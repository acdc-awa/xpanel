package nodegate

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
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
