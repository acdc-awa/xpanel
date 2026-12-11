package protocols

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/contracts"
)

// VLESSPlugin VLESS 协议插件（tcp/xhttp + reality/tls/none）。
// 收拢历史上散在 xray.buildClients、services.protoUsersFor、subscribe.BuildProxyItem、
// xray.buildRefOutbound 诸处的 VLESS 知识，生成侧与订阅侧严格同源。
type VLESSPlugin struct{}

func (VLESSPlugin) Protocol() string { return "vless" }

// Descriptor 声明 VLESS 的能力描述符。
func (VLESSPlugin) Descriptor() contracts.ProtocolDescriptor {
	return contracts.ProtocolDescriptor{
		Name:         "vless",
		Label:        "VLESS",
		Networks:     []string{"tcp", "xhttp"},
		Securities:   []string{"reality", "tls", "none"},
		Credential:   contracts.CredentialUUID,
		SupportsUDP:  true,
		HotSync:      true,
		AccountType:  "vless",
		InboundTypes: []string{"user"},
		Segments: []contracts.LayerSegment{
			{Layer: "settings", Key: "decryption", Role: contracts.RoleServerOnly},
			{Layer: "settings", Key: "encryption", Role: contracts.RoleClientOnly},
			{Layer: "settings", Key: "fallbacks", Role: contracts.RoleBoth},
			{Layer: "stream", Key: "tcpSettings", Role: contracts.RoleBoth},
			{Layer: "stream", Key: "xhttpSettings", Role: contracts.RoleBoth},
			{Layer: "stream", Key: "tlsSettings", Role: contracts.RoleBoth},
			{Layer: "stream", Key: "realitySettings", Role: contracts.RoleBoth},
			{Layer: "stream", Key: "sockopt", Role: contracts.RoleBoth},
		},
	}
}

// NormalizeServer 服务端规范化：
//  1. xray 拒绝入站级 encryption（运行时恒为 none），库内存量写入也必须剥掉；
//  2. decryption 是 vlessenc 安全层的服务端载体：合法则原样保留，否则补 "none"。
func (VLESSPlugin) NormalizeServer(spec *contracts.InboundSpec) (*contracts.ServerOverrides, error) {
	settings := make(map[string]any, len(spec.Settings)+1)
	for k, v := range spec.Settings {
		settings[k] = v
	}
	delete(settings, "encryption")
	dec, _ := settings["decryption"].(string)
	if VlessEncEnabled(dec) {
		if err := ValidateVlessEncDecryption(dec); err != nil {
			return nil, fmt.Errorf("VLESS Encryption decryption 非法: %w", err)
		}
	} else {
		settings["decryption"] = "none"
	}
	return &contracts.ServerOverrides{Settings: settings}, nil
}

// ServerUsers 生成服务端入站的用户数组，返回挂载键 clients 及用户元素。
func (VLESSPlugin) ServerUsers(users []protocol.User, _ *contracts.InboundSpec) (string, []any, error) {
	clients := make([]any, 0, len(users))
	for _, u := range users {
		if u.UUID == "" {
			continue
		}
		c := map[string]any{
			"id":    u.UUID,
			"email": u.Email,
		}
		if u.Flow != "" {
			c["flow"] = u.Flow
		}
		clients = append(clients, c)
	}
	return "clients", clients, nil
}

// ResolveFlow 用户 flow 决议（生成侧盖戳与订阅侧同源）：空 = 无流控，vision 显式开启。
func (VLESSPlugin) ResolveFlow(spec *contracts.InboundSpec, inboundFlow string) string {
	if vlessEncActive(spec) {
		return ""
	}
	return resolveVLESSFlow(inboundFlow)
}

// ResolveRelayFlow 机间中继凭据的 flow：在 ResolveFlow 之上，tcp + reality/tls 时
// 即使入站选「无」也补 vision（中继链路两端都由面板生成，恒用同一 flow 不会失配；
// 该行为不受入站 flow 选项影响，2026-11-04 起普通用户才由「空=自动」改为「空=无」）。
func (VLESSPlugin) ResolveRelayFlow(spec *contracts.InboundSpec, inboundFlow string) string {
	if vlessEncActive(spec) {
		return ""
	}
	flow := resolveVLESSFlow(inboundFlow)
	if flow == "" && spec.Network == "tcp" &&
		(spec.Security == "reality" || spec.Security == "tls") {
		flow = "xtls-rprx-vision"
	}
	return flow
}

