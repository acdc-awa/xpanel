package contracts

import (
	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
)

// ClientTLSOverride 接入点客户端安全层（TLS）覆写参数（仅 RoleSubscription 消费）。
// 零值字段表示沿用入站自身配置或默认回退链；RolePeer 节点间互联完全忽略本结构。
type ClientTLSOverride struct {
	Security             string   // ""=继承入站 | "tls" | "none"
	SNI                  string
	ALPN                 []string
	Fingerprint          string
	CertVerifyMode       string // ""=继承入站 | "system" | "inbound_pin" | "custom_pin" | "insecure"
	AllowInsecure        bool
	PinnedPeerCertSha256 string
	VerifyPeerCertByName string
	ECH                  *ECHClientOptions
}

// ClientTLSOverrideFromModel 将落库模型 models.AccessPointClientTLS 转为契约覆写结构；
// nil 或全零值时返回 nil。
func ClientTLSOverrideFromModel(cfg *models.AccessPointClientTLS) *ClientTLSOverride {
	if cfg == nil || cfg.IsZero() {
		return nil
	}
	out := &ClientTLSOverride{
		Security:             cfg.Security,
		SNI:                  cfg.SNI,
		Fingerprint:          cfg.Fingerprint,
		CertVerifyMode:       cfg.CertVerifyMode,
		AllowInsecure:        cfg.AllowInsecure,
		PinnedPeerCertSha256: cfg.PinnedPeerCertSha256,
		VerifyPeerCertByName: cfg.VerifyPeerCertByName,
	}
	if len(cfg.ALPN) > 0 {
		out.ALPN = append([]string(nil), cfg.ALPN...)
	}
	if cfg.ECHEnabled {
		out.ECH = &ECHClientOptions{
			Enabled:         true,
			Config:          cfg.ECHConfig,
			QueryServerName: cfg.ECHQueryServerName,
		}
	}
	return out
}

// EndpointRole 区分客户端投影语义。
type EndpointRole string

const (
	RoleSubscription EndpointRole = "subscription" // 用户客户端订阅（消费接入点客户端 TLS 覆写）
	RolePeer         EndpointRole = "peer"         // 节点间互联（消费 RefTarget 内部真实地址与 InternalUUID）
)

// CredentialKind 凭证语义（决定服务端用户元素与客户端凭证字段）。
type CredentialKind string

const (
	CredentialUUID     CredentialKind = "uuid"     // vless / vmess
	CredentialPassword CredentialKind = "password" // hysteria / trojan / ss / socks / http
)

// FieldRole 字段角色：决定 sanitize 剥离与订阅消费。
type FieldRole string

const (
	RoleServerOnly FieldRole = "server" // 只进服务端配置（如 realitySettings.privateKey）
	RoleClientOnly FieldRole = "client" // 只进客户端（如 fingerprint）
	RoleBoth       FieldRole = "both"
)

// LayerSegment 某一层上的协议专有具名段。
type LayerSegment struct {
	Layer string // "settings" | "stream" | "sniffing"
	Key   string // "xhttpSettings" / "hysteriaSettings" / "finalmask" / "realitySettings"
	Role  FieldRole
}

// ProtocolDescriptor 协议能力描述符（纯数据；生成/校验/订阅/前端共用）。
type ProtocolDescriptor struct {
	Name  string // Xray 的 protocol 字符串："vless" / "hysteria" / ...
	Label string // 前端显示名

	Networks   []string // 允许的传输：{"tcp","xhttp"} / {"hysteria"}
	Securities []string // 允许的安全层：{"reality","tls","none"} / {"tls"}

	// 非空 = 该协议强绑定此值，前端不可选、生成期强制。
	ForceNetwork  string // hysteria → "hysteria"
	ForceSecurity string // hysteria → "tls"

	Credential  CredentialKind
	SupportsUDP bool
	HotSync     bool   // 能否 gRPC 热更（决定用户变更走热更还是整配置重推）
	AccountType string // agent 侧 account 的 Go 类型标识："vless" / "hysteria"

	InboundTypes []string       // 允许的入站角色：{"user","relay"} / {"user"}
	Segments     []LayerSegment // 该协议的专有段（供 sanitize/订阅/前端）
}

