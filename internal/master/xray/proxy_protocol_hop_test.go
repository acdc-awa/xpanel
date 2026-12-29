package xray_test

// 出站级 PROXY Protocol：开关只存在于 server_outbounds.send_proxy_protocol 上，
// Xray v26.12.22（#7281）起生成期直接注入出站自身的 streamSettings.finalmask.tcp（proxy-protocol），
// 不再派生 pp-<tag> freedom 出站。这里断言配置结构并通过 xray -test 金标准校验。

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acdc-awa/xpanel/internal/master/xray"
	"github.com/acdc-awa/xpanel/internal/models"
)

func ppRefFixture(t *testing.T, targetNetwork string) (models.Inbound, *xray.GenerateContext, []models.ServerOutbound, uint64) {
	t.Helper()
	target := models.Inbound{
		ID: 99, ServerID: 2, Tag: "landing", Protocol: models.ProtocolVless, Port: 443,
		Type:           models.InboundTypeUser,
		StreamSettings: `{"network":"` + targetNetwork + `","security":"none"}`,
		Enabled:        true,
	}
	ref := target.ID
	ctx := &xray.GenerateContext{
		RefTargets: map[uint64]xray.RefTarget{
			target.ID: {Inbound: target, ServerHost: "10.0.0.5"},
		},
	}
	outs := []models.ServerOutbound{{
		ID: 1, ServerID: 1, Tag: "to-landing", Protocol: "vless", InboundRef: &ref,
		InternalUUID: "33333333-3333-3333-3333-333333333333",
		Enabled:      true, SendProxyProtocol: true,
	}}
	return target, ctx, outs, ref
}

func outboundByTag(t *testing.T, parsed map[string]any, tag string) map[string]any {
	t.Helper()
	for _, o := range asArray(t, parsed["outbounds"], "outbounds") {
		om, _ := o.(map[string]any)
		if om["tag"] == tag {
			return om
		}
	}
	return nil
}