// vlessEncActive 判断入站是否启用 VLESS Encryption（settings.decryption 非空且非 none）。
// vlessenc 与 XTLS 不搭配：XTLS 只在 TCP+TLS/REALITY 下能直接对拷加密后的数据，
// vlessenc 下没有可对拷的底层 TLS，只能是「仅穿透 Encryption」——此时带 flow 不但拿不到
// XTLS 的收益，还会把两条链路锁死在同一个 flow 上。故启用 vlessenc 时一律不产出 flow，
// 显式配置的 xtls-rprx-vision 也按空处理（生成侧与订阅侧同源，两端不会失配）。
func vlessEncActive(spec *contracts.InboundSpec) bool {
	if spec == nil {
		return false
	}
	dec, _ := spec.Settings["decryption"].(string)
	return VlessEncEnabled(dec)
}

// resolveVLESSFlow flow 决议规则（2026-11-04 起）：
// **空 = 无流控**（不再按 tcp+reality 自动注入 vision）；xtls-rprx-vision 原样透传；
// 遗留值 none 是「空」的别名（旧语义为显式关闭，结果相同），只为存量行与旧客户端保留。
//
// 为什么不能保留「自动」：xray 对 flow 不匹配是双向硬拒绝——客户端发 vision 而服务端账号
// 没有 flow，报 "is not able to use the flow"；客户端不发 flow 而服务端账号是 vision（TCP/Mux），
// 报 "is rejected since the client flow is empty"。订阅链接是按需现算的，语义一改链接立刻变，
// 而服务端配置要等下一次推送——所以存量「本来在跑 vision」的入站已由启动迁移
// （models.migrateVlessFlowExplicitVision）固化为显式 vision，行为不变。
func resolveVLESSFlow(inboundFlow string) string {
	if inboundFlow == "none" {
		return ""
	}
	return inboundFlow
}

// ValidateInbound 协议级校验（JSON 可解析性与 REALITY 密钥预检由上层/xray 校验承担）。
func (VLESSPlugin) ValidateInbound(_ *contracts.InboundSpec) error { return nil }

// ProjectClient 统一客户端端点投影（按 role 区分 subscription / peer）。
func (p VLESSPlugin) ProjectClient(in *contracts.ClientProjectionInput) (*contracts.ProxyNodeDTO, error) {
	if in == nil {
		return nil, fmt.Errorf("projection input 不能为空")
	}

	switch in.Role {
	case contracts.RolePeer:
		return p.projectPeer(in)
	case contracts.RoleSubscription:
		return p.projectSubscription(in), nil
	default:
		return nil, fmt.Errorf("未知投影角色: %s", in.Role)
	}
}

// projectBase 协议语义投影（P2 订阅 / P4 互联共用）：传输层 + 安全层。
// 只依赖入站规范模型与「生效的安全类型」，不关心角色、地址、凭证来源；
// 角色差异（名字/地址/端口、凭证、抹平下发）由调用方在此之上覆写。
func (p VLESSPlugin) projectBase(spec *contracts.InboundSpec, sec string) *contracts.ProxyNodeDTO {
	dto := &contracts.ProxyNodeDTO{
		ID:        spec.ID,
		Protocol:  "vless",
		Transport: &contracts.TransportOptions{Network: spec.Network},
		Security:  &contracts.SecurityOptions{Type: sec},
	}
	// 指纹为客户端角色字段（streamSettings.fingerprint），仅 TLS 类安全层消费，空兜底 chrome。
	fp := spec.Fingerprint
	if fp == "" {
		fp = "chrome"
	}
	switch sec {
	case "tls":
		if spec.TLS != nil {
			dto.Security.SNI = spec.TLS.ServerName
			dto.Security.AllowInsecure = spec.TLS.AllowInsecure
			if len(spec.TLS.ALPN) > 0 {
				dto.Security.ALPN = append([]string(nil), spec.TLS.ALPN...)
			}
		}
		if len(dto.Security.ALPN) == 0 && spec.Network == "xhttp" {
			dto.Security.ALPN = []string{"h2"}
		}
		dto.Security.Fingerprint = fp
	case "reality":
		if r := spec.Reality; r != nil {
			dto.Security.SNI = r.ServerName
			dto.Security.Reality = contracts.NewRealityOptions(r.PublicKey, r.ShortID)
		}
		dto.Security.Fingerprint = fp
	}

	if spec.Network == "xhttp" {
		if spec.XHTTP != nil {
			dto.Transport.Mode = spec.XHTTP.Mode
			dto.Transport.Path = spec.XHTTP.Path
			dto.Transport.Host = spec.XHTTP.Host
			if len(spec.XHTTP.Extra) > 0 {
				dto.Transport.Opts = make(map[string]string, len(spec.XHTTP.Extra))
				for k, v := range spec.XHTTP.Extra {
					dto.Transport.Opts[k] = v
				}
			}
		}
	}
	return dto
}

