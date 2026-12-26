// Package subscribe 生成 Clash YAML / Base64 订阅（按 UA 区分）。
// 节点组装走协议插件（protocols），导出器原生消费 contracts.ProxyNodeDTO；
// 依据《mihomo-订阅语法.md》与《知识状态清单》A 类实测结论。
package subscribe

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/protocols"
	"github.com/acdc-awa/xpanel/internal/models"
)

// builtinTemplateBody 内置模板共用主体：BuiltinDefaultClashTemplate 与 BuiltinSeedSubTemplate
// 仅 rules 段不同，正文合到一处，避免两份近似全文各自演化。
// （此前前端 BASIC_TEMPLATE 与后端常量就是两份全文副本，rules 段已出现漂移。）
const builtinTemplateBody = `mixed-port: 7890
allow-lan: true
mode: rule
log-level: info
ipv6: false

dns:
  enable: true
  listen: 0.0.0.0:1053
  enhanced-mode: fake-ip
  nameserver:
    - 223.5.5.5
    - 119.29.29.29

proxies:
$PROXIES$

proxy-groups:
  - { name: 节点选择, type: select, proxies: [DIRECT, $ALL_PROXIES$] }
  - { name: 自动选择, type: url-test, url: http://cp.cloudflare.com/generate_204, interval: 300, proxies: [$ALL_PROXIES$] }

rules:
`

// BuiltinDefaultClashTemplate 系统内置基础默认模板：权限组未自定义模板（clash_template 为空）时回落使用。
const BuiltinDefaultClashTemplate = builtinTemplateBody + `  - MATCH,节点选择
`

// BuiltinSeedSubTemplate 模板库首次初始化时播种的「极简基础模板」正文。
// 比回落用的默认模板多一条面板域名直连规则（$PANEL_HOST$ 由 BuildClashWithTemplate 替换为面板域名），
// 避免客户端把面板自身流量也送进代理形成回环——库里的模板是给管理员当起点用的，防回环属常态需求；
// 而「未自定义模板」的回落路径保持原样，不改动存量权限组的订阅输出。
const BuiltinSeedSubTemplate = builtinTemplateBody + `  - 'DOMAIN,$PANEL_HOST$,DIRECT'
  - 'MATCH,节点选择'
`

// BuiltinSeedSubTemplateName 播种条目的默认名（用户可改名/删除，与自建模板完全同权）。
const BuiltinSeedSubTemplateName = "极简基础模板"

var filterRegex = regexp.MustCompile(`(?i)(?:-\s*)?\$FILTER_PROXIES\(([^)]+)\)\$?`)
var filterBraceRegex = regexp.MustCompile(`(?i)(?:-\s*)?\{filter_proxies\(([^)]+)\)\}`)

func escapeSingleQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// sanitizeNodeName 清洗接入点名称：去掉控制字符、把换行/制表折叠为空格。
// 名称会进入 Clash 节点名与 VLESS 分享链接的 #fragment，控制字符会污染 YAML 结构
// 或客户端显示（2026-10-28 审查 P3-3）。单引号由 escapeSingleQuote 单独处理。
func sanitizeNodeName(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(cleaned), " ")
}

// isPureBase64ECH 判断 ECH Config 是否为合法纯 base64。
// mihomo 的 ech-opts.config 会直接 base64.StdEncoding.DecodeString，若写入 Xray 的
// "domain+https://..." 形态会导致整个代理加载失败；同时标准 base64 字符集本身含 '+'，
// 因此不能粗暴禁用 '+'，而是排除含 '.' / ':' / "://" / 空白 / "+system" 等非 base64 形态并做实际解码校验。
func isPureBase64ECH(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "://") || strings.ContainsAny(s, ".: \t\r\n") {
		return false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		rhs := strings.ToLower(s[idx+1:])
		if rhs == "system" || rhs == "local" || rhs == "dhcp" {
			return false
		}
	}
	dec, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(dec) > 0
}

