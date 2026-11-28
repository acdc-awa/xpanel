package models

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ServerTypeXray 托管 Xray-core 计算节点（默认服务器类型；l4_relay 已于 2026-08-24 退役）。
const ServerTypeXray = "xray"

// Server 节点服务器（对应 §5 servers）。
type Server struct {
	ID         uint64 `gorm:"primaryKey" json:"id"`
	ServerType string `gorm:"size:32;default:xray" json:"server_type"` // xray（托管节点；l4_relay 已于 2026-08-24 退役）
	Name       string `gorm:"size:64;not null" json:"name"`
	Host       string `gorm:"size:255;not null" json:"host"`
	NodeID     string `gorm:"size:32;uniqueIndex;not null" json:"node_id"`
	Secret     string `gorm:"size:64;not null" json:"-"`
	Location   string `gorm:"size:64" json:"location"`
	Remark     string `gorm:"size:255" json:"remark"`
	// VPS 到期日（纯日历日 YYYY-MM-DD，空=未设置）。续费日是"哪一天"而不是某一瞬，
	// 故全程不存时刻、不做时区换算——一旦存成时刻，同一日期在不同展示时区会漂成前后一天。
	ExpireAt     string `gorm:"size:10" json:"expire_at"`
	BillingCycle string `gorm:"size:32" json:"billing_cycle"`                   // 计费周期（月付/季付/年付/一次性 等或自定义）
	Price        string `gorm:"size:64" json:"price"`                           // 价格 / 续费金额（如 $5.99 / ¥35 / 120/年）
	IDCAddress   string `gorm:"column:idc_address;size:255" json:"idc_address"` // IDC 地址 / 服务商控制台链接
	// 网卡周期流量统计（2026-11-15）：服务器卡/概览展示「本周期用了多少」。
	// 数据源是节点上报的累计物理网卡 Rx/Tx 字节（agent collector），与 xray 用户流量无关。
	//   - NICResetPeriod 非空 = 流量周期与计费周期独立，按到期日（expire_at）为锚点滚动；
	//     空 = 跟随计费周期（billing_cycle + expire_at 推导），推导不出按自然月。
	//   - 有起点且 NICCycleDays>0 = 固定天数周期；有起点、天数为 0 = 按计费周期长度（识别不出按 1 个月）。
	//     NICCycleStart 是与 NICResetPeriod 互斥的存量逃生口（自定义起点），两者同时为空时完全走自动，
	//     存量服务器升级后行为一致。
	NICResetPeriod        string `gorm:"column:nic_reset_period;size:16;default:''" json:"nic_reset_period"`         // 流量重置周期：''/natural_month/1m/3m/6m
	NICCycleStart         string `gorm:"column:nic_cycle_start;size:10" json:"nic_cycle_start"`                      // 存量：统计周期起点 YYYY-MM-DD（空=自动）
	NICCycleDays          int    `gorm:"column:nic_cycle_days;default:0" json:"nic_cycle_days"`                      // 存量：固定天数周期（0=按计费周期长度）
	NICQuotaGB            int64  `gorm:"column:nic_quota_gb;default:0" json:"nic_quota_gb"`                          // 每周期流量额度（GB，0=不限）
	NICQuotaDirection     string `gorm:"column:nic_quota_direction;size:8;default:total" json:"nic_quota_direction"` // 额度口径：total/rx/tx/max
	Status                int    `gorm:"default:0;index" json:"status"`                                              // 0 离线 1 在线
	SortOrder             int    `gorm:"default:0;index" json:"sort_order"`                                          // 排序序号（数字越小越靠前，默认 0）
	ShowInAvailability    bool   `gorm:"column:show_in_availability;default:false" json:"show_in_availability"`      // 是否在用户端「节点可用性」栏目展示（默认关闭）
	PublicName            string `gorm:"column:public_name;size:64" json:"public_name"`                              // 用户端可用性栏目对外展示名（留空时回退为地区+服务器名）
	DefaultOutboundTag    string `gorm:"size:64;default:direct" json:"default_outbound_tag"`                         // 默认出口（路由未命中时的出站标签）
	RoutingDomainStrategy string `gorm:"size:32;default:AsIs" json:"routing_domain_strategy"`                        // 路由域名策略 AsIs/IPIfNonMatch/IPOnDemand
	// 出站域名解析策略不在此建模：它是出站级属性，唯一入口是出站编辑器，
	// 落点 = ServerOutbound.StreamSettingsJSON 的 sockopt.domainStrategy
	// （settings.domainStrategy 自 xray v26.9.8 起废弃）。历史上的服务器级
	// default_outbound_domain_strategy 列已移除，存量值由 migrateDefaultOutboundDSIntoOutbounds 并入出站。
	AgentVersion string `gorm:"size:32" json:"agent_version"` // 节点心跳上报的 agent 版本（旧 agent 为空）
	// AgentCaps 节点能力声明（心跳上报，逗号分隔；旧 agent 为空）。
	// 主控据此选择只在新 agent 上可行的配置形态（当前仅 push_ca → 出站 CA 用 certificateFile）。
	AgentCaps   string `gorm:"size:128" json:"agent_caps"`
	XrayRunning bool   `gorm:"default:false" json:"xray_running"` // 节点心跳上报的 xray 进程运行状态（旧 agent 不上报，保持上次值）
	// xray 启动失败可观测性（2026-09-21）：节点把"为什么没起来"带回主控，面板直接显示，
	// 不必再 SSH 翻 journalctl。旧 agent 不发这些字段（空值保持，不覆盖）。
	XrayState     string     `gorm:"size:16" json:"xray_state"`       // running / restarting / failed / stopped
	XrayLastError string     `gorm:"size:512" json:"xray_last_error"` // 最近一次启动失败原因（含退出码与 xray 原始报错）
	XrayErrorAt   *time.Time `json:"xray_error_at"`                   // 该原因的观测时刻
	XrayFailures  int        `gorm:"default:0" json:"xray_failures"`  // 连续启动失败次数（成功后归零）
	// 配置对账（2026-09-21）：节点上报的两个内容哈希，主控据此发现"节点跑的不是我以为的配置"
	// 或"磁盘被改过"（xray 只在启动时读一次配置，热更落盘只改磁盘、不改运行中内容）。
	// 旧 agent 不上报（空值保持，不覆盖）。
	XrayDiskHash    string `gorm:"size:64" json:"xray_disk_hash"`
	XrayRunningHash string `gorm:"size:64" json:"xray_running_hash"`
	// XrayVersion 节点上报的 xray 内核版本（如 "26.10.21"）。旧 agent 不填（空值保持，不覆盖）。
	XrayVersion string `gorm:"size:32" json:"xray_version"`
	// 连接数快照（2026-11-01）：节点心跳上报的整机连接表指标（节点读 /proc/net）。
	// -1 表示从未上报（旧 agent、或非 Linux 节点采集不了），0 是合法值（确实没有连接），两者不可混用。
	ConnTCPEstablished int `gorm:"default:-1" json:"conn_tcp_established"` // TCP 已建立连接数
	ConnTCPTotal       int `gorm:"default:-1" json:"conn_tcp_total"`       // TCP 表项总数（不含 LISTEN）
	ConnUDP            int `gorm:"default:-1" json:"conn_udp"`             // UDP 绑定 socket 数（不是会话数）
	// 当前在线用户 IP 快照：agent 心跳每次覆写的 JSON（[]{email,ips}，源自 xray GetUsersStats，
	// refcount 语义=当前活跃连接的去重源 IP）。不直接 JSON 透出，经 GET /admin/servers/:id/online-ips
	// 解析归类后返回。
	OnlineIPs  string     `gorm:"type:text" json:"-"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	// DeletedAt 归档标记（2026-10-25）：删服务器改为软删除——入站/出站/路由/待推配置/上报数据
	// 仍硬删（运维面保持干净），但 servers 行保留。原因有二：
	//  ① traffic_logs 需要按服务器归集历史（删除前的明细不能因 INNER JOIN 入站而丢）；
	//  ② SQLite 的整数主键会复用已删除的最大 rowid，保留行可避免新服务器继承旧服务器历史。
	// GORM 自动把归档行从服务器列表/拓扑/接入点候选/节点认证等常规查询中过滤掉。
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// HasAgentCap 节点是否声明了某项能力（空值 = 旧 agent，恒 false）。
func (s *Server) HasAgentCap(cap string) bool {
	if s == nil || s.AgentCaps == "" {
		return false
	}
	for _, c := range strings.Split(s.AgentCaps, ",") {
		if strings.TrimSpace(c) == cap {
			return true
		}
	}
	return false
}

// Inbound 入站（接入点），每节点可配多个。
// settings_json 存协议层 JSON（clients 动态注入 / fallbacks / decryption）；
// stream_settings 存传输层 JSON（network / security / realitySettings / wsSettings / tlsSettings 等）；
// sniffing 存流量嗅探 JSON。
type Inbound struct {
	ID             uint64  `gorm:"primaryKey" json:"id"`
	ServerID       uint64  `gorm:"index;not null" json:"server_id"`
	Tag            string  `gorm:"size:64;not null" json:"tag"`
	Protocol       string  `gorm:"size:16;not null" json:"protocol"` // vless / vmess / trojan / shadowsocks
	Port           int     `gorm:"not null" json:"port"`
	Listen         string  `gorm:"size:64" json:"listen"`            // 监听地址，空 = 0.0.0.0
	SettingsJSON   string  `gorm:"type:text" json:"settings_json"`   // 协议 settings（透传，clients 由后端注入）
	StreamSettings string  `gorm:"type:text" json:"stream_settings"` // 传输 streamSettings（透传）
	Sniffing       string  `gorm:"type:text" json:"sniffing"`        // 嗅探配置（透传）
	Ratio          float64 `gorm:"default:1" json:"ratio"`
	// 流量统计（冗余计数器，避免每次 SUM traffic_logs）
	Up            int64      `gorm:"default:0" json:"up"`
	Down          int64      `gorm:"default:0" json:"down"`
	Total         int64      `gorm:"default:0" json:"total"`                     // 入站总流量上限，单位 **GB**（0=不限；判定用 QuotaBytes 换算成字节）
	TrafficReset  string     `gorm:"size:16;default:never" json:"traffic_reset"` // never / daily / weekly / monthly
	LastResetDate string     `gorm:"size:10" json:"-"`                           // ISSUE-05：上次清零周期键（YYYY-MM-DD / YYYY-MM），防止同周期重复清零
	ExpiryTime    *time.Time `json:"expiry_time,omitempty"`                      // 入站自身到期时间
	// 分享地址（订阅专用，与节点监听解耦：四层转发场景监听为内网，订阅给用户的是转发端点）
	ShareAddrStrategy string `gorm:"size:16;default:node" json:"share_addr_strategy"` // node（服务器 Host）/ custom（自定义地址）
	ShareAddr         string `gorm:"size:255" json:"share_addr"`                      // 自定义分享地址（域名/IP，不带端口）
	SharePort         int    `gorm:"default:0" json:"share_port"`                     // 自定义分享端口（0 = 使用入站端口）
	// 订阅覆写字段（与本地物理监听解耦，支持 Caddy/CDN TLS 卸载模式）
	// 对外安全层由接入层决议；Host / path 取 streamSettings.xhttpSettings（v7 已删除
	// share_security / share_host / share_path 三列）。
	ShareSNI           string  `gorm:"size:255" json:"share_sni"`                 // 订阅 SNI 覆写（如反代域名）
	ShareAllowInsecure bool    `gorm:"default:false" json:"share_allow_insecure"` // 订阅是否跳过证书检查
	LayerID            *uint64 `gorm:"index" json:"layer_id,omitempty"`           // 所属对外接入层（空/0 = 直连自持端点；见 AccessLayer）
	// 入站物理类型形态：user / tunnel（relay / forward 均已退役，仅存量数据保留）
	Type            string  `gorm:"size:16;default:user" json:"type"`         // user（用户入站）/ tunnel（四层直通管道）；relay 仅存量
	InternalUUID    string  `gorm:"size:36" json:"internal_uuid,omitempty"`   // 历史列（relay 模型已退役），仅老库兜底
	TargetInboundID *uint64 `gorm:"index" json:"target_inbound_id,omitempty"` // 四层直通目标落地入站 ID（空=待拓扑连线）
	TargetAddress   string  `gorm:"size:255" json:"target_address,omitempty"` // 手动指定的外部目标地址
	TargetPort      int     `gorm:"default:0" json:"target_port,omitempty"`   // 手动指定的外部目标端口
	CertID          *uint64 `gorm:"index" json:"cert_id,omitempty"`           // TLS 入站选择证书（certs 表）
	Enabled         bool    `gorm:"default:true" json:"enabled"`
	Remark          string  `gorm:"size:255" json:"remark"` // 入站名称/备注说明 (如独立通道名称等)
	// 入站级流控（写进生成的 clients，VLESS settings 无顶层 flow，不入 settings_json）：
	// 空 = 无流控（2026-11-04 起；旧语义是 TCP+REALITY 自动注入 vision，存量已由启动迁移固化）；
	// xtls-rprx-vision = 为该入站用户全部开启；
	// none = 「空」的存量别名（旧语义为显式关闭），等价于空。（UserInbound per-user 覆盖已随 2026-08-14 批2 冻结删除）
	Flow      string    `gorm:"size:32" json:"flow"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// IsTunnel 判断入站是否为四层直通管道（端口转发）。
func (inb *Inbound) IsTunnel() bool {
	return inb.Protocol == ProtocolTunnel || inb.Type == InboundTypeTunnel
}

// quotaBytesPerGB 入站配额的单位换算基数（GiB，与前端 total_gb 展示同口径）。
const quotaBytesPerGB int64 = 1024 * 1024 * 1024

// QuotaBytes 入站总流量上限换算成字节（0=不限）。
// `total` 列存的是 **GB**（J9 起 UI/API 的 total_gb 原样落库），而 up/down 与
// traffic_logs 全是字节——限额判定必须在唯一一处换算，否则 100GB 的配额会被
// 100 字节的用量判超额（历史上四处判定各自拿字节比 GB，就是这个后果）。
func (inb *Inbound) QuotaBytes() int64 {
	if inb.Total <= 0 {
		return 0
	}
	return inb.Total * quotaBytesPerGB
}

// QuotaExhausted 本周期用量是否已跑满上限（up/down 均为自上次 traffic_reset 清零
// 以来的字节累计）。0=不限恒为 false。
func (inb *Inbound) QuotaExhausted() bool {
	q := inb.QuotaBytes()
	return q > 0 && inb.Up+inb.Down >= q
}

// IsForwardProxy 判断入站是否为无用户维度的转发入口（四层直通 / 独立通道）。
// 这类入站 settings 原样透传，不注入 clients；已退役的 Mixed/SOCKS5/HTTP 协议不再匹配，
// 存量脏数据会落入通用分支并被协议注册表显式拒绝（Fail-closed）。
func (inb *Inbound) IsForwardProxy() bool {
	return inb.Protocol == ProtocolTunnel || inb.Type == InboundTypeForward || inb.Type == InboundTypeTunnel
}

// CanServeAccessPoint 判断入站端口是否具备对外接入属性（可挂载用户接入点）。
// 任何非内部中转链路（relay，已退役、仅存量数据）的入站端口（包括用户接入入站、四层直通、
// 转发代理以及后续添加的任何新协议）均具备对外接入属性。
func (inb *Inbound) CanServeAccessPoint() bool {
	return inb.Type != InboundTypeRelay
}

// Plan 套餐。
type Plan struct {
	ID           uint64 `gorm:"primaryKey" json:"id"`
	Name         string `gorm:"size:64;not null" json:"name"`
	Description  string `gorm:"type:text" json:"description"` // 自定义文案/套餐特性说明
	PriceCents   int64  `gorm:"not null" json:"price_cents"`  // 价格（分）
	TrafficGB    int64  `gorm:"not null" json:"traffic_gb"`
	DurationDays int    `gorm:"not null" json:"duration_days"`
	// DeviceLimit 已下线（2026-10-27）：Xray 无设备数限制能力，字段不再对外暴露、
	// 不参与订阅/配置生成。列与快照写入保留，仅为数据可回滚（业务只写不读）。
	DeviceLimit       int    `gorm:"default:0" json:"-"`
	PermissionGroupID uint64 `gorm:"index;default:0" json:"permission_group_id"` // 绑定权限组（0=不绑定）
	SortOrder         int    `gorm:"default:0" json:"sort_order"`                // 商城展示排序（越小越靠前；同值按价格升序）
	IsFeatured        bool   `gorm:"default:false" json:"is_featured"`           // 商城「热门推荐」标记（多选时仅排最前的生效）
	// 销售两属性（2026-09-03 替代 enabled，Xboard show/sell/renew 收敛式）：
	// purchasable=商店展示并允许新购（非持有者）；renewable=持有者续费顺延。
	// 商店身份感知过滤：非持有者只见 purchasable，持有者额外见自己可续费的套餐；
	// 支付接口按同一矩阵兜底（持有查 renewable，非持有查 purchasable）。
	Purchasable bool `gorm:"default:false" json:"purchasable"`
	Renewable   bool `gorm:"default:false" json:"renewable"`
	// DeletedAt 归档标记（2026-10-25）：删除套餐改为归档——默认列表与商城不可见，
	// 管理端可「显示已归档」查看并恢复；历史订单靠 Order.PlanName/PlanSnapshot 自持可读信息。
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// OrderPlanSnapshot 订单上的套餐快照结构（JSON 序列化载体）。
type OrderPlanSnapshot struct {
	ID                uint64 `json:"id"`
	Name              string `json:"name"`
	PriceCents        int64  `json:"price_cents"`
	TrafficGB         int64  `json:"traffic_gb"`
	DurationDays      int    `json:"duration_days"`
	PermissionGroupID uint64 `json:"permission_group_id"`
}

// PlanOrderSnapshot 订单上的套餐快照（JSON）。下单时点固化，套餐归档/改名后旧订单仍可
// 展示「当时买的是什么」，并在待支付订单履约时作为权益发放依据。
func PlanOrderSnapshot(p *Plan) string {
	if p == nil {
		return ""
	}
	b, err := json.Marshal(OrderPlanSnapshot{
		ID: p.ID, Name: p.Name, PriceCents: p.PriceCents, TrafficGB: p.TrafficGB,
		DurationDays: p.DurationDays, PermissionGroupID: p.PermissionGroupID,
	})
	if err != nil {
		return ""
	}
	return string(b)
}

// ParsePlanOrderSnapshot 反序列化并校验订单套餐快照，还原为履约可用的 Plan 结构。
func ParsePlanOrderSnapshot(raw string) (*Plan, error) {
	var snap OrderPlanSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return nil, err
	}
	if snap.ID == 0 || snap.DurationDays <= 0 || snap.TrafficGB < 0 || snap.PriceCents < 0 {
		return nil, errors.New("订单套餐快照缺少必要字段")
	}
	return &Plan{
		ID:                snap.ID,
		Name:              snap.Name,
		PriceCents:        snap.PriceCents,
		TrafficGB:         snap.TrafficGB,
		DurationDays:      snap.DurationDays,
		PermissionGroupID: snap.PermissionGroupID,
	}, nil
}

// Order 订单（统一承载套餐订单与充值订单；支持 pending -> paid / cancelled 完整状态机）。
type Order struct {
	ID             uint64 `gorm:"primaryKey" json:"id"`
	OrderNo        string `gorm:"size:32;uniqueIndex;not null" json:"order_no"`
	OrderType      string `gorm:"size:16;default:plan;index" json:"order_type"` // plan / recharge
	UserID         uint64 `gorm:"index;not null" json:"user_id"`
	PlanID         uint64 `gorm:"index;not null" json:"plan_id"`
	AmountCents    int64  `gorm:"not null" json:"amount_cents"`
	PaymentMethod  string `gorm:"size:32;default:balance;index" json:"payment_method"`   // balance / gift_card / 第三方支付渠道
	PaymentChannel string `gorm:"size:32;default:'';index" json:"payment_channel,omitempty"`
	PayPayload     string `gorm:"type:text" json:"pay_payload,omitempty"` // 异步支付载体（JSON：pay_url/qr_code 等）
	Status         string `gorm:"size:16;default:paid;index" json:"status"` // pending / paid / cancelled
	// 套餐快照（2026-10-25）：套餐可归档，历史订单不能依赖实时 JOIN plans 取名称。
	// PlanName 用于列表展示；PlanSnapshot 固化下单时点的名称/价格/流量/时长/权限组。
	// 存量订单由 backfillOrderPlanNames 回填名称，快照留空（属一次性迁移前的历史行）。
	PlanName     string     `gorm:"size:64" json:"plan_name"`
	PlanSnapshot string     `gorm:"type:text" json:"-"`
	TradeNo      string     `gorm:"size:64;index" json:"trade_no,omitempty"`
	CancelReason string     `gorm:"size:32" json:"cancel_reason,omitempty"`
	ExpiresAt    *time.Time `gorm:"index" json:"expires_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	PaidAt       *time.Time `json:"paid_at"`
	CancelledAt  *time.Time `json:"cancelled_at,omitempty"`
}

// TrafficLog 节点上报的流量明细（按 用户×入站×周期）。
// (user_id, inbound_id, period_start) 三列唯一：同一上报周期重复投递时覆盖合并（补报幂等）。
// 2026-08-14 U1 修复：原仅 period_start 单列唯一索引 → 多用户共周期上报时互相冲突丢数据。
// up/down 恒为原始字节（展示口径：dashboard/管理端/入站计数）；
// billed_* 为计费口径（套餐配额判定/自动续费触发/订阅用量展示），落库时按
// (用户生效组, 服务器) 生效入站倍率折算；历史行由一次性迁移按 1:1 回填。
type TrafficLog struct {
	ID     uint64 `gorm:"primaryKey" json:"id"`
	UserID uint64 `gorm:"uniqueIndex:idx_traffic_uid_inb_period_cycle,priority:1;not null" json:"user_id"`
	// ServerID 上报节点（2026-10-25）：入库时按连接身份写入，而不是靠 inbound_id 反查。
	// 服务器删除会级联删入站，历史明细若只挂 inbound_id 就再也无法按服务器归集；
	// 同时它也避免 SQLite 主键复用导致的历史误归集。0 = 迁移前旧行且入站已不存在（无法重建）。
	ServerID    uint64    `gorm:"default:0" json:"server_id"`
	InboundID   uint64    `gorm:"uniqueIndex:idx_traffic_uid_inb_period_cycle,priority:2;index" json:"inbound_id"`
	UpBytes     int64     `gorm:"not null" json:"up_bytes"`
	DownBytes   int64     `gorm:"not null" json:"down_bytes"`
	BilledUp    int64     `gorm:"default:0" json:"billed_up"`
	BilledDown  int64     `gorm:"default:0" json:"billed_down"`
	PeriodStart time.Time `gorm:"uniqueIndex:idx_traffic_uid_inb_period_cycle,priority:3;index:idx_traffic_period_start" json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	// CycleID 账期 ID（审计 F3）：节点在采集时刻打标的本条增量所属计费周期。计费/配额按
	// 「cycle_id = 用户当前 traffic_cycle_id」归属，不再依赖上报时刻落进哪个小时桶。
	// 0 = 未知（旧 agent 未打标 / 历史行）：回退按 period_start >= traffic_cycle_start 归属。
	// 必须进唯一索引：同一小时桶内跨账期的两行不得合并，否则计费口径不可区分。
	CycleID   uint64    `gorm:"uniqueIndex:idx_traffic_uid_inb_period_cycle,priority:4;default:0" json:"cycle_id"`
	CreatedAt time.Time `json:"created_at"`
}

// TrafficBatch 流量上报批次去重记录（审计 F2）。
//
// 为什么必须有：traffic_logs 的小时桶 upsert 是**加法**（同一小时多次上报要累加，不能改覆盖），
// 因此「同一批数据被重复投递」与「同一小时内两批合法增量」在库内不可区分——去重键必须来自
// 节点（BatchID 由 agent 生成、重发复用同一 ID）。去重记录与流量写入在同一事务，提交后才回 ACK。
//
// 保留期 trafficBatchRetentionDays（见 services）必须 ≥ agent outbox 最大保留时长，
// 否则「节点长期离线后补报」会在去重记录被清理后重复计量。
type TrafficBatch struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	ServerID  uint64    `gorm:"uniqueIndex:idx_traffic_batch,priority:1;not null" json:"server_id"`
	BatchID   string    `gorm:"size:64;uniqueIndex:idx_traffic_batch,priority:2;not null" json:"batch_id"`
	Entries   int       `json:"entries"`
	UpBytes   int64     `json:"up_bytes"`
	DownBytes int64     `json:"down_bytes"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// TrafficDaily 每日汇总（仪表盘用）。
type TrafficDaily struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	UserID    uint64    `gorm:"index;not null" json:"user_id"`
	Date      string    `gorm:"size:10;index" json:"date"` // YYYY-MM-DD
	UpBytes   int64     `gorm:"not null" json:"up_bytes"`
	DownBytes int64     `gorm:"not null" json:"down_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// NodeReport 节点心跳/状态上报。
type NodeReport struct {
	ID          uint64  `gorm:"primaryKey" json:"id"`
	ServerID    uint64  `gorm:"index:idx_server_reported,priority:1;not null" json:"server_id"`
	CPU         float64 `json:"cpu"`
	Mem         float64 `json:"mem"`
	MemTotal    uint64  `json:"mem_total"`
	Disk        float64 `json:"disk"`
	DiskTotal   uint64  `json:"disk_total"`
	OnlineUsers int     `json:"online_users"`
	RxRate      float64 `json:"rx_rate"`
	TxRate      float64 `json:"tx_rate"`
	RxBytes     uint64  `json:"rx_bytes"`
	TxBytes     uint64  `json:"tx_bytes"`
	// 连接数快照（2026-11-15）：整机 socket 数，与 servers.conn_* 同源同口径，取窗口末值。
	// 用指针而不是 -1 哨兵：本列上线前的存量行、旧 agent、非 Linux 节点都是「没有数据」，
	// 而 0 是合法值（空闲节点的已建立连接恒为 0），两者必须可区分。
	ConnTCPEstablished *int      `json:"conn_tcp_established"`
	ConnTCPTotal       *int      `json:"conn_tcp_total"`
	ConnUDP            *int      `json:"conn_udp"`
	ReportedAt         time.Time `gorm:"index:idx_server_reported,priority:2;index" json:"reported_at"`
}

// ServerNICTrafficDaily 服务器网卡流量日聚合（2026-11-15）。
//
// 节点上报的是「自开机累计」的物理网卡 Rx/Tx 字节（见 agent collector），
// 主控在每条指标帧上做差分并按业务时区归日累加。日表是「周期流量」的唯一账本：
// node_reports 只保 30 天且会被降采样，不能直接当长期周期账本。
//
// LastRawRx/LastRawTx 是写这一行时对应到的原始累计值（不是当日累计），
// 用于主控重启后从「上次落库的位置」继续差分：崩溃时最多回放一个 flush 窗口，
// 不会因为重启把停机期间的网卡流量漏掉（除非节点在停机期间重启、计数器归零）。
type ServerNICTrafficDaily struct {
	ID       uint64 `gorm:"primaryKey" json:"id"`
	ServerID uint64 `gorm:"uniqueIndex:idx_nic_server_date,priority:1;not null" json:"server_id"`
	// Date 业务时区日期（YYYY-MM-DD）：与仪表盘「今日/本月」、流量日汇总同口径。
	Date      string    `gorm:"size:10;uniqueIndex:idx_nic_server_date,priority:2;not null" json:"date"`
	RxBytes   int64     `gorm:"not null" json:"rx_bytes"` // 当日网卡接收增量（下行）
	TxBytes   int64     `gorm:"not null" json:"tx_bytes"` // 当日网卡发送增量（上行）
	LastRawRx uint64    `gorm:"not null" json:"last_raw_rx"`
	LastRawTx uint64    `gorm:"not null" json:"last_raw_tx"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 固定表名：GORM 默认会把 Daily 复数化成 server_nic_traffic_dailies，
// 而回填/基线查询的裸 SQL 使用单数表名，显式钉死避免两套名字并存。
func (ServerNICTrafficDaily) TableName() string { return "server_nic_traffic_daily" }

// AuditLog 审计日志（管理员操作、登录、订单确认等）。
//
// v5 起补成「可取证、可搜索、可追溯的审计事件」：
//   - OperatorName 是写入时的操作人快照（= 当时的 users.email），不再实时 join users——
//     改邮箱/删用户都不会改写历史（搜索也直接打在这一列上）；
//   - TargetType/TargetID/TargetName 是目标对象的类型/主键/写入时显示名快照，
//     支撑「看某个对象的历史」；
//   - Status 从 detail 信封里提出来单列，便于按成功/失败筛选。
type AuditLog struct {
	ID           uint64 `gorm:"primaryKey" json:"id"`
	OperatorType string `gorm:"size:16;index" json:"operator_type"` // admin / user / system
	OperatorID   uint64 `gorm:"index" json:"operator_id"`
	OperatorName string `gorm:"size:128;index" json:"operator_name"`
	Action       string `gorm:"size:64;index" json:"action"`
	// Category 模块分类（servers/users/billing/inbounds/settings/auth/other）。
	// 写入时由 AuditCategory 单源判定并落库，列表筛选直接按列匹配；
	// 存量行由启动迁移回填（见 BackfillAuditCategories）。
	Category   string    `gorm:"size:16;index;default:''" json:"category"`
	TargetType string    `gorm:"size:32;index;index:idx_audit_logs_target,priority:1" json:"target_type"`
	TargetID   uint64    `gorm:"index:idx_audit_logs_target,priority:2" json:"target_id"`
	TargetName string    `gorm:"size:255" json:"target_name"`
	Status     int       `gorm:"index" json:"status"`
	Detail     string    `gorm:"type:text" json:"detail"`
	IP         string    `gorm:"size:64" json:"ip"`
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}

// PendingConfig 服务器待推送的 Xray 配置（每服务器一条最新；节点离线时保留，上线后自动补推）。
type PendingConfig struct {
	ID         uint64 `gorm:"primaryKey" json:"id"`
	ServerID   uint64 `gorm:"uniqueIndex;not null" json:"server_id"`
	ConfigJSON string `gorm:"type:text" json:"-"`
	Status     string `gorm:"size:16;default:pending" json:"status"` // pending / pushed
	// AppliedJSON 主控记录的「节点磁盘上应有的内容」：冷推成功时 = 刚推送的整份配置；
	// 热更落盘成功后 = 节点刚写下的那份（含最新用户集）。AppliedHash 是它的内容哈希，
	// 与节点上报的 disk_hash 对账即可发现磁盘偏离（第三方改动 / 落盘静默失败）。空 = 无记录。
	AppliedJSON string `gorm:"type:text" json:"-"`
	AppliedHash string `gorm:"size:64" json:"-"`
	// 推送可观测性（2026-08-31）：pending 期间最近一次失败原因/累计失败次数/最后尝试时间，
	// 面板直接展示失败原因；成功推送（MarkPushedIfSame）或重新生成（SavePending）后清零。
	LastError     string     `gorm:"size:500" json:"last_error"`
	Attempts      int        `json:"attempts"`
	LastAttemptAt *time.Time `json:"last_attempt_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	PushedAt      *time.Time `json:"pushed_at"`
}

// PendingCert 证书待推记录（U7：节点离线/推送失败时记录，上线后按需对账补推）。
// 唯一键是 (server_id, cert_id)：同一节点可能同时有多张待推证书，单列唯一会互相覆盖。
type PendingCert struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	ServerID  uint64    `gorm:"not null;uniqueIndex:idx_pending_certs_server_cert" json:"server_id"`
	CertID    uint64    `gorm:"not null;uniqueIndex:idx_pending_certs_server_cert" json:"cert_id"`
	Status    string    `gorm:"size:16;default:pending" json:"status"` // pending / pushed
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Setting 站点配置（公告等键值对）。
type Setting struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	Key       string    `gorm:"size:64;uniqueIndex;not null" json:"key"`
	Value     string    `gorm:"type:text" json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// 四层直通派生对象的固定属性（C2，2026-09-28）。
//
//   - TunnelOutboundPriority：派生 freedom 出站（out-<tag>）的优先级。历史上它是"生成时追加在
//     节点出站之后"，取一个足够大的常量即可保持数组顺序与历史逐字节一致；出站优先级只影响
//     xray 出站数组顺序（数组首个是默认出口，由 servers.default_outbound_tag 置顶），不参与语义。
//   - TunnelRulePriority：派生转发规则的优先级 = 历史上"直通规则固定注入在全部节点规则之前"的位置。
//     节点规则默认优先级为 0，故默认行为不变；管理员想让自己的规则越过直通规则（例如按来源封禁），
//     把该规则的优先级设成小于本值即可——这是给无认证的四层直通做收口的唯一途径。
const (
	TunnelOutboundPriority = 1000
	TunnelRulePriority     = -100
)

// ServerOutbound 服务器独立出站规则（§多节点 3x-ui 架构）。
type ServerOutbound struct {
	ID                 uint64 `gorm:"primaryKey" json:"id"`
	ServerID           uint64 `gorm:"index;not null" json:"server_id"`
	Tag                string `gorm:"size:64;not null" json:"tag"`
	Protocol           string `gorm:"size:32;not null" json:"protocol"` // freedom / blackhole / socks / vmess / etc.
	SettingsJSON       string `gorm:"type:text" json:"settings_json"`
	StreamSettingsJSON string `gorm:"type:text" json:"stream_settings_json,omitempty"`
	// OutboundJSON 原生完整 Xray 出站 JSON（非空时优先直接透传并校验，对标 RuleJSON）
	OutboundJSON string `gorm:"type:text" json:"outbound_json,omitempty"`
	SendThrough  string `gorm:"size:64" json:"send_through,omitempty"`
	// SendProxyProtocol 引用型出站是否向落地发送 PROXY Protocol v2（携带客户端真实 IP）。
	// 生成期派生一个不落库的 freedom（tag = pp-<tag>）承担 PP 报文，本行自身注入
	// sockopt.dialerProxy 指向它；落地入站的接收侧由 syncTargetProxyProtocol 同步。
	SendProxyProtocol bool `gorm:"not null;default:false" json:"send_proxy_protocol"`
	// Phase T 拓扑化：引用目标入站（落地），vnext 由生成器自动构造；空 = 沿用透传 settings_json
	InboundRef *uint64 `gorm:"index" json:"inbound_ref,omitempty"`
	// InboundRef 跨机链式出站的专属机间认证凭据（主控同步生成 UUIDv4）
	InternalUUID   string `gorm:"size:36" json:"internal_uuid,omitempty"`
	OwnerInboundID uint64 `gorm:"index" json:"owner_inbound_id,omitempty"`
	// InboundRef 节点间 TLS 验证方式："" = 自动（目标有 CA 则优先 CA，否则 Pin）；"ca" = 强制托管 CA 验签；"pin" = 强制指纹 Pin
	TlsVerifyMode string    `gorm:"size:16" json:"tls_verify_mode,omitempty"`
	Enabled       bool      `gorm:"default:true" json:"enabled"`
	Priority      int       `gorm:"default:0" json:"priority"`
	Remark        string    `gorm:"size:255" json:"remark"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// DefaultFreedomDirectSettingsJSON freedom 出站的面板默认 settings（canonical 形状，唯一真源）。
// 三处必须一致：嵌入式模板 config.template.json 的 direct 段、EnsureDefaultServerOutbounds 的种子行、
// 以及存量迁移的回填值；xray 包有测试断言模板与本体一致，勿单独改其中一处。
//
// 域名解析策略不在此处：freedom 的 settings.domainStrategy 自 xray v26.9.8 起已废弃，
// 唯一落点是 streamSettings.sockopt.domainStrategy（见 xray.normalizeFreedomDomainStrategy）。
//
// 语义（对照 xray freedom 的 finalRules）：
//   - {block, ip:geoip:private, delay:"0"}：私网目标在「最终 IP 解析后、拨号前」被拦，
//     目标不会被拨号；delay 显式设 0 → 立即关闭连接，而非官方默认的 30-90s 黑洞挂起。
//     （键名原为 blockDelay，xray v26.11 起弃用并改名 delay，生成期会做兼容迁移。）
//   - {allow}：无条件的兜底放行规则。freedom 内建安全策略（对来自 VLESS/VMess/Trojan/SS 入站的
//     流量默认阻断私网与保留网段）只在「无显式规则命中」时生效，这条 allow 会取代它——即除私网外
//     一律放行，同时也不再拦保留网段（官方文档提示需自行评估安全影响）。
const DefaultFreedomDirectSettingsJSON = `{"finalRules":[{"action":"block","ip":["geoip:private"],"delay":"0"},{"action":"allow"}]}`

// ServerRoutingRule 服务器独立路由规则（§多节点 3x-ui 架构）。
type ServerRoutingRule struct {
	ID          uint64 `gorm:"primaryKey" json:"id"`
	ServerID    uint64 `gorm:"index;not null" json:"server_id"`
	OutboundTag string `gorm:"size:64;not null" json:"outbound_tag"`
	RuleJSON    string `gorm:"type:text" json:"rule_json,omitempty"` // 自定义完整 Rule JSON
	Domain      string `gorm:"type:text" json:"domain,omitempty"`    // 逗号/换行分隔或 JSON 数组
	IP          string `gorm:"type:text" json:"ip,omitempty"`        // 逗号/换行分隔或 JSON 数组
	Port        string `gorm:"size:64" json:"port,omitempty"`
	Network     string `gorm:"size:32" json:"network,omitempty"`
	Protocol    string `gorm:"size:64" json:"protocol,omitempty"`      // bittorrent / http / tls / quic，逗号分隔多选
	InboundTag  string `gorm:"type:text" json:"inbound_tag,omitempty"` // 逗号/换行分隔或 JSON 数组
	// OwnerInboundID > 0 = 该规则由某个四层直通入站自动维护（C2）：可编辑（改指向/加条件/调优先级），
	// 但不可删除——停用或删除直通本身才是唯一入口；删除直通时级联删除。
	OwnerInboundID uint64    `gorm:"index" json:"owner_inbound_id,omitempty"`
	Enabled        bool      `gorm:"default:true" json:"enabled"`
	Priority       int       `gorm:"default:0" json:"priority"`
	Remark         string    `gorm:"size:255" json:"remark"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}