func (p VLESSPlugin) projectSubscription(in *contracts.ClientProjectionInput) *contracts.ProxyNodeDTO {
	spec := in.Spec
	if spec == nil {
		return nil
	}

	// 对外安全层决议：
	//  - 入站为 REALITY：强制保持 reality（接入点不可覆盖为 tls / none）；
	//  - 否则若接入点显式指定 tls / none：取接入点值；
	//  - 否则继承入站 streamSettings.security（缺省 none）。
	sec := spec.Security
	if sec == "" {
		sec = "none"
	}
	if sec != "reality" && in.ClientTLS != nil {
		if in.ClientTLS.Security == "tls" || in.ClientTLS.Security == "none" {
			sec = in.ClientTLS.Security
		}
	}

	dto := p.projectBase(spec, sec)
	dto.Name = in.Name
	dto.ServerHost = in.Host
	dto.ServerPort = in.Port
	// vlessenc：服务端 settings.decryption 派生客户端 encryption；派生失败说明密钥非法，
	// 与其下发一个必然不通的节点，不如按参数不足跳过（调用方会记日志）。
	encryption := "none"
	if dec, _ := spec.Settings["decryption"].(string); VlessEncEnabled(dec) {
		enc, err := VlessEncClientFromDecryption(dec)
		if err != nil {
			return nil
		}
		encryption = enc
	}
	dto.Auth = &contracts.ClientCredentialDTO{UUID: in.UserUUID, Encryption: encryption}
	// flow 与服务端注入同源（空=无流控）；vlessenc 下不产出 flow。
	dto.Auth.Flow = ""
	if !vlessEncActive(spec) {
		dto.Auth.Flow = resolveVLESSFlow(in.InboundFlow)
	}

	switch sec {
	case "tls":
		inheritInboundTLS := spec.Security == "tls" && spec.TLS != nil
		// SNI：AP 覆写 →（入站本身为 tls 时）入站 serverName → 生效连接 Host
		sni := ""
		if in.ClientTLS != nil && in.ClientTLS.SNI != "" {
			sni = in.ClientTLS.SNI
		} else if inheritInboundTLS && spec.TLS.ServerName != "" {
			sni = spec.TLS.ServerName
		} else {
			sni = in.Host
		}
		dto.Security.SNI = sni

		// ALPN：AP 覆写 →（入站本身为 tls 时）入站 tlsSettings.alpn → xhttp 缺省 ["h2"] / tcp 留空
		if in.ClientTLS != nil && len(in.ClientTLS.ALPN) > 0 {
			dto.Security.ALPN = append([]string(nil), in.ClientTLS.ALPN...)
		} else if inheritInboundTLS && len(spec.TLS.ALPN) > 0 {
			dto.Security.ALPN = append([]string(nil), spec.TLS.ALPN...)
		} else if spec.Network == "xhttp" {
			dto.Security.ALPN = []string{"h2"}
		} else {
			dto.Security.ALPN = nil
		}

		// uTLS 指纹：AP 覆写 → 入站 fingerprint → "chrome"
		if in.ClientTLS != nil && in.ClientTLS.Fingerprint != "" {
			dto.Security.Fingerprint = in.ClientTLS.Fingerprint
		}

		// 证书校验（继承入站 / 系统 CA / 固定入站 Pin / 自定义 Pin / 跳过校验，严格互斥）
		ApplySubscriptionTLSVerify(dto, in, inheritInboundTLS)

		if in.ClientTLS != nil && in.ClientTLS.ECH != nil && in.ClientTLS.ECH.Enabled {
			echCopy := *in.ClientTLS.ECH
			dto.Security.ECH = &echCopy
		}
	case "reality":
		// reality 入站缺 SNI/公钥时返回 nil（与历史上 FormatProxiesYAML 跳过坏节点同源）
		if r := spec.Reality; r == nil || r.ServerName == "" {
			return nil
		}
	default:
		// 明文安全层强制清空全部 TLS 相关属性，防止误下发 alpn 等字段
		dto.Security.SNI = ""
		dto.Security.ALPN = nil
		dto.Security.Fingerprint = ""
		dto.Security.AllowInsecure = false
		dto.Security.PinnedPeerCertSha256 = ""
		dto.Security.VerifyPeerCertByName = ""
		dto.Security.ECH = nil
	}

	// xhttp 的 mode / path / host 全部来自入站 streamSettings（与反代同源）：
	// 不再提供客户端侧覆写，避免出现「反代按 A 路径、xray 只认 B 路径」这类必坏组合。
	return dto
}

