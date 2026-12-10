package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
)

func setupUDSAndClientTLSRouter(t *testing.T) (*gin.Engine, *gorm.DB, *Deps) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, models.AutoMigrate(db))

	d := &Deps{DB: db}
	r := gin.New()
	r.POST("/api/v1/admin/inbounds", d.AdminCreateInbound)
	r.PUT("/api/v1/admin/inbounds/:id", d.AdminUpdateInbound)
	r.POST("/api/v1/admin/servers/:id/outbounds", d.AdminCreateServerOutbound)
	r.POST("/api/v1/admin/access-points", d.AdminCreateAccessPoint)
	r.PUT("/api/v1/admin/access-points/:id", d.AdminUpdateAccessPoint)
	r.PUT("/api/v1/admin/access-points/:id/target", d.AdminSetAccessPointTarget)
	r.GET("/api/v1/admin/access-points", d.AdminGetAccessPoints)
	return r, db, d
}

func doJSONReq(t *testing.T, r *gin.Engine, method, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestUDSInboundGuardrailsAndAccessPointClientTLS 覆盖：
//  1. VLESS xhttp UDS 创建成功且 port 归一化为 0；
//  2. 同服务器归一化 UDS 路径判重（/dev/shm/a.sock 与 /dev/shm/a.sock,0666 冲突）；
//  3. 非 VLESS（tunnel / hysteria）禁设 UDS；
//  4. tunnel 禁指 UDS 入站；出站 InboundRef 禁指 UDS 入站；
//  5. 已被出站引用的 TCP 入站禁切 UDS；
//  6. 接入点绑定 UDS 时 custom_port=0 被拒，填 443 + client_tls(tls, alpn=[h3]) 成功并返回 resolved_security/resolved_alpn；
//  7. 接入点绑定 REALITY 入站时拒绝覆写 security=tls；绑定 Hysteria 2 时仅保留 sni/allow_insecure；
//  8. 拖拽连线（PUT /access-points/:id/target）连到 UDS 且 custom_port=0 被拒。
func TestUDSInboundGuardrailsAndAccessPointClientTLS(t *testing.T) {
	r, db, _ := setupUDSAndClientTLSRouter(t)

	srv1 := models.Server{Name: "HK01", Host: "hk.origin.example.com", NodeID: "n-hk", Secret: "s1"}
	srv2 := models.Server{Name: "GZ01", Host: "gz.entry.example.com", NodeID: "n-gz", Secret: "s2"}
	require.NoError(t, db.Create(&srv1).Error)
	require.NoError(t, db.Create(&srv2).Error)

	// 1. 创建 VLESS xhttp UDS 入站（故意传 port=8443 验证被归一化为 0）
	w := doJSONReq(t, r, http.MethodPost, "/api/v1/admin/inbounds", map[string]any{
		"server_id":       srv1.ID,
		"tag":             "vless-xhttp-uds",
		"protocol":        "vless",
		"port":            8443,
		"listen":          "/dev/shm/xray-xhttp.sock,0666",
		"stream_settings": `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/xhttp-stream"}}`,
	})
	require.Equal(t, http.StatusOK, w.Code, "创建 UDS 入站应成功: %s", w.Body.String())

	var createdInb struct {
		Data struct {
			Inbound inboundView `json:"inbound"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdInb))
	udsInbID := createdInb.Data.Inbound.ID
	require.NotZero(t, udsInbID)
	require.Equal(t, 0, createdInb.Data.Inbound.Port, "UDS 入站 port 必须归一化为 0")

	// 2. 同机 UDS 路径判重（去掉 ,0666 后归一化一致 → 400）
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/inbounds", map[string]any{
		"server_id":       srv1.ID,
		"tag":             "vless-xhttp-uds-dup",
		"protocol":        "vless",
		"port":            0,
		"listen":          "/dev/shm/xray-xhttp.sock",
		"stream_settings": `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/p2"}}`,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "同机归一化 UDS 路径冲突应被拒")

	// 3. tunnel 禁指 UDS 入站
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/inbounds", map[string]any{
		"server_id":         srv2.ID,
		"tag":               "tun-to-uds",
		"protocol":          "tunnel",
		"type":              "tunnel",
		"port":              10001,
		"target_inbound_id": udsInbID,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "tunnel 指向 UDS 入站应被拒")

	// 4. 出站 InboundRef 禁指 UDS 入站
	w = doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/admin/servers/%d/outbounds", srv2.ID), map[string]any{
		"tag":         "out-to-uds",
		"protocol":    "vless",
		"inbound_ref": udsInbID,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "出站 InboundRef 指向 UDS 入站应被拒")

	// 5. 已被出站引用的普通 TCP 入站不能切为 UDS
	tcpInb := models.Inbound{
		ServerID: srv1.ID, Tag: "vless-tcp-ref", Protocol: models.ProtocolVless, Port: 18443,
		StreamSettings: `{"network":"tcp","security":"none"}`, Type: models.InboundTypeUser, Enabled: true,
	}
	require.NoError(t, db.Create(&tcpInb).Error)
	refOb := models.ServerOutbound{
		ServerID: srv2.ID, Tag: "relay-ref", Protocol: "vless", InboundRef: &tcpInb.ID, Enabled: true,
	}
	require.NoError(t, db.Create(&refOb).Error)

	w = doJSONReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/admin/inbounds/%d", tcpInb.ID), map[string]any{
		"listen": "/dev/shm/hijack.sock,0666",
		"port":   0,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "被出站引用的入站切换为 UDS 应被拒")

	// 6. 接入点绑定 UDS 但 custom_port=0 → 400
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/access-points", map[string]any{
		"name":              "HK-UDS-无端口",
		"custom_host":       "hk.example.com",
		"custom_port":       0,
		"target_type":       "inbound",
		"target_inbound_id": udsInbID,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "绑定 UDS 入站且 custom_port=0 应被拒")

	// 7. 接入点绑定 UDS + custom_port=443 + client_tls (TLS + h3 + ECH) → 200
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/access-points", map[string]any{
		"name":              "HK-直连-H3",
		"custom_host":       "hk.example.com",
		"custom_port":       443,
		"target_type":       "inbound",
		"target_inbound_id": udsInbID,
		"client_tls": map[string]any{
			"security":    "tls",
			"sni":         "hk.example.com",
			"alpn":        []string{"h3"},
			"fingerprint": "chrome",
			"ech_enabled": true,
			"ech_config":  "cloudflare-ech.com+https://1.1.1.1/dns-query",
		},
	})
	require.Equal(t, http.StatusOK, w.Code, "创建带 client_tls 的 UDS 接入点失败: %s", w.Body.String())

	var apResp struct {
		Data struct {
			AccessPoint AccessPointView `json:"access_point"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &apResp))
	require.True(t, apResp.Data.AccessPoint.TargetInboundIsUDS)
	require.Equal(t, "tls", apResp.Data.AccessPoint.ResolvedSecurity)
	require.Equal(t, []string{"h3"}, apResp.Data.AccessPoint.ResolvedALPN)
	require.NotNil(t, apResp.Data.AccessPoint.ClientTLS)
	require.Equal(t, "hk.example.com", apResp.Data.AccessPoint.ClientTLS.SNI)

	// 7b. 局部更新（如列表行内切换 enabled，不传 client_tls 字段）不得误清空已有 client_tls
	apID := apResp.Data.AccessPoint.ID
	w = doJSONReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/admin/access-points/%d", apID), map[string]any{
		"name":              "HK-直连-H3",
		"enabled":           false,
		"custom_host":       "hk.example.com",
		"custom_port":       443,
		"target_type":       "inbound",
		"target_inbound_id": udsInbID,
	})
	require.Equal(t, http.StatusOK, w.Code, "省略 client_tls 的更新应成功: %s", w.Body.String())
	var apAfterToggle struct {
		Data struct {
			AccessPoint AccessPointView `json:"access_point"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &apAfterToggle))
	require.False(t, apAfterToggle.Data.AccessPoint.Enabled)
	require.NotNil(t, apAfterToggle.Data.AccessPoint.ClientTLS, "省略 client_tls 字段不得清空原有配置")
	require.Equal(t, []string{"h3"}, apAfterToggle.Data.AccessPoint.ClientTLS.ALPN)

	// 8. 拖拽连线（PUT /target）：无 custom_port 的草稿 AP 连到 UDS 入站应被拒
	draftAP := models.UserAccessPoint{Name: "草稿AP", Enabled: true}
	require.NoError(t, db.Create(&draftAP).Error)
	w = doJSONReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/admin/access-points/%d/target", draftAP.ID), map[string]any{
		"target_type":       "inbound",
		"target_inbound_id": udsInbID,
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "无 custom_port 的 AP 拖拽连线到 UDS 入站应被拒")

	// 9. REALITY 入站不允许 AP 覆写 security=tls
	realityInb := models.Inbound{
		ServerID: srv1.ID, Tag: "vless-reality", Protocol: models.ProtocolVless, Port: 443,
		StreamSettings: `{"network":"tcp","security":"reality","realitySettings":{"serverNames":["www.example.com"],"publicKey":"pbk","shortIds":["ab"]}}`,
		Type:           models.InboundTypeUser, Enabled: true,
	}
	require.NoError(t, db.Create(&realityInb).Error)
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/access-points", map[string]any{
		"name":              "AP-REALITY-非法覆写",
		"target_type":       "inbound",
		"target_inbound_id": realityInb.ID,
		"client_tls":        map[string]any{"security": "tls"},
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "REALITY 目标不允许覆盖为 tls")

	// 10. Hysteria 2 接入点仅保留 sni 与 allow_insecure（拒绝 security=none，自动裁剪 alpn）
	hy2Inb := models.Inbound{
		ServerID: srv1.ID, Tag: "hy2-main", Protocol: models.ProtocolHysteria, Port: 9443,
		StreamSettings: `{"network":"hysteria","security":"tls"}`, Type: models.InboundTypeUser, Enabled: true,
	}
	require.NoError(t, db.Create(&hy2Inb).Error)
	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/access-points", map[string]any{
		"name":              "AP-Hy2-非法none",
		"target_type":       "inbound",
		"target_inbound_id": hy2Inb.ID,
		"client_tls":        map[string]any{"security": "none"},
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "Hysteria 2 不允许覆写为 none")

	w = doJSONReq(t, r, http.MethodPost, "/api/v1/admin/access-points", map[string]any{
		"name":              "AP-Hy2-正常",
		"target_type":       "inbound",
		"target_inbound_id": hy2Inb.ID,
		"client_tls": map[string]any{
			"sni":            "hy2.example.com",
			"allow_insecure": true,
			"alpn":           []string{"h2"},
			"fingerprint":    "chrome",
		},
	})
	require.Equal(t, http.StatusOK, w.Code, "Hysteria 2 正常创建失败: %s", w.Body.String())
	var hy2Resp struct {
		Data struct {
			AccessPoint AccessPointView `json:"access_point"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &hy2Resp))
	require.Equal(t, "tls", hy2Resp.Data.AccessPoint.ResolvedSecurity)
	require.Equal(t, []string{"h3"}, hy2Resp.Data.AccessPoint.ResolvedALPN)
	require.NotNil(t, hy2Resp.Data.AccessPoint.ClientTLS)
	require.Equal(t, "hy2.example.com", hy2Resp.Data.AccessPoint.ClientTLS.SNI)
	require.True(t, hy2Resp.Data.AccessPoint.ClientTLS.AllowInsecure)
	require.Empty(t, hy2Resp.Data.AccessPoint.ClientTLS.ALPN, "Hysteria 2 应裁剪不支持的 ALPN 覆写")
	require.Empty(t, hy2Resp.Data.AccessPoint.ClientTLS.Fingerprint, "Hysteria 2 应裁剪不支持的 uTLS 指纹")
}
