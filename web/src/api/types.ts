/** 后端统一响应：{ code, message, data }，code=0 成功。 */
export interface ApiResp<T = unknown> {
  code: number
  message: string
  data: T
}

export type Role = 'admin' | 'user'

export interface UserInfo {
  id: number
  email: string
  role: Role
  status: number
  plan_id: number
  plan_name?: string
  permission_group_id?: number
  effective_group_id?: number
  expire_at: string | null
  balance_cents?: number
  subscribe_token?: string
  subscribe_url?: string
  subscribe_path?: string
  created_at: string
  up_bytes: number
  down_bytes: number
  used_bytes: number
  total_bytes: number
  must_change_pwd?: boolean
  totp_enabled?: boolean
  auto_renew_expire?: boolean
  auto_renew_exhaust?: boolean
}

export interface LoginResult {
  user?: UserInfo
  twofa_required?: boolean
}

export interface DashboardSummary {
  today_revenue_cents: number
  today_recharge_count?: number
  today_used_cards_count: number
  month_revenue_cents: number
  total_revenue_cents: number
  today_traffic_up: number
  today_traffic_down: number
  today_traffic_total: number
  month_traffic_total: number
  online_servers: number
  total_servers: number
  active_users: number
  total_users: number
  total_orders: number
  today_orders: number
  realtime_rx_rate: number
  realtime_tx_rate: number
}

export interface TrafficTrendPoint {
  date: string
  up_bytes: number
  down_bytes: number
  total_bytes: number
}

export interface ServerTrafficItem {
  server_id: number
  name: string
  location: string
  up_bytes: number
  down_bytes: number
  total_bytes: number
  percent: number
  /** 服务器已归档：不在服务器列表，但历史流量仍计入统计 */
  deleted?: boolean
}

export interface UserTrafficRankItem {
  user_id: number
  email: string
  plan_name: string
  up_bytes: number
  down_bytes: number
  total_bytes: number
}

export interface ServerMatrixItem {
  id: number
  sort_order?: number
  name: string
  node_id: string
  host: string
  location: string
  status: number
  last_seen_at: string | null
  cpu: number
  mem: number
  mem_total: number
  disk: number
  disk_total: number
  rx_rate: number
  tx_rate: number
  online_users: number
  is_active_flow: boolean
}

export interface RecentGiftCardItem {
  id: number
  code_masked: string
  name: string
  face_value_cents: number
  used_by_email: string
  used_at: string
}

export interface RecentOrderItem {
  id: number
  order_no: string
  order_type?: string
  email: string
  plan_name: string
  amount_cents: number
  payment_method: string
  status: string
  created_at: string
  paid_at: string | null
}

export interface RevenueChannelItem {
  channel: string
  channel_name: string
  amount_cents: number
  count: number
  percent: number
}

export interface RevenueTrendChannelItem {
  channel: string
  channel_name: string
  amount_cents: number
  count: number
}

export interface RevenueTrendPoint {
  date: string
  total_cents: number
  total_count: number
  by_channel: RevenueTrendChannelItem[]
}

export interface DashboardData {
  summary: DashboardSummary
  traffic_trend: TrafficTrendPoint[]
  /** 流量口径（server_breakdown / user_rank / server_rank 同源同期） */
  rank_period: 'today' | '7d' | 'month'
  /** 口径中文标签，直接用于图表副标题/表头，避免各处自行复述走样 */
  rank_label: string
  /** 口径起点（业务日期，含） */
  rank_since: string
  server_breakdown: ServerTrafficItem[]
  user_rank: UserTrafficRankItem[]
  server_rank: ServerTrafficItem[]
  server_matrix: ServerMatrixItem[]
  revenue_breakdown: RevenueChannelItem[]
  revenue_trend: RevenueTrendPoint[]
  recent_gift_cards: RecentGiftCardItem[]
  recent_orders: RecentOrderItem[]
}

export interface DashboardRealtimeData {
  realtime_rx_rate: number
  realtime_tx_rate: number
  online_servers: number
  total_servers: number
  server_matrix: ServerMatrixItem[]
}