// projectPeer 节点间互联投影：消费真实监听与内部凭证（RefTarget），忽略门面覆写。
func (p VLESSPlugin) projectPeer(in *contracts.ClientProjectionInput) (*contracts.ProxyNodeDTO, error) {
	if in.RefTarget == nil {
		return nil, fmt.Errorf("节点互联投影必须包含 RefTarget")
	}
	target := in.RefTarget
	inb := target.Inbound
	spec := contracts.DecodeInbound(&inb)

	dto := p.projectBase(spec, spec.Security)
	dto.Name = inb.Tag
	dto.ServerHost = target.ServerHost
	dto.ServerPort = inb.Port

	encryption := "none"
	dec, err := VlessDecryptionFromSettings(inb.SettingsJSON)
	if err != nil {
		return nil, fmt.Errorf("目标入站 %s settings 解析失败: %w", inb.Tag, err)
	}
	if VlessEncEnabled(dec) {
		if encryption, err = VlessEncClientFromDecryption(dec); err != nil {
			return nil, fmt.Errorf("目标入站 %s VLESS Encryption 派生失败: %w", inb.Tag, err)
		}
	}

	flow := ""
	// vlessenc 下不带 flow（见 vlessEncActive 注释）：中继链路两端都由本规则决议，不会失配。
	if !vlessEncActive(spec) && spec.Network == "tcp" &&
		(spec.Security == "reality" || spec.Security == "tls") {
		flow = "xtls-rprx-vision"
	}

	peerUUID := in.OutboundUUID
	if peerUUID == "" {
		peerUUID = inb.InternalUUID
	}

	dto.Auth = &contracts.ClientCredentialDTO{
		UUID:       peerUUID,
		Flow:       flow,
		Encryption: encryption,
		Extra:      make(map[string]any),
	}
	if target.CertPin != "" {
		dto.Auth.Extra["CertPin"] = target.CertPin
	}

	switch spec.Security {
	case "reality":
		// 目标 reality 缺 serverName/公钥时历史上不写 realitySettings（保持原状，避免掩盖坏目标）
		if r := spec.Reality; r == nil || r.ServerName == "" {
			dto.Security.Reality = nil
			dto.Security.SNI = ""
		}
	case "tls":
		serverName := target.ServerHost
		if t := spec.TLS; t != nil && t.ServerName != "" {
			serverName = t.ServerName
		}
		ApplyPeerTLSValidation(dto, in, serverName)
	}

	return dto, nil
}