// formatClashALPN 将 ALPN 列表格式化为单行 YAML 流数组（如 [h3]、[h2, http/1.1]）。
func formatClashALPN(alpn []string) string {
	if len(alpn) == 0 {
		return ""
	}
	items := make([]string, 0, len(alpn))
	for _, raw := range alpn {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, ",'\":[]{} ") {
			items = append(items, yamlQuote(v))
		} else {
			items = append(items, v)
		}
	}
	if len(items) == 0 {
		return ""
	}
	return "[" + strings.Join(items, ", ") + "]"
}

// formatClashECHOpts 按 mihomo adapter/outbound/ech.go 语义渲染 ech-opts 内部键值。
// 仅当 config 为纯 base64 时才输出 config；其余形态（空或 Xray domain+dns）走 DNS 自动查询模式。
func formatClashECHOpts(ech *contracts.ECHClientOptions) string {
	if ech == nil || !ech.Enabled {
		return ""
	}
	cfg := strings.TrimSpace(ech.Config)
	if isPureBase64ECH(cfg) {
		return fmt.Sprintf("enable: true, config: %s", yamlQuote(cfg))
	}
	qsn := strings.TrimSpace(ech.QueryServerName)
	if qsn == "" {
		if idx := strings.IndexByte(cfg, '+'); idx > 0 {
			qsn = strings.TrimSpace(cfg[:idx])
		}
	}
	if qsn != "" {
		return fmt.Sprintf("enable: true, query-server-name: %s", yamlQuote(qsn))
	}
	return "enable: true"
}

