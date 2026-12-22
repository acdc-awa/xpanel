// Package xray 负责从「服务器 + 入站 + 用户」生成 Xray 配置。
// 支持协议：VLESS（tcp+reality+vision / tcp+tls+fallbacks / xhttp+reality / xhttp+tls）；其他协议后续扩展。
package xray

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel-node/pkg/tlscert"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/protocols"
	"github.com/acdc-awa/xpanel/internal/models"
)

// UserEmailFor 用户在指定入站的 Xray 统计键 email：u<uid>.i<iid>@panel.local（UUID 不变，
// 仅是统计键）。xray 用户级计数器（user>>>email）与在线地图均无入站维度，这里把入站
// 维度直接注入统计键，流量回收即可精确归账 (用户, 入站) 并按该入站倍率计费（2026-09-06）。
// 约束与保障：
//   - xray 仅要求 email 在单个入站内唯一（vless validator 按 ToLower 建键，跨入站可重复），
//     同一用户多入站多键、不同用户不同键天然满足；
//   - 全小写数字格式，不受 xray 大小写折叠影响（旧方案注入真实邮箱时会被 ToLower，
//     回收端大小写敏感查库导致静默丢流量）；
//   - 不含 ">"（counter 名裸拼接 user>>>email>>>traffic>>>uplink，email 不得含分隔符）。
//
// 撞名豁免：若用户注册了形如 u1.i2@panel.local 的真实邮箱，其流量会按键解析归到
// 用户 1——与旧 fallback 格式 user-<id>@panel.local 同类既有怪癖，解析优先于查库。
func UserEmailFor(u *models.User, inboundID uint64) string {
	return fmt.Sprintf("u%d.i%d@panel.local", u.ID, inboundID)
}

var (
	userEmailForRe     = regexp.MustCompile(`^u(\d+)\.i(\d+)@panel\.local$`)
	userEmailLegacyRe  = regexp.MustCompile(`^user-(\d+)@panel\.local$`)
	relayEmailRe       = regexp.MustCompile(`^relay\.in_(\d+)\.out_(\d+)@panel\.local$`)
	relayEmailLegacyRe = regexp.MustCompile(`^relay\.out_(\d+)@panel\.local$`)
)

// ParseRelayEmail 反解 RelayEmail 格式 → (inboundID, outboundID, ok)。
func ParseRelayEmail(email string) (inboundID, outboundID uint64, ok bool) {
	e := strings.ToLower(email)
	if m := relayEmailRe.FindStringSubmatch(e); m != nil {
		iid, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		oid, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		return iid, oid, true
	}
	if m := relayEmailLegacyRe.FindStringSubmatch(e); m != nil {
		oid, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		return 0, oid, true
	}
	return 0, 0, false
}

// ParseUserEmailFor 反解 UserEmailFor 格式 → (用户ID, 入站ID)；非该格式返回 false。
// 先小写化：xray validator 按 ToLower 建键，防手改配置注入大写后对不上。
func ParseUserEmailFor(email string) (userID, inboundID uint64, ok bool) {
	uid, iid, ok := ParseUserEmailAny(email)
	if !ok || iid == 0 {
		return 0, 0, false
	}
	return uid, iid, true
}

// ParseUserEmailAny 兼容解析面板生成的用户统计键：新格式 u<uid>.i<iid>@panel.local →
// (uid, iid, true)；旧格式 user-<uid>@panel.local → (uid, 0, true)——存量节点在配置
// 重生成前仍按旧键上报，回收端必须继续认得。其余（真实邮箱/relay/自定义/数字溢出）→ false。
func ParseUserEmailAny(email string) (userID, inboundID uint64, ok bool) {
	e := strings.ToLower(email)
	if m := userEmailForRe.FindStringSubmatch(e); m != nil {
		uid, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		iid, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		return uid, iid, true
	}
	if m := userEmailLegacyRe.FindStringSubmatch(e); m != nil {
		uid, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		return uid, 0, true
	}
	return 0, 0, false
}

// CountDistinctOnlineUsers 按去重用户口径统计在线快照人数：面板用户按统计键反解去重
// （按入站区分统计键后，同一商业用户若跨入站/双协议连接，只计一人）；
// relay 内部账户与自定义 email 各计一。
func CountDistinctOnlineUsers(users []protocol.OnlineUserIPs) int {
	if len(users) == 0 {
		return 0
	}
	seenUsers := make(map[uint64]struct{}, len(users))
	n := 0
	for _, u := range users {
		if uid, _, ok := ParseUserEmailAny(u.Email); ok {
			if _, dup := seenUsers[uid]; !dup {
				seenUsers[uid] = struct{}{}
				n++
			}
		} else {
			n++
		}
	}
	return n
}

// RelayEmail relay 入站在 Xray 中的 email（不入用户体系，仅 stats 标识）。
func RelayEmail(tag string) string {
	return fmt.Sprintf("relay-%s@panel.local", tag)
}

// certDomainFor 返回入站绑定证书的域名（ctx 为 nil / 未绑定 / 域名非法时返回 false）。
func certDomainFor(inb *models.Inbound, ctx *GenerateContext) (string, bool) {
	if inb.CertID == nil || ctx == nil || ctx.CertDomains == nil {
		return "", false
	}
	domain, ok := ctx.CertDomains[*inb.CertID]
	if !ok || domain == "" || strings.ContainsAny(domain, "/\\") || domain == "." || domain == ".." {
		return "", false
	}
	return domain, true
}

// certFilePath 托管证书固定路径（与 agent push_cert 落盘一致，通配符经 CertDirName 映射）。
func certFilePath(domain, file string) string {
	return "/etc/xray/certs/" + tlscert.CertDirName(domain) + "/" + file
}

// ValidateInbound 校验入站 JSON 基本有效性，并对 xmux 做语义预检。
func ValidateInbound(settingsJSON, streamSettings, sniffing string) error {
	if settingsJSON != "" {
		var v any
		if err := json.Unmarshal([]byte(settingsJSON), &v); err != nil {
			return fmt.Errorf("settings JSON 无效: %w", err)
		}
	}
	if streamSettings != "" {
		var v any
		if err := json.Unmarshal([]byte(streamSettings), &v); err != nil {
			return fmt.Errorf("streamSettings JSON 无效: %w", err)
		}
	}
	if sniffing != "" {
		var v any
		if err := json.Unmarshal([]byte(sniffing), &v); err != nil {
			return fmt.Errorf("sniffing JSON 无效: %w", err)
		}
	}
	// REALITY 密钥格式预检（非法 base64/长度推送到 agent 端 -test 才暴露）
	if err := validateXHTTPXmux(streamSettings); err != nil {
		return err
	}
	return ValidateRealityStream(streamSettings)
}

// ValidateOutbound 校验出站 settings/streamSettings JSON 有效性，
// 并对旧嵌套 vnext/servers、REALITY 密钥与 xmux 做语义预检（01 号文档 §4 第 6 项）。
func ValidateOutbound(settingsJSON, streamSettings string) error {
	for _, s := range []string{settingsJSON, streamSettings} {
		if s == "" {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return fmt.Errorf("出站 JSON 无效: %w", err)
		}
	}
	if settingsJSON != "" {
		var m map[string]any
		if err := json.Unmarshal([]byte(settingsJSON), &m); err == nil {
			if err := rejectLegacyOutboundNested(m); err != nil {
				return err
			}
		}
	}
	if err := validateXHTTPXmux(streamSettings); err != nil {
		return err
	}
	return ValidateRealityStream(streamSettings)
}