// FormatLink 格式化为标准 vless:// 订阅链接。
func (VLESSPlugin) FormatLink(dto *contracts.ProxyNodeDTO) (string, error) {
	if dto == nil || dto.Auth == nil || dto.Auth.UUID == "" {
		return "", fmt.Errorf("vless DTO 缺少 UUID")
	}
	q := url.Values{}
	enc := "none"
	if dto.Auth.Encryption != "" {
		enc = dto.Auth.Encryption
	}
	q.Set("encryption", enc)

	sec := "none"
	if dto.Security != nil && dto.Security.Type != "" {
		sec = dto.Security.Type
	}
	q.Set("security", sec)
	switch sec {
	case "reality":
		if dto.Security.Reality == nil || dto.Security.Reality.PublicKey == "" {
			return "", fmt.Errorf("reality 缺少公钥")
		}
		q.Set("pbk", dto.Security.Reality.PublicKey)
		if dto.Security.Reality.ShortID != "" {
			q.Set("sid", dto.Security.Reality.ShortID)
		}
		if dto.Security.SNI != "" {
			q.Set("sni", dto.Security.SNI)
		}
		fp := dto.Security.Fingerprint
		if fp == "" {
			fp = "chrome"
		}
		q.Set("fp", fp)
		// 方言翻译：DTO 的 SupportMLKEM 在链接里写成 query 参数（mihomo 的转换器识别它，
		// 见 common/convert/v.go → reality-opts.support-x25519mlkem768）。
		if dto.Security.Reality.SupportMLKEM {
			q.Set("support-x25519mlkem768", "1")
		}
	case "tls":
		if dto.Security.SNI != "" {
			q.Set("sni", dto.Security.SNI)
		}
		if len(dto.Security.ALPN) > 0 {
			q.Set("alpn", strings.Join(dto.Security.ALPN, ","))
		}
		if dto.Security.Fingerprint != "" {
			q.Set("fp", dto.Security.Fingerprint)
		}
		if dto.Security.AllowInsecure {
			q.Set("allowInsecure", "1")
		}
		if dto.Security.PinnedPeerCertSha256 != "" {
			q.Set("pcs", dto.Security.PinnedPeerCertSha256)
		}
		if dto.Security.VerifyPeerCertByName != "" {
			q.Set("vcn", dto.Security.VerifyPeerCertByName)
		}
		if dto.Security.ECH != nil && dto.Security.ECH.Enabled {
			if echCfg := strings.TrimSpace(dto.Security.ECH.Config); echCfg != "" {
				q.Set("ech", echCfg)
			}
		}
	}

	if dto.Auth.Flow != "" {
		q.Set("flow", dto.Auth.Flow)
	}

	net := "tcp"
	if dto.Transport != nil && dto.Transport.Network != "" {
		net = dto.Transport.Network
	}
	q.Set("type", net)
	switch net {
	case "xhttp":
		if dto.Transport.Path != "" {
			q.Set("path", dto.Transport.Path)
		}
		if dto.Transport.Host != "" {
			q.Set("host", dto.Transport.Host)
		}
		if dto.Transport.Mode != "" {
			q.Set("mode", dto.Transport.Mode)
		}
		// 进阶参数：链接通道只能通过 extra=<xray SplitHTTPConfig JSON> 承载
		// （mihomo 的转换器解析它并翻译成 xhttp-opts；YAML 导出走另一条路径）。
		if extra := xhttpExtraJSON(dto.Transport); extra != "" {
			q.Set("extra", extra)
		}
	case "ws":
		if dto.Transport.Path != "" {
			q.Set("path", dto.Transport.Path)
		}
		if dto.Transport.Host != "" {
			q.Set("host", dto.Transport.Host)
		}
	case "grpc":
		if dto.Transport.Opts != nil && dto.Transport.Opts["serviceName"] != "" {
			q.Set("serviceName", dto.Transport.Opts["serviceName"])
		}
	}

	frag := url.QueryEscape(dto.Name)
	return fmt.Sprintf("vless://%s@%s:%d?%s#%s", dto.Auth.UUID, dto.ServerHost, dto.ServerPort, q.Encode(), frag), nil
}