// formatClashNode 生成单行紧凑 Flow 映射的 VLESS 节点 YAML（遵循 mihomo/Clash 官方规范，移除冗余字段）。
// 导出器为哑渲染器：flow 等协议语义已由插件决议进 DTO，此处只做格式映射；
// 新协议的 Clash 分支在此按 dto.Protocol 扩展。
func formatClashNode(dto *contracts.ProxyNodeDTO) string {
	if dto == nil || dto.Auth == nil {
		return ""
	}
	switch dto.Protocol {
	case "vless":
		if dto.Transport == nil || dto.Security == nil {
			return ""
		}
		sec := dto.Security.Type
		if sec == "reality" && dto.Security.Reality == nil {
			return ""
		}
		parts := make([]string, 0, 16)
		parts = append(parts, fmt.Sprintf("name: '%s'", escapeSingleQuote(dto.Name)))
		parts = append(parts, "type: vless")
		parts = append(parts, fmt.Sprintf("server: %s", dto.ServerHost))
		parts = append(parts, fmt.Sprintf("port: %d", dto.ServerPort))
		if dto.IPVersion != "" {
			parts = append(parts, fmt.Sprintf("ip-version: %s", dto.IPVersion))
		}
		parts = append(parts, fmt.Sprintf("uuid: %s", dto.Auth.UUID))
		parts = append(parts, "udp: true")

		// vlessenc：服务端 decryption 派生的客户端 encryption，缺了会退化成明文 VLESS。
		if dto.Auth.Encryption != "" && dto.Auth.Encryption != "none" {
			parts = append(parts, fmt.Sprintf("encryption: %s", dto.Auth.Encryption))
		}

		// flow: 仅 TCP 传输可用且有效（插件已决议，含自动 vision 与 none 抑制）
		network := dto.Transport.Network
		if network == "tcp" && dto.Auth.Flow != "" {
			parts = append(parts, fmt.Sprintf("flow: %s", dto.Auth.Flow))
		}

		// 客户端 utls 指纹：入站 streamSettings.fingerprint（插件已兜底 chrome）
		fp := dto.Security.Fingerprint
		if fp == "" {
			fp = "chrome"
		}

		switch sec {
		case "reality":
			parts = append(parts, "tls: true")
			if dto.Security.SNI != "" {
				parts = append(parts, fmt.Sprintf("servername: %s", dto.Security.SNI))
			}
			// 方言翻译：DTO 的 SupportMLKEM 在 mihomo YAML 里是 reality-opts 下的 bool 字段。
			realityOpts := fmt.Sprintf("public-key: %s, short-id: %s", dto.Security.Reality.PublicKey, dto.Security.Reality.ShortID)
			if dto.Security.Reality.SupportMLKEM {
				realityOpts += ", support-x25519mlkem768: true"
			}
			parts = append(parts, fmt.Sprintf("reality-opts: { %s }", realityOpts))
			parts = append(parts, fmt.Sprintf("client-fingerprint: %s", fp))
		case "tls":
			parts = append(parts, "tls: true")
			if dto.Security.AllowInsecure {
				parts = append(parts, "skip-cert-verify: true")
			}
			if dto.Security.SNI != "" {
				parts = append(parts, fmt.Sprintf("servername: %s", dto.Security.SNI))
			}
			alpnList := dto.Security.ALPN
			if len(alpnList) == 0 && network == "xhttp" {
				alpnList = []string{"h2"}
			}
			if alpn := formatClashALPN(alpnList); alpn != "" {
				parts = append(parts, fmt.Sprintf("alpn: %s", alpn))
			}
			parts = append(parts, fmt.Sprintf("client-fingerprint: %s", fp))
			if dto.Security.PinnedPeerCertSha256 != "" {
				parts = append(parts, fmt.Sprintf("fingerprint: %s", yamlQuote(dto.Security.PinnedPeerCertSha256)))
			}
			if dto.Security.VerifyPeerCertByName != "" {
				parts = append(parts, fmt.Sprintf("name-cert-verify: %s", yamlQuote(dto.Security.VerifyPeerCertByName)))
			}
			if echOpts := formatClashECHOpts(dto.Security.ECH); echOpts != "" {
				parts = append(parts, fmt.Sprintf("ech-opts: { %s }", echOpts))
			}
		default:
			parts = append(parts, "tls: false")
		}

		if network == "xhttp" {
			parts = append(parts, "network: xhttp")
			if opts := renderXHTTPOpts(dto.Transport); opts != "" {
				parts = append(parts, fmt.Sprintf("xhttp-opts: { %s }", opts))
			}
		} else {
			parts = append(parts, "network: tcp")
		}

		return fmt.Sprintf("    - { %s }", strings.Join(parts, ", "))

	case "hysteria":
		password := dto.Auth.Password
		if password == "" {
			password = dto.Auth.UUID
		}
		if password == "" {
			return ""
		}
		parts := make([]string, 0, 16)
		parts = append(parts, fmt.Sprintf("name: '%s'", escapeSingleQuote(dto.Name)))
		parts = append(parts, "type: hysteria2")
		parts = append(parts, fmt.Sprintf("server: %s", dto.ServerHost))
		parts = append(parts, fmt.Sprintf("port: %d", dto.ServerPort))
		if dto.IPVersion != "" {
			parts = append(parts, fmt.Sprintf("ip-version: %s", dto.IPVersion))
		}
		parts = append(parts, fmt.Sprintf("password: '%s'", escapeSingleQuote(password)))
		if dto.Security != nil {
			if dto.Security.SNI != "" {
				parts = append(parts, fmt.Sprintf("sni: %s", dto.Security.SNI))
			}
			if dto.Security.AllowInsecure {
				parts = append(parts, "skip-cert-verify: true")
			}
			// hysteria2 的 fingerprint 是证书 SHA-256 Pin（非浏览器 uTLS 指纹；QUIC 不支持 uTLS）。
			if dto.Security.PinnedPeerCertSha256 != "" {
				parts = append(parts, fmt.Sprintf("fingerprint: %s", yamlQuote(dto.Security.PinnedPeerCertSha256)))
			}
			if dto.Security.VerifyPeerCertByName != "" {
				parts = append(parts, fmt.Sprintf("name-cert-verify: %s", yamlQuote(dto.Security.VerifyPeerCertByName)))
			}
		}
		parts = append(parts, "alpn: [h3]")
		// 服务端 finalmask 投影出来的客户端参数：obfs 不同步会直接连不上。
		opts := hy2Opts(dto)
		parts = append(parts, hy2ObfsYAML(opts)...)
		if opts != nil {
			if up := protocols.Hy2BandwidthToMihomo(opts[protocols.Hy2OptBwUp]); up != "" {
				parts = append(parts, fmt.Sprintf("up: %s", yamlQuote(up)))
			}
			if down := protocols.Hy2BandwidthToMihomo(opts[protocols.Hy2OptBwDown]); down != "" {
				parts = append(parts, fmt.Sprintf("down: %s", yamlQuote(down)))
			}
			if ports := opts[protocols.Hy2OptPorts]; ports != "" {
				parts = append(parts, fmt.Sprintf("ports: %s", yamlQuote(ports)))
				if interval := opts[protocols.Hy2OptHopInterval]; interval != "" {
					parts = append(parts, fmt.Sprintf("hop-interval: %s", yamlQuote(interval)))
				}
			}
		}
		return fmt.Sprintf("    - { %s }", strings.Join(parts, ", "))

	case "socks", "socks5":
		parts := make([]string, 0, 10)
		parts = append(parts, fmt.Sprintf("name: '%s'", escapeSingleQuote(dto.Name)))
		parts = append(parts, "type: socks5")
		parts = append(parts, fmt.Sprintf("server: %s", dto.ServerHost))
		parts = append(parts, fmt.Sprintf("port: %d", dto.ServerPort))
		if dto.IPVersion != "" {
			parts = append(parts, fmt.Sprintf("ip-version: %s", dto.IPVersion))
		}
		if dto.Auth != nil && dto.Auth.User != "" {
			parts = append(parts, fmt.Sprintf("username: '%s'", escapeSingleQuote(dto.Auth.User)))
			parts = append(parts, fmt.Sprintf("password: '%s'", escapeSingleQuote(dto.Auth.Password)))
		}
		if dto.Security != nil && dto.Security.Type == "tls" {
			parts = append(parts, "tls: true")
			if dto.Security.SNI != "" {
				parts = append(parts, fmt.Sprintf("servername: %s", dto.Security.SNI))
			}
		}
		parts = append(parts, "udp: true")
		return fmt.Sprintf("    - { %s }", strings.Join(parts, ", "))

	case "http":
		parts := make([]string, 0, 10)
		parts = append(parts, fmt.Sprintf("name: '%s'", escapeSingleQuote(dto.Name)))
		parts = append(parts, "type: http")
		parts = append(parts, fmt.Sprintf("server: %s", dto.ServerHost))
		parts = append(parts, fmt.Sprintf("port: %d", dto.ServerPort))
		if dto.IPVersion != "" {
			parts = append(parts, fmt.Sprintf("ip-version: %s", dto.IPVersion))
		}
		if dto.Auth != nil && dto.Auth.User != "" {
			parts = append(parts, fmt.Sprintf("username: '%s'", escapeSingleQuote(dto.Auth.User)))
			parts = append(parts, fmt.Sprintf("password: '%s'", escapeSingleQuote(dto.Auth.Password)))
		}
		if dto.Security != nil && dto.Security.Type == "tls" {
			parts = append(parts, "tls: true")
			if dto.Security.SNI != "" {
				parts = append(parts, fmt.Sprintf("servername: %s", dto.Security.SNI))
			}
		}
		return fmt.Sprintf("    - { %s }", strings.Join(parts, ", "))

	default:
		return ""
	}
}

