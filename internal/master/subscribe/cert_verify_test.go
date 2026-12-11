package subscribe

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/models"
)

func TestAccessPointClientTLSNormalizeModes(t *testing.T) {
	// 1. 存量数据仅设 allow_insecure=true → 自动归为 insecure
	legacyInsecure := models.AccessPointClientTLS{AllowInsecure: true}
	legacyInsecure.Normalize()
	if legacyInsecure.CertVerifyMode != models.CertVerifyInsecure || !legacyInsecure.AllowInsecure {
		t.Fatalf("legacy allow_insecure normalize unexpected: %+v", legacyInsecure)
	}

	// 2. 存量数据同时设 allow_insecure=true 与 pin → Pin 优先（更安全），清掉 allow_insecure
	legacyBoth := models.AccessPointClientTLS{
		AllowInsecure:        true,
		PinnedPeerCertSha256: "aabbcc",
	}
	legacyBoth.Normalize()
	if legacyBoth.CertVerifyMode != models.CertVerifyCustomPin || legacyBoth.AllowInsecure || legacyBoth.PinnedPeerCertSha256 != "aabbcc" {
		t.Fatalf("legacy pin+insecure normalize unexpected: %+v", legacyBoth)
	}

	// 3. 显式 insecure 模式清空 pin 和 vcn
	explicitInsecure := models.AccessPointClientTLS{
		CertVerifyMode:       models.CertVerifyInsecure,
		PinnedPeerCertSha256: "deadbeef",
		VerifyPeerCertByName: "example.com",
	}
	explicitInsecure.Normalize()
	if !explicitInsecure.AllowInsecure || explicitInsecure.PinnedPeerCertSha256 != "" || explicitInsecure.VerifyPeerCertByName != "" {
		t.Fatalf("explicit insecure should clear pin/vcn: %+v", explicitInsecure)
	}

	// 4. 显式 system / inbound_pin 模式不被视为 IsZero，且清空 pin 与 allow_insecure
	explicitSystem := models.AccessPointClientTLS{
		CertVerifyMode:       models.CertVerifySystem,
		AllowInsecure:        true,
		PinnedPeerCertSha256: "deadbeef",
	}
	explicitSystem.Normalize()
	if explicitSystem.IsZero() || explicitSystem.AllowInsecure || explicitSystem.PinnedPeerCertSha256 != "" {
		t.Fatalf("explicit system normalize unexpected: %+v", explicitSystem)
	}
}

