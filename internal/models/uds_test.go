package models

import (
	"strings"
	"testing"
)

func TestUDSListenHelpers(t *testing.T) {
	if !IsUDSListen("/dev/shm/xray.sock") {
		t.Fatal("filepath UDS should be detected")
	}
	if !IsUDSListen("  /dev/shm/xray.sock,0666  ") {
		t.Fatal("filepath UDS with perm should be detected")
	}
	if !IsUDSListen("@xray-xhttp") {
		t.Fatal("abstract UDS should be detected")
	}
	if IsUDSListen("0.0.0.0") || IsUDSListen("127.0.0.1") || IsUDSListen("") {
		t.Fatal("IP or empty listen must not be detected as UDS")
	}

	if got := StripUDSPerm("/dev/shm/xray.sock,0666"); got != "/dev/shm/xray.sock" {
		t.Fatalf("StripUDSPerm = %q", got)
	}
	if got := StripUDSPerm("@xray-xhttp"); got != "@xray-xhttp" {
		t.Fatalf("StripUDSPerm abstract = %q", got)
	}

	// 同机判重归一化：权限后缀不同与多余斜杠应归一到同一路径
	a := NormalizeUDSListen("/dev/shm/a.sock")
	b := NormalizeUDSListen("/dev/shm/a.sock,0666")
	c := NormalizeUDSListen("/dev/shm//a.sock,0660")
	if a != b || a != c || a != "/dev/shm/a.sock" {
		t.Fatalf("NormalizeUDSListen mismatch: a=%q b=%q c=%q", a, b, c)
	}
	if got := NormalizeUDSListen("@xray-xhttp"); got != "@xray-xhttp" {
		t.Fatalf("NormalizeUDSListen abstract = %q", got)
	}

	validCases := []string{
		"/dev/shm/xray-xhttp.sock",
		"/dev/shm/xray-xhttp.sock,0666",
		"/run/xpanel/in-1.sock,660",
		"@xray-xhttp",
		"@@xray.xhttp_1/a-b",
	}
	for _, tc := range validCases {
		if err := ValidateUDSListen(tc); err != nil {
			t.Errorf("ValidateUDSListen(%q) unexpected error: %v", tc, err)
		}
	}

	invalidCases := []string{
		"",
		"relative/path.sock",
		"/",
		"/dev/shm/",
		"/dev/shm/a.sock,0666,extra",
		"/dev/shm/a.sock,0888",
		"/dev/shm/a.sock,66",
		"/dev/shm/a.sock,06666",
		"/dev/shm/a.sock,abc",
		"/dev/shm/../a.sock",
		"/dev/shm/a sock",
		"/" + strings.Repeat("a", 104), // 总长 105 > 104
		"@",
		"@" + strings.Repeat("a", 104), // 总长 105 > 104
		"@bad name",
		"@bad$name",
	}
	for _, tc := range invalidCases {
		if err := ValidateUDSListen(tc); err == nil {
			t.Errorf("ValidateUDSListen(%q) expected error, got nil", tc)
		}
	}
}

func TestAccessPointClientTLSNormalizeAndCodec(t *testing.T) {
	cfg := &AccessPointClientTLS{
		Security:           "  TLS ",
		SNI:                " hk.example.com ",
		ALPN:               []string{" h3 ", "", "h2", "h3"},
		Fingerprint:        " chrome ",
		ECHEnabled:         false,
		ECHConfig:          "should-be-cleared",
		ECHQueryServerName: "should-also-be-cleared",
	}
	raw := EncodeClientTLS(cfg)
	if raw == "" {
		t.Fatal("expected non-empty encoded json")
	}
	ap := &UserAccessPoint{ClientTLSJSON: raw}
	dec := ap.DecodeClientTLS()
	if dec == nil {
		t.Fatal("expected decoded struct")
	}
	if dec.Security != "tls" || dec.SNI != "hk.example.com" || dec.Fingerprint != "chrome" {
		t.Fatalf("unexpected normalized fields: %+v", dec)
	}
	if len(dec.ALPN) != 2 || dec.ALPN[0] != "h3" || dec.ALPN[1] != "h2" {
		t.Fatalf("unexpected ALPN: %+v", dec.ALPN)
	}
	if dec.ECHConfig != "" || dec.ECHQueryServerName != "" {
		t.Fatalf("disabled ECH should clear subfields: %+v", dec)
	}

	// 零值编码为空串，解码为 nil
	if got := EncodeClientTLS(&AccessPointClientTLS{ALPN: []string{"  "}}); got != "" {
		t.Fatalf("zero config should encode to empty string, got %q", got)
	}
	if got := (&UserAccessPoint{ClientTLSJSON: "{}"}).DecodeClientTLS(); got != nil {
		t.Fatalf("empty json should decode to nil, got %+v", got)
	}
}