// FormatNodesYAML 将节点 DTO 列表格式化为 YAML 节点块（每项单行紧凑映射），并返回有效节点名称列表。
func FormatNodesYAML(nodes []contracts.ProxyNodeDTO) (string, []string) {
	var b strings.Builder
	names := make([]string, 0, len(nodes))
	for i := range nodes {
		line := formatClashNode(&nodes[i])
		if line == "" {
			continue
		}
		names = append(names, nodes[i].Name)
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String(), names
}

// BuildClashWithTemplate 根据自定义模板与占位符生成 Clash YAML。
// 若 template 为空，则回退至内置标准模板。
func BuildClashWithTemplate(nodes []contracts.ProxyNodeDTO, template string, panelHost ...string) string {
	raw := strings.TrimSpace(template)
	if raw == "" {
		raw = BuiltinDefaultClashTemplate
	}

	host := "localhost"
	if len(panelHost) > 0 && panelHost[0] != "" {
		host = panelHost[0]
	}

	proxiesYAML, names := FormatNodesYAML(nodes)

	// 1. 替换面板域名占位符
	processed := raw
	processed = strings.ReplaceAll(processed, "$PANEL_HOST$", host)
	processed = strings.ReplaceAll(processed, "$PANEL_DOMAIN$", host)
	processed = strings.ReplaceAll(processed, "$SUB_DOMAIN$", host)

	// 2. 替换 $PROXIES$ 节点池占位符
	if strings.Contains(processed, "$PROXIES$") {
		processed = strings.ReplaceAll(processed, "$PROXIES$", strings.TrimRight(proxiesYAML, "\n"))
	} else if strings.Contains(processed, "{proxies}") {
		processed = strings.ReplaceAll(processed, "{proxies}", strings.TrimRight(proxiesYAML, "\n"))
	} else if strings.Contains(processed, "{all_proxies}") && strings.Contains(processed, "proxies:") {
		processed = strings.Replace(processed, "{all_proxies}", strings.TrimRight(proxiesYAML, "\n"), 1)
	}

	// 3. 按行处理策略组内的 $ALL_PROXIES$ 和 $FILTER_PROXIES(...)$
	lines := strings.Split(processed, "\n")
	resultLines := make([]string, 0, len(lines)+len(names)*2)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// 检查是否为行内数组（包含 '[' 与 ']'）
		if strings.Contains(line, "[") && strings.Contains(line, "]") &&
			(strings.Contains(line, "$ALL_PROXIES$") || strings.Contains(line, "$FILTER_PROXIES(") ||
				strings.Contains(line, "{all_proxies}") || strings.Contains(line, "{filter_proxies(")) {
			resultLines = append(resultLines, replaceInlineArrayPlaceholders(line, names))
			continue
		}

		// 多行列表模式：检查 $ALL_PROXIES$ / {all_proxies}
		if strings.Contains(trimmed, "$ALL_PROXIES$") || strings.Contains(trimmed, "{all_proxies}") {
			indent := getLeadingWhitespace(line)
			if indent == "" {
				indent = "      "
			}
			if len(names) > 0 {
				for _, n := range names {
					resultLines = append(resultLines, fmt.Sprintf("%s- '%s'", indent, escapeSingleQuote(n)))
				}
			} else {
				resultLines = append(resultLines, fmt.Sprintf("%s- DIRECT", indent))
			}
			continue
		}

		// 多行列表模式：检查 $FILTER_PROXIES(pattern)$
		if m := filterRegex.FindStringSubmatch(trimmed); len(m) > 1 {
			pattern := strings.TrimSpace(m[1])
			indent := getLeadingWhitespace(line)
			if indent == "" {
				indent = "      "
			}
			matchedNames := filterNodeNames(names, pattern)
			if len(matchedNames) > 0 {
				for _, n := range matchedNames {
					resultLines = append(resultLines, fmt.Sprintf("%s- '%s'", indent, escapeSingleQuote(n)))
				}
			} else {
				resultLines = append(resultLines, fmt.Sprintf("%s- DIRECT", indent))
			}
			continue
		}

		// 多行列表模式：检查 {filter_proxies(pattern)}
		if m := filterBraceRegex.FindStringSubmatch(trimmed); len(m) > 1 {
			pattern := strings.TrimSpace(m[1])
			indent := getLeadingWhitespace(line)
			if indent == "" {
				indent = "      "
			}
			matchedNames := filterNodeNames(names, pattern)
			if len(matchedNames) > 0 {
				for _, n := range matchedNames {
					resultLines = append(resultLines, fmt.Sprintf("%s- '%s'", indent, escapeSingleQuote(n)))
				}
			} else {
				resultLines = append(resultLines, fmt.Sprintf("%s- DIRECT", indent))
			}
			continue
		}

		resultLines = append(resultLines, line)
	}

	return strings.Join(resultLines, "\n")
}