// RenderOutbound 将中性 ProxyNodeDTO 渲染为 Xray 客户端出站结构 map。
func (VLESSPlugin) RenderOutbound(dto *contracts.ProxyNodeDTO) (map[string]any, error) {
	if dto == nil || dto.Auth == nil {
		return nil, fmt.Errorf("DTO 不能为空")
	}
	encryption := dto.Auth.Encryption
	if encryption == "" {
		encryption = "none"
	}
	user := map[string]any{
		"id":         dto.Auth.UUID,
		"encryption": encryption,
	}
	if dto.Auth.Flow != "" {
		user["flow"] = dto.Auth.Flow
	}
	item := map[string]any{
		"protocol": "vless",
		"settings": map[string]any{
			"vnext": []any{map[string]any{
				"address": dto.ServerHost,
				"port":    dto.ServerPort,
				"users":   []any{user},
			}},
		},
	}

	net := "tcp"
	if dto.Transport != nil && dto.Transport.Network != "" {
		net = dto.Transport.Network
	}
	sec := "none"
	if dto.Security != nil && dto.Security.Type != "" {
		sec = dto.Security.Type
	}
	ss := map[string]any{
		"network":  net,
		"security": sec,
	}

	switch net {
	case "xhttp":
		ss["xhttpSettings"] = xhttpOutboundSettings(dto.Transport)
	case "ws":
		path := "/"
		if dto.Transport != nil && dto.Transport.Path != "" {
			path = dto.Transport.Path
		}
		ws := map[string]any{"path": path}
		if dto.Transport != nil && dto.Transport.Host != "" {
			ws["host"] = dto.Transport.Host
		}
		ss["wsSettings"] = ws
	case "grpc":
		svc := "grpc"
		if dto.Transport != nil && dto.Transport.Opts != nil && dto.Transport.Opts["serviceName"] != "" {
			svc = dto.Transport.Opts["serviceName"]
		}
		ss["grpcSettings"] = map[string]any{"serviceName": svc}
	}

	switch sec {
	case "reality":
		if dto.Security != nil && dto.Security.Reality != nil {
			fp := dto.Security.Fingerprint
			if fp == "" {
				fp = "chrome"
			}
			ss["realitySettings"] = map[string]any{
				"serverName":  dto.Security.SNI,
				"password":    dto.Security.Reality.PublicKey,
				"shortId":     dto.Security.Reality.ShortID,
				"fingerprint": fp,
				"spiderX":     "/",
			}
		}
	case "tls":
		if dto.Security != nil {
			tlsSettings := map[string]any{"serverName": dto.Security.SNI}
			if len(dto.Security.ALPN) > 0 {
				tlsSettings["alpn"] = dto.Security.ALPN
			}
			if dto.Security.Fingerprint != "" {
				tlsSettings["fingerprint"] = dto.Security.Fingerprint
			}
			if dto.Auth.Extra != nil {
				if pin, ok := dto.Auth.Extra["CertPin"].(string); ok && pin != "" {
					tlsSettings["pinnedPeerCertSha256"] = pin
				}
			}
			if dto.Security.PinnedPeerCertSha256 != "" {
				tlsSettings["pinnedPeerCertSha256"] = dto.Security.PinnedPeerCertSha256
			}
			if dto.Security.DisableSystemRoot {
				tlsSettings["disableSystemRoot"] = true
			}
			if dto.Security.VerifyPeerCertByName != "" {
				tlsSettings["verifyPeerCertByName"] = dto.Security.VerifyPeerCertByName
			}
			if dto.Security.ECH != nil && dto.Security.ECH.Enabled {
				if echCfg := strings.TrimSpace(dto.Security.ECH.Config); echCfg != "" {
					tlsSettings["echConfigList"] = echCfg
				}
			}
			if dto.Security.CACertFile != "" || dto.Security.CACert != "" {
				var certEntry map[string]any
				if dto.Security.CACertFile != "" {
					certEntry = map[string]any{"certificateFile": dto.Security.CACertFile, "usage": "verify"}
				} else {
					certEntry = map[string]any{"certificate": strings.Split(dto.Security.CACert, "\n"), "usage": "verify"}
				}
				tlsSettings["certificates"] = []any{certEntry}
			}
			ss["tlsSettings"] = tlsSettings
		}
	}

	item["streamSettings"] = ss
	return item, nil
}

// xhttpServerOnlyKeys 是 xhttpSettings 里只被服务端 hub 消费的键（见 fields_vless.go 的
// RoleServerOnly 声明与 xray transport/internet/splithttp/hub.go）。机间出站是客户端角色，
// 这些键必须剥离：带上它们不会让链路变通，只会把服务端调参混进客户端配置。
var xhttpServerOnlyKeys = map[string]struct{}{
	"noSSEHeader":          {},
	"scMaxBufferedPosts":   {},
	"scStreamUpServerSecs": {},
	"serverMaxHeaderBytes": {},
}

