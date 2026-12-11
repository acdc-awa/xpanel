package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// TestEnqueueConfigSkipsNoopClientOnlyEditAndStillPushesDependent 验证：
//  1. 修改入站的仅客户端字段（如 tlsSettings.serverName / udphop）时，源服务器生成结果与已应用字节一致，
//     enqueueConfig 自动跳过 SavePending 与冷推，不触发服务端重启；
//  2. 引用该入站的依赖服务器（出站为客户端角色，serverName / udphop 确实变化）独立判定并正常入队推送；
//  3. 反向验证：源服务器存在磁盘偏离（xray_disk_hash != applied_hash）或真实服务端字段变化时，仍正常入队推送。
func TestEnqueueConfigSkipsNoopClientOnlyEditAndStillPushesDependent(t *testing.T) {
	deps, db := setupTestDeps(t)
	cfgSvc := &services.ConfigService{DB: db}
	deps.Config = cfgSvc
	deps.Hub = nodegate.NewHub(db, nil, cfgSvc)
	gin.SetMode(gin.TestMode)

	srvA := models.Server{Name: "Origin", Host: "10.0.0.1", NodeID: "node-a", Secret: "s1", Status: 1}
	srvB := models.Server{Name: "Transit", Host: "10.0.0.2", NodeID: "node-b", Secret: "s2", Status: 1}
	if err := db.Create(&srvA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&srvB).Error; err != nil {
		t.Fatal(err)
	}

	inbA := models.Inbound{
		ServerID:     srvA.ID,
		Tag:          "hy-origin",
		Protocol:     models.ProtocolHysteria,
		Port:         8443,
		Type:         models.InboundTypeUser,
		InternalUUID: "11111111-1111-1111-1111-111111111111",
		StreamSettings: `{
			"network":"hysteria",
			"security":"tls",
			"tlsSettings":{"serverName":"old.example.com","certificates":[{"certificateFile":"/etc/cert.pem","keyFile":"/etc/key.pem"}]},
			"hysteriaSettings":{"version":2,"udpIdleTimeout":60},
			"finalmask":{"udp":[{"type":"udphop","settings":{"mode":"intervalRemote","remotePorts":"20000-25000"}}]}
		}`,
		Enabled: true,
	}
	if err := db.Create(&inbA).Error; err != nil {
		t.Fatal(err)
	}
	refID := inbA.ID
	obB := models.ServerOutbound{
		ServerID:     srvB.ID,
		Tag:          "to-origin",
		Protocol:     models.ProtocolHysteria,
		InboundRef:   &refID,
		InternalUUID: "22222222-2222-2222-2222-222222222222",
		Enabled:      true,
	}
	if err := db.Create(&obB).Error; err != nil {
		t.Fatal(err)
	}

	// 初始同步两台服务器：标记为 pushed + applied，且 disk_hash 与 applied_hash 一致
	markSynced := func(serverID uint64) {
		t.Helper()
		cfg, err := cfgSvc.Generate(serverID)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfgSvc.SavePending(serverID, cfg); err != nil {
			t.Fatal(err)
		}
		p, err := cfgSvc.GetPending(serverID)
		if err != nil || p == nil {
			t.Fatal(err)
		}
		if _, err := cfgSvc.MarkPushedIfSame(p.ID, cfg); err != nil {
			t.Fatal(err)
		}
		if err := cfgSvc.MarkApplied(serverID, cfg); err != nil {
			t.Fatal(err)
		}
		db.Model(&models.Server{}).Where("id = ?", serverID).Update("xray_disk_hash", services.ContentHash(cfg))
	}
	markSynced(srvA.ID)
	markSynced(srvB.ID)

	// 1. 仅修改入站客户端字段：tlsSettings.serverName 与 udphop.remotePorts
	newStream := `{
		"network":"hysteria",
		"security":"tls",
		"tlsSettings":{"serverName":"new.example.com","certificates":[{"certificateFile":"/etc/cert.pem","keyFile":"/etc/key.pem"}]},
		"hysteriaSettings":{"version":2,"udpIdleTimeout":60},
		"finalmask":{"udp":[{"type":"udphop","settings":{"mode":"intervalRemote","remotePorts":"30000-35000"}}]}
	}`
	body, _ := json.Marshal(map[string]any{"stream_settings": newStream})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(inbA.ID, 10)}}
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/inbounds/"+strconv.FormatUint(inbA.ID, 10), bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminUpdateInbound(c)
	if w.Code != http.StatusOK {
		t.Fatalf("update inbound failed: %d, body=%s", w.Code, w.Body.String())
	}

	pA, _ := cfgSvc.GetPending(srvA.ID)
	if pA == nil || pA.Status != "pushed" {
		t.Fatalf("仅改客户端字段时源服务器不应重新入队冷推，实际 status=%v", pA)
	}
	pB, _ := cfgSvc.GetPending(srvB.ID)
	if pB == nil || pB.Status != "pending" {
		t.Fatalf("依赖服务器的出站需消费新 serverName/udphop，应进入 pending，实际: %+v", pB)
	}

	// 2. 反向验证：源服务器磁盘偏离时，即使内容一致也必须入队修复
	db.Model(&models.Server{}).Where("id = ?", srvA.ID).Update("xray_disk_hash", "drifted-hash")
	if err := deps.enqueueConfig(srvA.ID); err != nil {
		t.Fatalf("enqueueConfig failed: %v", err)
	}
	pA2, _ := cfgSvc.GetPending(srvA.ID)
	if pA2 == nil || pA2.Status != "pending" {
		t.Fatalf("磁盘偏离时不得跳过冷推，实际: %+v", pA2)
	}
}