// replaceInlineArrayPlaceholders 替换行内数组 `[item1, $ALL_PROXIES$, ...]` 中的占位符。
func replaceInlineArrayPlaceholders(line string, names []string) string {
	// 替换 $ALL_PROXIES$ / {all_proxies}
	if strings.Contains(line, "$ALL_PROXIES$") || strings.Contains(line, "{all_proxies}") {
		quotedNames := make([]string, 0, len(names))
		for _, n := range names {
			quotedNames = append(quotedNames, fmt.Sprintf("'%s'", escapeSingleQuote(n)))
		}
		replacement := strings.Join(quotedNames, ", ")
		if replacement == "" {
			replacement = "DIRECT"
		}
		line = strings.ReplaceAll(line, "$ALL_PROXIES$", replacement)
		line = strings.ReplaceAll(line, "{all_proxies}", replacement)
	}

	// 替换 $FILTER_PROXIES(pattern)$
	line = filterRegex.ReplaceAllStringFunc(line, func(match string) string {
		m := filterRegex.FindStringSubmatch(match)
		if len(m) <= 1 {
			return match
		}
		pattern := strings.TrimSpace(m[1])
		matched := filterNodeNames(names, pattern)
		if len(matched) == 0 {
			return ""
		}
		quotedMatched := make([]string, 0, len(matched))
		for _, n := range matched {
			quotedMatched = append(quotedMatched, fmt.Sprintf("'%s'", escapeSingleQuote(n)))
		}
		return strings.Join(quotedMatched, ", ")
	})

	// 替换 {filter_proxies(pattern)}
	line = filterBraceRegex.ReplaceAllStringFunc(line, func(match string) string {
		m := filterBraceRegex.FindStringSubmatch(match)
		if len(m) <= 1 {
			return match
		}
		pattern := strings.TrimSpace(m[1])
		matched := filterNodeNames(names, pattern)
		if len(matched) == 0 {
			return ""
		}
		quotedMatched := make([]string, 0, len(matched))
		for _, n := range matched {
			quotedMatched = append(quotedMatched, fmt.Sprintf("'%s'", escapeSingleQuote(n)))
		}
		return strings.Join(quotedMatched, ", ")
	})

	// 清理多余空项与逗号
	line = cleanInlineArray(line)
	return line
}

