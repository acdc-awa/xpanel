package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
)

func TestExtractManagedCertIDs(t *testing.T) {
	cfg := `{
		"inbounds": [
			{"streamSettings":{"tlsSettings":{"certificates":[
				{"certificateFile":"/etc/xray/certs/cert-12/fullchain.pem","keyFile":"/etc/xray/certs/cert-12/key.pem"}
			]}}},
			{"streamSettings":{"tlsSettings":{"certificates":[
				{"certificateFile":"/etc/xray/certs/cert-7/fullchain.pem","keyFile":"/etc/xray/certs/cert-7/key.pem"}
			]}}},
			{"streamSettings":{"tlsSettings":{"certificates":[
				{"certificateFile":"/etc/xray/certs/cert-12/fullchain.pem"},
				{"certificateFile":"/etc/xray/certs/ca/3.crt"},
				{"certificateFile":"/etc/xray/certs/example.com/fullchain.pem"}
			]}}}
		]
	}`
	got := ExtractManagedCertIDs(cfg)
	want := []uint64{12, 7}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractManagedCertIDs = %v, want %v", got, want)
	}
}

func TestInboundUsesTLS(t *testing.T) {
	cases := []struct {
		name           string
		protocol       string
		inboundType    string
		streamSettings string
		want           bool
	}{
		{"vless tls", "vless", "user", `{"security":"tls"}`, true},
		{"vless reality", "vless", "user", `{"security":"reality"}`, false},
		{"vless none", "vless", "user", `{"security":"none"}`, false},
		{"vless empty", "vless", "user", "", false},
		{"hysteria empty", "hysteria", "user", "", true},
		{"tunnel ignores tls", "tunnel", "tunnel", `{"security":"tls"}`, false},
		{"invalid json conservative", "vless", "user", "{bad", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := xray.InboundUsesTLS(tc.protocol, tc.inboundType, tc.streamSettings); got != tc.want {
				t.Fatalf("InboundUsesTLS = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCertRefsAndDeleteIgnoreNonTLSStaleCertID(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	srv := models.Server{Name: "srv-1", Host: "1.1.1.1", NodeID: "n1", Secret: "s1"}
	db.Create(&srv)

	certStale := models.Cert{Domain: "stale.example.com", NotAfter: time.Now().Add(24 * time.Hour)}
	certActive := models.Cert{Domain: "active.example.com", NotAfter: time.Now().Add(24 * time.Hour)}
	db.Create(&certStale)
	db.Create(&certActive)

	// 脏行：reality 入站残留 certStale ID，实际节点已不使用
	db.Create(&models.Inbound{
		ServerID: srv.ID, Tag: "reality-in", Protocol: "vless", Port: 4431,
		Type: models.InboundTypeUser, Enabled: true, CertID: &certStale.ID,
		StreamSettings: `{"network":"tcp","security":"reality"}`,
	})
	db.Create(&models.PendingCert{ServerID: srv.ID, CertID: certStale.ID, Status: "pending"})
	// 正常行：hysteria 入站即使 stream_settings 为空也强制使用 TLS
	db.Create(&models.Inbound{
		ServerID: srv.ID, Tag: "hy2-in", Protocol: "hysteria", Port: 8443,
		Type: models.InboundTypeUser, Enabled: true, CertID: &certActive.ID,
	})

	// 1. AdminCerts 只把真正启用 TLS 的入站计入引用
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/certs", nil)
	deps.AdminCerts(c)
	if w.Code != http.StatusOK {
		t.Fatalf("AdminCerts status=%d body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Data struct {
			Items []certView `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	refsByID := map[uint64]int{}
	for _, it := range listResp.Data.Items {
		refsByID[it.ID] = len(it.Refs)
	}
	if refsByID[certStale.ID] != 0 {
		t.Fatalf("非 TLS 残留引用不应显示为占用，certStale refs=%d", refsByID[certStale.ID])
	}
	if refsByID[certActive.ID] != 1 {
		t.Fatalf("Hysteria 强制 TLS 引用应计为 1，certActive refs=%d", refsByID[certActive.ID])
	}

	// 2. 删除 certActive 应被拒绝
	wActive := httptest.NewRecorder()
	cActive, _ := gin.CreateTestContext(wActive)
	cActive.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", certActive.ID)}}
	cActive.Request = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/admin/certs/%d", certActive.ID), nil)
	deps.AdminDeleteCert(cActive)
	if wActive.Code != http.StatusBadRequest {
		t.Fatalf("删除仍在使用的 TLS 证书应 400，got %d body=%s", wActive.Code, wActive.Body.String())
	}

	// 3. 删除 certStale 应放行，并连带清理残留 cert_id 与 PendingCert
	wStale := httptest.NewRecorder()
	cStale, _ := gin.CreateTestContext(wStale)
	cStale.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", certStale.ID)}}
	cStale.Request = httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/admin/certs/%d", certStale.ID), nil)
	deps.AdminDeleteCert(cStale)
	if wStale.Code != http.StatusOK {
		t.Fatalf("删除仅被非 TLS 脏行残留引用的证书应成功，got %d body=%s", wStale.Code, wStale.Body.String())
	}
	var inb models.Inbound
	if err := db.Where("tag = ?", "reality-in").First(&inb).Error; err != nil {
		t.Fatal(err)
	}
	if inb.CertID != nil {
		t.Fatalf("删除后非 TLS 入站残留 cert_id 应清空，actual=%v", *inb.CertID)
	}
	var pcCnt int64
	db.Model(&models.PendingCert{}).Where("cert_id = ?", certStale.ID).Count(&pcCnt)
	if pcCnt != 0 {
		t.Fatalf("删除证书后 PendingCert 应清空，actual=%d", pcCnt)
	}
}

func TestUpdateInbound_ClearsCertIDOnNonTLSAndNull(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.PUT("/api/v1/admin/inbounds/:id", deps.AdminUpdateInbound)
	r.POST("/api/v1/admin/inbounds", deps.AdminCreateInbound)

	srv := models.Server{Name: "srv-u", Host: "2.2.2.2", NodeID: "nu", Secret: "su"}
	db.Create(&srv)
	certA := models.Cert{Domain: "a.example.com", NotAfter: time.Now().Add(24 * time.Hour)}
	certB := models.Cert{Domain: "b.example.com", NotAfter: time.Now().Add(24 * time.Hour)}
	db.Create(&certA)
	db.Create(&certB)

	// 1. 创建非 TLS 入站时携带 cert_id，后端必须归一为 NULL
	privKey, _, err := xray.GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	realityStream := fmt.Sprintf(`{"network":"tcp","security":"reality","realitySettings":{"privateKey":%q,"dest":"example.com:443","serverNames":["example.com"],"shortIds":["a1b2"]}}`, privKey)
	createBody, _ := json.Marshal(map[string]any{
		"server_id":       srv.ID,
		"tag":             "create-reality",
		"protocol":        "vless",
		"port":            14431,
		"cert_id":         certA.ID,
		"settings_json":   `{"decryption":"none"}`,
		"stream_settings": realityStream,
	})
	wCreate := httptest.NewRecorder()
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/admin/inbounds", bytes.NewReader(createBody))
	reqCreate.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusOK {
		t.Fatalf("创建入站失败: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created models.Inbound
	db.Where("tag = ?", "create-reality").First(&created)
	if created.CertID != nil {
		t.Fatalf("非 TLS 新建入站不得保留 cert_id，actual=%v", *created.CertID)
	}

	// 2. TLS 入站绑定 certA → 切到 certB（仅 B 被占用）
	inb := models.Inbound{
		ServerID: srv.ID, Tag: "tls-switch", Protocol: "vless", Port: 14432,
		Type: models.InboundTypeUser, Enabled: true, CertID: &certA.ID,
		SettingsJSON:   `{"decryption":"none"}`,
		StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"a.example.com"}}`,
	}
	db.Create(&inb)

	swapBody, _ := json.Marshal(map[string]any{"cert_id": certB.ID})
	wSwap := httptest.NewRecorder()
	reqSwap := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/inbounds/%d", inb.ID), bytes.NewReader(swapBody))
	reqSwap.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wSwap, reqSwap)
	if wSwap.Code != http.StatusOK {
		t.Fatalf("换证更新失败: %d %s", wSwap.Code, wSwap.Body.String())
	}
	db.First(&inb, inb.ID)
	if inb.CertID == nil || *inb.CertID != certB.ID {
		t.Fatalf("期望 cert_id=%d, actual=%v", certB.ID, inb.CertID)
	}

	// 3. 切到本地文件证书并传 "cert_id": null，必须解绑 certB
	localBody := []byte(`{"cert_id":null,"stream_settings":"{\"network\":\"tcp\",\"security\":\"tls\",\"tlsSettings\":{\"certificates\":[{\"certificateFile\":\"/etc/ssl/a.crt\",\"keyFile\":\"/etc/ssl/a.key\"}]}}"}`)
	wLocal := httptest.NewRecorder()
	reqLocal := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/inbounds/%d", inb.ID), bytes.NewReader(localBody))
	reqLocal.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wLocal, reqLocal)
	if wLocal.Code != http.StatusOK {
		t.Fatalf("传 null 解绑失败: %d %s", wLocal.Code, wLocal.Body.String())
	}
	db.First(&inb, inb.ID)
	if inb.CertID != nil {
		t.Fatalf("传 cert_id=null 后应解绑，actual=%v", *inb.CertID)
	}

	// 4. 先绑回 certA，再切到 reality（故意仍带着 cert_id: certA），后端必须自动清理 cert_id
	db.Model(&inb).Updates(map[string]any{"cert_id": certA.ID})
	toReality, _ := json.Marshal(map[string]any{
		"cert_id":         certA.ID,
		"stream_settings": realityStream,
	})
	wReality := httptest.NewRecorder()
	reqReality := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/inbounds/%d", inb.ID), bytes.NewReader(toReality))
	reqReality.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wReality, reqReality)
	if wReality.Code != http.StatusOK {
		t.Fatalf("切到 reality 失败: %d %s", wReality.Code, wReality.Body.String())
	}
	db.First(&inb, inb.ID)
	if inb.CertID != nil {
		t.Fatalf("切到 reality 后即使请求带着旧 cert_id 也应清空，actual=%v", *inb.CertID)
	}

	// 5. 非法 cert_id 类型应返回 400
	wBad := httptest.NewRecorder()
	reqBad := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/inbounds/%d", inb.ID), bytes.NewReader([]byte(`{"cert_id":"abc"}`)))
	reqBad.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("非法 cert_id 应返回 400, got %d body=%s", wBad.Code, wBad.Body.String())
	}
}

func TestServerCAIDsIgnoresNonTLSInboundAndPushConfigCommandSyncsCerts(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	srvEdge := models.Server{Name: "edge", Host: "10.0.0.1", NodeID: "n-edge", Secret: "s1"}
	srvExit := models.Server{Name: "exit", Host: "10.0.0.2", NodeID: "n-exit", Secret: "s2"}
	db.Create(&srvEdge)
	db.Create(&srvExit)

	caStale := models.CACert{Name: "ca-stale", CACertPEM: "pem1", NotAfter: time.Now().Add(24 * time.Hour)}
	caActive := models.CACert{Name: "ca-active", CACertPEM: "pem2", NotAfter: time.Now().Add(24 * time.Hour)}
	db.Create(&caStale)
	db.Create(&caActive)

	certStale := models.Cert{Domain: "stale.ca.local", CAID: &caStale.ID, NotAfter: time.Now().Add(24 * time.Hour)}
	certActive := models.Cert{Domain: "active.ca.local", CAID: &caActive.ID, NotAfter: time.Now().Add(24 * time.Hour)}
	db.Create(&certStale)
	db.Create(&certActive)

	// 历史脏入站：reality 却残留 certStale；正常入站：tls 绑定 certActive
	inbReality := models.Inbound{
		ServerID: srvExit.ID, Tag: "exit-reality", Protocol: "vless", Port: 4431,
		Type: models.InboundTypeUser, Enabled: true, CertID: &certStale.ID,
		StreamSettings: `{"network":"tcp","security":"reality"}`,
	}
	inbTLS := models.Inbound{
		ServerID: srvExit.ID, Tag: "exit-tls", Protocol: "vless", Port: 4432,
		Type: models.InboundTypeUser, Enabled: true, CertID: &certActive.ID,
		StreamSettings: `{"network":"tcp","security":"tls"}`,
	}
	db.Create(&inbReality)
	db.Create(&inbTLS)

	db.Create(&models.ServerOutbound{
		ServerID: srvEdge.ID, Tag: "to-reality", Protocol: "vless", Enabled: true,
		InboundRef: &inbReality.ID, InternalUUID: "11111111-1111-1111-1111-111111111111",
	})
	db.Create(&models.ServerOutbound{
		ServerID: srvEdge.ID, Tag: "to-tls", Protocol: "vless", Enabled: true,
		InboundRef: &inbTLS.ID, InternalUUID: "22222222-2222-2222-2222-222222222222",
	})

	gotCAIDs := deps.serverCAIDs(srvEdge.ID)
	wantCAIDs := []uint64{caActive.ID}
	if !reflect.DeepEqual(gotCAIDs, wantCAIDs) {
		t.Fatalf("serverCAIDs = %v, want %v（不得包含非 TLS 残留 cert 的 CA）", gotCAIDs, wantCAIDs)
	}

	// 验证 AdminServerCommand push_config：显式传入引用不存在托管证书的 config_json 时，
	// 必须在 EnsureConfigCerts 阶段拦截返回 ok=false，不得越过证书校验直接下发配置。
	deps.Hub = nodegate.NewHub(db, nil, deps.Config)
	t.Cleanup(deps.Hub.Shutdown)
	r := gin.New()
	r.POST("/api/v1/admin/servers/command", deps.AdminServerCommand)
	deps.Hub.SetOnlineForTest(srvExit.ID, time.Now())

	cmdBody, _ := json.Marshal(map[string]any{
		"ids":         []uint64{srvExit.ID},
		"type":        "push_config",
		"config_json": `{"inbounds":[{"streamSettings":{"tlsSettings":{"certificates":[{"certificateFile":"/etc/xray/certs/cert-999999/fullchain.pem"}]}}}]}`,
	})
	wCmd := httptest.NewRecorder()
	reqCmd := httptest.NewRequest(http.MethodPost, "/api/v1/admin/servers/command", bytes.NewReader(cmdBody))
	reqCmd.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wCmd, reqCmd)
	if wCmd.Code != http.StatusOK {
		t.Fatalf("push_config status=%d body=%s", wCmd.Code, wCmd.Body.String())
	}
	var cmdResp struct {
		Data struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wCmd.Body.Bytes(), &cmdResp); err != nil {
		t.Fatal(err)
	}
	if cmdResp.Data.OK || cmdResp.Data.Error == "" {
		t.Fatalf("引用缺失证书的 push_config 应被 EnsureConfigCerts 拦截 (ok=false)，got %+v", cmdResp.Data)
	}
}