// xhttpObjectKeys 在 DTO.Opts 里以 JSON 字符串存储、xray 侧却是结构体的键，必须还原成对象。
// 其余键保持字符串：Int32Range 接受 "a-b" 字符串，而把纯数字串还原成数字会破坏
// sessionIDTable 这类字符表（"0123456789" 会被当成数字）。
var xhttpObjectKeys = map[string]struct{}{
	"headers":          {},
	"xmux":             {},
	"downloadSettings": {},
}

// xhttpBoolKeys 在 DTO.Opts 里以 "true"/"false" 字符串存储、xray 侧是 bool 的键。
var xhttpBoolKeys = map[string]struct{}{
	"xPaddingObfsMode": {},
	"noGRPCHeader":     {},
}

// NormalizeXHTTPClientOpts 对合并后的 XHTTP 客户端进阶参数做统一归一化，
// 供机间出站（xhttpOutboundSettings）、vless:// extra=（xhttpExtraJSON）以及
// mihomo YAML（renderXHTTPOpts）三处共用，避免客户端因缺省值不一致断联：
//   - xPaddingObfsMode=true：按 Xray Build() 语义补齐全部 6 项（bytes/key/header/placement/method）；
//   - xPaddingObfsMode=false：剥离无效的 obfs 4 项（保留单独设置的 xPaddingBytes）；
//   - sessionIDPlacement / seqPlacement 非 path 且缺键名时补齐 Xray 默认键名，为 path 时剥离多余键名；
//   - sessionIDTable 为空时剥离无效的 sessionIDLength。
func NormalizeXHTTPClientOpts(merged map[string]any) {
	if len(merged) == 0 {
		return
	}
	strVal := func(k string) string {
		v, ok := merged[k]
		if !ok || v == nil {
			return ""
		}
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	boolVal := func(k string) bool {
		v, ok := merged[k]
		if !ok || v == nil {
			return false
		}
		switch b := v.(type) {
		case bool:
			return b
		case string:
			parsed, err := strconv.ParseBool(strings.TrimSpace(b))
			return err == nil && parsed
		default:
			return false
		}
	}

	// 1. Padding 归一化
	if boolVal("xPaddingObfsMode") {
		merged["xPaddingObfsMode"] = true
		if strVal("xPaddingBytes") == "" {
			merged["xPaddingBytes"] = "100-1000"
		}
		if strVal("xPaddingKey") == "" {
			merged["xPaddingKey"] = "x_padding"
		}
		if strVal("xPaddingHeader") == "" {
			merged["xPaddingHeader"] = "X-Padding"
		}
		if strVal("xPaddingPlacement") == "" {
			merged["xPaddingPlacement"] = "queryInHeader"
		}
		if strVal("xPaddingMethod") == "" {
			merged["xPaddingMethod"] = "repeat-x"
		}
	} else {
		delete(merged, "xPaddingObfsMode")
		delete(merged, "xPaddingKey")
		delete(merged, "xPaddingHeader")
		delete(merged, "xPaddingPlacement")
		delete(merged, "xPaddingMethod")
	}

	// 2. 会话 ID 位置与键名归一化
	switch sp := strVal("sessionIDPlacement"); sp {
	case "", "path":
		delete(merged, "sessionIDKey")
	case "header":
		if strVal("sessionIDKey") == "" {
			merged["sessionIDKey"] = "X-Session"
		}
	case "query", "cookie":
		if strVal("sessionIDKey") == "" {
			merged["sessionIDKey"] = "x_session"
		}
	}
	if strVal("sessionIDTable") == "" {
		delete(merged, "sessionIDLength")
	}

	// 3. 序列号位置与键名归一化
	switch qp := strVal("seqPlacement"); qp {
	case "", "path":
		delete(merged, "seqKey")
	case "header":
		if strVal("seqKey") == "" {
			merged["seqKey"] = "X-Seq"
		}
	case "query", "cookie":
		if strVal("seqKey") == "" {
			merged["seqKey"] = "x_seq"
		}
	}
}

// xhttpOutboundSettings 把中性 DTO 的 xhttp 传输投影成 xray 客户端 xhttpSettings。
//
// 服务端的会话/填充/复用参数与客户端必须逐项一致：落地入站要求 sessionIDPlacement=header
// 而客户端不带，握手就会失败（实测表现为 GET/POST 全 502）。因此这里只剥服务端专属键，
// 其余进阶参数（xPadding*/sessionID*/seq*/uplink*/scMaxEachPostBytes/xmux/headers/
// downloadSettings/extra）全部原样投影——与订阅侧 mihomo 翻译同源。
func xhttpOutboundSettings(t *contracts.TransportOptions) map[string]any {
	xh := map[string]any{"mode": "auto", "path": "/"}
	if t == nil {
		return xh
	}
	if t.Mode != "" {
		xh["mode"] = t.Mode
	}
	if t.Path != "" {
		xh["path"] = t.Path
	}
	if t.Host != "" {
		xh["host"] = t.Host
	}
	if len(t.Opts) == 0 {
		return xh
	}

	// extra 是 xray 的第二套入口（xhttpSettings.extra 会被解到同一个结构体）：
	// xray Build() 在 extra 存在时整体替换 cfg，只把外层 host/path/mode 回填进去，
	// 因此 extra 内的同键优先于顶层。这里必须同序——反了的话节点按 extra 跑、
	// 机间出站按顶层跑，两端会话/填充参数会不一致。
	merged := make(map[string]any, len(t.Opts))
	for k, v := range t.Opts {
		if k != "extra" {
			merged[k] = v
		}
	}
	if raw := t.Opts["extra"]; strings.TrimSpace(raw) != "" {
		var extra map[string]any
		if err := json.Unmarshal([]byte(raw), &extra); err == nil {
			for k, v := range extra {
				switch k {
				case "host", "path", "mode":
					continue // 外层始终生效，extra 内这三个键被 xray 覆盖
				}
				merged[k] = v
			}
		}
	}

	NormalizeXHTTPClientOpts(merged)

	for k, v := range merged {
		if _, serverOnly := xhttpServerOnlyKeys[k]; serverOnly {
			continue
		}
		if _, isBool := xhttpBoolKeys[k]; isBool {
			if b, err := strconv.ParseBool(strings.TrimSpace(fmt.Sprint(v))); err == nil {
				xh[k] = b
			}
			continue
		}
		if _, isObject := xhttpObjectKeys[k]; isObject {
			if obj := xhttpObjectValue(v); len(obj) > 0 {
				xh[k] = obj
			}
			continue
		}
		if s, ok := xhttpScalarValue(v); ok {
			xh[k] = s
		}
	}
	return xh
}

// xhttpObjectValue 把 Opts 里的 JSON 字符串或原始 map 还原成对象；空对象/非法值返回 nil。
func xhttpObjectValue(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case string:
		s := strings.TrimSpace(t)
		if s == "" || s == "{}" || s == "null" {
			return nil
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(s), &parsed); err != nil {
			return nil
		}
		return parsed
	default:
		return nil
	}
}

