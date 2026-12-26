package nodegate

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

func errf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

func openTelemetryV2TestDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "telemetry_v2.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&models.Server{},
		&models.NodeReport{},
		&models.AuditLog{},
		&models.Setting{},
		&models.ServerNICTraffic{},
		&models.PendingConfig{},
	); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// TestTelemetryV2_MetricsOnlineNodeEventLifecycle 覆盖 telemetry_v2 主控侧核心语义：
// 1. metrics 接管 mem/disk 与 30s 节流写库 last_seen_at / 连接数，不覆盖 xrayRunning 与 userRates；
// 2. online 维护在线人数/IP/速率，0 用户幂等清零；
// 3. node_event 触发 xray_start_failed / xray_recovered 审计，xray_running=false 即时清零在线名单，
//    并拦截 xray 停机后迟到的非零 online 帧回灌；
// 4. node_reports 1 分钟聚合行包含来自 metrics 与 online 的全部字段；
// 5. auth.BootID 自动兜底 metrics 网卡差分（即使 metrics 不再重复带 boot_id）。
func TestTelemetryV2_MetricsOnlineNodeEventLifecycle(t *testing.T) {
	db := openTelemetryV2TestDB(t)
	srv := models.Server{ID: 11, Name: "JP-Edge", Host: "10.0.0.11", NodeID: "node-11", Secret: "s"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	h := &Hub{
		DB:            db,
		conns:         make(map[uint64]*Conn),
		latestMetrics: make(map[uint64]*NodeMetricsSnapshot),
		nicAcc:        make(map[uint64]*nicAccumulator),
		nicConfigs:    make(map[uint64]*models.Server),
	}
	conn := newTestConn(11)
	h.conns[11] = conn

	// 建连 auth 首帧交接初始状态与 boot_id
	running := true
	h.applyAuthMetadata(conn, protocol.AuthPayload{
		NodeID:      "node-11",
		Version:     "v0.5.0",
		XrayVersion: "26.12.22",
		Caps:        []string{protocol.CapPushCA, protocol.CapSyncCerts, protocol.CapTelemetryV2},
		BootID:      "boot-alpha",
		NICs:        []protocol.NICInfo{{Name: "eth0", IsDefault: true, Selected: true}},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    "hash-1",
		RunningHash: "hash-1",
	}, time.Now(), true)

	if !conn.telemetryV2.Load() || !conn.xrayRunning.Load() || conn.bootID != "boot-alpha" {
		t.Fatalf("auth 初始化连接状态失败: v2=%v running=%v boot=%q",
			conn.telemetryV2.Load(), conn.xrayRunning.Load(), conn.bootID)
	}

	// 1. 发送 online 帧（2 个入站 email 归属 1 个去重用户）
	sendOnline := func(p protocol.OnlinePayload) {
		raw, _ := json.Marshal(p)
		h.handleOnline(conn, &protocol.Message{Type: protocol.MsgOnline, Payload: raw})
	}
	sendOnline(protocol.OnlinePayload{
		OnlineUsers: 2,
		OnlineIPs: []protocol.OnlineUserIPs{
			{Email: "u1.i1@panel.local", IPs: []string{"1.1.1.1"}},
			{Email: "u1.i2@panel.local", IPs: []string{"2.2.2.2"}},
		},
		UserRates: []protocol.UserRatePayload{
			{Email: "u1.i1@panel.local", Up: 512, Down: 1024},
		},
		TS: time.Now().Unix(),
	})

	snap, ok := h.GetLatestMetrics(11)
	if !ok || snap.OnlineUsers != 1 || len(snap.UserRates) != 1 || snap.UserRates[0].Down != 1024 {
		t.Fatalf("online 帧未正确写入快照: %+v", snap)
	}

	// 2. 发送 metrics 帧（无 boot_id、无 user_rates、无 xray_running；带 mem/disk/conns/nic_counters）
	conn.lastDBUpdate = time.Now().Add(-31 * time.Second)
	conn.lastReportAt = time.Now().Add(-2 * nodeReportSampleInterval)
	sendMetrics := func(m protocol.MetricsPayload) {
		raw, _ := json.Marshal(m)
		h.handleMetrics(conn, &protocol.Message{Type: protocol.MsgMetrics, Payload: raw})
	}
	sendMetrics(protocol.MetricsPayload{
		CPU:       35.5,
		Mem:       2048,
		MemTotal:  8192,
		Disk:      4096,
		DiskTotal: 16384,
		RxRate:    3000,
		TxRate:    4000,
		RxBytes:   10000,
		TxBytes:   20000,
		Conns:     &protocol.ConnStatsPayload{TCPEstablished: 15, TCPTotal: 20, UDP: 4},
		NICCounters: []protocol.NICCounter{
			{Name: "eth0", RxBytes: 10000, TxBytes: 20000},
		},
		TS: time.Now().Unix(),
	})

	snap, _ = h.GetLatestMetrics(11)
	if snap.CPU != 35.5 || snap.Mem != 2048 || snap.MemTotal != 8192 || snap.Disk != 4096 || snap.DiskTotal != 16384 {
		t.Fatalf("telemetry_v2 metrics 未更新 CPU/Mem/Disk: %+v", snap)
	}
	if !snap.XrayRunning || len(snap.UserRates) != 1 || snap.OnlineUsers != 1 {
		t.Fatalf("telemetry_v2 metrics 不应覆盖 XrayRunning 或 UserRates/OnlineUsers: %+v", snap)
	}

	// 验证 servers 表 last_seen_at 与连接数由 metrics 接管落库
	var gotSrv models.Server
	if err := db.First(&gotSrv, 11).Error; err != nil {
		t.Fatal(err)
	}
	if gotSrv.ConnTCPEstablished != 15 || gotSrv.LastSeenAt == nil {
		t.Fatalf("metrics 应接管 last_seen_at 与连接数落库: conn=%d last_seen=%v", gotSrv.ConnTCPEstablished, gotSrv.LastSeenAt)
	}

	// 验证 node_reports 1 分钟聚合行同时包含 metrics 与 online 字段
	var reports []models.NodeReport
	if err := db.Where("server_id = ?", 11).Find(&reports).Error; err != nil {
		t.Fatal(err)
	}
	if len(reports) == 0 {
		t.Fatal("应生成 node_reports 聚合行")
	}
	rep := reports[len(reports)-1]
	if rep.CPU != 35.5 || rep.Mem != 2048 || rep.Disk != 4096 || rep.OnlineUsers != 1 || rep.RxRate != 3000 {
		t.Fatalf("node_reports 聚合行字段不完整: %+v", rep)
	}

	// 验证 nicAcc 基线已吃进 auth.BootID（而非空字符串）
	h.nicMu.Lock()
	nicBoot := ""
	if acc := h.nicAcc[11]; acc != nil {
		nicBoot = acc.baseline.BootID
	}
	h.nicMu.Unlock()
	if nicBoot != "boot-alpha" {
		t.Fatalf("metrics 网卡差分应沿用 auth.BootID=boot-alpha，实际 %q", nicBoot)
	}

	// 3. online 发送 0 用户：幂等清零在线名单与速率
	sendOnline(protocol.OnlinePayload{OnlineUsers: 0, TS: time.Now().Unix()})
	snap, _ = h.GetLatestMetrics(11)
	if snap.OnlineUsers != 0 || len(snap.OnlineIPs) != 0 || len(snap.UserRates) != 0 {
		t.Fatalf("0 用户 online 帧应幂等清零在线名单与速率: %+v", snap)
	}

	// 先恢复有在线用户，再通过 node_event 上报 xray 失败停机
	sendOnline(protocol.OnlinePayload{
		OnlineUsers: 1,
		OnlineIPs:   []protocol.OnlineUserIPs{{Email: "u2.i1@panel.local", IPs: []string{"3.3.3.3"}}},
		UserRates:   []protocol.UserRatePayload{{Email: "u2.i1@panel.local", Up: 100, Down: 200}},
		TS:          time.Now().Unix(),
	})

	sendEvent := func(ev protocol.NodeEventPayload) {
		raw, _ := json.Marshal(ev)
		h.handleNodeEvent(conn, &protocol.Message{Type: protocol.MsgNodeEvent, Payload: raw})
	}
	sendEvent(protocol.NodeEventPayload{
		XrayRunning:   false,
		XrayState:     "failed",
		XrayLastError: "bind: address already in use",
		XrayErrorAt:   time.Now().Unix(),
		XrayFailures:  8,
		DiskHash:      "hash-1",
		RunningHash:   "hash-1",
		TS:            time.Now().Unix(),
	})

	// 停机瞬间在线名单与速率必须立即清零
	snap, _ = h.GetLatestMetrics(11)
	if snap.XrayRunning || snap.OnlineUsers != 0 || len(snap.OnlineIPs) != 0 || len(snap.UserRates) != 0 {
		t.Fatalf("node_event(xray_running=false) 应立即清零在线名单与速率: %+v", snap)
	}

	// 反向保护：xray 停机后迟到的非零 online 帧必须被丢弃，绝不写回僵尸在线名单
	sendOnline(protocol.OnlinePayload{
		OnlineUsers: 1,
		OnlineIPs:   []protocol.OnlineUserIPs{{Email: "u2.i1@panel.local", IPs: []string{"3.3.3.3"}}},
		UserRates:   []protocol.UserRatePayload{{Email: "u2.i1@panel.local", Up: 999, Down: 999}},
		TS:          time.Now().Unix(),
	})
	snap, _ = h.GetLatestMetrics(11)
	if snap.OnlineUsers != 0 || len(snap.OnlineIPs) != 0 || len(snap.UserRates) != 0 {
		t.Fatalf("xray 未运行时迟到的 online 帧不应写回非零在线数据: %+v", snap)
	}

	// 恢复运行：应产出 failed + recovered 两条系统审计
	sendEvent(protocol.NodeEventPayload{
		XrayRunning:  true,
		XrayState:    "running",
		XrayFailures: 0,
		DiskHash:     "hash-1",
		RunningHash:  "hash-1",
		XrayVersion:  "26.12.23",
		TS:           time.Now().Unix(),
	})
	var audits []models.AuditLog
	db.Order("id ASC").Find(&audits)
	if len(audits) != 2 || audits[0].Action != "servers.xray_start_failed" || audits[1].Action != "servers.xray_recovered" {
		t.Fatalf("node_event 跃迁应产生 failed 与 recovered 两条审计，实际: %+v", audits)
	}
	if err := db.First(&gotSrv, 11).Error; err != nil {
		t.Fatal(err)
	}
	if gotSrv.XrayVersion != "26.12.23" || gotSrv.XrayState != "running" || gotSrv.XrayLastError != "" {
		t.Fatalf("node_event 恢复后 servers 状态未更新: ver=%q state=%q err=%q",
			gotSrv.XrayVersion, gotSrv.XrayState, gotSrv.XrayLastError)
	}
}

// TestTelemetryV2_NodeEventTriggersRepairDisk 验证 node_event 检出磁盘偏离时触发冷推修复。
func TestTelemetryV2_NodeEventTriggersRepairDisk(t *testing.T) {
	h, db := newApplyHub(t)
	srv := seedServer(t, db, "node-12", "in-a")
	const stale = `{"inbounds":[{"tag":"in-a"}],"note":"stale-disk"}`
	markSynced(t, h, db, srv.ID, stale)

	conn := newTestConn(srv.ID)
	h.mu.Lock()
	h.conns[srv.ID] = conn
	h.mu.Unlock()

	raw, _ := json.Marshal(protocol.NodeEventPayload{
		XrayRunning: true,
		XrayState:   "running",
		DiskHash:    "drifted-hash",
		RunningHash: "expected-hash",
		TS:          time.Now().Unix(),
	})
	h.handleNodeEvent(conn, &protocol.Message{Type: protocol.MsgNodeEvent, Payload: raw})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p, err := h.Config.GetPending(srv.ID); err == nil && p != nil && p.Status == "pending" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("node_event 磁盘哈希偏离未触发 repairDisk 冷推修复")
}

// TestAgentOnlineIntervalSetting 验证 agent_online_interval 默认值与 clamp（2–1800s）。
func TestAgentOnlineIntervalSetting(t *testing.T) {
	db := openTelemetryV2TestDB(t)
	if got := services.AgentOnlineIntervalSec(db); got != 5 {
		t.Fatalf("默认 agent_online_interval 应为 5s，实际 %d", got)
	}
	if err := services.SaveAgentSettingsGroup(db, map[string]string{
		services.SettingAgentOnlineInterval: "1",
	}); err == nil || !strings.Contains(err.Error(), "2–1800") {
		t.Fatalf("online=1 应被拒绝（下限 2s），实际 err=%v", err)
	}
	if err := services.SaveAgentSettingsGroup(db, map[string]string{
		services.SettingAgentOnlineInterval: "12",
	}); err != nil {
		t.Fatalf("保存 online=12 失败: %v", err)
	}
	if got := services.AgentOnlineIntervalSec(db); got != 12 {
		t.Fatalf("保存后读取应为 12，实际 %d", got)
	}
	grp := services.AgentSettingsGroup(db)
	if grp[services.SettingAgentOnlineInterval] != "12" {
		t.Fatalf("AgentSettingsGroup 缺少 agent_online_interval: %+v", grp)
	}
}

// TestServeWSTelemetryV2Wire 端到端线格式验证（新 Agent ↔ 新 Master）：
// 1. 真实 ServeWS 握手：auth 带元数据 → auth_ok 含 telemetry_v2；
// 2. PushAgentSettings 收到 online_interval_sec；
// 3. 连续发送 metrics / online / node_event（不发 heartbeat）→ 内存快照、servers 与审计全部生效；
// 4. 旧 Agent（裸 auth + heartbeat）连接同一主控完整兼容。
func TestServeWSTelemetryV2Wire(t *testing.T) {
	db := openTelemetryV2TestDB(t)
	h := NewHub(db, nil, nil)
	t.Cleanup(h.Shutdown)

	srvV2 := models.Server{NodeID: "wire-v2", Secret: util.HashSecret("sec-v2"), Name: "WireV2"}
	srvOld := models.Server{NodeID: "wire-old", Secret: util.HashSecret("sec-old"), Name: "WireOld"}
	if err := db.Create(&srvV2).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&srvOld).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	// === 场景 A：新 Agent ↔ 新 Master（telemetry_v2，无 heartbeat）===
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=wire-v2", nil)
	if err != nil {
		t.Fatalf("dial v2: %v", err)
	}
	defer ws.Close()

	running := true
	authRaw, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "wire-v2",
		Secret:      "sec-v2",
		Version:     "v0.5.0",
		XrayVersion: "26.12.22",
		Caps:        []string{protocol.CapPushCA, protocol.CapSyncCerts},
		BootID:      "boot-wire",
		NICs:        []protocol.NICInfo{{Name: "ens3", IsDefault: true, Selected: true}},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    "dh-1",
		RunningHash: "rh-1",
	})
	if err := ws.WriteMessage(websocket.TextMessage, authRaw); err != nil {
		t.Fatal(err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	okMsg, err := protocol.Decode(data)
	if err != nil || okMsg.Type != protocol.MsgAuthOK {
		t.Fatalf("期望 auth_ok，实际 %v %s", err, string(data))
	}
	var authOK protocol.AuthOKPayload
	if err := okMsg.PayloadTo(&authOK); err != nil || !authOK.HasCap(protocol.CapTelemetryV2) {
		t.Fatalf("auth_ok 缺少 telemetry_v2: %+v", authOK)
	}

	// 读取主控上线下发的 agent_settings 并验证 online_interval_sec
	gotOnlineSec := 0
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for i := 0; i < 4; i++ {
		_, sdata, rerr := ws.ReadMessage()
		if rerr != nil {
			break
		}
		sm, derr := protocol.Decode(sdata)
		if derr == nil && sm.Type == protocol.MsgAgentSettings {
			var sp protocol.AgentSettingsPayload
			_ = sm.PayloadTo(&sp)
			gotOnlineSec = sp.OnlineIntervalSec
			ack, _ := protocol.Encode(protocol.MsgResult, sm.ID, protocol.ResultPayload{OK: true})
			_ = ws.WriteMessage(websocket.TextMessage, ack)
			break
		}
	}
	_ = ws.SetReadDeadline(time.Time{})
	if gotOnlineSec != 5 {
		t.Fatalf("上线下发 agent_settings.online_interval_sec = %d, want 5", gotOnlineSec)
	}

	// 发 metrics + online + node_event（全程不发 heartbeat）
	mRaw, _ := protocol.Encode(protocol.MsgMetrics, "", protocol.MetricsPayload{
		CPU: 22, Mem: 512, MemTotal: 2048, Disk: 100, DiskTotal: 1000, RxRate: 500, TxRate: 600, TS: time.Now().Unix(),
	})
	oRaw, _ := protocol.Encode(protocol.MsgOnline, "", protocol.OnlinePayload{
		OnlineUsers: 1,
		OnlineIPs:   []protocol.OnlineUserIPs{{Email: "u5.i1@panel.local", IPs: []string{"9.9.9.9"}}},
		UserRates:   []protocol.UserRatePayload{{Email: "u5.i1@panel.local", Up: 30, Down: 40}},
		TS:          time.Now().Unix(),
	})
	if err := ws.WriteMessage(websocket.TextMessage, mRaw); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, oRaw); err != nil {
		t.Fatal(err)
	}
	waitMetrics(t, h, srvV2.ID, func(m *NodeMetricsSnapshot) bool {
		return m.CPU == 22 && m.Mem == 512 && m.OnlineUsers == 1 && len(m.UserRates) == 1 && m.XrayRunning
	})

	evRaw, _ := protocol.Encode(protocol.MsgNodeEvent, "", protocol.NodeEventPayload{
		XrayRunning:   false,
		XrayState:     "failed",
		XrayLastError: "port occupied",
		XrayFailures:  8,
		TS:            time.Now().Unix(),
	})
	if err := ws.WriteMessage(websocket.TextMessage, evRaw); err != nil {
		t.Fatal(err)
	}
	waitMetrics(t, h, srvV2.ID, func(m *NodeMetricsSnapshot) bool {
		return !m.XrayRunning && m.OnlineUsers == 0 && len(m.UserRates) == 0
	})
	closeWSAndWait(t, h, ws, srvV2.ID)

	// === 场景 B：旧 Agent（裸 auth + heartbeat）↔ 新 Master ===
	wsOld, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=wire-old", nil)
	if err != nil {
		t.Fatalf("dial old: %v", err)
	}
	defer wsOld.Close()

	oldAuth, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{NodeID: "wire-old", Secret: "sec-old"})
	if err := wsOld.WriteMessage(websocket.TextMessage, oldAuth); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wsOld.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	hbRaw, _ := protocol.Encode(protocol.MsgHeartbeat, "", protocol.HeartbeatPayload{
		CPU: 44, Mem: 777, MemTotal: 1024, RxRate: 88, XrayRunning: true, OnlineUsers: 2, Version: "v0.4.0", TS: time.Now().Unix(),
	})
	if err := wsOld.WriteMessage(websocket.TextMessage, hbRaw); err != nil {
		t.Fatal(err)
	}
	waitMetrics(t, h, srvOld.ID, func(m *NodeMetricsSnapshot) bool {
		return m.CPU == 44 && m.Mem == 777 && m.RxRate == 88 && m.OnlineUsers == 2 && m.XrayRunning
	})
	closeWSAndWait(t, h, wsOld, srvOld.ID)
}

