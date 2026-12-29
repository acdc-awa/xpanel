package nodegate

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// TestPushPending_CertSyncBeforeConfigAndGCAfter 验证 PushPending 的严格时序：
// CertSyncer 必须在 MsgPushConfig 之前同步完成；CertGC 必须在 MsgPushConfig 成功并落账后才触发。
func TestPushPending_CertSyncBeforeConfigAndGCAfter(t *testing.T) {
	h, db := newApplyHub(t)
	srv := seedServer(t, db, "node-cert-order", "in-tls")
	const cfg = `{"inbounds":[{"tag":"in-tls","streamSettings":{"tlsSettings":{"certificates":[{"certificateFile":"/etc/xray/certs/cert-2/fullchain.pem","keyFile":"/etc/xray/certs/cert-2/key.pem"}]}}}]}`
	if err := h.Config.SavePending(srv.ID, cfg); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}

	gcDone := make(chan struct{})
	h.CertSyncer = func(serverID uint64, configJSON string) error {
		if serverID != srv.ID {
			t.Errorf("CertSyncer serverID = %d, want %d", serverID, srv.ID)
		}
		if !strings.Contains(configJSON, "in-tls") {
			t.Errorf("CertSyncer 未收到目标配置 JSON: %s", configJSON)
		}
		record("cert_sync")
		return nil
	}
	h.CertGC = func(serverID uint64) {
		if serverID != srv.ID {
			t.Errorf("CertGC serverID = %d, want %d", serverID, srv.ID)
		}
		record("cert_gc")
		close(gcDone)
	}

	conn := newTestConn(srv.ID)
	h.mu.Lock()
	h.conns[srv.ID] = conn
	h.mu.Unlock()
	t.Cleanup(func() { conn.closeSafe() })
	go func() {
		for {
			select {
			case raw := <-conn.Send:
				msg, err := protocol.Decode(raw)
				if err != nil {
					continue
				}
				if msg.Type == protocol.MsgPushConfig {
					record("push_config")
				}
				resRaw, _ := json.Marshal(protocol.ResultPayload{OK: true})
				h.handleResult(&protocol.Message{Type: protocol.MsgResult, ID: msg.ID, Payload: resRaw})
			case <-conn.done:
				return
			}
		}
	}()

	h.PushPending(srv.ID)

	select {
	case <-gcDone:
	case <-time.After(3 * time.Second):
		t.Fatal("等待 CertGC 完成超时")
	}

	mu.Lock()
	got := strings.Join(events, " -> ")
	mu.Unlock()
	want := "cert_sync -> push_config -> cert_gc"
	if got != want {
		t.Fatalf("执行顺序 = %q, want %q", got, want)
	}
}

// TestPushPending_CertSyncFailureBlocksConfigPush 验证当托管证书下发失败时，
// PushPending 必须暂缓下发 MsgPushConfig、不触发 CertGC，并把原因写入 pending.last_error。
func TestPushPending_CertSyncFailureBlocksConfigPush(t *testing.T) {
	h, db := newApplyHub(t)
	srv := seedServer(t, db, "node-cert-fail", "in-tls")
	const cfg = `{"inbounds":[{"tag":"in-tls"}]}`
	if err := h.Config.SavePending(srv.ID, cfg); err != nil {
		t.Fatal(err)
	}

	gcCalled := false
	pushCalled := false
	h.CertSyncer = func(serverID uint64, configJSON string) error {
		return errors.New("节点拒收证书")
	}
	h.CertGC = func(serverID uint64) {
		gcCalled = true
	}

	conn := newTestConn(srv.ID)
	h.mu.Lock()
	h.conns[srv.ID] = conn
	h.mu.Unlock()
	t.Cleanup(func() { conn.closeSafe() })
	go func() {
		for {
			select {
			case raw := <-conn.Send:
				msg, err := protocol.Decode(raw)
				if err != nil {
					continue
				}
				if msg.Type == protocol.MsgPushConfig {
					pushCalled = true
				}
				resRaw, _ := json.Marshal(protocol.ResultPayload{OK: true})
				h.handleResult(&protocol.Message{Type: protocol.MsgResult, ID: msg.ID, Payload: resRaw})
			case <-conn.done:
				return
			}
		}
	}()

	h.PushPending(srv.ID)

	if pushCalled {
		t.Fatal("证书下发失败时绝不能继续发送 MsgPushConfig")
	}
	if gcCalled {
		t.Fatal("配置未生效时绝不能触发 CertGC")
	}
	var p models.PendingConfig
	if err := db.Where("server_id = ?", srv.ID).First(&p).Error; err != nil {
		t.Fatal(err)
	}
	if p.Status != "pending" {
		t.Fatalf("pending.Status = %q, want pending", p.Status)
	}
	if !strings.Contains(p.LastError, "证书下发失败") {
		t.Fatalf("pending.LastError = %q, 应包含证书下发失败原因", p.LastError)
	}
}