// ValidateOutboundJSON 校验原生完整 Outbound JSON 是否包含已废除的嵌套 vnext / servers 写法。
func ValidateOutboundJSON(outboundJSON string) error {
	if strings.TrimSpace(outboundJSON) == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(outboundJSON), &m); err != nil {
		return fmt.Errorf("Outbound JSON 格式非法: %w", err)
	}
	if err := rejectLegacyOutboundNested(m); err != nil {
		return err
	}
	if ss, ok := m["streamSettings"]; ok {
		if raw, err := json.Marshal(ss); err == nil {
			if err := validateXHTTPXmux(string(raw)); err != nil {
				return err
			}
			if err := ValidateRealityStream(string(raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

// rejectLegacyOutboundNested 拦截 Xray v26.12.22（#7505 / #7599）已移除的
// settings.vnext[] / settings.servers[] 嵌套写法，提前在保存期给出清晰中文提示。
func rejectLegacyOutboundNested(m map[string]any) error {
	if m == nil {
		return nil
	}
	check := func(obj map[string]any) error {
		if _, has := obj["vnext"]; has {
			return fmt.Errorf("Xray v26.12.22 已废除出站 settings.vnext 嵌套写法，请改用扁平 settings（直接写 address、port、id 等字段）")
		}
		if _, has := obj["servers"]; has {
			return fmt.Errorf("Xray v26.12.22 已废除出站 settings.servers 嵌套写法，请改用扁平 settings（直接写 address、port 等字段）")
		}
		return nil
	}
	if err := check(m); err != nil {
		return err
	}
	if settings, ok := m["settings"].(map[string]any); ok {
		return check(settings)
	}
	return nil
}

// ValidateUDSInboundStream 校验 UDS 入站与安全层/ALPN 的组合约束。
// UDS 仅支持面向流（SOCK_STREAM）的本机传输，不支持基于 UDP/QUIC 的 HTTP/3 服务端监听；
// 若 UDS 入站开启 TLS 且 ALPN 仅含 h3，保存期拦截并提示由前置反代终结 TLS。
func ValidateUDSInboundStream(listen, streamSettings string) error {
	if !models.IsUDSListen(listen) || strings.TrimSpace(streamSettings) == "" {
		return nil
	}
	var s struct {
		Security string `json:"security"`
		TLS      *struct {
			ALPN []string `json:"alpn"`
		} `json:"tlsSettings"`
	}
	if err := json.Unmarshal([]byte(streamSettings), &s); err != nil {
		return nil // JSON 语法错误交由 ValidateInbound 统一报错
	}
	if strings.EqualFold(strings.TrimSpace(s.Security), "tls") && s.TLS != nil && len(s.TLS.ALPN) > 0 {
		onlyH3 := true
		hasAny := false
		for _, a := range s.TLS.ALPN {
			v := strings.ToLower(strings.TrimSpace(a))
			if v == "" {
				continue
			}
			hasAny = true
			if v != "h3" {
				onlyH3 = false
				break
			}
		}
		if hasAny && onlyH3 {
			return fmt.Errorf("Unix Domain Socket 仅支持流式传输，服务端不能将 ALPN 仅设为 h3（QUIC）；如需 HTTP/3 请将入站设为明文（none）由前置反代终结 TLS 并在接入点配置 alpn=h3")
		}
	}
	return nil
}

// ValidateTLSCertSource 保存期校验：TLS 入站必须有可用的服务端证书来源。
// 来源二选一：绑定面板托管证书（certID），或 certificates 里成对的证书/私钥。
// 否则节点加载配置时直接失败（xray -test 不校验这一点，只有真正握手才暴露）。
// Hysteria 2 无论 streamSettings 是否为空都强制 TLS（协议插件会补 security=tls），因此单独判定。
func ValidateTLSCertSource(streamSettings string, certID *uint64, protocol string) error {
	if certID != nil && *certID != 0 {
		return nil
	}
	isTLS := protocol == models.ProtocolHysteria
	if strings.TrimSpace(streamSettings) == "" {
		if !isTLS {
			return nil
		}
	} else {
		var s struct {
			Security string `json:"security"`
			TLS      *struct {
				Certificates []struct {
					Usage           string   `json:"usage"`
					CertificateFile string   `json:"certificateFile"`
					KeyFile         string   `json:"keyFile"`
					Certificate     []string `json:"certificate"`
					Key             []string `json:"key"`
				} `json:"certificates"`
			} `json:"tlsSettings"`
		}
		if err := json.Unmarshal([]byte(streamSettings), &s); err != nil {
			return fmt.Errorf("streamSettings JSON 无效: %w", err)
		}
		if s.Security != "tls" {
			return nil
		}
		if s.TLS != nil {
			for _, c := range s.TLS.Certificates {
				if c.Usage == "verify" {
					continue // 纯客户端语义，服务端忽略
				}
				if c.CertificateFile != "" && c.KeyFile != "" {
					return nil
				}
				if len(c.Certificate) > 0 && len(c.Key) > 0 {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("TLS 入站必须绑定托管证书，或填写成对的证书/私钥文件路径")
}

// ValidateRealityStream 校验 streamSettings 中 REALITY 密钥格式：x25519 密钥须为
// base64 RawURL 解码 32 字节（xray x25519 输出格式）。非法直接报错，避免配置
// 推送到 agent 端 -test 才暴露（01 号文档 §4 第 6 项）。
func ValidateRealityStream(streamSettings string) error {
	if streamSettings == "" {
		return nil
	}
	var s struct {
		Security string `json:"security"`
		Reality  *struct {
			PrivateKey string `json:"privateKey"`
			PublicKey  string `json:"publicKey"` // 兼容旧名
			Password   string `json:"password"`  // 标准名（出站）
		} `json:"realitySettings"`
	}
	if err := json.Unmarshal([]byte(streamSettings), &s); err != nil {
		return fmt.Errorf("streamSettings JSON 无效: %w", err)
	}
	if s.Security != "reality" || s.Reality == nil {
		return nil
	}
	if s.Reality.PrivateKey != "" {
		if err := checkX25519Key(s.Reality.PrivateKey); err != nil {
			return fmt.Errorf("REALITY privateKey 非法: %w", err)
		}
	}
	pk := s.Reality.Password
	if pk == "" {
		pk = s.Reality.PublicKey
	}
	if pk != "" {
		if err := checkX25519Key(pk); err != nil {
			return fmt.Errorf("REALITY 公钥(password/publicKey) 非法: %w", err)
		}
	}
	return nil
}

// checkX25519Key x25519 密钥格式：base64 RawURL 解码后须为 32 字节（xray x25519 输出格式）。
func checkX25519Key(k string) error {
	dec, err := base64.RawURLEncoding.DecodeString(k)
	if err != nil {
		return fmt.Errorf("base64 解码失败: %w", err)
	}
	if len(dec) != 32 {
		return fmt.Errorf("解码后 %d 字节，须为 32 字节", len(dec))
	}
	return nil
}

// ParseStringList 解析 JSON 数组字符串或逗号/换行/分号分隔字符串。
func ParseStringList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		var arr []string
		if err := json.Unmarshal([]byte(s), &arr); err == nil {
			return arr
		}
	}
	lines := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	})
	var res []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			res = append(res, l)
		}
	}
	return res
}

// RefTarget / GenerateContext 已上提为契约类型（Stage 4），此处保留别名以兼容既有代码与测试。
type RefTarget = contracts.RefTarget

// GenerateContext 拓扑化上下文（Phase T）：跨服务器引用与证书映射，由调用方从 DB 组装。
// 传 nil 时行为与旧版完全一致（无 InboundRef / CertID 注入）。
type GenerateContext = contracts.TopologyContext

// Generate 生成完整 Xray 配置（模板驱动：不可变段来自模板，动态段由代码填空）。
// usersByTag 为「入站 tag → 已按权限组过滤的用户列表」（服务层 GetValidUsers 计算结果，
// 与热更新 SyncUsers 同一数据源；12 号文档：订阅/热更新/配置生成消费同一组计算结果）。
// defaultOutboundTag 为空时使用 outbounds 第一个；routingDomainStrategy 为空时使用模板默认值。
// defaultOutboundTag 只决定 outbounds[0]（Xray 路由未命中时的兜底出口），不携带解析策略：
// freedom 出站的 settings.domainStrategy 一律取自该出站在库内的自有配置（唯一入口 = 出站编辑器）。
// 2026-08-14 方向①/批2：UserInbound 冻结删除，per-user 覆盖不再存在（仅入站级 Flow 三态）。
func Generate(inbounds []models.Inbound, outbounds []models.ServerOutbound, routingRules []models.ServerRoutingRule, usersByTag map[string][]protocol.User, ctx *GenerateContext, defaultOutboundTag string, routingDomainStrategy string) ([]byte, error) {
	cfg := LoadTemplate()

	// 旧数据/测试夹具可能无 Type（DB 默认 user）——归一化避免"未知类型"
	for i := range inbounds {
		if inbounds[i].Type == "" {
			inbounds[i].Type = models.InboundTypeUser
		}
	}

	// 预检：InboundRef 出站或其引用的落地入站必须持有认证凭据
	for _, ob := range outbounds {
		if !ob.Enabled {
			continue
		}
		if ob.SendProxyProtocol && ob.InboundRef == nil {
			return nil, fmt.Errorf("出站 %s 开启了 PROXY Protocol，但未引用落地入站", ob.Tag)
		}
		if ob.InboundRef == nil {
			continue
		}
		// 出站级 PROXY Protocol 只对「TCP 引用型出站」成立：自定义 JSON 会覆盖用户手写的
		// sockopt，Hysteria 2 走 QUIC/UDP 根本没有 PP 头可加。两者都 fail-closed，
		// 否则开关看着是开的、实际发不出去，落地按 REQUIRE 解析时整条链路必然断。
		if ob.SendProxyProtocol {
			if strings.TrimSpace(ob.OutboundJSON) != "" {
				return nil, fmt.Errorf("出站 %s 是自定义 JSON，不支持 PROXY Protocol 开关（会覆盖手写 sockopt）", ob.Tag)
			}
			if target, ok := ctxTarget(ctx, *ob.InboundRef); ok && target.Inbound.Protocol != "vless" {
				return nil, fmt.Errorf("出站 %s 的落地入站 %s 协议为 %s，PROXY Protocol 仅支持 VLESS（TCP）",
					ob.Tag, target.Inbound.Tag, models.ProtocolDisplayName(target.Inbound.Protocol))
			}
		}
		// 只有协议型出站才需要凭据校验。freedom / blackhole 是本机出口（四层直通派生的
		// redirect 出站也带 InboundRef 以便跟随落地地址），不带任何认证字段——把它算进来会让
		// 「直通 → 普通 VLESS 落地（无内部账号）」这种合法组合直接生成失败。
		if ob.Protocol == "freedom" || ob.Protocol == "blackhole" {
			continue
		}
		target, ok := ctxTarget(ctx, *ob.InboundRef)
		if !ok {
			return nil, fmt.Errorf("出站 %s 引用的入站 %d 不存在", ob.Tag, *ob.InboundRef)
		}
		if (target.Inbound.Protocol == "vless" || target.Inbound.Protocol == "hysteria") &&
			target.Inbound.InternalUUID == "" && ob.InternalUUID == "" {
			return nil, fmt.Errorf("出站 %s 引用的落地入站 %s 未完成内部账户 setup（InternalUUID 为空）", ob.Tag, target.Inbound.Tag)
		}
	}

	// 1. 入站：全部启用的入站（四层直通只注入监听，派生出站与转发规则是库内真行，见 C2）
	inboundList := []any{}
	for _, inb := range inbounds {
		if !inb.Enabled {
			continue
		}
		if inb.Type == models.InboundTypeTunnel ||
			(inb.Type == models.InboundTypeChannel && inb.Protocol == models.ProtocolTunnel) ||
			(inb.Type == models.InboundTypeForward && inb.Protocol == models.ProtocolTunnel) {
			// C2（2026-09-28）：直通的派生 freedom 出站（`out-<tag>`）与转发规则已落库为真行
			// （owner_inbound_id = 该入站），本函数不再现场派生——出站随 Outbounds 参数、规则随
			// RoutingRules 参数进来，顺序由 Priority 决定（见 mergeRoutingRules）。
			item, err := buildTunnelInbound(&inb, contracts.DecodeInbound(&inb), ctx)
			if err != nil {
				return nil, fmt.Errorf("生成直通管道 %s 失败: %w", inb.Tag, err)
			}
			if item == nil {
				// 未连线或目标缺失，作为草稿跳过注入 Xray
				continue
			}
			inboundList = append(inboundList, item)
			continue
		}
		item, err := buildInbound(&inb, usersByTag, ctx)
		if err != nil {
			return nil, fmt.Errorf("生成入站 %s 失败: %w", inb.Tag, err)
		}
		if item == nil {
			// 协议插件判定为不可生成（如无有效认证账号），物理跳过注入 Xray
			continue
		}
		inboundList = append(inboundList, item)
	}
	// api 入站：内部 gRPC 通信（tunnel 是 dokodemo-door 的别名，二者加载同一配置）
	inboundList = append(inboundList, map[string]any{
		"tag": "api", "listen": "127.0.0.1", "port": 10085,
		"protocol": "tunnel", "settings": map[string]any{"address": "127.0.0.1"},
	})
	cfg["inbounds"] = inboundList

	// 2. 出站：模板基础出站 + 节点自定义出站（含直通落库的 out-<tag>）叠加，然后按默认出口排序
	obs, err := mergeOutbounds(cfg["outbounds"], outbounds, ctx, defaultOutboundTag)
	if err != nil {
		return nil, err
	}
	cfg["outbounds"] = obs

	// 3. 路由规则：保留模板 routing 顶层字段 + api 保护规则 + 节点规则叠加（含直通落库的转发规则）
	routing := map[string]any{}
	if tmplRouting, ok := cfg["routing"].(map[string]any); ok {
		for k, v := range tmplRouting {
			routing[k] = v
		}
	}
	routing["rules"] = mergeRoutingRules(routingRules)
	if routingDomainStrategy != "" {
		routing["domainStrategy"] = routingDomainStrategy
	}
	cfg["routing"] = routing

	// 4. 规则库热重载：顶层 geodata.cron 让 xray 按周期重读磁盘上的 geoip.dat/geosite.dat。
	// assets 留空表示只重读本地文件（不联网）；这样 agent 的规则库更新落盘后无需重启内核。
	// 模板若已显式给出 geodata（自定义 cron/assets），以模板为准。
	if _, exists := cfg["geodata"]; !exists {
		cfg["geodata"] = map[string]any{"cron": "0 5 * * *"}
	}

	return json.MarshalIndent(cfg, "", "  ")
}

// mergeOutbounds 合并模板出站与节点自定义出站。模板提供基础（direct/blocked/api），
// 节点 ServerOutbound 叠加在模板之上。同 tag 时节点覆盖模板（允许管理员自定义基础策略）。
// InboundRef 出站忽略手填 settings/streamSettings，扁平出站结构由生成器按目标入站自动构造。
// defaultTag 非空时将该标签的出站移至数组首位（xray 将数组首个出站作为路由默认出口）。
func mergeOutbounds(tmpl any, outs []models.ServerOutbound, ctx *GenerateContext, defaultTag string) ([]any, error) {
	seen := make(map[string]int) // tag → index in list
	list := make([]any, 0)
	if arr, ok := tmpl.([]any); ok {
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				if tag, _ := m["tag"].(string); tag != "" {
					seen[tag] = len(list)
				}
			}
			list = append(list, item)
		}
	}
	for _, ob := range outs {
		if !ob.Enabled {
			continue
		}
		if ob.InboundRef == nil && strings.TrimSpace(ob.SettingsJSON) == "" && strings.TrimSpace(ob.OutboundJSON) == "" &&
			ob.Protocol != "freedom" && ob.Protocol != "blackhole" {
			// 草稿未连线出站（等待管理员在拓扑画布/出站编辑器中选择目标入站）：
			// 安全跳过注入，避免 Xray 配置校验失败。
			continue
		}
		item := make(map[string]any)

		if strings.TrimSpace(ob.OutboundJSON) != "" {
			// 原生完整出站 JSON 优先模式
			var parsed map[string]any
			if err := json.Unmarshal([]byte(ob.OutboundJSON), &parsed); err == nil {
				item = parsed
			}
		} else if ob.InboundRef != nil && ctx != nil && ob.Protocol != "freedom" {
			// InboundRef 节点间出站：由对应目标协议插件统一投影全自动构造（支持 vless / hysteria / mixed 等）
			if target, ok := ctx.RefTargets[*ob.InboundRef]; ok {
				if err := buildRefOutbound(item, target, ob); err != nil {
					return nil, err
				}
			}
		} else if ob.InboundRef != nil && ctx != nil && ob.Protocol == "freedom" {
			// InboundRef freedom 出站（四层直通派生链路）：redirect 目标跟随落地入站，保留已配置的其它设置
			var parsed map[string]any
			if ob.SettingsJSON != "" {
				_ = json.Unmarshal([]byte(ob.SettingsJSON), &parsed)
			}
			if parsed == nil {
				parsed = make(map[string]any)
			}
			if target, ok := ctx.RefTargets[*ob.InboundRef]; ok {
				parsed["redirect"] = fmt.Sprintf("%s:%d", target.ServerHost, target.Inbound.Port)
			}
			item["settings"] = parsed
		} else if ob.SettingsJSON != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(ob.SettingsJSON), &parsed); err == nil {
				_, hasProto := parsed["protocol"]
				_, hasSettings := parsed["settings"]
				switch {
				case hasProto || hasSettings:
					// 完整出站配置（含 protocol / settings 键）：透传到顶层
					for k, v := range parsed {
						item[k] = v
					}
				default:
					// 裸 settings（如 {"address": ..., "port": ...}）：只进 settings，
					// 避免顶层 + settings 双写脏数据（01 号文档 §4 附注）
					item["settings"] = parsed
				}
			}
		}
		if ob.Tag != "" {
			item["tag"] = ob.Tag
		}
		if ob.Protocol != "" && item["protocol"] == nil {
			item["protocol"] = ob.Protocol
		}
		if ob.StreamSettingsJSON != "" {
			var stream map[string]any
			if err := json.Unmarshal([]byte(SanitizeOutboundStreamSettings(ob.StreamSettingsJSON)), &stream); err == nil {
				item["streamSettings"] = stream
			}
		}
		if ob.SendThrough != "" {
			item["sendThrough"] = ob.SendThrough
		}
		// 出站级 PROXY Protocol（xray v26.12.22 #7281）：直接挂载到出站自身的
		// streamSettings.finalmask.tcp，不再派生 pp-<tag> freedom 出站。
		if ob.SendProxyProtocol {
			if err := applyProxyProtocolFinalMask(item, ob); err != nil {
				return nil, err
			}
		}
		// blackhole 出站（xray v26.12.22 #7281 已合并进 freedom）在输出层转译为
		// freedom + 无条件 block firewall，保留面板内部 blackhole 业务语义同时零弃用告警。
		translateBlackholeOutbound(item)
		// vless 扁平出站兜底注入 encryption:"none"（xray 校验强制，见 01 号文档 §2.2）
		normalizeVlessOutbound(item)
		// freedom 出站面板开关（block_cn）拆分为 firewall，面板键不透传给 xray
		translateFreedomPanelKeys(item)
		// domainStrategy 落到官方位置（streamSettings.sockopt），不再使用已废弃的 settings 字段
		normalizeFreedomDomainStrategy(item)
		// 旧 freedom.settings.proxyProtocol 迁至 streamSettings.finalmask.tcp
		normalizeFreedomProxyProtocol(item)
		// 兼容旧键名 finalRules → firewall 与 blockDelay → delay
		normalizeFreedomFirewallDelay(item)
		tag, _ := item["tag"].(string)
		if tag != "" {
			if idx, exists := seen[tag]; exists {
				list[idx] = item // 覆盖模板中的同 tag 出站
				continue
			}
			seen[tag] = len(list)
		}
		list = append(list, item)
	}

	// 默认出口置顶：xray 路由未命中时使用 outbounds[0] 作为默认出口
	if defaultTag != "" {
		for i, item := range list {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["tag"].(string); t == defaultTag {
					// 移到首位
					copy(list[1:i+1], list[0:i])
					list[0] = item
					break
				}
			}
		}
	}

	return list, nil
}

