package subscribe

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/models"
)

// TestBuildNodeDTO_PlaintextXHTTP_NoALPN 验证明文 VLESS xhttp 不会误输出 alpn:[h2]。
func TestBuildNodeDTO_PlaintextXHTTP_NoALPN(t *testing.T) {
	srv := &models.Server{ID: 1, Name: "香港01-直连", Host: "hk.node.local"}
	inb := &models.Inbound{
		ID:             10,
		ServerID:       1,
		Tag:            "vless-xhttp-direct",
		Protocol:       "vless",
		Port:           10086,
		Listen:         "127.0.0.1",
		StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/my-vless-xhttp","host":"cdn.host.example"}}`,
	}

	uuid := "11111111-2222-3333-4444-555555555555"
	dto := BuildNodeDTO(srv, inb, uuid, nil)
	if dto == nil {
		t.Fatalf("BuildNodeDTO returned nil")
	}
	if dto.ServerHost != "hk.node.local" || dto.ServerPort != 10086 {
		t.Fatalf("got %s:%d, want hk.node.local:10086", dto.ServerHost, dto.ServerPort)
	}
	if dto.Security == nil || dto.Security.Type != "none" || len(dto.Security.ALPN) != 0 {
		t.Fatalf("明文安全层不应携带 ALPN: got %+v", dto.Security)
	}
	if dto.Transport == nil || dto.Transport.Path != "/my-vless-xhttp" || dto.Transport.Host != "cdn.host.example" {
		t.Fatalf("path/host 应只取传输设置: got %+v", dto.Transport)
	}

	// Clash YAML：含 tls: false 且绝对不含 alpn:
	clashYAML := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dto}, "")
	for _, want := range []string{"server: hk.node.local", "port: 10086", "tls: false", "network: xhttp", "path: '/my-vless-xhttp'", "host: 'cdn.host.example'"} {
		if !strings.Contains(clashYAML, want) {
			t.Errorf("Clash YAML 缺少 %q:\n%s", want, clashYAML)
		}
	}
	if strings.Contains(clashYAML, "alpn:") {
		t.Errorf("明文 xhttp 不得输出 alpn:\n%s", clashYAML)
	}

	// vless:// 链接：security=none 且不含 alpn=
	b64 := BuildBase64([]contracts.ProxyNodeDTO{*dto})
	dec, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("Base64 解码失败: %v", err)
	}
	vlessURL := strings.TrimSpace(string(dec))
	if !strings.Contains(vlessURL, "security=none") || !strings.Contains(vlessURL, "type=xhttp") {
		t.Errorf("vless:// 缺少基础字段: %s", vlessURL)
	}
	if strings.Contains(vlessURL, "alpn=") {
		t.Errorf("明文 xhttp vless:// 不得输出 alpn=: %s", vlessURL)
	}
}

