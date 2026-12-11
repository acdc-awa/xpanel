// Package protocols 协议插件注册表：同一协议的服务端注入与客户端映射内聚于一个插件。
// 新增协议 = 新增一个实现 contracts.ProtocolPlugin 的文件并在 init 注册，
// 生成（xray driver）、订阅（subscribe）、取数（services）三侧自动获得该协议能力。
package protocols

import (
	"fmt"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/models"
)

var registry = contracts.NewPluginRegistry()

func init() {
	registry.Register(VLESSPlugin{})
	registry.Register(HysteriaPlugin{})
}

// Find 按协议名查找插件；未注册返回 nil。
func Find(proto string) contracts.ProtocolPlugin {
	return registry.Find(proto)
}

// RenderOutbound 将统一中性 ProxyNodeDTO 渲染为 Xray 客户端出站结构 map。
func RenderOutbound(dto *contracts.ProxyNodeDTO) (map[string]any, error) {
	if dto == nil {
		return nil, fmt.Errorf("DTO 不能为空")
	}
	p := Find(dto.Protocol)
	if p == nil {
		return nil, fmt.Errorf("暂不支持将协议 %q 渲染为出站配置", dto.Protocol)
	}
	return p.RenderOutbound(dto)
}

// FormatLink 将统一中性 ProxyNodeDTO 导出为对应协议的标准订阅链接。
func FormatLink(dto *contracts.ProxyNodeDTO) (string, error) {
	if dto == nil {
		return "", fmt.Errorf("DTO 不能为空")
	}
	p := Find(dto.Protocol)
	if p == nil {
		return "", fmt.Errorf("暂不支持将协议 %q 格式化为订阅链接", dto.Protocol)
	}
	return p.FormatLink(dto)
}

// RegisteredProtocols 获取所有已注册的协议名列表。
func RegisteredProtocols() []string {
	return registry.RegisteredProtocols()
}

// NormalizeServer 调用协议插件的服务端规范化；未注册协议原样透传
// （与历史行为一致：真正拒绝发生在 ServerUsers，未知协议无法注入用户）。
func NormalizeServer(proto string, spec *contracts.InboundSpec) (*contracts.ServerOverrides, error) {
	if p := Find(proto); p != nil {
		return p.NormalizeServer(spec)
	}
	return nil, nil
}

// ServerUsers 按协议生成服务端入站用户数组及挂载键名。
// 未注册协议显式报错拒绝（Fail-Closed 铁律，坚决杜绝静默注入假 UUID 或丢节点）。
func ServerUsers(proto string, users []protocol.User, spec *contracts.InboundSpec) (string, []any, error) {
	p := Find(proto)
	if p == nil {
		return "", nil, fmt.Errorf("协议 %q 未注册协议插件", proto)
	}
	return p.ServerUsers(users, spec)
}

// ResolveFlow 按协议决议用户 flow（生成侧盖戳与订阅侧同源）；
// 未注册协议返回空（flow 是 VLESS 语义，不应泄漏到其他协议）。
func ResolveFlow(proto string, spec *contracts.InboundSpec, inboundFlow string) string {
	if p := Find(proto); p != nil {
		return p.ResolveFlow(spec, inboundFlow)
	}
	return ""
}

// ResolveRelayFlow 按协议决议机间中继凭据的 flow（服务端注入）。
// 未注册协议返回空。
func ResolveRelayFlow(proto string, spec *contracts.InboundSpec, inboundFlow string) string {
	if p := Find(proto); p != nil {
		return p.ResolveRelayFlow(spec, inboundFlow)
	}
	return ""
}