// appendProxyProtocolTCPMask 向出站的 streamSettings.finalmask.tcp 追加 proxy-protocol mask（幂等，不重复追加）。
func appendProxyProtocolTCPMask(item map[string]any, version int) {
	if version != 1 && version != 2 {
		version = 2
	}
	ss, _ := item["streamSettings"].(map[string]any)
	if ss == nil {
		ss = make(map[string]any)
		item["streamSettings"] = ss
	}
	fm, _ := ss["finalmask"].(map[string]any)
	if fm == nil {
		fm = make(map[string]any)
		ss["finalmask"] = fm
	}
	tcpMasks, _ := fm["tcp"].([]any)
	for _, entry := range tcpMasks {
		if m, ok := entry.(map[string]any); ok {
			if typ, _ := m["type"].(string); strings.EqualFold(strings.TrimSpace(typ), "proxy-protocol") {
				return
			}
		}
	}
	fm["tcp"] = append(tcpMasks, map[string]any{
		"type":     "proxy-protocol",
		"settings": map[string]any{"version": version},
	})
}

// applyProxyProtocolFinalMask 为开启了开关的引用型出站直接注入 streamSettings.finalmask.tcp 的
// proxy-protocol v2。任何不满足前置条件的组合都报错（fail-closed），不静默降级：
// 开关开着却发不出 PP，落地按 REQUIRE 解析时整条链路必然断。
func applyProxyProtocolFinalMask(item map[string]any, ob models.ServerOutbound) error {
	tag, _ := item["tag"].(string)
	if tag == "" {
		return fmt.Errorf("出站 %d 缺少 tag，无法配置 PROXY Protocol", ob.ID)
	}
	if ob.InboundRef == nil || *ob.InboundRef == 0 {
		return fmt.Errorf("出站 %s 未引用落地入站，无法配置 PROXY Protocol", tag)
	}
	ss, _ := item["streamSettings"].(map[string]any)
	if ss != nil {
		if network, _ := ss["network"].(string); network != "" && network != "tcp" && network != "raw" {
			return fmt.Errorf("出站 %s 的传输层是 %s，PROXY Protocol 仅支持 TCP", tag, network)
		}
	}
	appendProxyProtocolTCPMask(item, 2)
	return nil
}

