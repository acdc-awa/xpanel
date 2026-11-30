package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
)

func setupTunnelBoundaryTest(t *testing.T) (*Deps, models.Server, models.Inbound, models.Inbound, models.Inbound) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Server{}, &models.Inbound{}, &models.ServerOutbound{}, &models.ServerRoutingRule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv := models.Server{Name: "s1", Host: "1.2.3.4", NodeID: "n1"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	vlessTCP := models.Inbound{
		ServerID: srv.ID, Tag: "vless-tcp", Protocol: models.ProtocolVless, Port: 443,
		Type: models.InboundTypeUser, Enabled: true,
		StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	vlessXHTTP := models.Inbound{
		ServerID: srv.ID, Tag: "vless-xhttp", Protocol: models.ProtocolVless, Port: 8443,
		Type: models.InboundTypeUser, Enabled: true,
		StreamSettings: `{"network":"xhttp","security":"none"}`,
	}
	hy2 := models.Inbound{
		ServerID: srv.ID, Tag: "hy2-in", Protocol: models.ProtocolHysteria, Port: 20443,
		Type: models.InboundTypeUser, Enabled: true,
		StreamSettings: `{"network":"hysteria","security":"tls"}`,
	}
	for _, inb := range []*models.Inbound{&vlessTCP, &vlessXHTTP, &hy2} {
		if err := db.Create(inb).Error; err != nil {
			t.Fatal(err)
		}
	}
	return &Deps{DB: db}, srv, vlessTCP, vlessXHTTP, hy2
}

func postCreateInbound(t *testing.T, deps *Deps, body map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/inbounds", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminCreateInbound(c)
	return w.Code, w.Body.String()
}

func putUpdateInbound(t *testing.T, deps *Deps, id uint64, body map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/admin/inbounds/"+strconv.FormatUint(id, 10), bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(id, 10)}}
	deps.AdminUpdateInbound(c)
	return w.Code, w.Body.String()
}

func TestTunnelPPAndUDPBoundaries(t *testing.T) {
	deps, srv, vlessTCP, vlessXHTTP, hy2 := setupTunnelBoundaryTest(t)

	// 1. 纯 UDP 通道显式开启 PP → 拒绝
	code, body := postCreateInbound(t, deps, map[string]any{
		"server_id":       srv.ID,
		"tag":             "tun-udp-pp",
		"protocol":        "tunnel",
		"type":            "tunnel",
		"port":            10001,
		"settings_json":   `{"network":"udp"}`,
		"stream_settings": `{"proxy_protocol":true}`,
		"target_address":  "1.1.1.1",
		"target_port":     53,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "纯 UDP") {
		t.Fatalf("纯 UDP 开 PP 应返回 400，实际 %d: %s", code, body)
	}

	// 2. 纯 UDP 通道未显式写 proxy_protocol：生成期兜底为 false，可直通 Hysteria 2
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-udp-hy2",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10002,
		"settings_json":     `{"network":"udp"}`,
		"stream_settings":   `{}`,
		"target_inbound_id": hy2.ID,
	})
	if code != http.StatusOK {
		t.Fatalf("纯 UDP 直通 Hy2 应成功，实际 %d: %s", code, body)
	}
	var udpTunnel models.Inbound
	if err := deps.DB.Where("tag = ?", "tun-udp-hy2").First(&udpTunnel).Error; err != nil {
		t.Fatal(err)
	}
	if xray.TunnelSendProxyProtocol(&udpTunnel) {
		t.Errorf("纯 UDP tunnel 的 TunnelSendProxyProtocol 必须兜底返回 false")
	}
	// 确认 Hysteria 2 的 stream_settings 未被污染写入 tcpSettings.acceptProxyProtocol
	var hy2Reload models.Inbound
	_ = deps.DB.First(&hy2Reload, hy2.ID)
	if strings.Contains(hy2Reload.StreamSettings, "acceptProxyProtocol") {
		t.Errorf("Hysteria 2 不应被写入 acceptProxyProtocol: %s", hy2Reload.StreamSettings)
	}

	// 3. tcp,udp 直通指向 Hysteria 2 且开 PP（含缺省开）→ 拒绝
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-hy2-pp",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10003,
		"settings_json":     `{"network":"tcp,udp"}`,
		"stream_settings":   `{"proxy_protocol":true}`,
		"target_inbound_id": hy2.ID,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "不支持接收 PROXY Protocol") {
		t.Fatalf("指向 Hy2 开 PP 应返回 400，实际 %d: %s", code, body)
	}

	// 4. tcp,udp 直通指向 VLESS+XHTTP 且开 PP → 拒绝；关 PP → 通过
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-xhttp-pp",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10004,
		"settings_json":     `{"network":"tcp,udp"}`,
		"stream_settings":   `{"proxy_protocol":true}`,
		"target_inbound_id": vlessXHTTP.ID,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "不支持接收 PROXY Protocol") {
		t.Fatalf("指向 VLESS+XHTTP 开 PP 应返回 400，实际 %d: %s", code, body)
	}
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-xhttp-nopp",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10005,
		"settings_json":     `{"network":"tcp"}`,
		"stream_settings":   `{"proxy_protocol":false}`,
		"target_inbound_id": vlessXHTTP.ID,
	})
	if code != http.StatusOK {
		t.Fatalf("指向 VLESS+XHTTP 关 PP 应成功，实际 %d: %s", code, body)
	}

	// 5. 网络不相交：仅 TCP 指向 Hysteria 2 → 拒绝
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-tcp-hy2",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10006,
		"settings_json":     `{"network":"tcp"}`,
		"stream_settings":   `{"proxy_protocol":false}`,
		"target_inbound_id": hy2.ID,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "网络类型不兼容") {
		t.Fatalf("仅 TCP 指向 Hy2 应返回 400，实际 %d: %s", code, body)
	}

	// 6. 网络不相交：仅 UDP 指向 VLESS TCP → 拒绝
	code, body = postCreateInbound(t, deps, map[string]any{
		"server_id":         srv.ID,
		"tag":               "tun-udp-vless",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10007,
		"settings_json":     `{"network":"udp"}`,
		"stream_settings":   `{"proxy_protocol":false}`,
		"target_inbound_id": vlessTCP.ID,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "网络类型不兼容") {
		t.Fatalf("仅 UDP 指向 VLESS TCP 应返回 400，实际 %d: %s", code, body)
	}

	// 7. UpdateInbound 路径：已绑定 Hy2 的纯 UDP 直通，后续改 network=tcp 或显式开 PP 同样被拦截
	code, body = putUpdateInbound(t, deps, udpTunnel.ID, map[string]any{
		"settings_json": `{"network":"tcp"}`,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "网络类型不兼容") {
		t.Fatalf("更新指向 Hy2 的直通为仅 TCP 应返回 400，实际 %d: %s", code, body)
	}
	code, body = putUpdateInbound(t, deps, udpTunnel.ID, map[string]any{
		"stream_settings": `{"proxy_protocol":true}`,
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "纯 UDP") {
		t.Fatalf("更新纯 UDP 直通显式开 PP 应返回 400，实际 %d: %s", code, body)
	}
}