// cleanInlineArray 清理行内数组 `[ ... ]` 因空替换可能产生的多余逗号。
func cleanInlineArray(s string) string {
	// [ , item ] -> [ item ]
	cleanStart := regexp.MustCompile(`\[\s*,+\s*`)
	s = cleanStart.ReplaceAllString(s, "[")
	// [ item, ] -> [ item ]
	cleanEnd := regexp.MustCompile(`\s*,+\s*\]`)
	s = cleanEnd.ReplaceAllString(s, "]")
	// item1, , item2 -> item1, item2
	cleanDouble := regexp.MustCompile(`,\s*,+`)
	for cleanDouble.MatchString(s) {
		s = cleanDouble.ReplaceAllString(s, ", ")
	}
	// proxies: [] -> proxies: [DIRECT]
	emptyArr := regexp.MustCompile(`proxies:\s*\[\s*\]`)
	s = emptyArr.ReplaceAllString(s, "proxies: [DIRECT]")
	return s
}

// filterNodeNames 按正则表达式或关键词过滤节点名。
func filterNodeNames(names []string, pattern string) []string {
	if pattern == "" {
		return names
	}
	re, err := regexp.Compile("(?i)" + pattern)
	matched := make([]string, 0, len(names))
	for _, n := range names {
		if err == nil {
			if re.MatchString(n) {
				matched = append(matched, n)
			}
		} else {
			if strings.Contains(strings.ToLower(n), strings.ToLower(pattern)) {
				matched = append(matched, n)
			}
		}
	}
	return matched
}

// getLeadingWhitespace 提取前导空白缩进。
func getLeadingWhitespace(s string) string {
	for i, r := range s {
		if r != ' ' && r != '\t' {
			return s[:i]
		}
	}
	return s
}