// TestServeWSAuthDriftRepairRunsAfterCertPusher 验证 auth 首帧检出磁盘哈希偏离时，
// repairDisk 严格在 CertPusher 完成之后才执行（不会抢在证书落盘之前冷推）。
func TestServeWSAuthDriftRepairRunsAfterCertPusher(t *testing.T) {
	h, db := newApplyHub(t)
	srv := seedServer(t, db, "node-drift-order", "in-a")
	if err := db.Model(&models.Server{}).Where("id = ?", srv.ID).Update("secret", util.HashSecret("sec")).Error; err != nil {
		t.Fatal(err)
	}
	const stale = `{"inbounds":[{"tag":"in-a"}],"note":"stale"}`
	markSynced(t, h, db, srv.ID, stale)

	certDone := make(chan struct{})
	h.CertPusher = func(serverID uint64) {
		time.Sleep(80 * time.Millisecond)
		// CertPusher 尚未返回时，pending 行仍应为 pushed（repairDisk 不得抢跑）
		if p, err := h.Config.GetPending(serverID); err == nil && p != nil && p.Status != "pushed" {
			t.Errorf("CertPusher 未完成前 repairDisk 已抢跑修改 pending.Status=%q", p.Status)
		}
		close(certDone)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=node-drift-order", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()

	running := true
	authRaw, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "node-drift-order",
		Secret:      "sec",
		Caps:        []string{protocol.CapPushCA, protocol.CapSyncCerts, protocol.CapTelemetryV2},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    "drifted-on-auth",
		RunningHash: "drifted-on-auth",
	})
	if err := ws.WriteMessage(websocket.TextMessage, authRaw); err != nil {
		t.Fatal(err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	okMsg, err := protocol.Decode(data)
	if err != nil || okMsg.Type != protocol.MsgAuthOK {
		t.Fatalf("期望 auth_ok，实际 %v %s", err, string(data))
	}

	select {
	case <-certDone:
	case <-time.After(3 * time.Second):
		t.Fatal("等待 CertPusher 完成超时")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p, err := h.Config.GetPending(srv.ID); err == nil && p != nil && p.Status == "pending" {
			closeWSAndWait(t, h, ws, srv.ID)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	closeWSAndWait(t, h, ws, srv.ID)
	t.Fatal("CertPusher 完成后 repairDisk 仍未重建 pending 配置")
}

// TestServeWSTelemetryV2RollbackFlag 验证主控 auth_ok.caps 移除 CapTelemetryV2 回滚时，
// 即使新 Agent 仍在 auth 中附带 XrayRunning 与 CapTelemetryV2，主控也不会误置 conn.telemetryV2，
// 旧 metrics 携带的 UserRates 与 XrayRunning 仍会被完整保留。
func TestServeWSTelemetryV2RollbackFlag(t *testing.T) {
	db := openTelemetryV2TestDB(t)
	h := NewHub(db, nil, nil)
	h.advertisedCaps = []string{protocol.CapTrafficAck, protocol.CapMetricsSplit}
	t.Cleanup(h.Shutdown)

	srv := models.Server{NodeID: "rollback-node", Secret: util.HashSecret("sec-rb"), Name: "Rollback"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=rollback-node", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()

	running := false
	authRaw, _ := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "rollback-node",
		Secret:      "sec-rb",
		Caps:        []string{protocol.CapPushCA, protocol.CapSyncCerts, protocol.CapTelemetryV2},
		XrayRunning: &running,
		XrayState:   "stopped",
	})
	if err := ws.WriteMessage(websocket.TextMessage, authRaw); err != nil {
		t.Fatal(err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	okMsg, err := protocol.Decode(data)
	if err != nil || okMsg.Type != protocol.MsgAuthOK {
		t.Fatalf("期望 auth_ok，实际 %v %s", err, string(data))
	}
	var authOK protocol.AuthOKPayload
	if err := okMsg.PayloadTo(&authOK); err != nil || authOK.HasCap(protocol.CapTelemetryV2) {
		t.Fatalf("回滚模式下 auth_ok 不应包含 telemetry_v2: %+v", authOK)
	}

	// 发送旧 metrics（携带 XrayRunning=true 与 UserRates）
	mRaw, _ := protocol.Encode(protocol.MsgMetrics, "", protocol.MetricsPayload{
		CPU:         19,
		RxRate:      100,
		TxRate:      200,
		XrayRunning: true,
		UserRates:   []protocol.UserRatePayload{{Email: "u9.i1@panel.local", Up: 77, Down: 88}},
		TS:          time.Now().Unix(),
	})
	if err := ws.WriteMessage(websocket.TextMessage, mRaw); err != nil {
		t.Fatal(err)
	}

	waitMetrics(t, h, srv.ID, func(m *NodeMetricsSnapshot) bool {
		return m.CPU == 19 && m.XrayRunning && len(m.UserRates) == 1 && m.UserRates[0].Down == 88
	})

	// 回滚模式下即使意外收到 online / node_event 帧，也不得绕过开关强制置位 conn.telemetryV2
	onlineRaw, _ := protocol.Encode(protocol.MsgOnline, "", protocol.OnlinePayload{
		OnlineUsers: 3,
		OnlineIPs:   []protocol.OnlineUserIPs{{Email: "u9.i1@panel.local", IPs: []string{"1.2.3.4"}}},
		TS:          time.Now().Unix(),
	})
	evRaw, _ := protocol.Encode(protocol.MsgNodeEvent, "", protocol.NodeEventPayload{
		XrayRunning: false,
		XrayState:   "failed",
		TS:          time.Now().Unix(),
	})
	if err := ws.WriteMessage(websocket.TextMessage, onlineRaw); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, evRaw); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	h.mu.RLock()
	conn := h.conns[srv.ID]
	h.mu.RUnlock()
	if conn != nil && conn.telemetryV2.Load() {
		t.Fatal("回滚模式下 conn.telemetryV2 必须保持 false")
	}
	if snap, ok := h.GetLatestMetrics(srv.ID); !ok || !snap.XrayRunning || snap.OnlineUsers != 0 {
		t.Fatalf("回滚模式下 online/node_event 不应覆盖旧指标语义: %+v", snap)
	}
	closeWSAndWait(t, h, ws, srv.ID)
}