export interface ServerMetricsData {
  server_id: number
  server_name: string
  host: string
  location: string
  range: string
  timestamps: string[]
  /** 各桶原始 UTC 时间戳（RFC3339），供前端按显示时区渲染坐标轴。 */
  timestamps_iso?: string[]
  cpu: number[]
  mem_percent: number[]
  mem_used: number[]
  mem_total: number
  disk_percent: number[]
  disk_total: number
  rx_mbps: number[]
  tx_mbps: number[]
  online_users: number[]
  /** 桶内峰值（同单位同口径，与上面的均值一一对应；旧后端无这些字段，故可选）。 */
  cpu_max?: number[]
  mem_percent_max?: number[]
  disk_percent_max?: number[]
  rx_mbps_max?: number[]
  tx_mbps_max?: number[]
  online_users_max?: number[]
  /**
   * 连接数（整机 socket 数，桶内均值）。-1 = 该桶没有可比样本（本列上线前的存量行、
   * 旧 agent、非 Linux 节点），前端丢点、不画成 0。旧后端无这些字段，故可选。
   */
  conn_tcp_established?: number[]
  conn_tcp_total?: number[]
  conn_udp?: number[]
}

export interface AdminUser {
  id: number
  email: string
  uuid: string
  remark?: string
  role: Role
  status: number
  plan_id: number
  permission_group_id?: number
  effective_group_id?: number
  expire_at: string | null
  balance_cents?: number
  created_at: string
  up_bytes: number
  down_bytes: number
  used_bytes: number
  total_bytes: number
  auto_renew_expire?: boolean
  auto_renew_exhaust?: boolean
}

export interface AdminUserPage {
  total: number
  page: number
  size: number
  items: AdminUser[]
}

export interface Invitation {
  id: number
  code: string
  created_by: number
  used_by: number
  used_at: string | null
  expires_at: string | null
  status: number
  created_at: string
}

export interface CreateInvitationResult {
  count: number
  codes: string[]
}

// ===== 礼品卡与账务系统 =====
export interface GiftCard {
  id: number
  code: string
  name: string
  face_value_cents: number
  status: 'unused' | 'used' | 'disabled'
  used_by: number
  used_by_email?: string // 后端批量补齐（未兑换为空）
  used_at: string | null
  expires_at: string | null
  created_by: number
  created_at: string
}

export interface BalanceLog {
  id: number
  user_id: number
  amount_cents: number
  balance_after: number
  type: 'recharge_gift_card' | 'order_payment' | 'admin_adjust' | 'refund'
  related_id: number
  remark: string
  created_at: string
}

// ===== P5 套餐 / 订单 / 审计 =====

export interface Plan {
  id: number
  name: string
  description?: string
  price_cents: number
  traffic_gb: number
  duration_days: number
  /** 库存上限（0/缺省=不限量） */
  capacity_limit?: number
  /** 当前未过期订阅人数（管理端返回） */
  active_count?: number
  /** 纯待支付订单预占人数（管理端返回） */
  pending_count?: number
  /** 实际占用份数 = active + pending（管理端返回） */
  used_count?: number
  /** 剩余库存（无限量为 null） */
  remaining?: number | null
  /** 是否已售罄 */
  sold_out?: boolean
  purchasable: boolean // 可新购（商店展示并允许非持有者购买）
  renewable: boolean // 可续费（持有者余额直付顺延）
  permission_group_id?: number // Phase T：绑定权限组（套餐自动授权）
  sort_order?: number // 商城展示排序（越小越靠前）
  is_featured?: boolean // 商城「热门推荐」标记
  /** 已归档：默认列表不返回，需 include_archived */
  archived?: boolean
  /** 归档时刻（未归档为 null） */
  archived_at?: string | null
  created_at: string
}

export type OrderStatus = 'paid'

export interface PaymentChannelInfo {
  id: string
  name: string
  description?: string
  flow_type: 'sync' | 'redirect' | 'qrcode' | string
  supports_recharge: boolean
  supports_plan_pay: boolean
  requires_amount: boolean
  min_amount_cents?: number
  max_amount_cents?: number
  enabled: boolean
}

export interface Order {
  id: number
  order_no: string
  order_type?: 'plan' | 'recharge' | string
  user_id: number
  email: string
  plan_id: number
  plan_name: string
  amount_cents: number
  payment_method?: 'balance' | 'gift_card' | string
  payment_channel?: string
  pay_payload?: string
  status: 'pending' | 'paid' | 'cancelled' | string
  cancel_reason?: string
  expires_at?: string | null
  created_at: string
  paid_at: string | null
  cancelled_at?: string | null
}

