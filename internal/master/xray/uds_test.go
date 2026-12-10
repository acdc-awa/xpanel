package xray_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
)

// TestGenerateConfig_UDS_OmitsPortAndValidatesXray 验证 VLESS UDS 入站（文件路径含权限后缀 +
// 抽象命名空间）在配置生成中写入 listen 并省略 port，且通过随仓 xray.exe -test 金标准校验。
func TestGenerateConfig_UDS_OmitsPortAndValidatesXray(t *testing.T) {
	inbounds := []models.Inbound{
		{
			ID:             1,
			ServerID:       1,
			Tag:            "vless-xhttp-uds-file",
			Protocol:       models.ProtocolVless,
			Port:           0,
			Listen:         "/dev/shm/xray-xhttp.sock,0666",
			SettingsJSON:   `{"decryption":"none"}`,
			StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/xhttp-stream"}}`,
			Type:           models.InboundTypeUser,
			Enabled:        true,
		},
		{
			ID:             2,
			ServerID:       1,
			Tag:            "vless-tcp-uds-abstract",
			Protocol:       models.ProtocolVless,
			Port:           0,
			Listen:         "@xpanel-vless-tcp",
			SettingsJSON:   `{"decryption":"none"}`,
			StreamSettings: `{"network":"tcp","security":"none"}`,
			Type:           models.InboundTypeUser,
			Enabled:        true,
		},
	}

	raw, err := xray.Generate(inbounds, nil, nil, vlessUsers("vless-xhttp-uds-file", "vless-tcp-uds-abstract"), nil, "", "")
	if err != nil {
		t.Fatalf("xray.Generate failed: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal generated config: %v", err)
	}
	inbArr := asArray(t, doc["inbounds"], "inbounds")

	found := map[string]map[string]any{}
	for _, item := range inbArr {
		m := asObject(t, item, "inbound")
		tag, _ := m["tag"].(string)
		found[tag] = m
	}

	for tag, wantListen := range map[string]string{
		"vless-xhttp-uds-file":   "/dev/shm/xray-xhttp.sock,0666",
		"vless-tcp-uds-abstract": "@xpanel-vless-tcp",
	} {
		m, ok := found[tag]
		if !ok {
			t.Fatalf("generated config missing inbound %q", tag)
		}
		if got, _ := m["listen"].(string); got != wantListen {
			t.Errorf("%s listen = %q, want %q", tag, got, wantListen)
		}
		if _, hasPort := m["port"]; hasPort {
			t.Errorf("%s UDS inbound must omit \"port\" field, got %v", tag, m["port"])
		}
	}

	// 金标准校验：用随仓 xray.exe -test 验证 UDS 入站配置能否通过官方配置解析。
	// 注：Xray-core infra/conf/xray.go:160 用 filepath.IsAbs(listen) || listen[0]=='@' 判定 UDS，
	// Windows 下 filepath.IsAbs("/dev/shm/...") 为 false，仅 Linux 节点可校验 POSIX 路径；
	// 抽象命名空间（@name）跨平台均由 listen[0]=='@' 命中，因此这里在 Windows 上用 @abstract 形态跑真实 xray.exe -test。
	xrayBin := filepath.Join("..", "..", "..", "tools", "xray-windows-64", "xray.exe")
	if _, err := os.Stat(xrayBin); err == nil {
		abstractOnly, err := xray.Generate([]models.Inbound{
			{
				ID:             1,
				ServerID:       1,
				Tag:            "vless-xhttp-uds-abstract",
				Protocol:       models.ProtocolVless,
				Port:           0,
				Listen:         "@xpanel-vless-xhttp",
				SettingsJSON:   `{"decryption":"none"}`,
				StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"mode":"auto","path":"/xhttp-stream"}}`,
				Type:           models.InboundTypeUser,
				Enabled:        true,
			},
			inbounds[1],
		}, nil, nil, vlessUsers("vless-xhttp-uds-abstract", "vless-tcp-uds-abstract"), nil, "", "")
		if err != nil {
			t.Fatalf("xray.Generate abstract UDS failed: %v", err)
		}
		tmpPath := filepath.Join(t.TempDir(), "uds-test.json")
		if err := os.WriteFile(tmpPath, abstractOnly, 0o600); err != nil {
			t.Fatalf("write temp config: %v", err)
		}
		out, err := exec.Command(xrayBin, "-test", "-config", tmpPath).CombinedOutput()
		if err != nil {
			t.Fatalf("xray -test failed on UDS config: %v\noutput:\n%s\nconfig:\n%s", err, string(out), string(abstractOnly))
		}
	}
}

func TestValidateUDSInboundStream(t *testing.T) {
	// UDS + tls + alpn 仅 h3 → 拒绝
	if err := xray.ValidateUDSInboundStream(
		"/dev/shm/x.sock,0666",
		`{"network":"xhttp","security":"tls","tlsSettings":{"alpn":["h3"]}}`,
	); err == nil {
		t.Fatal("UDS + tls + alpn=[h3] should be rejected")
	}
	// UDS + tls + alpn=[h2, h3] 或 alpn=[h2] → 允许
	if err := xray.ValidateUDSInboundStream(
		"/dev/shm/x.sock,0666",
		`{"network":"xhttp","security":"tls","tlsSettings":{"alpn":["h2"]}}`,
	); err != nil {
		t.Fatalf("UDS + tls + alpn=[h2] should be allowed: %v", err)
	}
	// UDS + none → 允许
	if err := xray.ValidateUDSInboundStream(
		"/dev/shm/x.sock,0666",
		`{"network":"xhttp","security":"none"}`,
	); err != nil {
		t.Fatalf("UDS + none should be allowed: %v", err)
	}
	// 非 UDS + tls + alpn=[h3] → 允许
	if err := xray.ValidateUDSInboundStream(
		"0.0.0.0",
		`{"network":"xhttp","security":"tls","tlsSettings":{"alpn":["h3"]}}`,
	); err != nil {
		t.Fatalf("TCP/UDP + tls + alpn=[h3] should be allowed: %v", err)
	}
}