// ctxTarget 从 GenerateContext 取引用目标（nil ctx 安全）。
func ctxTarget(ctx *GenerateContext, id uint64) (RefTarget, bool) {
	if ctx == nil || ctx.RefTargets == nil {
		return RefTarget{}, false
	}
	t, ok := ctx.RefTargets[id]
	return t, ok
}

// buildRefOutbound 按目标入站自动构造中转出站：由目标入站协议插件的 Peer 角色投影决议端点 DTO，
// 再由 protocols.RenderOutbound 统一渲染为对应核心的出站结构。
func buildRefOutbound(item map[string]any, target RefTarget, ob models.ServerOutbound) error {
	inb := target.Inbound
	plugin := protocols.Find(inb.Protocol)
	if plugin == nil {
		return fmt.Errorf("出站 %s 引用的目标入站协议 %q 未注册协议插件", item["tag"], inb.Protocol)
	}

	dto, err := plugin.ProjectClient(&contracts.ClientProjectionInput{
		Role:          contracts.RolePeer,
		RefTarget:     &target,
		OutboundUUID:  ob.InternalUUID,
		TlsVerifyMode: ob.TlsVerifyMode,
	})
	if err != nil {
		return fmt.Errorf("出站 %s 投影目标入站 %s 失败: %w", item["tag"], inb.Tag, err)
	}

	rendered, err := protocols.RenderOutbound(dto)
	if err != nil {
		return fmt.Errorf("出站 %s 渲染中转出站失败: %w", item["tag"], err)
	}
	for k, v := range rendered {
		item[k] = v
	}
	return nil
}