export interface AuditLog {
  id: number
  operator_type: string
  operator_id: number
  /** 操作人显示名：写入时快照（邮箱），system 类型为空 */
  operator_name?: string
  action: string
  /** 模块分类（servers/users/billing/inbounds/settings/auth/other），后端单源判定 */
  category?: string
  /** 分类展示名（服务器/用户/财务/…），后端给出，前端不再自行映射 */
  category_label?: string
  /** 目标对象类型/主键/写入时显示名快照（无目标对象时为空） */
  target_type?: string
  target_id?: number
  target_name?: string
  /** HTTP 状态码（从 detail 信封提取，0=旧行未回填） */
  status?: number
  detail: string
  /** 列表接口按 8 KB 截断 detail 时为 true，完整内容走 GET /admin/audit-logs/:id */
  detail_truncated?: boolean
  ip: string
  created_at: string
}


export interface InboundItem {
  id: number
  server_id: number
  server_name: string
  tag: string
  protocol: string
  port: number
  listen: string
  settings_json: string
  stream_settings: string
  sniffing: string
  ratio: number
  total_gb?: number // 入站总流量上限（GB，0=不限）
  /** 本周期已用字节（自上次 traffic_reset 清零以来的累计；tunnel 入站同样计数） */
  up?: number
  down?: number
  expiry_time?: string | null // 入站到期时间（null/缺失=永久）
  traffic_reset?: string // 重置周期 (never / daily / weekly / monthly)
  remark?: string // 备注/通道名称
  type?: string // user / tunnel（forward 仅存量）
  target_inbound_id?: number // 四层直通目标落地入站 ID
  target_address?: string // 手动指定的外部目标地址
  target_port?: number // 手动指定的外部目标端口
  cert_id?: number // 绑定的证书
  enabled: boolean
  flow?: string // 入站级流控：空=无流控 / xtls-rprx-vision
  created_at: string
}

// 客户端证书校验模式
export type CertVerifyMode = '' | 'system' | 'inbound_pin' | 'custom_pin' | 'insecure'

// 接入点客户端安全层（TLS）配置（订阅下发真源，全空即继承入站）
export interface AccessPointClientTLS {
  security?: '' | 'tls' | 'none'
  sni?: string
  alpn?: string[]
  fingerprint?: string
  cert_verify_mode?: CertVerifyMode
  allow_insecure?: boolean
  pinned_peer_cert_sha256?: string
  verify_peer_cert_by_name?: string
  ech_enabled?: boolean
  ech_config?: string
  ech_query_server_name?: string
}

// 接入点 mihomo ip-version 策略（空串 = 不输出，遵循客户端默认）
export type AccessPointIPVersion = '' | 'dual' | 'ipv4' | 'ipv6' | 'ipv4-prefer' | 'ipv6-prefer'

// 用户接入点（订阅与客户端对外配置的唯一真源）
export interface UserAccessPoint {
  id: number
  name: string
  custom_host?: string
  custom_port?: number
  ip_version?: AccessPointIPVersion
  client_tls?: AccessPointClientTLS | null
  target_type: 'inbound' | ''
  target_inbound_id?: number
  resolved_host?: string
  resolved_port?: number
  resolved_protocol?: string
  resolved_security?: string
  resolved_alpn?: string[]
  resolved_target_desc?: string
  target_server_name?: string
  target_inbound_tag?: string
  target_inbound_is_uds?: boolean
  target_inbound_listen?: string
  is_tunnel?: boolean
  tunnel_landing_desc?: string
  enabled: boolean
  remark?: string
  permission_group_ids: number[]
  created_at?: string
}

export interface SockoptSettings {
  mark?: number
  tcp_fast_open?: boolean | number
  tproxy?: 'off' | 'tproxy' | 'redirect'
  domain_strategy?: string
  tcp_congestion?: string
  tcp_mptcp?: boolean
  tcp_keep_alive_idle?: number
  tcp_keep_alive_interval?: number
  tcp_user_timeout?: number
  accept_proxy_protocol?: boolean
  interface?: string
  v6_only?: boolean
}


export interface FallbackItem {
  name?: string
  alpn?: string
  path?: string
  dest: string
  xver?: number
}

export interface ServerOutbound {
  id: number
  server_id: number
  tag: string
  protocol: string
  settings_json: string
  stream_settings_json?: string
  outbound_json?: string
  send_through?: string
  enabled: boolean
  priority: number
  remark: string
  inbound_ref?: number // Phase T：引用落地入站
  send_proxy_protocol?: boolean // 引用型出站向落地发送 PROXY Protocol v2（通过 finalmask.tcp 注入）
  tls_verify_mode?: string // 节点间 TLS 验证方式: '' (自动), 'ca' (托管CA), 'pin' (指纹Pin)
  owner_inbound_id?: number // C2：>0 = 由该四层直通入站自动维护（目标只能在通道页/入站页改）
  created_at: string
  updated_at: string
}