// BuildBase64 生成节点分享链接列表的 Base64（兜底，非 Clash 客户端）。
// 委托协议插件层的 FormatLink 统一生成，支持 VLESS / Hysteria 2 / SOCKS5 / HTTP。
func BuildBase64(nodes []contracts.ProxyNodeDTO) string {
	links := make([]string, 0, len(nodes))
	for i := range nodes {
		dto := &nodes[i]
		link, err := protocols.FormatLink(dto)
		if err != nil || link == "" {
			continue
		}
		links = append(links, link)
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n")))
}

// Hash 内容哈希（ETag 用）。
func Hash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// UserInfoHeader 生成 subscription-userinfo 头。
func UserInfoHeader(up, down, total, expire int64) string {
	if expire > 0 {
		return fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", up, down, total, expire)
	}
	return fmt.Sprintf("upload=%d; download=%d; total=%d", up, down, total)
}

// NodeName 生成节点名（服务器名 + 倍率 + 入站标签，如 '香港01 x1 | IEPL'）。
func NodeName(server *models.Server, inb *models.Inbound) string {
	ratioStr := ""
	if inb.Ratio > 0 {
		if inb.Ratio == float64(int64(inb.Ratio)) {
			ratioStr = fmt.Sprintf(" x%d", int64(inb.Ratio))
		} else {
			ratioStr = fmt.Sprintf(" x%g", inb.Ratio)
		}
	}
	if inb.Tag != "" {
		return fmt.Sprintf("%s%s | %s", server.Name, ratioStr, inb.Tag)
	}
	return fmt.Sprintf("%s%s", server.Name, ratioStr)
}

// projectInboundDTO 统一的订阅节点投影入口：按已决议的对外 host/port/name 与客户端 TLS 覆写生成 DTO。
func projectInboundDTO(inb *models.Inbound, host string, port int, name string, userUUID string, clientTLS *contracts.ClientTLSOverride, cert *models.Cert) *contracts.ProxyNodeDTO {
	plugin := protocols.Find(inb.Protocol)
	if plugin == nil {
		log.Printf("[subscribe] 入站 %s 协议 %q 未注册导出插件，跳过", inb.Tag, inb.Protocol)
		return nil
	}
	if strings.TrimSpace(host) == "" || port <= 0 {
		log.Printf("[subscribe] 入站 %s 解析出的对外地址或端口无效（host=%q, port=%d），跳过", inb.Tag, host, port)
		return nil
	}
	spec := contracts.DecodeInbound(inb)
	var inboundCertPin string
	var inboundCertAutoPin bool
	if cert != nil && cert.PinSHA256 != "" {
		inboundCertPin = cert.PinSHA256
	} else if spec.TLS != nil {
		inboundCertPin = strings.TrimSpace(spec.TLS.PinnedPeerCertSha256)
	}
	if spec.TLS != nil && spec.TLS.ClientPin != nil {
		inboundCertAutoPin = *spec.TLS.ClientPin
	} else if cert != nil && cert.PinSHA256 != "" {
		inboundCertAutoPin = cert.SelfSigned || (cert.CAID != nil && *cert.CAID != 0)
	} else {
		inboundCertAutoPin = inboundCertPin != ""
	}
	dto, err := plugin.ProjectClient(&contracts.ClientProjectionInput{
		Role:               contracts.RoleSubscription,
		Name:               name,
		Host:               host,
		Port:               port,
		Spec:               spec,
		ClientTLS:          clientTLS,
		InboundFlow:        inb.Flow,
		UserUUID:           userUUID,
		InboundCertPin:     inboundCertPin,
		InboundCertAutoPin: inboundCertAutoPin,
	})
	if err != nil {
		log.Printf("[subscribe] 入站 %s 投影订阅节点失败: %v，跳过", inb.Tag, err)
		return nil
	}
	if dto == nil {
		log.Printf("[subscribe] 入站 %s 协议参数不足以产出订阅节点（如 reality 缺 SNI/公钥），跳过", inb.Tag)
	}
	return dto
}

// BuildNodeDTO 将 Inbound 模型与 Server 模型直接转换为订阅导出用的 ProxyNodeDTO（直连场景）。
// clientTLS 为可选的客户端安全层覆写；nil 表示完全继承入站自身安全层。
func BuildNodeDTO(srv *models.Server, inb *models.Inbound, userUUID string, clientTLS *contracts.ClientTLSOverride) *contracts.ProxyNodeDTO {
	if srv == nil || inb == nil {
		return nil
	}
	return projectInboundDTO(inb, srv.Host, inb.Port, NodeName(srv, inb), userUUID, clientTLS, nil)
}

// ResolveAPSubscription 沿订阅管道解析用户接入点（AP）产出的订阅节点（/sub 实时订阅与画布预览同源）：
//  1. 寻路：若目标入站为 tunnel，防环递归追踪至落地承载协议入站；
//  2. 连接端点：默认基值取首跳（经 tunnel）或落地（直连）的 (Server.Host, Inbound.Port)，
//     AP 上的 CustomHost / CustomPort 覆写最高优先；最终 host 空或 port <= 0（如 UDS 未填对外端口）兜底跳过；
//  3. 客户端安全层：消费 AP 的 ClientTLSJSON（SNI / ALPN / uTLS / 证书校验模式 / Pin / VCN / ECH）及落地入站绑定证书，交协议插件决议。
//
// certMaps 为可选的证书映射（certID → models.Cert）；未传时仅退化为无法自动派生入站证书 Pin。
// 目标缺失 / 权限组过滤由调用方负责；此处仅解析，解析失败返回 nil。
func ResolveAPSubscription(ap *models.UserAccessPoint, srvMap map[uint64]models.Server, inbMap map[uint64]models.Inbound, userUUID string, certMaps ...map[uint64]models.Cert) *contracts.ProxyNodeDTO {
	if ap == nil || ap.TargetType != "inbound" || ap.TargetInboundID == nil {
		return nil
	}
	targetInb, ok := inbMap[*ap.TargetInboundID]
	if !ok {
		return nil
	}
	targetSrv, ok := srvMap[targetInb.ServerID]
	if !ok {
		return nil
	}

	firstHopSrv := targetSrv
	firstHopInb := targetInb

	// 四层直通管道寻路：若目标入站为 tunnel，沿 target_inbound_id 递归追溯终结承载协议的入站（VLESS / Hysteria 2）
	visited := make(map[uint64]bool)
	for targetInb.Type == models.InboundTypeTunnel || (targetInb.Type == models.InboundTypeForward && targetInb.Protocol == models.ProtocolTunnel) {
		visited[targetInb.ID] = true
		if targetInb.TargetInboundID == nil || *targetInb.TargetInboundID == 0 {
			// 管道草稿/未连线，不产出半成品节点
			return nil
		}
		nextInb, ok := inbMap[*targetInb.TargetInboundID]
		if !ok || visited[nextInb.ID] {
			// 落地入站不存在或检测到环路，跳过
			return nil
		}
		nextSrv, ok := srvMap[nextInb.ServerID]
		if !ok {
			return nil
		}
		targetInb = nextInb
		targetSrv = nextSrv
	}

	// 连接地址与端口基值：经 tunnel 取首跳，直连取落地；AP CustomHost/CustomPort 最高优先
	host := targetSrv.Host
	port := targetInb.Port
	if firstHopInb.Type == models.InboundTypeTunnel || (firstHopInb.Type == models.InboundTypeForward && firstHopInb.Protocol == models.ProtocolTunnel) {
		host = firstHopSrv.Host
		port = firstHopInb.Port
	}
	if h := strings.TrimSpace(ap.CustomHost); h != "" {
		host = h
	}
	if ap.CustomPort > 0 {
		port = ap.CustomPort
	}

	name := sanitizeNodeName(ap.Name)
	if name == "" {
		name = "未命名节点"
	}
	var targetCert *models.Cert
	if targetInb.CertID != nil && *targetInb.CertID != 0 && len(certMaps) > 0 && certMaps[0] != nil {
		if c, ok := certMaps[0][*targetInb.CertID]; ok {
			targetCert = &c
		}
	}
	dto := projectInboundDTO(&targetInb, host, port, name, userUUID, contracts.ClientTLSOverrideFromModel(ap.DecodeClientTLS()), targetCert)
	if dto != nil {
		if ipVer, ok := models.NormalizeIPVersion(ap.IPVersion); ok && ipVer != "" {
			dto.IPVersion = ipVer
		}
	}
	return dto
}