// TestResolveAPSubscription_UDSMultiAP_H3AndH2 验证同一明文 UDS xhttp 入站挂载 H3 与 H2 两个接入点，
// 以及未填 custom_port 时兜底跳过不产出 :0。
func TestResolveAPSubscription_UDSMultiAP_H3AndH2(t *testing.T) {
	srv := models.Server{ID: 1, Name: "HK01", Host: "origin.hk.example.com"}
	inbID := uint64(11)
	udsInb := models.Inbound{
		ID:             inbID,
		ServerID:       srv.ID,
		Tag:            "vless-xhttp-uds",
		Protocol:       models.ProtocolVless,
		Port:           0,
		Listen:         "/dev/shm/xray-xhttp.sock,0666",
		StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/xhttp-stream"}}`,
		Type:           models.InboundTypeUser,
		Enabled:        true,
	}
	srvMap := map[uint64]models.Server{srv.ID: srv}
	inbMap := map[uint64]models.Inbound{inbID: udsInb}
	uuid := "11111111-2222-3333-4444-555555555555"

	apH3 := models.UserAccessPoint{
		ID:              1,
		Name:            "HK 直连 H3",
		CustomHost:      "hk.example.com",
		CustomPort:      443,
		ClientTLSJSON:   models.EncodeClientTLS(&models.AccessPointClientTLS{Security: "tls", SNI: "hk.example.com", ALPN: []string{"h3"}}),
		TargetType:      "inbound",
		TargetInboundID: &inbID,
		Enabled:         true,
	}
	apH2 := models.UserAccessPoint{
		ID:              2,
		Name:            "HK CDN H2",
		CustomHost:      "cdn.example.com",
		CustomPort:      443,
		ClientTLSJSON:   models.EncodeClientTLS(&models.AccessPointClientTLS{Security: "tls", ALPN: []string{"h2"}}),
		TargetType:      "inbound",
		TargetInboundID: &inbID,
		Enabled:         true,
	}
	apBrokenUDS := models.UserAccessPoint{
		ID:              3,
		Name:            "漏填端口UDS",
		CustomHost:      "bad.example.com",
		CustomPort:      0,
		ClientTLSJSON:   models.EncodeClientTLS(&models.AccessPointClientTLS{Security: "tls"}),
		TargetType:      "inbound",
		TargetInboundID: &inbID,
		Enabled:         true,
	}

	dtoH3 := ResolveAPSubscription(&apH3, srvMap, inbMap, uuid)
	dtoH2 := ResolveAPSubscription(&apH2, srvMap, inbMap, uuid)
	if dtoH3 == nil || dtoH2 == nil {
		t.Fatalf("H3/H2 DTO 不应为空: h3=%v h2=%v", dtoH3, dtoH2)
	}
	if dtoBad := ResolveAPSubscription(&apBrokenUDS, srvMap, inbMap, uuid); dtoBad != nil {
		t.Fatalf("UDS 入站未填 custom_port 必须跳过，不应产出 :0 节点: %+v", dtoBad)
	}

	// SNI 留空自动回落 AP CustomHost
	if dtoH2.Security.SNI != "cdn.example.com" {
		t.Fatalf("H2 AP SNI 留空应回落 CustomHost, got %q", dtoH2.Security.SNI)
	}

	yamlOut := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dtoH3, *dtoH2}, "")
	for _, want := range []string{
		"name: 'HK 直连 H3'",
		"server: hk.example.com, port: 443",
		"tls: true, servername: hk.example.com, alpn: [h3]",
		"name: 'HK CDN H2'",
		"server: cdn.example.com, port: 443",
		"tls: true, servername: cdn.example.com, alpn: [h2]",
	} {
		if !strings.Contains(yamlOut, want) {
			t.Errorf("Clash YAML 缺少 %q:\n%s", want, yamlOut)
		}
	}

	rawLinks, err := base64.StdEncoding.DecodeString(BuildBase64([]contracts.ProxyNodeDTO{*dtoH3, *dtoH2}))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLinks)), "\n")
	if len(lines) != 2 {
		t.Fatalf("应产出 2 条链接，got %d: %s", len(lines), string(rawLinks))
	}
	u1, err := url.Parse(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	if u1.Query().Get("security") != "tls" || u1.Query().Get("sni") != "hk.example.com" || u1.Query().Get("alpn") != "h3" {
		t.Errorf("H3 vless:// 参数异常: %s", lines[0])
	}
	u2, err := url.Parse(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	if u2.Query().Get("security") != "tls" || u2.Query().Get("sni") != "cdn.example.com" || u2.Query().Get("alpn") != "h2" {
		t.Errorf("H2 vless:// 参数异常: %s", lines[1])
	}
}

// TestClientTLS_ECH_And_Pin_VCN_Separation 验证 ECH 三种形态及证书 Pin / uTLS / 按名验签双端映射。
func TestClientTLS_ECH_And_Pin_VCN_Separation(t *testing.T) {
	srv := &models.Server{ID: 1, Name: "S1", Host: "edge.example.com"}
	inb := &models.Inbound{
		ID:             20,
		ServerID:       1,
		Tag:            "vless-xhttp-none",
		Protocol:       models.ProtocolVless,
		Port:           443,
		StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/p"}}`,
	}
	uuid := "11111111-2222-3333-4444-555555555555"

	// 形态 1：ECH 纯开关（无 config）+ 证书 Pin（含逗号）+ 按名验签 + uTLS firefox
	dto1 := BuildNodeDTO(srv, inb, uuid, &contracts.ClientTLSOverride{
		Security:             "tls",
		SNI:                  "edge.example.com",
		ALPN:                 []string{"h2", "http/1.1"},
		Fingerprint:          "firefox",
		PinnedPeerCertSha256: "aa11bb22,cc33dd44",
		VerifyPeerCertByName: "cert.example.com",
		ECH:                  &contracts.ECHClientOptions{Enabled: true},
	})
	yaml1 := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dto1}, "")
	for _, want := range []string{
		"alpn: [h2, http/1.1]",
		"client-fingerprint: firefox",
		"fingerprint: 'aa11bb22,cc33dd44'",
		"name-cert-verify: 'cert.example.com'",
		"ech-opts: { enable: true }",
	} {
		if !strings.Contains(yaml1, want) {
			t.Errorf("形态1 Clash 缺少 %q:\n%s", want, yaml1)
		}
	}
	if strings.Contains(yaml1, ", fingerprint: firefox") || strings.Contains(yaml1, ", fingerprint: 'firefox'") {
		t.Errorf("uTLS 指纹绝不能写入 mihomo fingerprint 字段:\n%s", yaml1)
	}
	raw1, _ := base64.StdEncoding.DecodeString(BuildBase64([]contracts.ProxyNodeDTO{*dto1}))
	u1, _ := url.Parse(strings.TrimSpace(string(raw1)))
	if u1.Query().Get("fp") != "firefox" || u1.Query().Get("pcs") != "aa11bb22,cc33dd44" ||
		u1.Query().Get("vcn") != "cert.example.com" || u1.Query().Get("alpn") != "h2,http/1.1" {
		t.Errorf("形态1 vless:// 字段异常: %s", string(raw1))
	}
	if u1.Query().Get("ech") != "" {
		t.Errorf("形态1（无 ech_config）不应输出 ech=: %s", string(raw1))
	}

	// 形态 2：纯 base64 ECHConfigList（故意包含 '+' 字符 0xf8>>2=62，验证不会被误判为 domain+dns）
	pureB64 := base64.StdEncoding.EncodeToString([]byte{0xf8, 0x06, 0xfb, 0xef, 0xbe, 0x11, 0x22, 0x33})
	if !strings.Contains(pureB64, "+") {
		t.Fatalf("测试构造的 base64 应含 '+': %q", pureB64)
	}
	dto2 := BuildNodeDTO(srv, inb, uuid, &contracts.ClientTLSOverride{
		Security: "tls",
		ECH:      &contracts.ECHClientOptions{Enabled: true, Config: pureB64},
	})
	yaml2 := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dto2}, "")
	if !strings.Contains(yaml2, "ech-opts: { enable: true, config: '"+pureB64+"' }") {
		t.Errorf("形态2 纯 base64 应输出 ech-opts.config:\n%s", yaml2)
	}
	raw2, _ := base64.StdEncoding.DecodeString(BuildBase64([]contracts.ProxyNodeDTO{*dto2}))
	u2, _ := url.Parse(strings.TrimSpace(string(raw2)))
	if u2.Query().Get("ech") != pureB64 {
		t.Errorf("形态2 vless:// 缺少 ech=%q: %s", pureB64, string(raw2))
	}

	// 形态 3：Xray domain+dns 格式 → Clash 严禁输出 config:，自动抽取 query-server-name；vless:// 原样输出
	xrayECH := "cloudflare-ech.com+https://1.1.1.1/dns-query"
	dto3 := BuildNodeDTO(srv, inb, uuid, &contracts.ClientTLSOverride{
		Security: "tls",
		ECH:      &contracts.ECHClientOptions{Enabled: true, Config: xrayECH},
	})
	yaml3 := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dto3}, "")
	if strings.Contains(yaml3, "config:") {
		t.Errorf("形态3 Xray domain+dns 绝不能写进 mihomo ech-opts.config:\n%s", yaml3)
	}
	if !strings.Contains(yaml3, "ech-opts: { enable: true, query-server-name: 'cloudflare-ech.com' }") {
		t.Errorf("形态3 应自动抽取 query-server-name:\n%s", yaml3)
	}
	raw3, _ := base64.StdEncoding.DecodeString(BuildBase64([]contracts.ProxyNodeDTO{*dto3}))
	u3, _ := url.Parse(strings.TrimSpace(string(raw3)))
	if u3.Query().Get("ech") != xrayECH {
		t.Errorf("形态3 vless:// 应原样输出 ech=: %s", string(raw3))
	}

	// 形态 3b：显式 ech_query_server_name 优先于 + 前缀
	dto3b := BuildNodeDTO(srv, inb, uuid, &contracts.ClientTLSOverride{
		Security: "tls",
		ECH: &contracts.ECHClientOptions{
			Enabled:         true,
			Config:          xrayECH,
			QueryServerName: "custom-ech.example.com",
		},
	})
	yaml3b := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dto3b}, "")
	if !strings.Contains(yaml3b, "ech-opts: { enable: true, query-server-name: 'custom-ech.example.com' }") {
		t.Errorf("显式 query_server_name 应优先:\n%s", yaml3b)
	}
}