// Phase T：证书（PEM 不回传）
export interface CertRef {
  server_id: number
  server_name: string
  inbound_id: number
  inbound_tag: string
}

export interface CertChainItem {
  common_name: string
  organization?: string
  issuer_cn?: string
  key_type?: string
  not_before?: string
  not_after?: string
  is_ca: boolean
}

export interface CACertItem {
  id: number
  name: string
  common_name: string
  organization: string
  country: string
  ca_cert_pem: string
  has_key: boolean
  not_before?: string
  not_after: string
  key_type: string
  signature_algorithm?: string
  serial_number?: string
  issuer_cn?: string
  issuer_o?: string
  chain?: CertChainItem[]
  remark: string
  issued_count: number
  created_at: string
}

export interface CertItem {
  id: number
  domain: string
  common_name?: string
  san_dns?: string[]
  san_ip?: string[]
  cert_pem?: string
  not_before?: string
  not_after: string
  pin_sha256: string // leaf DER SHA-256（hex），链式代理 TLS 中转出站自动 pin
  self_signed: boolean // 面板一键生成的自签证书
  ca_id?: number
  ca_name?: string
  key_type?: string
  signature_algorithm?: string
  serial_number?: string
  issuer_cn?: string
  issuer_o?: string
  chain?: CertChainItem[]
  remark: string
  refs: CertRef[] // 引用该证书的入站位置（服务器/入站标签）
  created_at: string
}

// Phase T：权限组
export interface PermissionGroup {
  id: number
  name: string
  remark: string
  clash_template?: string // 组内自定义模板（绑定时为模板快照，未绑定时为生效内容）
  sub_template_id?: number | null // 绑定的模板库条目；空 = 自定义（空键）
  sub_template_name?: string // 绑定模板名（悬挂绑定为空）
  template_mode?: 'custom' | 'bound' // 空键状态
  template_source?: 'bound' | 'custom' | 'default' // 实际内容来源
  access_point_count?: number
  access_point_ids?: number[] // 组内优先级序（订阅输出同序）
  access_point_names?: string[]
  sort_order?: number // 管理端列表展示排序（拖拽维护，越小越靠前）
  created_at: string
  updated_at: string
}

export interface ServerRoutingRule {
  id: number
  server_id: number
  outbound_tag: string
  rule_json?: string
  domain?: string
  ip?: string
  port?: string
  network?: string
  protocol?: string
  inbound_tag?: string
  enabled: boolean
  priority: number
  remark: string
  owner_inbound_id?: number // C2：>0 = 由该四层直通入站自动维护（可编辑，不可删除）
  created_at: string
  updated_at: string
}

export type NoticeCategory = 'notice' | 'guide'

export interface NoticeItem {
  id: number
  category?: NoticeCategory
  title: string
  content: string
  is_pinned: boolean
  is_popup: boolean
  status: number
  sort_order: number
  created_at: string
  updated_at: string
}

export interface NoticePayload {
  category?: NoticeCategory
  title: string
  content: string
  is_pinned?: boolean
  is_popup?: boolean
  status?: number
  sort_order?: number
}

/** 管理端提醒（派生模型：后端每次按当前状态现算，不落库；已读保留并沉底）。 */
export interface AdminNotificationItem {
  key: string
  category: 'server' | 'version' | 'cert'
  severity: 'critical' | 'high' | 'medium' | 'low'
  title: string
  detail: string
  action_path: string
  action_label: string
  due_at?: string
  /** 条件状态指纹：已读之后条件升级时会重新变为未读。 */
  fingerprint: string
  read: boolean
}

export interface AdminNotificationsResult {
  items: AdminNotificationItem[]
  total: number
  unread_count: number
  generated_at: string
}

/** 用户端通知收件箱条目（聚合系统派生提醒、事件落库与已发布系统公告）。 */
export interface UserNotificationItem {
  key: string
  source: 'system' | 'notice' | 'ticket'
  severity: 'critical' | 'high' | 'medium' | 'low'
  title: string
  detail: string
  action_path?: string
  action_label?: string
  notice_id?: number
  read: boolean
  created_at?: string
  fingerprint?: string
}

export interface UserNotificationsResult {
  items: UserNotificationItem[]
  total: number
  unread_count: number
  generated_at: string
}