// xhttpScalarValue 把 Opts 值转成字符串；数值按整数输出（避免 1e+06 这类形态）。
func xhttpScalarValue(v any) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "", false
	case string:
		if strings.TrimSpace(t) == "" {
			return "", false
		}
		return t, true
	case bool:
		return strconv.FormatBool(t), true
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10), true
		}
		return strconv.FormatFloat(t, 'f', -1, 64), true
	default:
		b, err := json.Marshal(v)
		if err != nil || string(b) == "null" {
			return "", false
		}
		return string(b), true
	}
}

// xhttpExtraJSON 把 DTO 里的 xhttp 进阶参数还原成 xray SplitHTTPConfig 形态的 JSON，
// 供订阅链接的 extra= 参数使用（mihomo 的链接转换器会读它并翻译成 xhttp-opts）。
// host/path/mode 由 query 单独承载，不重复写入；数值型字段还原为数字。
func xhttpExtraJSON(t *contracts.TransportOptions) string {
	if t == nil || len(t.Opts) == 0 {
		return ""
	}
	merged := make(map[string]any, len(t.Opts))
	for k, raw := range t.Opts {
		if k == "extra" {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			merged[k] = v
		} else {
			merged[k] = raw
		}
	}
	// 与 xray Build() 同序：extra 覆盖顶层同键（host/path/mode 随后统一删除）。
	if raw := t.Opts["extra"]; raw != "" {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			for k, v := range m {
				merged[k] = v
			}
		}
	}
	delete(merged, "host")
	delete(merged, "path")
	delete(merged, "mode")
	NormalizeXHTTPClientOpts(merged)
	if len(merged) == 0 {
		return ""
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return ""
	}
	return string(b)
}
