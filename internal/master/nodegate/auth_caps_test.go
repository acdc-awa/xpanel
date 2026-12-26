package nodegate

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// TestServeWSAuthOKAdvertisesTrafficAck 真实握手：auth_ok 必须声明 traffic_ack 能力。
//
// 这是节点侧「等落库回执才删批」的唯一开关。一旦漏发（或回退成裸 {ok:true}），节点会静默
// 降级为发完即删——数据不丢但失去至少一次投递，且没有任何报错能提示这件事。所以这里走
// ServeWS 的真实握手把线格式钉住，而不是断言构造出的结构体（那样测不到回归）。
func TestServeWSAuthOKAdvertisesTrafficAck(t *testing.T) {
	h := newTestHub(t)
	srv := models.Server{NodeID: "node-caps", Secret: util.HashSecret("sec-caps"), Name: "caps"}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatalf("建服务器记录: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/node/ws?node_id=node-caps"
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()

	auth, err := protocol.Encode(protocol.MsgAuth, "",
		protocol.AuthPayload{NodeID: "node-caps", Secret: "sec-caps"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, auth); err != nil {
		t.Fatalf("写 auth: %v", err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("读 auth_ok: %v", err)
	}
	msg, err := protocol.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Type != protocol.MsgAuthOK {
		t.Fatalf("应回 auth_ok，实际 %s（payload=%s）", msg.Type, string(msg.Payload))
	}

	// 旧节点只看 ok：这个字段必须保留，否则旧节点判定认证失败
	var generic protocol.ResultPayload
	if err := msg.PayloadTo(&generic); err != nil {
		t.Fatalf("auth_ok 应按旧结构可解析（旧节点兼容）: %v", err)
	}
	if !generic.OK {
		t.Fatalf("auth_ok 必须带 ok=true，实际 payload=%s", string(msg.Payload))
	}

	var caps protocol.AuthOKPayload
	if err := msg.PayloadTo(&caps); err != nil {
		t.Fatal(err)
	}
	if !caps.HasCap(protocol.CapTrafficAck) {
		t.Fatalf("auth_ok 必须声明 %s（否则节点降级为发完即删），实际 payload=%s",
			protocol.CapTrafficAck, string(msg.Payload))
	}
	if !caps.HasCap(protocol.CapMetricsSplit) {
		t.Fatalf("auth_ok 必须声明 %s，实际 payload=%s",
			protocol.CapMetricsSplit, string(msg.Payload))
	}
	if !caps.HasCap(protocol.CapTelemetryV2) {
		t.Fatalf("auth_ok 必须声明 %s（否则节点无法启用遥测 v2），实际 payload=%s",
			protocol.CapTelemetryV2, string(msg.Payload))
	}

	// 收尾：auth_ok 之后 ServeWS 还要写在线状态、起后台推送，等网关注销再让测试返回。
	closeWSAndWait(t, h, ws, srv.ID)
}

// TestServeWSAuthMetadataAppliedBeforePushPending 验证 auth 首帧携带的 caps/disk_hash/boot_id/nics
// 在 CertPusher/PushPending 执行之前就已同步落库并写入内存快照，消灭上线竞态窗口。
func TestServeWSAuthMetadataAppliedBeforePushPending(t *testing.T) {
	h := newTestHub(t)
	srv := models.Server{NodeID: "node-hello", Secret: util.HashSecret("sec-hello"), Name: "hello"}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatalf("建服务器记录: %v", err)
	}

	checked := make(chan error, 1)
	h.CertPusher = func(serverID uint64) {
		var got models.Server
		if err := h.DB.First(&got, serverID).Error; err != nil {
			checked <- err
			return
		}
		if got.AgentCaps != "push_ca,sync_certs" || got.AgentVersion != "v0.5.0" ||
			got.XrayVersion != "26.12.22" || got.XrayDiskHash != "disk-h1" || !got.XrayRunning {
			checked <- errf("CertPusher 运行时 auth 元数据尚未落库: caps=%q ver=%q xray=%q hash=%q running=%v",
				got.AgentCaps, got.AgentVersion, got.XrayVersion, got.XrayDiskHash, got.XrayRunning)
			return
		}
		snap, ok := h.GetLatestMetrics(serverID)
		if !ok || snap.BootID != "boot-hello" || len(snap.NICs) != 1 || snap.NICs[0].Name != "eth0" {
			checked <- errf("CertPusher 运行时内存快照未同步 auth 元数据: ok=%v snap=%+v", ok, snap)
			return
		}
		checked <- nil
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws?node_id=node-hello", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()

	running := true
	auth, err := protocol.Encode(protocol.MsgAuth, "", protocol.AuthPayload{
		NodeID:      "node-hello",
		Secret:      "sec-hello",
		Version:     "v0.5.0",
		XrayVersion: "26.12.22",
		Caps:        []string{protocol.CapPushCA, protocol.CapSyncCerts},
		BootID:      "boot-hello",
		NICs:        []protocol.NICInfo{{Name: "eth0", IsDefault: true, Selected: true}},
		XrayRunning: &running,
		XrayState:   "running",
		DiskHash:    "disk-h1",
		RunningHash: "run-h1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, auth); err != nil {
		t.Fatalf("写 auth: %v", err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("读 auth_ok: %v", err)
	}
	msg, err := protocol.Decode(data)
	if err != nil || msg.Type != protocol.MsgAuthOK {
		t.Fatalf("应回 auth_ok，实际 %v %s", err, string(data))
	}
	if cerr := <-checked; cerr != nil {
		t.Fatal(cerr)
	}
	closeWSAndWait(t, h, ws, srv.ID)
}

// TestServeWSAuthBadRejectsWrongSecret 认证失败仍回 bad_auth（能力声明不得影响失败路径）。
func TestServeWSAuthBadRejectsWrongSecret(t *testing.T) {
	h := newTestHub(t)
	srv := models.Server{NodeID: "node-bad", Secret: util.HashSecret("right"), Name: "bad"}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatalf("建服务器记录: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/node/ws", h.ServeWS)
	ts := httptest.NewServer(r)
	defer ts.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/node/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()

	auth, err := protocol.Encode(protocol.MsgAuth, "",
		protocol.AuthPayload{NodeID: "node-bad", Secret: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, auth); err != nil {
		t.Fatalf("写 auth: %v", err)
	}
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("读 bad_auth: %v", err)
	}
	msg, err := protocol.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Type != protocol.MsgAuthBad {
		t.Fatalf("密钥错误应回 bad_auth，实际 %s", msg.Type)
	}
}
