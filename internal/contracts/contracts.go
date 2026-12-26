// Package contracts 定义系统统一纯数据契约（DTO）与扩展能力接口（Interfaces）。
// 契约层不依赖具体框架或 GORM 实现，也不依赖具体 Xray / Sing-box 实现；
// 为了承载业务接口，允许引用领域模型与协议 DTO，但保持单向依赖：
// contracts -> models/protocol，不能被上层具体实现反向依赖。
package contracts

import (
	"context"
	"time"
)

// ProxyNodeDTO 代理节点标准纯数据契约（订阅与代理导出时的公共模型）。
// 公共字段承载所有协议共有的连接信息；协议差异通过 Transport/Security/Auth/Features 扩展。
type ProxyNodeDTO struct {
	ID         uint64
	Name       string
	ServerHost string // 客户端连接的主机名/IP（由接入点或服务器 Host 决议）
	ServerPort int    // 客户端连接的端口（由接入点或入站端口决议）
	IPVersion  string // 可选 mihomo ip-version（""=不输出 | dual/ipv4/ipv6/ipv4-prefer/ipv6-prefer）
	Protocol   string // vless / vmess / trojan / ss / hysteria2 ...

	Transport *TransportOptions    // 传输层能力（tcp/xhttp/ws/grpc/quic...）
	Security  *SecurityOptions     // 安全层能力（none/tls/reality/ech...）
	Auth      *ClientCredentialDTO // 认证凭证（UUID/Password/Cipher...）
	Features  []string             // 专有特性，如 ["vision", "mux", "brutal"]
}

// TransportOptions 传输层通用扩展点。
type TransportOptions struct {
	Network string            // tcp, xhttp, ws, grpc, quic ...
	Path    string            // 传输设置单一来源（xhttpSettings.path），订阅与反代必须同值
	Host    string            // HTTP Host 头（xhttpSettings.host 单一来源）
	Mode    string            // XHTTP mode (auto, stream-up, packet-up)
	Opts    map[string]string // 附加传输参数

	// 后续新传输扩展字段追加到这里，不污染 ProxyNodeDTO 公共结构。
}

// ECHClientOptions 客户端 ECH（Encrypted Client Hello）参数。
type ECHClientOptions struct {
	Enabled         bool
	Config          string // 纯 base64 ECHConfigList 或 Xray "domain+dns"
	QueryServerName string // mihomo ech-opts.query-server-name（DNS 查询域名）
}

// SecurityOptions 安全层通用扩展点。
type SecurityOptions struct {
	Type                 string            // none, tls, reality
	SNI                  string            // 客户端 SNI（接入点覆写 → 入站 serverName → 生效 Host）
	ALPN                 []string          // 显式 ALPN 列表（如 ["h3"] / ["h2"] / ["http/1.1"]）
	AllowInsecure        bool              // 是否跳过证书校验
	Fingerprint          string            // 客户端 utls 指纹（client-fingerprint / fp；空视为 chrome）
	PinnedPeerCertSha256 string            // 证书指纹固定（hex SHA-256，逗号分隔；mihomo fingerprint / 链接 pcs）
	DisableSystemRoot    bool              // 禁用系统根证书
	VerifyPeerCertByName string            // 按名验签（mihomo name-cert-verify / 链接 vcn）
	CACertFile           string            // 自定义 CA 证书路径
	CACert               string            // 自定义 CA 证书 PEM 内容
	ECH                  *ECHClientOptions // ECH 客户端配置
	Reality              *RealityOptions
}

// RealityOptions REALITY 专有扩展参数。
type RealityOptions struct {
	PublicKey string
	ShortID   string
	// SupportMLKEM 客户端是否在 ClientHello 中携带 X25519MLKEM768 keyshare。
	// 这是派生值而非入站字段：Xray ≥26.9.8 的 REALITY 服务端强制要求该 keyshare，
	// 而 mihomo 默认主动剥离（为兼容旧服务端）——不开启则新内核上认证必然失败。
	// 旧内核/旧客户端忽略该参数，开启无副作用，故面板统一派生为 true。
	SupportMLKEM bool
}

// NewRealityOptions 构造 REALITY 客户端参数并落实面板默认策略（SupportMLKEM 开启）。
// 所有投影的 DTO 都必须经由此构造函数生成，避免漏设导致订阅静默丢失 keyshare。
func NewRealityOptions(publicKey, shortID string) *RealityOptions {
	return &RealityOptions{PublicKey: publicKey, ShortID: shortID, SupportMLKEM: true}
}

// ClientCredentialDTO 客户端认证凭证 DTO。
// 这里放“大多数代理协议会用到的通用认证字段”，具体协议用不到就留空；
// 更冷门的协议专属字段放入 Extra，避免公共结构被协议写死。
type ClientCredentialDTO struct {
	User           string         // SOCKS / HTTP username
	UUID           string         // VLESS / VMess
	Password       string         // Trojan / Shadowsocks / SOCKS / HTTP / Hysteria
	Cipher         string         // VMess cipher / Shadowsocks cipher
	AlterID        int            // VMess alterId
	Flow           string         // VLESS flow (xtls-rprx-vision, ...)
	Encryption     string         // VLESS 新 encryption / 其他协议的 encryption 选项
	PacketEncoding string         // vless/vmess packet-encoding
	Plugin         string         // Shadowsocks plugin
	PluginOpts     map[string]any // Shadowsocks plugin-opts
	Extra          map[string]any // 未来协议特别字段
}

// UserSummaryDTO 用户状态摘要 DTO。
type UserSummaryDTO struct {
	ID          uint64
	Email       string
	UUID        string
	Status      int // 1: 正常, 0: 禁用
	PlanID      uint64
	TrafficUsed int64
	TrafficMax  int64
	ExpireTime  *time.Time
}

// ExportOptions 订阅导出器选项。
type ExportOptions struct {
	Template  string // Clash/订阅模板；其他导出器可忽略
	PanelHost string // 面板域名，用于模板中的 $PANEL_HOST$ 等占位符
}

// SubscriptionExporter 订阅导出器插件接口。
type SubscriptionExporter interface {
	FormatKey() string // "clash", "sing-box", "base64", "surge"
	MatchUserAgent(ua string) bool
	Export(ctx context.Context, user UserSummaryDTO, nodes []ProxyNodeDTO, opts ExportOptions) (content string, contentType string, err error)
}