// TestAdminUpdateAccessPointSkipsSyncOnClientOnlyFields 验证：
// 仅改接入点的展示/客户端连接属性（name/custom_host/custom_port/client_tls/remark）时，
// 不调用 TriggerUserChange 广播热更；改 enabled / target / permission_group_ids 时正常触发。
func TestAdminUpdateAccessPointSkipsSyncOnClientOnlyFields(t *testing.T) {
	deps, db := setupTestDeps(t)
	cfgSvc := &services.ConfigService{DB: db}
	hub := nodegate.NewHub(db, nil, cfgSvc)
	deps.Config = cfgSvc
	deps.Hub = hub
	gin.SetMode(gin.TestMode)

	const plainSecret = "test-ap-secret"
	srv := models.Server{Name: "S1", Host: "10.0.0.1", NodeID: "node-ap", Secret: util.HashSecret(plainSecret), Status: 1}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	inb := models.Inbound{
		ServerID:       srv.ID,
		Tag:            "vless-ap",
		Protocol:       models.ProtocolVless,
		Port:           443,
		Type:           models.InboundTypeUser,
		StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"a.example.com"}}`,
		Enabled:        true,
	}
	if err := db.Create(&inb).Error; err != nil {
		t.Fatal(err)
	}
	inbID := inb.ID
	ap := models.UserAccessPoint{
		Name:            "AP-1",
		CustomHost:      "old.example.com",
		CustomPort:      443,
		TargetType:      "inbound",
		TargetInboundID: &inbID,
		Enabled:         true,
		Remark:          "r1",
	}
	if err := db.Create(&ap).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.PermissionGroupAccessPoint{PermissionGroupID: 1, AccessPointID: ap.ID}).Error; err != nil {
		t.Fatal(err)
	}

	// 启动测试 WS 服务并连上模拟节点，精确捕获 Hub 下发的 MsgSyncUsers 帧
	wsRouter := gin.New()
	wsRouter.GET("/node/ws", hub.ServeWS)
	wsSrv := httptest.NewServer(wsRouter)
	t.Cleanup(wsSrv.Close)
	t.Cleanup(hub.Shutdown)

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/node/ws"
	wsConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial test ws failed: %v", err)
	}
	t.Cleanup(func() { _ = wsConn.Close() })
	authFrame, _ := protocol.Encode(protocol.MsgAuth, "auth-1", protocol.AuthPayload{
		NodeID: srv.NodeID,
		Secret: plainSecret,
	})
	if err := wsConn.WriteMessage(websocket.TextMessage, authFrame); err != nil {
		t.Fatalf("send auth frame failed: %v", err)
	}

	var syncCalls atomic.Int32
	initialSyncDone := make(chan struct{}, 1)
	go func() {
		for {
			_, data, rerr := wsConn.ReadMessage()
			if rerr != nil {
				return
			}
			msg, derr := protocol.Decode(data)
			if derr != nil {
				continue
			}
			if msg.Type == protocol.MsgSyncUsers {
				n := syncCalls.Add(1)
				if n == 1 {
					select {
					case initialSyncDone <- struct{}{}:
					default:
					}
				}
			}
			if msg.ID != "" {
				reply, _ := protocol.Encode(protocol.MsgResult, msg.ID, protocol.ResultPayload{OK: true})
				_ = wsConn.WriteMessage(websocket.TextMessage, reply)
			}
		}
	}()

	// 等待节点上线首帧初始同步完成并清零计数
	select {
	case <-initialSyncDone:
	case <-time.After(3 * time.Second):
		t.Fatal("等待节点上线初始 SyncUsers 超时")
	}
	syncCalls.Store(0)

	putAP := func(payload map[string]any) {
		t.Helper()
		b, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(ap.ID, 10)}}
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/access-points/"+strconv.FormatUint(ap.ID, 10), bytes.NewReader(b))
		c.Request.Header.Set("Content-Type", "application/json")
		deps.AdminUpdateAccessPoint(c)
		if w.Code != http.StatusOK {
			t.Fatalf("AdminUpdateAccessPoint failed: %d, body=%s", w.Code, w.Body.String())
		}
	}

	// 1. 仅改名称、自定义连接地址/端口、client_tls、备注（权限组与启停/目标均不变）
	putAP(map[string]any{
		"name":                 "AP-1-Renamed",
		"custom_host":          "cdn.example.com",
		"custom_port":          8443,
		"client_tls":           map[string]any{"sni": "sni.example.com", "fingerprint": "chrome"},
		"target_type":          "inbound",
		"target_inbound_id":    inbID,
		"enabled":              true,
		"remark":               "new-remark",
		"permission_group_ids": []uint64{1},
	})
	time.Sleep(150 * time.Millisecond)
	if syncCalls.Load() != 0 {
		t.Fatalf("仅改接入点客户端/展示字段不应触发用户热更广播，实际触发 %d 次", syncCalls.Load())
	}

	waitSyncCount := func(want int32, label string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if syncCalls.Load() >= want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("%s：期望触发 %d 次热更广播，实际 %d 次", label, want, syncCalls.Load())
	}

	// 2. 反向验证：修改权限组 -> 必须触发热更广播
	putAP(map[string]any{
		"name":                 "AP-1-Renamed",
		"custom_host":          "cdn.example.com",
		"custom_port":          8443,
		"target_type":          "inbound",
		"target_inbound_id":    inbID,
		"enabled":              true,
		"remark":               "new-remark",
		"permission_group_ids": []uint64{1, 2},
	})
	waitSyncCount(1, "修改权限组")

	// 3. 反向验证：禁用接入点 -> 必须触发热更广播
	putAP(map[string]any{
		"name":                 "AP-1-Renamed",
		"custom_host":          "cdn.example.com",
		"custom_port":          8443,
		"target_type":          "inbound",
		"target_inbound_id":    inbID,
		"enabled":              false,
		"remark":               "new-remark",
		"permission_group_ids": []uint64{1, 2},
	})
	waitSyncCount(2, "禁用接入点")
}