func TestGenerateConfig_ProxyProtocolHopInjected(t *testing.T) {
	_, ctx, outs, _ := ppRefFixture(t, "tcp")
	raw, err := xray.Generate(
		[]models.Inbound{{ID: 1, Tag: "in", Protocol: "vless", Port: 10080, Type: models.InboundTypeUser, Enabled: true}},
		outs, nil, vlessUsers("in"), ctx, "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	body := outboundByTag(t, parsed, "to-landing")
	if body == nil {
		t.Fatal("to-landing 出站缺失")
	}
	stream := asObject(t, body["streamSettings"], "streamSettings")
	if stream["network"] != "tcp" {
		t.Errorf("network = %v, want tcp", stream["network"])
	}
	if sockopt, ok := stream["sockopt"].(map[string]any); ok && sockopt["dialerProxy"] != nil {
		t.Errorf("不应再注入 sockopt.dialerProxy: %v", sockopt["dialerProxy"])
	}
	// 不再派生 pp-<tag> freedom 出站
	if outboundByTag(t, parsed, "pp-to-landing") != nil {
		t.Fatal("不应再派生 pp-to-landing 出站")
	}
	// PP 通过 streamSettings.finalmask.tcp 挂载到出站自身
	fm := asObject(t, stream["finalmask"], "finalmask")
	tcpMasks := asArray(t, fm["tcp"], "finalmask.tcp")
	if len(tcpMasks) != 1 {
		t.Fatalf("len(finalmask.tcp) = %d, want 1", len(tcpMasks))
	}
	m0 := asObject(t, tcpMasks[0], "finalmask.tcp[0]")
	if m0["type"] != "proxy-protocol" {
		t.Errorf("finalmask.tcp[0].type = %v, want proxy-protocol", m0["type"])
	}
	ms := asObject(t, m0["settings"], "finalmask.tcp[0].settings")
	if ms["version"] != float64(2) {
		t.Errorf("finalmask.tcp[0].settings.version = %v, want 2", ms["version"])
	}
}

func TestGenerateConfig_ProxyProtocolHopAbsentWhenOff(t *testing.T) {
	_, ctx, outs, _ := ppRefFixture(t, "tcp")
	outs[0].SendProxyProtocol = false
	raw, err := xray.Generate(
		[]models.Inbound{{ID: 1, Tag: "in", Protocol: "vless", Port: 10080, Type: models.InboundTypeUser, Enabled: true}},
		outs, nil, vlessUsers("in"), ctx, "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	var parsed map[string]any
	json.Unmarshal(raw, &parsed)
	if outboundByTag(t, parsed, "pp-to-landing") != nil {
		t.Error("关闭开关时不应派生 pp- 出站")
	}
	body := outboundByTag(t, parsed, "to-landing")
	stream := asObject(t, body["streamSettings"], "streamSettings")
	if fm, ok := stream["finalmask"].(map[string]any); ok && fm["tcp"] != nil {
		t.Errorf("关闭开关时不应注入 finalmask.tcp: %v", fm["tcp"])
	}
}

func TestGenerateConfig_ProxyProtocolHopRejectsNonTCP(t *testing.T) {
	_, ctx, outs, _ := ppRefFixture(t, "xhttp")
	_, err := xray.Generate(
		[]models.Inbound{{ID: 1, Tag: "in", Protocol: "vless", Port: 10080, Type: models.InboundTypeUser, Enabled: true}},
		outs, nil, vlessUsers("in"), ctx, "", "")
	if err == nil {
		t.Fatal("XHTTP 落地开启 PP 应报错（XHTTP 不解析 PP 头）")
	}
	if !strings.Contains(err.Error(), "仅支持 TCP") {
		t.Errorf("错误信息未点明 TCP 限制: %v", err)
	}
}

func TestGenerateConfig_ProxyProtocolHopRequiresRef(t *testing.T) {
	outs := []models.ServerOutbound{{
		ID: 1, ServerID: 1, Tag: "standalone", Protocol: "freedom",
		SettingsJSON: models.DefaultFreedomDirectSettingsJSON,
		Enabled:      true, SendProxyProtocol: true,
	}}
	_, err := xray.Generate(nil, outs, nil, nil, nil, "", "")
	if err == nil {
		t.Fatal("未引用落地入站的出站开启 PP 应报错")
	}
	if !strings.Contains(err.Error(), "未引用落地入站") {
		t.Errorf("错误信息未点明缺少引用: %v", err)
	}
}

// TestGenerateConfig_ProxyProtocolHopXrayTestValidation 用随仓的 xray.exe 做金标准校验：
// 出站自身 finalmask.tcp 的 proxy-protocol、扁平 VLESS、firewall 与转译后的 blocked
// 都必须被内核接受且无弃用告警。
// 注意配置路径必须以 .json 结尾——xray 纯按扩展名判格式，.tmp 必然校验失败。
func TestGenerateConfig_ProxyProtocolHopXrayTestValidation(t *testing.T) {
	xrayBin := `..\..\..\tools\xray-windows-64\xray.exe`
	if _, err := os.Stat(xrayBin); err != nil {
		t.Skip("跳过 xray 二进制实测（文件不存在）")
	}
	_, ctx, outs, _ := ppRefFixture(t, "tcp")
	raw, err := xray.Generate(
		[]models.Inbound{{ID: 1, Tag: "in", Protocol: "vless", Port: 10080, Type: models.InboundTypeUser, Enabled: true}},
		outs, nil, vlessUsers("in"), ctx, "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	path := filepath.Join(t.TempDir(), "pp-hop.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	out, err := exec.Command(xrayBin, "-test", "-config", path).CombinedOutput()
	if err != nil {
		t.Fatalf("xray -test 校验失败: %v, out: %s", err, string(out))
	}
	if strings.Contains(strings.ToLower(string(out)), "deprecated") {
		t.Fatalf("xray -test 出现弃用告警:\n%s", string(out))
	}
}