// ClientProjectionInput 统一客户端投影输入。
type ClientProjectionInput struct {
	Role EndpointRole // subscription | peer

	// 订阅视角（RoleSubscription）：节点名/对外地址/端口已由订阅服务决议
	Name               string
	Host               string
	Port               int
	Spec               *InboundSpec       // 入站统一解码结果
	ClientTLS          *ClientTLSOverride // 接入点客户端安全层覆写（nil = 完全继承入站）
	InboundFlow        string             // 入站级 Flow
	UserUUID           string             // 用户凭证原料
	InboundCertPin     string             // 落地入站绑定证书的叶子 DER SHA-256（供继承/固定入站 Pin 使用）
	InboundCertAutoPin bool               // 落地入站绑定证书是否默认自动 Pin（自签或托管 CA 签发为 true）

	// 节点互联视角（RolePeer）：中转出站引用的真实目标节点信息
	RefTarget *RefTarget
	// 出站专属机间认证凭据（Per-Outbound InternalUUID）
	OutboundUUID string
	// TlsVerifyMode 出站显式配置的验证模式（"" = 自动/优先CA, "ca" = 强制CA验签, "pin" = 强制Pin）
	TlsVerifyMode string
}

// ServerOverrides 协议插件对服务端入站结构的规范化结果（纯数据，不修改入参 spec）。
// nil 字段表示该层无需修正：Settings 为 nil 时沿用 spec.Settings，Stream 为 nil 时沿用 spec.Stream。
// Stream 是「覆盖键」而不是完整替换：插件只声明该协议强制/派生的键。
type ServerOverrides struct {
	Settings map[string]any
	Stream   map[string]any
}

// ProtocolPlugin 协议插件：同一协议的「服务端规范化 / 服务端用户注入 / 用户 flow 决议 /
// 客户端投影 / 入站校验 / 能力描述」内聚一处。新增协议 = 实现本接口并注册。
type ProtocolPlugin interface {
	Protocol() string // "vless" / "hysteria" ...
	Descriptor() ProtocolDescriptor

	// NormalizeServer 服务端生成前的协议级规范化（纯函数：不读写 DB/文件，不修改入参）。
	// 负责落实协议强约束与派生默认（如 VLESS decryption 归一、Hysteria 2 强制
	// network/security/version）。返回 nil 表示无需修正。
	NormalizeServer(spec *InboundSpec) (*ServerOverrides, error)

	// ServerUsers 生成服务端入站用户数组：返回「挂载键名」+「元素切片」+「error」。
	// 如 vless 返回 key="clients", items=[{id,email,flow,limit}], err=nil。
	ServerUsers(users []protocol.User, spec *InboundSpec) (key string, items []any, err error)

	// ProjectClient 统一客户端端点投影（按 role 区分 subscription / peer）。
	ProjectClient(in *ClientProjectionInput) (*ProxyNodeDTO, error)

	// ResolveFlow 决议用户在该入站上的 flow（生成侧盖戳与订阅侧同源）。
	ResolveFlow(spec *InboundSpec, inboundFlow string) string

	// ResolveRelayFlow 决议机间中继凭据的 flow（仅服务端注入使用）。
	// 与商业用户的 ResolveFlow 分开：中继链路在 tls / vlessenc 下同样需要 vision。
	ResolveRelayFlow(spec *InboundSpec, inboundFlow string) string

	// ValidateInbound 入站保存时的协议级校验（在 JSON 可解析校验之上）。
	ValidateInbound(spec *InboundSpec) error

	// FormatLink 格式化为该协议的标准订阅 URL（如 vless://...）。
	FormatLink(dto *ProxyNodeDTO) (string, error)

	// RenderOutbound 渲染为 Xray 客户端出站结构 map（含 settings 与 streamSettings）。
	RenderOutbound(dto *ProxyNodeDTO) (map[string]any, error)
}

// PluginRegistry 协议插件注册表：按协议名注册/查找。
type PluginRegistry struct {
	plugins []ProtocolPlugin
}

// NewPluginRegistry 创建空注册表。
func NewPluginRegistry() *PluginRegistry {
	return &PluginRegistry{}
}

// Register 注册插件；后注册的同名插件覆盖之前的同名项。
func (r *PluginRegistry) Register(p ProtocolPlugin) {
	if p == nil {
		return
	}
	for i, old := range r.plugins {
		if old.Protocol() == p.Protocol() {
			r.plugins[i] = p
			return
		}
	}
	r.plugins = append(r.plugins, p)
}

// Find 按协议名查找插件；未找到返回 nil。
func (r *PluginRegistry) Find(proto string) ProtocolPlugin {
	for _, p := range r.plugins {
		if p.Protocol() == proto {
			return p
		}
	}
	return nil
}

// RegisteredProtocols 返回所有已注册的协议名。
func (r *PluginRegistry) RegisteredProtocols() []string {
	res := make([]string, 0, len(r.plugins))
	for _, p := range r.plugins {
		res = append(res, p.Protocol())
	}
	return res
}