// translateBlackholeOutbound 把面板内部的 blackhole 出站在 Xray 输出层转译为
// freedom + 无条件 block firewall（XTLS/Xray-core#7281），消除 v26.12.22 弃用警告。
// 必须显式写 delay:"0" 与 logLevel:"none"，否则 freedom 默认黑洞 30-90s 且刷 info 日志。
func translateBlackholeOutbound(item map[string]any) {
	proto, _ := item["protocol"].(string)
	if proto != "blackhole" {
		return
	}
	rule := map[string]any{
		"action":   "block",
		"delay":    "0",
		"logLevel": "none",
	}
	if settings, ok := item["settings"].(map[string]any); ok {
		if resp, ok := settings["response"].(map[string]any); ok {
			respType := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", resp["type"])))
			switch respType {
			case "http":
				rule["reply"] = map[string]any{"type": "http"}
			case "custom":
				reply := map[string]any{"type": "custom"}
				if data, ok := resp["customResponseData"].(string); ok && data != "" {
					reply["customResponseData"] = data
				}
				rule["reply"] = reply
			}
		}
	}
	item["protocol"] = "freedom"
	item["settings"] = map[string]any{
		"firewall": []any{rule},
	}
	delete(item, "streamSettings")
}

// normalizeVlessOutbound 对扁平 vless 出站的 settings 兜底注入
// encryption:"none"（缺该字段 xray -test 直接报错；入站相反，禁止 encryption）。
func normalizeVlessOutbound(item map[string]any) {
	proto, _ := item["protocol"].(string)
	if proto != "vless" {
		return
	}
	settings, _ := item["settings"].(map[string]any)
	if settings == nil {
		return
	}
	if _, has := settings["encryption"]; !has {
		settings["encryption"] = "none"
	}
}

// liftFreedomFinalRulesToFirewall 把存量/旧写法里的 settings.finalRules 归一为 settings.firewall。
func liftFreedomFinalRulesToFirewall(settings map[string]any) {
	if settings == nil {
		return
	}
	old, hasOld := settings["finalRules"]
	if !hasOld {
		return
	}
	delete(settings, "finalRules")
	if _, hasNew := settings["firewall"]; !hasNew {
		settings["firewall"] = old
	}
}

// translateFreedomPanelKeys 把 freedom 出站 settings 中的面板专用开关拆分为真实 xray 表达，
// 面板键本身不透传（xray freedom settings 无 block_cn 字段，静默忽略属于脏配置）。
// block_cn（阻止回国流量）→ 出站级 firewall 注入 {"action":"block","ip":["geoip:cn"]}：
// 路由层规则是全局分发（会误伤中转等其他出口的合法回国链路），firewall 只拦走该出站的
// 流量，且在解析出最终 IP 后、拨号前匹配，域名会被强制解析，比 geosite 更彻底；
// 域名级拦截无此字段，故仅支持 IP 级。
// 黑洞延迟有意不设置（保留官方默认 30-90s）：回国拦截历史上一直是出站级规则，
// 黑洞延迟起到抗探测作用；而私网拦截原先由路由层的 blocked 出站「立即断开」承担，改用
// firewall 后必须显式 delay:"0" 才能维持同样的快速失败（见 models 的 canonical 默认值）。
func translateFreedomPanelKeys(item map[string]any) {
	proto, _ := item["protocol"].(string)
	if proto != "freedom" {
		return
	}
	settings, _ := item["settings"].(map[string]any)
	if settings == nil {
		return
	}
	liftFreedomFinalRulesToFirewall(settings)
	blockCN, _ := settings["block_cn"].(bool)
	delete(settings, "block_cn")
	if !blockCN {
		return
	}
	rules, _ := settings["firewall"].([]any)
	for _, r := range rules {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if action, _ := m["action"].(string); action == "block" {
			if ips, ok := m["ip"].([]any); ok && len(ips) > 0 && ips[0] == "geoip:cn" {
				return // 已有同类规则（存量数据），不重复注入
			}
		}
	}
	newRule := map[string]any{"action": "block", "ip": []string{"geoip:cn"}}
	for i, r := range rules {
		if m, ok := r.(map[string]any); ok {
			if action, _ := m["action"].(string); action == "allow" {
				// 插在 allow 兜底之前（兜底后的规则永不匹配）
				updated := append(append(rules[:i:i], newRule), rules[i:]...)
				settings["firewall"] = updated
				return
			}
		}
	}
	settings["firewall"] = append(rules, newRule)
}

// normalizeFreedomProxyProtocol 把存量 freedom.settings.proxyProtocol（1/2）迁到
// streamSettings.finalmask.tcp 的 proxy-protocol（xray v26.12.22 #7281），消除弃用警告。
func normalizeFreedomProxyProtocol(item map[string]any) {
	if proto, _ := item["protocol"].(string); proto != "freedom" {
		return
	}
	settings, _ := item["settings"].(map[string]any)
	if settings == nil {
		return
	}
	raw, has := settings["proxyProtocol"]
	if !has {
		return
	}
	delete(settings, "proxyProtocol")
	var ver int
	switch v := raw.(type) {
	case float64:
		ver = int(v)
	case int:
		ver = v
	case int64:
		ver = int(v)
	}
	if ver == 1 || ver == 2 {
		appendProxyProtocolTCPMask(item, ver)
	}
}

// normalizeFreedomDomainStrategy 把 freedom 出站里已废弃的 settings.domainStrategy 搬到官方位置
// streamSettings.sockopt.domainStrategy。
//
// 上游自 v26.9.8（XTLS/Xray-core#6058）起不再由 freedom 读取 settings.domainStrategy：配置加载时
// 只打一条「deprecated and will be removed」告警，再把值挪进 sockopt.domainStrategy（infra/conf/xray.go）。
// 面板若继续生成旧字段，则每个节点每次启动都刷一条 Warning，且将来上游删除该键就彻底失效。
// 这里在生成期就写到位：值非 AsIs 时写入 sockopt（已有其它 sockopt 键时合并，不整块覆盖），
// 写完后一律从 settings 删除该键（AsIs 等于默认值，不需要落进配置）。
func normalizeFreedomDomainStrategy(item map[string]any) {
	if proto, _ := item["protocol"].(string); proto != "freedom" {
		return
	}
	settings, _ := item["settings"].(map[string]any)
	if settings == nil {
		return
	}
	ds, _ := settings["domainStrategy"].(string)
	delete(settings, "domainStrategy")
	if ds == "" || strings.EqualFold(ds, "AsIs") {
		return
	}
	stream, _ := item["streamSettings"].(map[string]any)
	if stream == nil {
		stream = make(map[string]any)
		item["streamSettings"] = stream
	}
	sockopt, _ := stream["sockopt"].(map[string]any)
	if sockopt == nil {
		sockopt = make(map[string]any)
		stream["sockopt"] = sockopt
	}
	// 与上游垫片一致：settings 里的显式值覆盖既有 sockopt（上游也是这么搬的）。
	sockopt["domainStrategy"] = ds
}