func TestResolveAPSubscriptionCertVerifyModes(t *testing.T) {
	const (
		selfPin   = "1111111111111111111111111111111111111111111111111111111111111111"
		caPin     = "2222222222222222222222222222222222222222222222222222222222222222"
		publicPin = "3333333333333333333333333333333333333333333333333333333333333333"
		customPin = "4444444444444444444444444444444444444444444444444444444444444444"
		userUUID  = "12345678-1234-1234-1234-123456789abc"
	)

	caID := uint64(9)
	certSelfID := uint64(1)
	certCAID := uint64(2)
	certPublicID := uint64(3)

	certMap := map[uint64]models.Cert{
		certSelfID:   {ID: certSelfID, Domain: "self.example.com", PinSHA256: selfPin, SelfSigned: true},
		certCAID:     {ID: certCAID, Domain: "ca.example.com", PinSHA256: caPin, CAID: &caID},
		certPublicID: {ID: certPublicID, Domain: "pub.example.com", PinSHA256: publicPin, SelfSigned: false},
	}

	srvMap := map[uint64]models.Server{
		1: {ID: 1, Name: "HK-1", Host: "hk1.example.com"},
	}

	vlessTLSStream := `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"hk1.example.com"}}`
	inbMap := map[uint64]models.Inbound{
		10: {ID: 10, ServerID: 1, Tag: "vless-self", Protocol: models.ProtocolVless, Port: 443, CertID: &certSelfID, StreamSettings: vlessTLSStream},
		11: {ID: 11, ServerID: 1, Tag: "vless-ca", Protocol: models.ProtocolVless, Port: 444, CertID: &certCAID, StreamSettings: vlessTLSStream},
		12: {ID: 12, ServerID: 1, Tag: "vless-pub", Protocol: models.ProtocolVless, Port: 445, CertID: &certPublicID, StreamSettings: vlessTLSStream},
		20: {ID: 20, ServerID: 1, Tag: "hy2-self", Protocol: models.ProtocolHysteria, Port: 8443, CertID: &certSelfID, StreamSettings: `{"network":"hysteria","security":"tls","tlsSettings":{"serverName":"hk1.example.com"}}`},
		21: {ID: 21, ServerID: 1, Tag: "hy2-pub", Protocol: models.ProtocolHysteria, Port: 8444, CertID: &certPublicID, StreamSettings: `{"network":"hysteria","security":"tls","tlsSettings":{"serverName":"hk1.example.com"}}`},
	}

	mkAP := func(inbID uint64, tls *models.AccessPointClientTLS) *models.UserAccessPoint {
		id := inbID
		return &models.UserAccessPoint{
			ID:              100 + inbID,
			Name:            "TestNode",
			TargetType:      "inbound",
			TargetInboundID: &id,
			ClientTLSJSON:   models.EncodeClientTLS(tls),
			Enabled:         true,
		}
	}

	decodeLink := func(dto *contracts.ProxyNodeDTO) string {
		b64 := BuildBase64([]contracts.ProxyNodeDTO{*dto})
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatalf("decode base64 failed: %v", err)
		}
		return string(raw)
	}

	t.Run("VLESS inherit self-signed auto pins leaf", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(10, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != selfPin || dto.Security.AllowInsecure {
			t.Fatalf("unexpected dto security: %+v", dto)
		}
		yaml := formatClashNode(dto)
		if !strings.Contains(yaml, "fingerprint: '"+selfPin+"'") || strings.Contains(yaml, "skip-cert-verify") {
			t.Fatalf("unexpected clash yaml: %s", yaml)
		}
		link := decodeLink(dto)
		if !strings.Contains(link, "pcs="+selfPin) || strings.Contains(link, "allowInsecure") {
			t.Fatalf("unexpected vless link: %s", link)
		}
	})

	t.Run("VLESS inherit CA-signed auto pins leaf", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(11, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != caPin || dto.Security.AllowInsecure {
			t.Fatalf("unexpected dto security: %+v", dto)
		}
	})

	t.Run("VLESS inherit external public cert uses system CA", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(12, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != "" || dto.Security.AllowInsecure {
			t.Fatalf("unexpected dto security: %+v", dto)
		}
	})

	t.Run("VLESS explicit system overrides self-signed auto pin (CDN/reverse proxy)", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(10, &models.AccessPointClientTLS{
			CertVerifyMode: models.CertVerifySystem,
		}), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != "" || dto.Security.AllowInsecure {
			t.Fatalf("expected system CA without pin/insecure, got: %+v", dto.Security)
		}
	})

	t.Run("VLESS explicit inbound_pin locks external public cert", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(12, &models.AccessPointClientTLS{
			CertVerifyMode: models.CertVerifyInboundPin,
		}), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != publicPin || dto.Security.AllowInsecure {
			t.Fatalf("expected public cert pin, got: %+v", dto.Security)
		}
	})

	t.Run("VLESS explicit insecure suppresses auto pin", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(10, &models.AccessPointClientTLS{
			CertVerifyMode: models.CertVerifyInsecure,
		}), srvMap, inbMap, userUUID, certMap)
		if dto == nil || !dto.Security.AllowInsecure || dto.Security.PinnedPeerCertSha256 != "" {
			t.Fatalf("expected insecure without pin, got: %+v", dto.Security)
		}
	})

	t.Run("Hysteria2 inherit self-signed auto pins leaf in Clash and URI", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(20, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != selfPin || dto.Security.AllowInsecure {
			t.Fatalf("unexpected hy2 dto security: %+v", dto)
		}
		yaml := formatClashNode(dto)
		if !strings.Contains(yaml, "fingerprint: '"+selfPin+"'") || strings.Contains(yaml, "skip-cert-verify") {
			t.Fatalf("unexpected hy2 clash yaml: %s", yaml)
		}
		link := decodeLink(dto)
		if !strings.Contains(link, "pinSHA256="+selfPin) || strings.Contains(link, "insecure=1") {
			t.Fatalf("unexpected hy2 link: %s", link)
		}
	})

	t.Run("Hysteria2 custom_pin and name-cert-verify", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(21, &models.AccessPointClientTLS{
			CertVerifyMode:       models.CertVerifyCustomPin,
			PinnedPeerCertSha256: customPin,
			VerifyPeerCertByName: "alt.example.com",
		}), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != customPin || dto.Security.VerifyPeerCertByName != "alt.example.com" || dto.Security.AllowInsecure {
			t.Fatalf("unexpected hy2 custom_pin dto security: %+v", dto.Security)
		}
		yaml := formatClashNode(dto)
		if !strings.Contains(yaml, "fingerprint: '"+customPin+"'") || !strings.Contains(yaml, "name-cert-verify: 'alt.example.com'") {
			t.Fatalf("unexpected hy2 clash yaml: %s", yaml)
		}
		link := decodeLink(dto)
		if !strings.Contains(link, "pinSHA256="+customPin) {
			t.Fatalf("unexpected hy2 link: %s", link)
		}
	})

	t.Run("Hysteria2 explicit system overrides self-signed auto pin", func(t *testing.T) {
		dto := ResolveAPSubscription(mkAP(20, &models.AccessPointClientTLS{
			CertVerifyMode: models.CertVerifySystem,
		}), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != "" || dto.Security.AllowInsecure {
			t.Fatalf("expected hy2 system CA, got: %+v", dto.Security)
		}
	})

	t.Run("Inbound explicit clientPin=false disables self-signed auto pin", func(t *testing.T) {
		inbMap[30] = models.Inbound{
			ID: 30, ServerID: 1, Tag: "vless-self-off", Protocol: models.ProtocolVless, Port: 450,
			CertID:         &certSelfID,
			StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"hk1.example.com","clientPin":false}}`,
		}
		dto := ResolveAPSubscription(mkAP(30, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != "" || dto.Security.AllowInsecure {
			t.Fatalf("expected no pin when inbound clientPin=false, got: %+v", dto.Security)
		}
		// 接入点显式覆写 inbound_pin 仍生效
		dtoOverride := ResolveAPSubscription(mkAP(30, &models.AccessPointClientTLS{
			CertVerifyMode: models.CertVerifyInboundPin,
		}), srvMap, inbMap, userUUID, certMap)
		if dtoOverride == nil || dtoOverride.Security.PinnedPeerCertSha256 != selfPin {
			t.Fatalf("expected AP inbound_pin override to win, got: %+v", dtoOverride.Security)
		}
	})

	t.Run("Inbound explicit clientPin=true enables external cert pin", func(t *testing.T) {
		inbMap[31] = models.Inbound{
			ID: 31, ServerID: 1, Tag: "vless-pub-on", Protocol: models.ProtocolVless, Port: 451,
			CertID:         &certPublicID,
			StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"hk1.example.com","clientPin":true}}`,
		}
		dto := ResolveAPSubscription(mkAP(31, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != publicPin {
			t.Fatalf("expected public cert pin when inbound clientPin=true, got: %+v", dto.Security)
		}
	})

	t.Run("Inbound local cert file with clientPin=true and manual pin", func(t *testing.T) {
		inbMap[32] = models.Inbound{
			ID: 32, ServerID: 1, Tag: "vless-local-pin", Protocol: models.ProtocolVless, Port: 452,
			StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{"serverName":"hk1.example.com","clientPin":true,"pinnedPeerCertSha256":"` + customPin + `"}}`,
		}
		dto := ResolveAPSubscription(mkAP(32, nil), srvMap, inbMap, userUUID, certMap)
		if dto == nil || dto.Security.PinnedPeerCertSha256 != customPin {
			t.Fatalf("expected local manual pin, got: %+v", dto.Security)
		}
	})
}