// ApplyPeerTLSValidation 统一处理机间互联 Peer 出站的 TLS 校验配置（支持 Pin 与 托管 CA 验签）。
func ApplyPeerTLSValidation(dto *contracts.ProxyNodeDTO, in *contracts.ClientProjectionInput, defaultServerName string) {
	if dto == nil || in == nil || in.RefTarget == nil || dto.Security == nil || dto.Security.Type != "tls" {
		return
	}
	target := in.RefTarget
	serverName := defaultServerName
	if target.TargetCertDomain != "" {
		serverName = target.TargetCertDomain
	}
	dto.Security.SNI = serverName

	// 托管 CA 验签材料：新 agent 走文件（push_ca 落盘），旧 agent 走内联 PEM。
	hasCA := target.CACert != "" || target.CACertFile != ""
	useCA := false
	if in.TlsVerifyMode == "ca" {
		useCA = hasCA
	} else if in.TlsVerifyMode == "pin" {
		useCA = false
	} else {
		// 自动模式：目标入站绑定证书若关联托管 CA，则优先采用 CA 验签
		useCA = hasCA
	}

	if useCA {
		if target.CACertFile != "" {
			dto.Security.CACertFile = target.CACertFile
			dto.Security.CACert = ""
		} else {
			dto.Security.CACert = target.CACert
		}
		dto.Security.DisableSystemRoot = true
		dto.Security.VerifyPeerCertByName = serverName
		if dto.Auth != nil && dto.Auth.Extra != nil {
			delete(dto.Auth.Extra, "CertPin")
		}
	} else if target.CertPin != "" {
		if dto.Auth != nil && dto.Auth.Extra != nil {
			dto.Auth.Extra["CertPin"] = target.CertPin
		}
	}
}

// ApplySubscriptionTLSVerify 统一决议客户端订阅（RoleSubscription）的 TLS 证书校验参数
// （AllowInsecure / PinnedPeerCertSha256 / VerifyPeerCertByName），确保 VLESS 与 Hysteria 2 语义一致且严格互斥。
func ApplySubscriptionTLSVerify(dto *contracts.ProxyNodeDTO, in *contracts.ClientProjectionInput, inheritInboundTLS bool) {
	if dto == nil || in == nil || dto.Security == nil || dto.Security.Type != "tls" {
		return
	}
	dto.Security.AllowInsecure = false
	dto.Security.PinnedPeerCertSha256 = ""
	dto.Security.VerifyPeerCertByName = ""

	mode := models.CertVerifyInherit
	if in.ClientTLS != nil {
		mode = in.ClientTLS.CertVerifyMode
		if mode == models.CertVerifyInherit {
			if in.ClientTLS.PinnedPeerCertSha256 != "" {
				mode = models.CertVerifyCustomPin
			} else if in.ClientTLS.AllowInsecure {
				mode = models.CertVerifyInsecure
			}
		}
	}

	switch mode {
	case models.CertVerifyInsecure:
		dto.Security.AllowInsecure = true
		return
	case models.CertVerifySystem:
		// 显式系统 CA 校验：不下发 Pin 也不跳过校验
	case models.CertVerifyInboundPin:
		if inheritInboundTLS && in.InboundCertPin != "" {
			dto.Security.PinnedPeerCertSha256 = in.InboundCertPin
		}
	case models.CertVerifyCustomPin:
		if in.ClientTLS != nil && in.ClientTLS.PinnedPeerCertSha256 != "" {
			dto.Security.PinnedPeerCertSha256 = in.ClientTLS.PinnedPeerCertSha256
		}
	default: // models.CertVerifyInherit
		if inheritInboundTLS {
			if in.InboundCertAutoPin && in.InboundCertPin != "" {
				dto.Security.PinnedPeerCertSha256 = in.InboundCertPin
			} else if in.Spec != nil && in.Spec.TLS != nil && in.Spec.TLS.AllowInsecure {
				// 兼容历史入站仍残留 allowInsecure=true 且未绑定私有证书的情况
				dto.Security.AllowInsecure = true
				return
			}
		}
	}

	if in.ClientTLS != nil && in.ClientTLS.VerifyPeerCertByName != "" {
		dto.Security.VerifyPeerCertByName = in.ClientTLS.VerifyPeerCertByName
	}
}