// TestBuildNodeDTO_InheritInboundALPN_And_Hysteria2 验证继承入站 TLS ALPN 与 Hysteria 2 AP 覆写。
func TestBuildNodeDTO_InheritInboundALPN_And_Hysteria2(t *testing.T) {
	srv := &models.Server{ID: 1, Name: "S1", Host: "s1.example.com"}
	inbTLS := &models.Inbound{
		ID:             30,
		ServerID:       1,
		Tag:            "vless-xhttp-tls-h3",
		Protocol:       models.ProtocolVless,
		Port:           443,
		StreamSettings: `{"network":"xhttp","security":"tls","tlsSettings":{"serverName":"s1.example.com","alpn":["h3"]},"xhttpSettings":{"mode":"auto","path":"/h3"}}`,
	}
	dto := BuildNodeDTO(srv, inbTLS, "11111111-2222-3333-4444-555555555555", nil)
	if dto == nil || len(dto.Security.ALPN) != 1 || dto.Security.ALPN[0] != "h3" {
		t.Fatalf("继承入站 TLS 应透传入站 ALPN [h3]: %+v", dto)
	}

	// Hysteria 2 AP 覆写 SNI 与 AllowInsecure
	inbHy2 := &models.Inbound{
		ID:             31,
		ServerID:       1,
		Tag:            "hy2-1",
		Protocol:       models.ProtocolHysteria,
		Port:           8443,
		StreamSettings: `{"network":"hysteria","security":"tls","tlsSettings":{"serverName":"origin.hy2.example.com"}}`,
	}
	dtoHy2 := BuildNodeDTO(srv, inbHy2, "pw-1", &contracts.ClientTLSOverride{
		SNI:           "override.hy2.example.com",
		AllowInsecure: true,
	})
	if dtoHy2 == nil || dtoHy2.Security.SNI != "override.hy2.example.com" || !dtoHy2.Security.AllowInsecure {
		t.Fatalf("Hysteria 2 AP 覆写未生效: %+v", dtoHy2)
	}
	if dtoHy2.Security.Fingerprint != "" {
		t.Fatalf("Hysteria 2 不得输出 uTLS Fingerprint: %q", dtoHy2.Security.Fingerprint)
	}
}