// TestServeWS_DriftRepairFailureSkipsCertGC 验证节点重连时若 auth 检出磁盘哈希偏离（needRepair=true）
// 且 pending 原本为 pushed：当 repairDisk 的冷推失败时，绝不能提前触发 CertGC 删除节点磁盘上的旧证书；
// 而当磁盘无偏离正常重连时，CertGC 正常触发一次。
func TestServeWS_DriftRepairFailureSkipsCertGC(t *testing.T) {
	h, db := newApplyHub(t)
	srv := seedServer(t, db, "node-drift-gc", "in-tls")
	if err := db.Model(&models.Server{}).Where("id = ?", srv.ID).Update("secret", util.HashSecret("sec")).Error; err != nil {
		t.Fatal(err)
	}
	const syncedCfg = `{"inbounds":[{"tag":"in-tls"}]}`
	markSynced(t, h, db, srv.ID, syncedCfg)

	var gcCount atomic.Int32
	pushAttempted := make(chan struct{}, 1)
	h.CertPusher = func(serverID uint64) {}
	h.CertGC = func(serverID uint64) {
		gcCount.Add(1)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	// 1. 磁盘哈希偏离重连，且节点拒绝本次 repairDisk 冷推 → CertGC 必须为 0 次
	ws1, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=node-drift-gc", nil)
	if err != nil {
		t.Fatalf("dial ws1: %v", err)
	}
	running := true
	authDrift, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "node-drift-gc",
		Secret:      "sec",
		Caps:        []string{protocol.CapSyncCerts, protocol.CapTelemetryV2},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    "old-disk-hash-with-cert-a",
		RunningHash: "old-disk-hash-with-cert-a",
	})
	if err := ws1.WriteMessage(websocket.TextMessage, authDrift); err != nil {
		t.Fatal(err)
	}
	// 读取 auth_ok，随后对收到的 push_config 返回失败回执
	go func() {
		for {
			_, raw, rerr := ws1.ReadMessage()
			if rerr != nil {
				return
			}
			msg, derr := protocol.Decode(raw)
			if derr != nil {
				continue
			}
			if msg.Type == protocol.MsgPushConfig {
				resRaw, _ := protocol.Encode(protocol.MsgResult, msg.ID, protocol.ResultPayload{
					OK:    false,
					Error: "模拟冷推失败",
				})
				_ = ws1.WriteMessage(websocket.TextMessage, resRaw)
				select {
				case pushAttempted <- struct{}{}:
				default:
				}
			} else if msg.ID != "" {
				resRaw, _ := protocol.Encode(protocol.MsgResult, msg.ID, protocol.ResultPayload{OK: true})
				_ = ws1.WriteMessage(websocket.TextMessage, resRaw)
			}
		}
	}()

	select {
	case <-pushAttempted:
	case <-time.After(3 * time.Second):
		ws1.Close()
		t.Fatal("等待 repairDisk 发起 MsgPushConfig 超时")
	}
	time.Sleep(80 * time.Millisecond)
	closeWSAndWait(t, h, ws1, srv.ID)

	if got := gcCount.Load(); got != 0 {
		t.Fatalf("repairDisk 冷推失败时绝不能触发 CertGC，实际触发 %d 次", got)
	}

	// 2. 正向对照：无待推送且磁盘哈希完全一致时重连 → CertGC 正常执行 1 次
	markSynced(t, h, db, srv.ID, syncedCfg)
	var p models.PendingConfig
	if err := db.Where("server_id = ?", srv.ID).First(&p).Error; err != nil {
		t.Fatal(err)
	}
	gcTriggered := make(chan struct{}, 1)
	h.CertGC = func(serverID uint64) {
		gcCount.Add(1)
		select {
		case gcTriggered <- struct{}{}:
		default:
		}
	}

	ws2, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=node-drift-gc", nil)
	if err != nil {
		t.Fatalf("dial ws2: %v", err)
	}
	authSynced, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "node-drift-gc",
		Secret:      "sec",
		Caps:        []string{protocol.CapSyncCerts, protocol.CapTelemetryV2},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    p.AppliedHash,
		RunningHash: p.AppliedHash,
	})
	if err := ws2.WriteMessage(websocket.TextMessage, authSynced); err != nil {
		t.Fatal(err)
	}
	_, _, _ = ws2.ReadMessage() // auth_ok

	select {
	case <-gcTriggered:
	case <-time.After(3 * time.Second):
		ws2.Close()
		t.Fatal("正常同步态重连时应触发一次 CertGC")
	}
	closeWSAndWait(t, h, ws2, srv.ID)
	if got := gcCount.Load(); got != 1 {
		t.Fatalf("期望 CertGC 共触发 1 次，实际 %d 次", got)
	}
}