// normalizeFreedomFirewallDelay 把 freedom firewall（含旧键名 finalRules）里已弃用的 blockDelay 键改写成 delay。
//
// xray v26.11（XTLS/Xray-core#7329）起 blockDelay 改名 delay，v26.12.22（#7281）起 finalRules 改名 firewall：
// 生成期统一改写，值原样搬运（区间字符串语义不变，单位仍是秒）；已同时存在 delay 时以 delay 为准。
// 块内不带该键的规则（如 block_cn 回国拦截）保持原样——它们依赖官方默认的 30-90s 黑洞延迟做抗探测。
func normalizeFreedomFirewallDelay(item map[string]any) {
	if proto, _ := item["protocol"].(string); proto != "freedom" {
		return
	}
	settings, _ := item["settings"].(map[string]any)
	if settings == nil {
		return
	}
	liftFreedomFinalRulesToFirewall(settings)
	rules, _ := settings["firewall"].([]any)
	for _, r := range rules {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		old, has := m["blockDelay"]
		if !has {
			continue
		}
		delete(m, "blockDelay")
		if _, hasNew := m["delay"]; !hasNew {
			m["delay"] = old
		}
	}
}

// mergeRoutingRules 合并模板路由规则与节点路由规则。
// 顺序：api 保护规则（最前）→ BT 屏蔽规则（等价于「Priority = 0 的第一条」）→ 节点规则（按 Priority ASC, id ASC 排序）。
// 私网阻断不在路由层（改由 freedom 出站 finalRules 承担，见函数内注释）。
//
// 四层直通规则自 C2（2026-09-28）起也是库内真行（Priority = -100），随 rules 一并排序，
// 因此默认位置与历史行为一致（全部节点规则之前），而管理员把某条规则的优先级设成 < -100
// 时就能排到它之前——这正是「给直通做来源限制」的唯一途径。
func mergeRoutingRules(rules []models.ServerRoutingRule) []any {
	list := []any{
		map[string]any{
			"type":        "field",
			"inboundTag":  []string{"api"},
			"outboundTag": "api",
		},
	}

	// 先按 Priority 稳定排序（同优先级保持调用方给的顺序，生产端是 id ASC）。
	// 排序放在生成器里而不是只依赖调用方的取数顺序：BT 规则的插入位置是按优先级判定的，
	// 若规则未经排序，插入点与命中顺序会互相矛盾（顺序 = 谁先命中，必须与优先级一致）。
	sorted := append([]models.ServerRoutingRule(nil), rules...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority < sorted[j].Priority })
	rules = sorted

	// 默认内置规则：BT 流量屏蔽。BT 属服务器级滥用防护（P2P 分发不因出站不同而改变性质，
	// freedom 的 finalRules 也无对应能力），故仍在路由层注入。
	// 仅当 DB 中不存在同类型规则时才注入（允许用户自定义覆盖）。
	//
	// 位置语义（C2 起显式化）：BT 规则等价于「Priority = 0 的第一条」——优先级为负的规则
	// （含 Priority = -100 的直通规则）越过它，优先级 >= 0 的规则排在它之后。这与历史行为
	// 逐字节一致（历史上直通规则固定注入在此处、节点规则全在其后），同时让"想把某条规则
	// 排到直通之前"变得可表达。
	hasBT := false
	for _, rule := range rules {
		if rule.Enabled && rule.Protocol == "bittorrent" {
			hasBT = true
		}
	}
	btRule := map[string]any{
		"type":        "field",
		"protocol":    []string{"bittorrent"},
		"outboundTag": "blocked",
	}
	btEmitted := false

	// 私网阻断不再在路由层注入（2026-09-17）：路由规则自上而下首个命中生效，且该规则不带
	// inboundTag/outbound 维度限定，会抢在管理员「入站 → 其他出站」的规则之前把目标为私网的
	// 连接全部丢给 blocked——即使那条链路本来需要访问私网（且注入规则在 UI 中不可见，管理员
	// 无从排查）。私网拦截改由各 freedom 出站的 finalRules 承担：作用域限于真正走该出站的流量，
	// 且在最终 IP 解析后、拨号前匹配（目标根本不会被拨号），UDP 还逐包匹配，比路由层更严。
	// 详见 translateFreedomPanelKeys / models.DefaultFreedomDirectSettingsJSON。

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if !btEmitted && !hasBT && rule.Priority >= 0 {
			list = append(list, btRule)
			btEmitted = true
		}
		if rule.RuleJSON != "" {
			var rmap map[string]any
			if err := json.Unmarshal([]byte(rule.RuleJSON), &rmap); err == nil {
				if rmap["type"] == nil {
					rmap["type"] = "field"
				}
				if rule.OutboundTag != "" && rmap["outboundTag"] == nil {
					rmap["outboundTag"] = rule.OutboundTag
				}
				list = append(list, rmap)
				continue
			}
		}
		rmap := map[string]any{
			"type":        "field",
			"outboundTag": rule.OutboundTag,
		}
		if domains := ParseStringList(rule.Domain); len(domains) > 0 {
			rmap["domain"] = domains
		}
		if ips := ParseStringList(rule.IP); len(ips) > 0 {
			rmap["ip"] = ips
		}
		if rule.Port != "" {
			rmap["port"] = rule.Port
		}
		if rule.Network != "" {
			rmap["network"] = rule.Network
		}
		if protocols := ParseStringList(rule.Protocol); len(protocols) > 0 {
			rmap["protocol"] = protocols
		}
		if rule.InboundTag != "" {
			rmap["inboundTag"] = ParseStringList(rule.InboundTag)
		}
		list = append(list, rmap)
	}
	// 全部规则的优先级都为负（或有规则被禁用而没触发上面的插入点）：BT 规则落到末尾
	if !btEmitted && !hasBT {
		list = append(list, btRule)
	}
	return list
}