// TestResolveAPSubscription_IPVersion 验证接入点 ip-version 透传到 Clash YAML（含显式 dual），
// 留空时不输出，且不影响 Base64 分享链接。
func TestResolveAPSubscription_IPVersion(t *testing.T) {
	srv := models.Server{ID: 1, Name: "S1", Host: "s1.example.com"}
	vlessID := uint64(40)
	hy2ID := uint64(41)
	inbVless := models.Inbound{
		ID:             vlessID,
		ServerID:       1,
		Tag:            "vless-tcp",
		Protocol:       models.ProtocolVless,
		Port:           443,
		StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"s1.example.com"}}`,
		Type:           models.InboundTypeUser,
		Enabled:        true,
	}
	inbHy2 := models.Inbound{
		ID:             hy2ID,
		ServerID:       1,
		Tag:            "hy2-1",
		Protocol:       models.ProtocolHysteria,
		Port:           8443,
		StreamSettings: `{"network":"hysteria","security":"tls","tlsSettings":{"serverName":"s1.example.com"}}`,
		Type:           models.InboundTypeUser,
		Enabled:        true,
	}
	srvMap := map[uint64]models.Server{srv.ID: srv}
	inbMap := map[uint64]models.Inbound{vlessID: inbVless, hy2ID: inbHy2}
	uuid := "11111111-2222-3333-4444-555555555555"

	// 1. 留空不输出 ip-version
	apEmpty := models.UserAccessPoint{ID: 1, Name: "Empty", TargetType: "inbound", TargetInboundID: &vlessID, Enabled: true}
	dtoEmpty := ResolveAPSubscription(&apEmpty, srvMap, inbMap, uuid)
	if dtoEmpty == nil {
		t.Fatal("dtoEmpty 为 nil")
	}
	if dtoEmpty.IPVersion != "" {
		t.Fatalf("留空应为空串，实际 %q", dtoEmpty.IPVersion)
	}
	yamlEmpty := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dtoEmpty}, "")
	if strings.Contains(yamlEmpty, "ip-version:") {
		t.Errorf("留空不得输出 ip-version:\n%s", yamlEmpty)
	}

	// 2. 显式 dual 也必须输出
	apDual := models.UserAccessPoint{ID: 2, Name: "Dual", IPVersion: "dual", TargetType: "inbound", TargetInboundID: &vlessID, Enabled: true}
	dtoDual := ResolveAPSubscription(&apDual, srvMap, inbMap, uuid)
	yamlDual := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dtoDual}, "")
	if !strings.Contains(yamlDual, "ip-version: dual") {
		t.Errorf("显式 dual 必须输出 ip-version: dual:\n%s", yamlDual)
	}

	// 3. Hysteria 2 + ipv6-prefer
	apHy2 := models.UserAccessPoint{ID: 3, Name: "Hy2V6", IPVersion: "ipv6-prefer", TargetType: "inbound", TargetInboundID: &hy2ID, Enabled: true}
	dtoHy2 := ResolveAPSubscription(&apHy2, srvMap, inbMap, uuid)
	yamlHy2 := BuildClashWithTemplate([]contracts.ProxyNodeDTO{*dtoHy2}, "")
	if !strings.Contains(yamlHy2, "ip-version: ipv6-prefer") {
		t.Errorf("hy2 应输出 ip-version: ipv6-prefer:\n%s", yamlHy2)
	}

	// 4. socks5 / http 通用字段输出
	socksYAML := BuildClashWithTemplate([]contracts.ProxyNodeDTO{{
		Name: "S5", ServerHost: "s5.example.com", ServerPort: 1080, IPVersion: "ipv4", Protocol: "socks5", Auth: &contracts.ClientCredentialDTO{},
	}, {
		Name: "H1", ServerHost: "h1.example.com", ServerPort: 8080, IPVersion: "ipv4-prefer", Protocol: "http", Auth: &contracts.ClientCredentialDTO{},
	}}, "")
	if !strings.Contains(socksYAML, "type: socks5, server: s5.example.com, port: 1080, ip-version: ipv4") {
		t.Errorf("socks5 缺少 ip-version: ipv4:\n%s", socksYAML)
	}
	if !strings.Contains(socksYAML, "type: http, server: h1.example.com, port: 8080, ip-version: ipv4-prefer") {
		t.Errorf("http 缺少 ip-version: ipv4-prefer:\n%s", socksYAML)
	}

	// 5. Base64 链接不包含 ip-version
	rawB64 := BuildBase64([]contracts.ProxyNodeDTO{*dtoDual})
	dec, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		t.Fatalf("Base64 解码失败: %v", err)
	}
	if strings.Contains(string(dec), "ip-version") || strings.Contains(string(dec), "ip_version") {
		t.Errorf("Base64 分享链接不应包含 ip-version: %s", string(dec))
	}
}
