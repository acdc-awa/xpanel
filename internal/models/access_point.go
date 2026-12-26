package models

import (
	"encoding/json"
	"strings"
	"time"
)

// 客户端证书校验模式（AccessPointClientTLS.CertVerifyMode）。
const (
	CertVerifyInherit    = ""            // 继承入站（自签/托管 CA 自动默认 Pin 叶子，外部公信证书走系统 CA）
	CertVerifySystem     = "system"      // 显式系统 CA 校验（适合套 CDN / Nginx 反代）
	CertVerifyInboundPin = "inbound_pin" // 显式固定入站绑定证书的叶子 Pin
	CertVerifyCustomPin  = "custom_pin"  // 自定义 SHA-256 指纹固定
	CertVerifyInsecure   = "insecure"    // 跳过证书校验（skip-cert-verify / allowInsecure）
)

// 接入点出站/连接 IP 版本策略（mihomo 通用字段 ip-version）。
// 空串表示不输出该字段，遵循客户端默认行为（mihomo 默认 dual）。
const (
	IPVersionAuto       = ""
	IPVersionDual       = "dual"
	IPVersionIPv4       = "ipv4"
	IPVersionIPv6       = "ipv6"
	IPVersionIPv4Prefer = "ipv4-prefer"
	IPVersionIPv6Prefer = "ipv6-prefer"
)

// NormalizeIPVersion 归一化并校验 ip-version 枚举值；非法值返回 ("", false)。
func NormalizeIPVersion(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case IPVersionAuto, IPVersionDual, IPVersionIPv4, IPVersionIPv6, IPVersionIPv4Prefer, IPVersionIPv6Prefer:
		return v, true
	default:
		return "", false
	}
}

// AccessPointClientTLS 接入点客户端安全层（TLS）配置（落库 JSON，零值即完全继承入站）。
// 仅在订阅生成（RoleSubscription）时生效；节点间互联（RolePeer）完全忽略。
type AccessPointClientTLS struct {
	// 安全层模式：""（继承入站）| "tls" | "none"
	Security string `json:"security,omitempty"`

	// 常用客户端 TLS 项
	SNI            string   `json:"sni,omitempty"`              // 客户端 SNI；留空按回退链推导
	ALPN           []string `json:"alpn,omitempty"`             // 如 ["h3"] / ["h2"] / ["http/1.1"] / ["h2","http/1.1"]
	Fingerprint    string   `json:"fingerprint,omitempty"`      // uTLS 指纹（chrome/firefox/safari/...；""=继承入站，缺省 chrome）
	CertVerifyMode string   `json:"cert_verify_mode,omitempty"` // 证书校验模式：""=继承入站 | "system" | "inbound_pin" | "custom_pin" | "insecure"
	AllowInsecure  bool     `json:"allow_insecure,omitempty"`   // 跳过证书校验（skip-cert-verify / allowInsecure=1，与 CertVerifyMode="insecure" 同步）

	// 进阶客户端 TLS 项
	PinnedPeerCertSha256 string `json:"pinned_peer_cert_sha256,omitempty"` // 证书 SHA-256 Pin（逗号分隔；mihomo fingerprint / 链接 pcs / hy2 pinSHA256）
	VerifyPeerCertByName string `json:"verify_peer_cert_by_name,omitempty"` // 按名验签（mihomo name-cert-verify / 链接 vcn）
	ECHEnabled           bool   `json:"ech_enabled,omitempty"`              // 是否启用 ECH
	ECHConfig            string `json:"ech_config,omitempty"`               // 纯 base64 ECHConfigList 或 Xray "domain+dns"
	ECHQueryServerName   string `json:"ech_query_server_name,omitempty"`    // mihomo ech-opts.query-server-name（DNS 查 HTTPS 记录域名）
}

// Normalize 清洗并归一化客户端 TLS 配置：去空白、ALPN 去空去重、证书校验模式互斥清理、关闭 ECH 时清理子项。
func (c *AccessPointClientTLS) Normalize() {
	if c == nil {
		return
	}
	c.Security = strings.ToLower(strings.TrimSpace(c.Security))
	c.SNI = strings.TrimSpace(c.SNI)
	c.Fingerprint = strings.TrimSpace(c.Fingerprint)
	c.CertVerifyMode = strings.ToLower(strings.TrimSpace(c.CertVerifyMode))
	c.PinnedPeerCertSha256 = strings.TrimSpace(c.PinnedPeerCertSha256)
	c.VerifyPeerCertByName = strings.TrimSpace(c.VerifyPeerCertByName)
	c.ECHConfig = strings.TrimSpace(c.ECHConfig)
	c.ECHQueryServerName = strings.TrimSpace(c.ECHQueryServerName)

	// 兼容存量数据（未写入 cert_verify_mode 时，按旧字段推导；同时填了 Pin 和 AllowInsecure 时以 Pin 为准更安全）
	if c.CertVerifyMode == CertVerifyInherit {
		if c.PinnedPeerCertSha256 != "" {
			c.CertVerifyMode = CertVerifyCustomPin
		} else if c.AllowInsecure {
			c.CertVerifyMode = CertVerifyInsecure
		}
	}

	// 按证书校验模式执行互斥清理
	switch c.CertVerifyMode {
	case CertVerifyInsecure:
		c.AllowInsecure = true
		c.PinnedPeerCertSha256 = ""
		c.VerifyPeerCertByName = ""
	case CertVerifyCustomPin:
		c.AllowInsecure = false
	case CertVerifySystem, CertVerifyInboundPin, CertVerifyInherit:
		c.AllowInsecure = false
		c.PinnedPeerCertSha256 = ""
	}

	if len(c.ALPN) > 0 {
		seen := make(map[string]bool, len(c.ALPN))
		clean := make([]string, 0, len(c.ALPN))
		for _, item := range c.ALPN {
			v := strings.TrimSpace(item)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			clean = append(clean, v)
		}
		if len(clean) == 0 {
			c.ALPN = nil
		} else {
			c.ALPN = clean
		}
	} else {
		c.ALPN = nil
	}

	if !c.ECHEnabled {
		c.ECHConfig = ""
		c.ECHQueryServerName = ""
	}
}