// buildInbound 服务端入站投影（P1）：从 InboundSpec（settings/stream/sniffing 一次解码）
// 组装 xray 入站。协议专属语义全部由协议插件的 NormalizeServer 提供，本函数不再认识具体协议；
// 动态注入 clients 列表（按入站二态分流——user 动态用户 / relay 内部 UUID）。
func buildInbound(inb *models.Inbound, usersByTag map[string][]protocol.User, ctx *GenerateContext) (map[string]any, error) {
	spec, err := contracts.DecodeInboundStrict(inb)
	if err != nil {
		return nil, fmt.Errorf("入站 %s %w", inb.Tag, err)
	}
	// 协议级规范化：强约束与派生默认（VLESS decryption、Hysteria 2 network/security/version …）。
	overrides, err := protocols.NormalizeServer(inb.Protocol, spec)
	if err != nil {
		return nil, fmt.Errorf("入站 %s %w", inb.Tag, err)
	}
	settings, stream := spec.Settings, spec.Stream
	if overrides != nil {
		if overrides.Settings != nil {
			settings = overrides.Settings
		}
		if len(overrides.Stream) > 0 {
			if stream == nil {
				stream = make(map[string]any, len(overrides.Stream))
			}
			for k, v := range overrides.Stream {
				stream[k] = v
			}
		}
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if stream != nil {
		stream = sanitizeStreamMap(stream)
		// 服务端入站不消费客户端校验证书/根池的字段，生成前剥离，避免脏配置透传。
		stripInboundClientOnlyTLS(stream)
		stripInboundClientOnlyReality(stream)
		// udphop 只存在于客户端实现；服务端带它会在监听阶段报 "udphop: client only"。
		stripInboundClientOnlyMasks(stream)
		// xmux / downloadSettings 等只被客户端 dialer 消费；入站 DB 保留给订阅，生成侧剥离。
		stripInboundClientOnlyXHTTP(stream)
	}

	// 入站认证用户/凭据动态装配
	switch {
	case inb.IsForwardProxy():
		// 四层直通 / 独立通道：没有用户维度，settings 原样透传（不注入 clients）。
	default:
		// 通用入站：多源动态汇聚（商业用户 + 连入出站的机间中继凭据）
		var aggregatedUsers []protocol.User

		// 1. 商业用户（由服务层 GetValidUsers 按接入点白名单派生过滤）
		if commercialUsers, ok := usersByTag[inb.Tag]; ok {
			aggregatedUsers = append(aggregatedUsers, commercialUsers...)
		}

		// 2. 机间中继凭据（来自所有连入该入站的前置 ServerOutbound）
		if ctx != nil && ctx.ReferencingOutbounds != nil {
			for _, refOut := range ctx.ReferencingOutbounds[inb.ID] {
				refUUID := refOut.InternalUUID
				if refUUID == "" && inb.InternalUUID != "" {
					refUUID = inb.InternalUUID
				}
				if refUUID != "" {
					aggregatedUsers = append(aggregatedUsers, protocol.User{
						UUID:  refUUID,
						Email: fmt.Sprintf("relay.in_%d.out_%d@panel.local", inb.ID, refOut.ID),
						Flow:  protocols.ResolveRelayFlow(inb.Protocol, spec, inb.Flow),
					})
				}
			}
		}

		// 兼容存量单测与遗留数据：若显式标为 relay
		if inb.Type == models.InboundTypeRelay {
			if inb.InternalUUID == "" {
				return nil, fmt.Errorf("relay 入站 %s 缺少内部 UUID（请先执行 setup-internal）", inb.Tag)
			}
			if len(aggregatedUsers) == 0 {
				aggregatedUsers = append(aggregatedUsers, protocol.User{
					UUID:  inb.InternalUUID,
					Email: RelayEmail(inb.Tag),
					Flow:  protocols.ResolveRelayFlow(inb.Protocol, spec, inb.Flow),
				})
			}
		}

		// 3. 零用户入站处理：
		//    VLESS 与 Hysteria 2 在空 clients/users 下均由 Xray-core 源码确认严格 fail-closed
		//    （VLESS validator 返回 nil 拒连；Hysteria 2 剥离 auth 后空 validator 拒连），
		//    且均支持 gRPC AddUser 动态热注。新建入站直接写入配置并冷推重启监听，
		//    后续绑定接入点走纯 gRPC 热更 + 落盘，不再卡在"从未监听"。
		//    其余协议若无有效认证凭据，仍保持物理跳过防御。
		if ctx != nil && len(aggregatedUsers) == 0 &&
			inb.Protocol != models.ProtocolVless && inb.Protocol != models.ProtocolHysteria {
			log.Printf("[xray-generate] 入站 %s (id=%d, protocol=%s) 无有效认证用户或连入出站，物理跳过以防开放代理或启动报错", inb.Tag, inb.ID, inb.Protocol)
			return nil, nil
		}

		key, items, err := protocols.ServerUsers(inb.Protocol, aggregatedUsers, spec)
		if err != nil {
			return nil, fmt.Errorf("入站 %s 注入用户失败: %w", inb.Tag, err)
		}
		settings[key] = items
	}

	item := map[string]any{
		"tag":      spec.Tag,
		"protocol": spec.Protocol,
		"settings": settings,
	}
	if models.IsUDSListen(spec.Listen) {
		// UDS 入站（文件路径 /...[,perm] 或抽象命名空间 @...）必须写入 listen 并省略 port，
		// 与 Xray InboundDetourConfig 的 listenDS 分支完全对齐。
		item["listen"] = strings.TrimSpace(spec.Listen)
	} else {
		item["port"] = spec.Port
		if spec.Listen != "" && spec.Listen != "0.0.0.0" {
			item["listen"] = spec.Listen
		}
	}
	if stream != nil {
		// 证书路径动态注入（Phase T）：当关联了 CertID 且为 TLS 入站时，注入托管证书路径并保留已有 CA 证书
		if spec.Security == "tls" {
			if domain, ok := certDomainFor(inb, ctx); ok {
				var tlsSettings map[string]any
				if ts, ok := stream["tlsSettings"].(map[string]any); ok && ts != nil {
					tlsSettings = ts
				} else {
					tlsSettings = make(map[string]any)
				}
				serverCert := map[string]any{
					"certificateFile": certFilePath(domain, "fullchain.pem"),
					"keyFile":         certFilePath(domain, "key.pem"),
				}
				// 绑定托管证书时以托管路径为准；usage=verify 项已在 sanitize 阶段剥离。
				tlsSettings["certificates"] = []any{serverCert}
				stream["tlsSettings"] = tlsSettings
			}
		}
		// PROXY Protocol 规范化：若开启了 acceptProxyProtocol，确保注入 tcpSettings，并清理顶层私有键
		if ap, _ := stream["acceptProxyProtocol"].(bool); ap {
			if tcpS, ok := stream["tcpSettings"].(map[string]any); ok {
				tcpS["acceptProxyProtocol"] = true
			} else {
				stream["tcpSettings"] = map[string]any{"acceptProxyProtocol": true}
			}
			delete(stream, "acceptProxyProtocol")
		}
		item["streamSettings"] = stream
	}
	// 解析 sniffing JSON（完全透传）
	if spec.Sniffing != nil {
		item["sniffing"] = spec.Sniffing
	}
	return item, nil
}

// TunnelOutboundTag 直通派生 freedom 出站的 tag（唯一命名来源，改名级联也用它）。
func TunnelOutboundTag(inboundTag string) string { return "out-" + inboundTag }

// TunnelTarget 解析直通入站的目标：连线目标（TargetInboundID → 目标服务器 Host + 目标入站端口）
// 优先，其次手动外部地址。ok=false = 草稿（既未连线也无有效手动目标）。
//
// 唯一实现：生成器的草稿判定与落库 reconcile 都用它，避免"什么算有目标"出现两份口径。
func TunnelTarget(inb *models.Inbound, ctx *GenerateContext) (host string, port int, ok bool) {
	if inb.TargetInboundID != nil && *inb.TargetInboundID > 0 {
		if target, found := ctxTarget(ctx, *inb.TargetInboundID); found {
			return target.ServerHost, target.Inbound.Port, target.ServerHost != "" && target.Inbound.Port > 0
		}
		return "", 0, false
	}
	if inb.TargetAddress != "" && inb.TargetPort > 0 {
		return inb.TargetAddress, inb.TargetPort, true
	}
	return "", 0, false
}

// TunnelNetwork 返回四层直通入站的转发网络（归一化小写：tcp / udp / tcp,udp，缺省 tcp,udp）。
// 优先读 settings.network（xray 正式位置），缺省时回退兼容旧版 streamSettings.network。
func TunnelNetwork(inb *models.Inbound) string {
	if inb == nil {
		return "tcp,udp"
	}
	if inb.SettingsJSON != "" {
		var s map[string]any
		if json.Unmarshal([]byte(inb.SettingsJSON), &s) == nil {
			if n, _ := s["network"].(string); strings.TrimSpace(n) != "" {
				return normalizeTunnelNetwork(n)
			}
		}
	}
	if inb.StreamSettings != "" {
		var ss map[string]any
		if json.Unmarshal([]byte(inb.StreamSettings), &ss) == nil {
			if n, _ := ss["network"].(string); strings.TrimSpace(n) != "" {
				return normalizeTunnelNetwork(n)
			}
		}
	}
	return "tcp,udp"
}

func normalizeTunnelNetwork(raw string) string {
	hasTCP, hasUDP := false, false
	for _, p := range strings.Split(strings.ToLower(raw), ",") {
		switch strings.TrimSpace(p) {
		case "tcp":
			hasTCP = true
		case "udp":
			hasUDP = true
		}
	}
	switch {
	case hasTCP && hasUDP:
		return "tcp,udp"
	case hasTCP:
		return "tcp"
	case hasUDP:
		return "udp"
	default:
		return "tcp,udp"
	}
}

// InboundNetworks 返回入站实际监听/承载的四层网络类型（TCP / UDP）。
func InboundNetworks(inb *models.Inbound) (hasTCP, hasUDP bool) {
	if inb == nil {
		return true, false
	}
	proto := strings.ToLower(strings.TrimSpace(inb.Protocol))
	if inb.Type == models.InboundTypeTunnel || proto == models.ProtocolTunnel || proto == "dokodemo-door" {
		net := TunnelNetwork(inb)
		return strings.Contains(net, "tcp"), strings.Contains(net, "udp")
	}
	if proto == models.ProtocolHysteria || proto == "hysteria2" {
		return false, true
	}
	// VLESS（tcp / xhttp）均走 TCP
	return true, false
}

// InboundSupportsAcceptPP 判断目标入站是否支持接收 PROXY Protocol v2（tcpSettings.acceptProxyProtocol）。
// 仅 VLESS(tcp/raw) 与包含 TCP 的 tunnel 支持；Hysteria 2（QUIC/UDP）、VLESS(xhttp) 与纯 UDP tunnel 不支持。
func InboundSupportsAcceptPP(inb *models.Inbound) bool {
	if inb == nil {
		return false
	}
	proto := strings.ToLower(strings.TrimSpace(inb.Protocol))
	if inb.Type == models.InboundTypeTunnel || proto == models.ProtocolTunnel || proto == "dokodemo-door" {
		hasTCP, _ := InboundNetworks(inb)
		return hasTCP
	}
	if proto != models.ProtocolVless {
		return false
	}
	if inb.StreamSettings != "" {
		var ss map[string]any
		if json.Unmarshal([]byte(inb.StreamSettings), &ss) == nil {
			if n, _ := ss["network"].(string); n != "" && n != "tcp" && n != "raw" {
				return false
			}
		}
	}
	return true
}

// TunnelExplicitProxyProtocol 判断直通的 streamSettings 是否显式写了 proxy_protocol / proxyProtocol=true。
func TunnelExplicitProxyProtocol(inb *models.Inbound) bool {
	if inb == nil || inb.StreamSettings == "" {
		return false
	}
	var ss map[string]any
	if err := json.Unmarshal([]byte(inb.StreamSettings), &ss); err != nil {
		return false
	}
	for _, key := range []string{"proxy_protocol", "proxyProtocol"} {
		if v, present := ss[key].(bool); present && v {
			return true
		}
	}
	return false
}

// TunnelSendProxyProtocol 直通出站是否向目标发送 PROXY Protocol v2（发送侧语义）：
// 1. 纯 UDP 通道（network=udp）恒返回 false——Xray freedom 的 proxyProtocol 不区分 TCP/UDP，
//    往 UDP 报文头写 PPv2 会直接破坏对端首包；
// 2. 其余（tcp / tcp,udp）沿用既有约定——只有显式写 false 才关闭，缺省 / true 开启。
// 私有键两种写法都认（proxy_protocol 为面板通道表单写的键，proxyProtocol 为手写配置）。
func TunnelSendProxyProtocol(inb *models.Inbound) bool {
	if TunnelNetwork(inb) == "udp" {
		return false
	}
	if inb == nil || inb.StreamSettings == "" {
		return true
	}
	var ss map[string]any
	if err := json.Unmarshal([]byte(inb.StreamSettings), &ss); err != nil {
		return true
	}
	for _, key := range []string{"proxy_protocol", "proxyProtocol"} {
		if v, present := ss[key].(bool); present && !v {
			return false
		}
	}
	return true
}

// TunnelOutboundSettings 直通派生 freedom 出站的 settings（目标由 redirect 承担）。
// C1 起目标住在出站，C2 起该字符串落库（server_outbounds.settings_json）。
// xray v26.12.22（#7281）起 PROXY Protocol 迁至 streamSettings.finalmask.tcp，见 TunnelOutboundStreamSettings。
func TunnelOutboundSettings(host string, port int) (string, error) {
	obSettings := map[string]any{"redirect": fmt.Sprintf("%s:%d", host, port)}
	raw, err := json.Marshal(obSettings)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// TunnelOutboundStreamSettings 直通派生 freedom 出站的 streamSettings（承载 PROXY Protocol v2）。
// sendProxyProtocol 为 false 时返回空串；为 true 时写入 finalmask.tcp 的 proxy-protocol（仅作用于 TCP）。
func TunnelOutboundStreamSettings(sendProxyProtocol bool) string {
	if !sendProxyProtocol {
		return ""
	}
	return `{"finalmask":{"tcp":[{"type":"proxy-protocol","settings":{"version":2}}]}}`
}

// buildTunnelInbound 生成四层直通管道入站（tunnel，**只监听**）。
// 目标不写进入站：目标由该直通的 freedom 出站（tag = TunnelOutboundTag(tag)）的 `redirect` 承担
// （入站 = 哪里听、出站 = 转到哪，两者解耦；该出站自 C2 起是库内真行）。
// 若既无连线目标又无有效手动外部目标，返回 nil（草稿状态，跳过注入 Xray，防启动报错）。
func buildTunnelInbound(inb *models.Inbound, spec *contracts.InboundSpec, ctx *GenerateContext) (map[string]any, error) {
	if _, _, ok := TunnelTarget(inb, ctx); !ok {
		// 目标未配置或未连线，作为草稿状态跳过注入
		return nil, nil
	}

	network := "tcp,udp"
	wantAcceptPP := false
	// settings.network 是 xray tunnel 入站的正式位置（dokodemo-door 是同一配置的旧别名）；stream.network 仅为兼容
	// 旧版面板把转发网络写进 streamSettings 的存量数据。
	if spec.Settings != nil {
		if n, _ := spec.Settings["network"].(string); n != "" {
			network = n
		}
	}
	if spec.Stream != nil {
		if n, _ := spec.Stream["network"].(string); n != "" && (spec.Settings == nil || spec.Settings["network"] == nil) {
			network = n
		}
		// 接收侧 PROXY Protocol：唯一入口是 tcpSettings.acceptProxyProtocol（顶层
		// acceptProxyProtocol 是旧版面板写法，规范化后同样落进 tcpSettings）。
		// 面板私有键 proxy_protocol / proxyProtocol 是**发送侧**语义（由派生 freedom 出站的
		// proxyProtocol: 2 承担），不能拿来打开接收侧——首跳客户端不发 PP 头，开了会吞掉请求；
		// 而链式管道中「谁接收」由保存直通时的落地配对写入，不靠发送键推导。
		if ap, _ := spec.Stream["acceptProxyProtocol"].(bool); ap {
			wantAcceptPP = true
		}
		if tcpS, ok := spec.Stream["tcpSettings"].(map[string]any); ok {
			if ap, _ := tcpS["acceptProxyProtocol"].(bool); ap {
				wantAcceptPP = true
			}
		}
	}

	settings := map[string]any{
		"network":        network,
		"followRedirect": false,
	}

	item := map[string]any{
		"tag":      spec.Tag,
		"protocol": "tunnel",
		"port":     spec.Port,
		"settings": settings,
	}
	if wantAcceptPP {
		item["streamSettings"] = map[string]any{
			"tcpSettings": map[string]any{"acceptProxyProtocol": true},
		}
	}
	if spec.Listen != "" && spec.Listen != "0.0.0.0" {
		item["listen"] = spec.Listen
	}
	return item, nil
}