// IsZero 判断配置是否全为零值（即完全继承入站安全层，无任何接入点覆写）。
func (c *AccessPointClientTLS) IsZero() bool {
	if c == nil {
		return true
	}
	return c.Security == "" &&
		c.SNI == "" &&
		len(c.ALPN) == 0 &&
		c.Fingerprint == "" &&
		c.CertVerifyMode == "" &&
		!c.AllowInsecure &&
		c.PinnedPeerCertSha256 == "" &&
		c.VerifyPeerCertByName == "" &&
		!c.ECHEnabled &&
		c.ECHConfig == "" &&
		c.ECHQueryServerName == ""
}

// EncodeClientTLS 归一化并序列化客户端 TLS 配置；nil 或全零值返回空串。
func EncodeClientTLS(cfg *AccessPointClientTLS) string {
	if cfg == nil {
		return ""
	}
	cp := *cfg
	if len(cfg.ALPN) > 0 {
		cp.ALPN = append([]string(nil), cfg.ALPN...)
	}
	cp.Normalize()
	if cp.IsZero() {
		return ""
	}
	b, err := json.Marshal(&cp)
	if err != nil {
		return ""
	}
	return string(b)
}

// UserAccessPoint 用户接入点（订阅与客户端对外配置的唯一真源：命名 + 权限组白名单 + 连接端点 + 客户端 TLS 覆写）。
type UserAccessPoint struct {
	ID              uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Name            string    `gorm:"type:varchar(128);not null" json:"name"`                    // 接入点显示名称，如 "香港直连 H3"
	CustomHost      string    `gorm:"type:varchar(255);default:''" json:"custom_host,omitempty"` // 可选自定义连接域名/IP（留空继承服务器 Host）
	CustomPort      int       `gorm:"default:0" json:"custom_port,omitempty"`                    // 可选自定义连接端口（0=继承目标入站端口；UDS 目标必填）
	IPVersion       string    `gorm:"column:ip_version;type:varchar(16);default:''" json:"ip_version,omitempty"` // 可选 mihomo ip-version（""=不输出 | dual/ipv4/ipv6/ipv4-prefer/ipv6-prefer）
	ClientTLSJSON   string    `gorm:"column:client_tls_json;type:text;default:''" json:"-"`      // 客户端 TLS 覆写 JSON（对外以结构化 client_tls 暴露）
	TargetType      string    `gorm:"type:varchar(32);not null;default:''" json:"target_type"`   // "inbound" | ""（2026-08-24 起 L4 中转建模退役，端点由 CustomHost/Port 覆写表达）
	TargetInboundID *uint64   `gorm:"index" json:"target_inbound_id"`                            // 连线目标入站 ID
	Enabled         bool      `gorm:"not null;default:true" json:"enabled"`
	Remark          string    `gorm:"type:varchar(255)" json:"remark"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (UserAccessPoint) TableName() string {
	return "user_access_points"
}

// DecodeClientTLS 解析接入点上的客户端 TLS 覆写；未配置或全零值时返回 nil。
func (ap *UserAccessPoint) DecodeClientTLS() *AccessPointClientTLS {
	if ap == nil || strings.TrimSpace(ap.ClientTLSJSON) == "" {
		return nil
	}
	var cfg AccessPointClientTLS
	if err := json.Unmarshal([]byte(ap.ClientTLSJSON), &cfg); err != nil {
		return nil
	}
	cfg.Normalize()
	if cfg.IsZero() {
		return nil
	}
	return &cfg
}

// PermissionGroupAccessPoint 权限组与用户接入点的多对多关联（显式白名单权限模型）。
// SortOrder 为组内展示优先级（2026-09-03）：订阅按「用户生效组」的绑定序输出节点，
// 同一接入点绑定多组时可在各组内排不同顺位；值小的在前，同值回退绑定 ID 稳定序。
type PermissionGroupAccessPoint struct {
	PermissionGroupID uint64 `gorm:"primaryKey;autoIncrement:false" json:"permission_group_id"`
	AccessPointID     uint64 `gorm:"primaryKey;autoIncrement:false;index" json:"access_point_id"`
	SortOrder         int    `gorm:"not null;default:0" json:"sort_order"`
}

func (PermissionGroupAccessPoint) TableName() string {
	return "permission_group_access_points"
}
