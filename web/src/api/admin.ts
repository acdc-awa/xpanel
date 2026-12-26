import { http } from './http'
import type {
  DashboardData,
  DashboardRealtimeData,
  ServerMetricsData,
  AdminUser,
  AdminUserPage,
  ApiResp,
  AuditLog,
  CertItem,
  CACertItem,
  CreateInvitationResult,
  InboundItem,
  UserAccessPoint,
  Invitation,
  Order,
  PermissionGroup,
  Plan,
  NoticeCategory,
  NoticeItem,
  NoticePayload,
  AdminNotificationsResult,
  ServerOutbound,
  ServerRoutingRule,
} from './types'

export type {
  DashboardData,
  DashboardRealtimeData,
  ServerMetricsData,
  AdminUser,
  AdminUserPage,
  AuditLog,
  CertItem,
  CACertItem,
  InboundItem,
  UserAccessPoint,
  AccessPointClientTLS,
  Invitation,
  Order,
  PermissionGroup,
  Plan,
  ServerOutbound,
  ServerRoutingRule,
} from './types'

/** 仪表盘流量口径：今日 / 近 7 天 / 本月（驱动排行榜与服务器流量分布，三者同源）。 */
export type RankPeriod = 'today' | '7d' | '30d' | 'month'

/**
 * 仪表盘完整报表（scope=full，缺省）：重聚合 SQL，低频轮询（30s）。
 * days / rank_period 只对本端点生效。
 */
export function getDashboard(days?: 3 | 7 | 30, rankPeriod?: RankPeriod) {
  const params: Record<string, string | number> = {}
  if (days) params.days = days
  if (rankPeriod) params.rank_period = rankPeriod
  return http.get<ApiResp<DashboardData>>('/admin/dashboard', { params })
}

/**
 * 仪表盘高频轻量实时指标：与完整报表同一端点，用 scope=realtime 只取内存快照
 * （一条 servers 查询 + 网关内存，不含任何聚合），高频轮询（默认 3s）。
 */
export function getDashboardRealtime() {
  return http.get<ApiResp<DashboardRealtimeData>>('/admin/dashboard', {
    params: { scope: 'realtime' },
  })
}

export interface BackupItem {
  file: string
  size: number
  created_at: string
}

export function getBackups() {
  return http.get<ApiResp<{ items: BackupItem[] }>>('/admin/backup')
}

export function createBackup() {
  return http.post<ApiResp<BackupItem>>('/admin/backup')
}

export function deleteBackup(file: string) {
  return http.delete<ApiResp<{ file: string }>>(`/admin/backup/${encodeURIComponent(file)}`)
}

/** 上传本地 .db 备份（multipart 字段 file）；后端会先校验再入库。 */
export function uploadBackup(file: File) {
  const fd = new FormData()
  fd.append('file', file)
  // 备份可达数十 MB，放宽超时；body 上限由后端上传专用分组放开。
  return http.post<ApiResp<BackupItem>>('/admin/backup/upload', fd, { timeout: 300000 })
}

export interface RestoreResult {
  file: string
  safety_backup: BackupItem
  restarting: boolean
}

/** 用指定备份替换当前数据库并触发面板重启（重启后需重新登录）。 */
export function restoreBackup(file: string) {
  return http.post<ApiResp<RestoreResult>>('/admin/backup/restore', { file })
}

// ---- 数据管理（日志可视化 / 按日期清理 / 空间回收） ----

export interface LogDayStat {
  date: string
  traffic_logs: number
  node_reports: number
  audit_logs: number
}

export interface AuditCategoryStat {
  code: string
  label: string
  locked: boolean
  total: number
  disabled: boolean
  retention_days: number
}

export interface AuditPolicy {
  disabled_categories: string[]
  skip_restart_xray: boolean
  retention_days: Record<string, number>
}

export interface LogStats {
  days: LogDayStat[]
  totals: { traffic_logs: number; node_reports: number; audit_logs: number }
  traffic_min_delete: string
  retention: Record<string, string>
  audit_categories: AuditCategoryStat[]
  audit_policy: AuditPolicy
  sqlite_avail: boolean
  db_size?: number
  wal_size?: number
}

export function getLogStats(days: number) {
  return http.get<ApiResp<LogStats>>('/admin/data/log-stats', { params: { days } })
}

export function cleanupLogs(table: string, before: string, categories?: string[]) {
  const payload: { table: string; before: string; categories?: string[] } = { table, before }
  if (categories && categories.length > 0) {
    payload.categories = categories
  }
  return http.post<ApiResp<{ table: string; before: string; deleted: number; categories?: string[] }>>(
    '/admin/data/logs/cleanup',
    payload,
  )
}

export function updateAuditPolicy(policy: AuditPolicy) {
  return http.put<ApiResp<AuditPolicy>>('/admin/data/audit-policy', policy)
}

export interface AuditCleanupPreview {
  before: string
  total: number
  counts: Record<string, number>
}

export function getAuditCleanupPreview(before: string) {
  return http.get<ApiResp<AuditCleanupPreview>>('/admin/data/audit-cleanup-preview', { params: { before } })
}

export interface VacuumResult {
  db_size_before: number
  wal_size_before: number
  db_size_after: number
  wal_size_after: number
  reclaimed: number
}

export function vacuumDatabase() {
  return http.post<ApiResp<VacuumResult>>('/admin/data/vacuum')
}

export interface SystemStatus {
  app_name: string
  app_env: string
  panel_version: string
  go_version: string
  goroutines: number
  uptime_seconds: number
  server_time: string
  db_driver: string
  db_ok: boolean
  db_latency_ms: number
  db_error?: string
  mem_alloc_mb: number
  mem_sys_mb: number
  backup_enabled: boolean
  /** 数据库协议版本（schema versioning）：库记录值 / 面板期望值 */
  schema_version?: string
  schema_min_compatible?: string
  schema_migrated_by?: string
  schema_expected?: number
  counts: {
    users: number
    servers: number
    inbounds: number
    orders: number
    gift_cards: number
    audit_logs: number
  }
}

export function getSystemStatus() {
  return http.get<ApiResp<SystemStatus>>('/admin/system/status')
}

// ===== 管理端提醒（顶栏铃铛）：派生 + 已读指纹 =====

export function getNotifications() {
  return http.get<ApiResp<AdminNotificationsResult>>('/admin/notifications')
}

/** 标记单条管理端提醒为已读（记录指纹；条件升级时自动恢复未读）。 */
export function markAdminNotificationRead(key: string) {
  return http.post<ApiResp<{ read: boolean; dismissed: boolean }>>(
    `/admin/notifications/${encodeURIComponent(key)}/read`,
  )
}

/** 批量将当前全部管理端提醒标记为已读。 */
export function markAllAdminNotificationsRead() {
  return http.post<ApiResp<{ marked: number }>>('/admin/notifications/read-all')
}

/** 删除单条已读管理端提醒（当前条件指纹下隐藏，条件升级后自动以未读重现）。 */
export function deleteAdminNotification(key: string) {
  return http.delete<ApiResp<{ deleted: boolean }>>(
    `/admin/notifications/${encodeURIComponent(key)}`,
  )
}

/** 清空当前管理端列表中所有已读提醒。 */
export function clearReadAdminNotifications() {
  return http.post<ApiResp<{ deleted: number }>>('/admin/notifications/clear-read')
}

/** 向后兼容别名：语义已统一为标记已读。 */
export function dismissNotification(key: string) {
  return markAdminNotificationRead(key)
}

// ===== 面板内更新（容器形态自更新：下载校验替换后容器自重启） =====

export interface UpdateCheckResult {
  enabled: boolean
  current_version: string
  latest_version?: string
  available?: boolean
  asset_url?: string
  sha256_url?: string
}

export function checkUpdate() {
  return http.get<ApiResp<UpdateCheckResult>>('/admin/update/check')
}

// 更新进度快照（phase 语义与 agent UpgradeProgressPayload 对齐，见后端 update.go）
export interface UpdateProgress {
  running: boolean
  phase: string // checking | downloading | verifying | replacing | restarting | failed | success
  from_version?: string
  target_version?: string
  message?: string
  error?: string
  started_at?: string
  updated_at?: string
}

export interface UpdateStatusResult {
  enabled: boolean
  current_version: string
  progress: UpdateProgress
}

export function getUpdateStatus() {
  return http.get<ApiResp<UpdateStatusResult>>('/admin/update/status')
}

export function applyUpdate(version = '') {
  // 显式携带目标版本：审计日志记录的是请求体，之前传空串导致日志里只见 {"version":""}（2026-09-03）。
  // 服务端解析更新源后立即返回（下载/替换转后台执行），进度经 getUpdateStatus 轮询获取。
  return http.post<ApiResp<{ ok: boolean; started: boolean; version: string; message: string; progress?: UpdateProgress }>>(
    '/admin/update/apply',
    { version },
    { timeout: 30000 },
  )
}

// 版本列表（安装历史版本 / 回滚）：来自 GitHub Release API，安装仍走 applyUpdate(version)。
export interface ReleaseItem {
  version: string
  name?: string
  published_at?: string
  prerelease?: boolean
  installable: boolean // 当前架构是否有可用资产
  current: boolean // 是否为当前运行版本
  asset_url?: string
}

export interface ReleasesResult {
  enabled: boolean
  current_version: string
  releases: ReleaseItem[]
}

export function listReleases() {
  return http.get<ApiResp<ReleasesResult>>('/admin/update/releases', { timeout: 20000 })
}

export function getServerMetrics(id: number, range = '1h') {
  return http.get<ApiResp<ServerMetricsData>>(`/admin/servers/${id}/metrics`, { params: { range } })
}

// 节点当前在线用户（agent 心跳携带的 xray OnlineMap 快照，连接级实时数据）
export interface OnlineUserIPItem {
  email: string
  kind: 'user' | 'relay' | 'other' // user=面板用户 / relay=中转内部账户 / other=自定义 email
  name?: string // kind=user 时的邮箱
  user_id?: number
  ips: string[]
}

export function getServerOnlineIPs(id: number) {
  return http.get<ApiResp<{ online_users: number; users: OnlineUserIPItem[] }>>(`/admin/servers/${id}/online-ips`)
}

/** 单条（用户, 入站）瞬时速率（快车道 metrics 帧，纯内存）。 */
export interface UserRateItem {
  email: string
  stats_email: string
  user_id?: number
  /** 0 = 旧统计键（user-<uid>@panel.local）反解不出入站 */
  inbound_id: number
  inbound_tag: string
  inbound_name: string
  up: number
  down: number
}

export interface UserRatesData {
  /** false = 节点从未发过快车道帧（旧 agent），前端隐藏速率列与入站筛选 */
  supported: boolean
  /** 速率帧到达时刻（unix 秒）；0 = 无 */
  sampled_at: number
  inbounds: { id: number; tag: string; name: string }[]
  rates: UserRateItem[]
}

export function getServerUserRates(id: number) {
  return http.get<ApiResp<UserRatesData>>(`/admin/servers/${id}/user-rates`)
}

// ===== 站点设置（设置页，批7 分组式：site/captcha） =====

export interface SiteGroup {
  app_name: string
  app_description: string
  logo: string
  favicon: string
  subscribe_domain: string
  subscribe_url: string
  subscribe_path: string
  sub_deny_code: string
  sub_clean_ua: string
  sub_strict_ua: string
  sub_blocked_ua: string
  sub_profile_title: string
  sub_update_interval: string
  tos_url: string
  stop_register: string
  currency: string
  currency_symbol: string
}

export interface CaptchaGroup {
  captcha_enable: string
  captcha_type: string
  turnstile_site_key: string
  /** 只写不读：后端不会回显明文；表单留空表示「保持原密钥不变」。 */
  turnstile_secret_key?: string
  /** 只读：secret 是否已配置（"1"/"0"）。 */
  turnstile_secret_key_configured?: string
  /** 写入指令：值为 "1" 时清除已保存的 secret。 */
  turnstile_secret_key_clear?: string
}

// 节点上报周期（秒；agent_settings 消息下发到在线节点，保存即时生效）
export interface AgentGroup {
  agent_report_interval: string
  /** 兼容旧版 Agent 的状态心跳周期，默认 5s（telemetry_v2 新版 Agent 已停发周期 heartbeat） */
  agent_heartbeat_interval: string
  /** 整机实时指标周期（CPU / 内存 / 磁盘 / 网速 / 连接数 / 网卡计数），默认 3s */
  agent_metrics_interval: string
  /** 在线用户与每用户速率周期（telemetry_v2），默认 5s */
  agent_online_interval: string
}

// 时区：business_timezone 决定按天口径（今日/每日汇总），display_timezone 决定前端展示（browser=跟随浏览器）
export interface TimezoneGroup {
  business_timezone: string
  display_timezone: string
}

export interface SiteSettings {
  site: SiteGroup
  captcha: CaptchaGroup
  agent: AgentGroup
  retention?: Record<string, string>
  timezone?: TimezoneGroup
}

// 保存时各分组按需提交（分组内的字段也可省略，例如 secret 留空=保持原值）
export interface SiteSettingsUpdate {
  site?: Partial<SiteGroup>
  captcha?: Partial<CaptchaGroup>
  agent?: Partial<AgentGroup>
  retention?: Record<string, string>
  timezone?: Partial<TimezoneGroup>
}

export function getSettings() {
  return http.get<ApiResp<SiteSettings>>('/admin/settings')
}

export function updateSettings(payload: SiteSettingsUpdate) {
  return http.put<ApiResp<SiteSettings>>('/admin/settings', payload)
}

export interface AdminUserQuery {
  status?: '' | '0' | '1'
  plan_id?: '' | number
  group_id?: '' | number
  role?: '' | 'user' | 'admin'
}

export function getUsers(page = 1, size = 20, keyword = '', filters?: AdminUserQuery) {
  const params: Record<string, string | number> = { page, size, keyword }
  if (filters) {
    if (filters.status !== undefined && filters.status !== '') params.status = filters.status
    if (filters.plan_id !== undefined && filters.plan_id !== '') params.plan_id = filters.plan_id
    if (filters.group_id !== undefined && filters.group_id !== '') params.group_id = filters.group_id
    if (filters.role !== undefined && filters.role !== '') params.role = filters.role
  }
  return http.get<ApiResp<AdminUserPage>>('/admin/users', { params })
}

export function getUser(id: number) {
  return http.get<ApiResp<{ user: AdminUser }>>(`/admin/users/${id}`)
}

export function updateUser(
  id: number,
  payload: {
    email?: string
    role?: 'admin' | 'user'
    plan_id?: number
    permission_group_id?: number
    expire_at?: string | null
    status?: number
    password?: string
    remark?: string
    auto_renew_expire?: boolean
    auto_renew_exhaust?: boolean
  },
) {
  return http.put<ApiResp<{ user: AdminUser }>>(`/admin/users/${id}`, payload)
}

export function getInvitations() {
  return http.get<ApiResp<{ items: Invitation[] }>>('/admin/invitations')
}

export function getUserSubscribeToken(id: number) {
  return http.get<ApiResp<{ id: number; subscribe_token: string }>>(`/admin/users/${id}/subscribe-token`)
}

export function resetUserSubscribeToken(id: number) {
  return http.post<ApiResp<{ id: number; subscribe_token: string; uuid?: string }>>(`/admin/users/${id}/subscribe-token/reset`)
}

export function createInvitations(count: number, expires?: string) {
  return http.post<ApiResp<CreateInvitationResult>>('/admin/invitations', {
    count,
    expires: expires ?? '',
  })
}

export function revokeInvitation(id: number) {
  return http.delete<ApiResp<{ id: number; status: number }>>(`/admin/invitations/${id}`)
}

// ===== P1 节点通道：服务器管理 =====

export interface ServerItem {
  id: number
  server_type?: 'xray'
  name: string
  host: string
  node_id: string
  location: string
  remark: string
  status: number // 0 离线 1 在线
  sort_order?: number // 排序序号（越小越靠前）
  config_status: string // pushed / pending / ''（无待推送配置）
  push_error?: string // 待推送配置最近一次失败原因（仅 pending 时有值）
  push_attempts?: number // 待推送配置累计失败次数
  push_last_try_at?: string | null
  xray_running: boolean // 节点心跳上报的 xray 进程运行状态
  xray_state?: string // running / restarting / failed / stopped（旧 agent 为空）
  xray_last_error?: string // 最近一次 xray 启动失败原因（含退出码与 xray 原始报错）
  xray_error_at?: string | null // 该原因的观测时刻
  xray_failures?: number // 连续启动失败次数（成功后归零）
  xray_disk_hash?: string // 节点磁盘配置内容哈希（sha256；旧 agent 为空）
  xray_running_hash?: string // 节点当前运行中配置的内容哈希（热更落盘只改磁盘，不改它）
  config_drift?: boolean // 节点磁盘与主控记录不一致（第三方改动 / 落盘失败 / 回退过）
  // 面板状态（后端推导）：none 未投递 / pending 待推送 / rejected 节点拒绝 / synced 已同步 / drift 磁盘偏离
  push_state?: string
  default_outbound_tag: string // 路由默认出口
  routing_domain_strategy: string // 路由域名策略（路由匹配阶段）
  agent_version: string // 节点心跳上报的 agent 版本（旧 agent 为空）
  xray_version?: string // 节点心跳上报的 xray 内核版本（旧 agent 为空）
  // 连接数快照（-1 = 从未上报；0 是合法值）
  conn_tcp_established: number // TCP 已建立连接数
  conn_tcp_total: number // TCP 表项总数（不含 LISTEN）
  conn_udp: number // UDP 绑定 socket 数（不是会话数）
  expire_at?: string // VPS 到期日（YYYY-MM-DD，空串=未设置；仅作到期提醒）
  price?: string // 续费价格/备注（如 年付 ¥120 / $5.99/月）
  idc_address?: string // IDC 控制台地址
  // 网卡周期流量独立配置（schema v11：与到期日解耦，精确到分钟，1000 进制 GB）
  nic_reset_mode?: NicResetMode
  nic_reset_anchor?: string // natural_month 为 HH:MM；其余模式为 YYYY-MM-DD HH:MM
  nic_reset_days?: number // 仅 fixed_days 模式使用（1..3650）
  nic_interfaces?: string[] // 手动指定统计网卡（空数组=自动识别 IPv4+IPv6 默认路由并集）
  detected_nics?: DetectedNicInfo[] // Agent 建连首帧与按需状态查询上报的本机网卡清单
  nic_quota_gb?: number // 每周期流量额度（1000 进制 GB，0=不限）
  nic_quota_direction?: NicQuotaDirection // 额度口径
  nic_traffic?: ServerNicTraffic // 本周期用量 + 进度（列表接口附带）
  show_in_availability?: boolean // 是否在用户端「节点可用性」栏目展示
  public_name?: string // 用户端可用性栏目对外展示名（留空回退为地区+服务器名）
  last_seen_at: string | null
  created_at: string
}

export type NicQuotaDirection = 'total' | 'rx' | 'tx' | 'max'

export type NicResetMode =
  | 'natural_month'
  | 'monthly'
  | 'quarterly'
  | 'semi_annual'
  | 'yearly'
  | 'fixed_days'
  | 'none'

export interface DetectedNicInfo {
  name: string
  rx_bytes: number
  tx_bytes: number
  is_default?: boolean
  is_virtual?: boolean
  selected?: boolean
}

/** 服务器网卡周期流量（整机物理网卡口径，1000 进制 GB，不是 xray 用户流量）。 */
export interface ServerNicTraffic {
  rx_bytes: number // 生效下行（含本周期校准）
  tx_bytes: number // 生效上行（含本周期校准）
  total_bytes: number // Rx+Tx
  raw_rx_bytes: number // 原始实测下行
  raw_tx_bytes: number // 原始实测上行
  calibrated: boolean // 本周期是否已手动校准
  cal_rx_offset?: number
  cal_tx_offset?: number
  cycle_start: string // 业务时区 YYYY-MM-DD HH:MM（none 无起点时为空）
  cycle_end?: string // 业务时区 YYYY-MM-DD HH:MM（不含；none 为空）
  cycle_start_unix?: number
  cycle_end_unix?: number
  cycle_mode: NicResetMode
  cycle_label: string
  tracked_since?: string // 账本最早记录时刻 YYYY-MM-DD HH:MM；空=还没有数据
  partial: boolean // 数据起点晚于周期起点（本周期不完整）
  quota_gb: number // 1000 进制 GB，0=不限
  quota_bytes: number
  quota_direction: NicQuotaDirection
  quota_used_bytes: number // 已按 quota_direction 取口径
  quota_percent: number // 可 >100
  quota_state?: '' | 'ok' | 'warning' | 'exceeded'
}

export interface CreateServerResult {
  server: ServerItem
  node_id: string
  secret: string // 仅创建时返回一次
  install_cmd: string // 节点一键安装命令（含 secret，仅创建时有效）
}

export interface CommandResult<T = unknown> {
  ok: boolean
  error: string
  data: T
}

export function getServers() {
  return http.get<ApiResp<{ items: ServerItem[] }>>('/admin/servers')
}

export function createServer(payload: {
  server_type?: 'xray'
  name: string
  host: string
  location?: string
  remark?: string
  expire_at?: string | null // YYYY-MM-DD；null/空=不设到期日
  price?: string
  idc_address?: string
  nic_reset_mode?: NicResetMode
  nic_reset_anchor?: string
  nic_reset_days?: number
  nic_interfaces?: string[]
  nic_quota_gb?: number
  nic_quota_direction?: NicQuotaDirection
  sort_order?: number
  show_in_availability?: boolean
  public_name?: string
}) {
  return http.post<ApiResp<CreateServerResult>>('/admin/servers', payload)
}

export function deleteServer(id: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/servers/${id}`)
}

export function updateServer(
  id: number,
  payload: {
    server_type?: 'xray'
    name?: string
    host?: string
    location?: string
    remark?: string
    default_outbound_tag?: string
    routing_domain_strategy?: string
    expire_at?: string | null // 缺省=不更新；null/空串=清空；否则 YYYY-MM-DD
    price?: string
    idc_address?: string
    nic_reset_mode?: NicResetMode
    nic_reset_anchor?: string
    nic_reset_days?: number
    nic_interfaces?: string[]
    nic_quota_gb?: number
    nic_quota_direction?: NicQuotaDirection
    sort_order?: number
    show_in_availability?: boolean
    public_name?: string
  },
) {
  return http.put<ApiResp<{ server: ServerItem }>>(`/admin/servers/${id}`, payload)
}

export function calibrateServerNic(
  id: number,
  payload: {
    clear?: boolean
    mode?: 'total' | 'split'
    used_gb?: number
    rx_gb?: number
    tx_gb?: number
  },
) {
  return http.put<ApiResp<{ nic_traffic: ServerNicTraffic }>>(`/admin/servers/${id}/nic-calibration`, payload)
}

export function resetServerSecret(id: number) {
  return http.post<ApiResp<{ node_id: string; secret: string; install_cmd?: string }>>(`/admin/servers/${id}/reset-secret`)
}

/** 全量重排：ids 必须覆盖当前全部服务器（顺序即新 sort_order），页面数据过期时后端返回 400。 */
export function reorderServers(ids: number[]) {
  return http.put<ApiResp<{ ordered: number }>>('/admin/servers/order', { ids })
}

// ---- 服务器指令（单台与批量共用同一端点） ----

export type ServerCommandType = 'upgrade_agent' | 'upgrade_xray' | 'restart_xray' | 'push_config' | 'get_status' | 'get_logs'

export interface ServerCommandPayload {
  ids: number[]
  type: ServerCommandType
  target?: string
  force?: boolean
  config_json?: string
  lines?: number
}

export interface CommandDispatchSkip {
  id: number
  name?: string
  reason: string
}

export interface CommandDispatchResult {
  target: string
  dispatched: { id: number; name: string }[]
  skipped: CommandDispatchSkip[]
}

/**
 * 统一的服务器指令入口：单台传 `ids:[id]`，批量传多个 id。
 * - 动作类（升级 Agent / 升级 Xray / 重启 Xray）立即返回派发清单，实际结果经
 *   `getServerUpgradeStatuses()` 轮询；节点下载二进制可能耗时数分钟，所以不能同步等。
 * - 查询/推送类（get_status / get_logs / push_config）只接受单台，同步返回节点回执。
 */
export function runServerCommand<T = CommandResult | CommandDispatchResult>(payload: ServerCommandPayload) {
  return http.post<ApiResp<T>>('/admin/servers/command', payload)
}

export interface AgentVersionInfo {
  latest_version: string
  repo: string
  checked_at: string
}

// 查询官方最新的 Agent 发布版本
export function getAgentLatestVersion(refresh = false) {
  return http.get<ApiResp<AgentVersionInfo>>('/admin/servers/agent-version', {
    params: refresh ? { refresh: 1 } : undefined,
  })
}

export interface AgentUpgradeStatus {
  phase: 'starting' | 'checking' | 'downloading' | 'verifying' | 'replacing' | 'restarting' | 'failed' | 'success'
  target?: string
  message: string
  error?: string
  ts: number
  // 操作对象：agent（默认/空）| xray | restart。三者共用同一个状态槽，界面据此显示对应文案。
  kind?: 'agent' | 'xray' | 'restart'
}

export function getServerUpgradeStatus(id: number) {
  return http.get<ApiResp<{ status: AgentUpgradeStatus | null }>>(`/admin/servers/${id}/upgrade-status`)
}

// ---- 版本目录（Agent / Xray 共用，均读 releases.atom） ----

export interface ReleaseVersionInfo {
  latest_version: string
  versions: string[]
  checked_at: string
}

// 可选内核版本（含 prerelease，按新→旧；atom 只给最近若干条，更老的版本由界面手填）
export function getXrayVersions(refresh = false) {
  return http.get<ApiResp<ReleaseVersionInfo>>('/admin/servers/xray-versions', {
    params: refresh ? { refresh: 1 } : undefined,
  })
}

// Agent 可选版本（与内核版本目录同源；用于面板内自由升级/降级）
export function getAgentVersions(refresh = false) {
  return http.get<ApiResp<ReleaseVersionInfo>>('/admin/servers/agent-versions', {
    params: refresh ? { refresh: 1 } : undefined,
  })
}

export function getServerUpgradeStatuses(ids?: number[]) {
  return http.get<ApiResp<{ statuses: Record<string, AgentUpgradeStatus> }>>('/admin/servers/upgrade-status', {
    params: ids?.length ? { ids: ids.join(',') } : undefined,
  })
}

// ===== P3 入站管理 + 配置生成 =====

export interface InboundPayload {
  server_id: number
  tag: string
  protocol: string
  port: number
  listen?: string
  settings_json?: string
  stream_settings?: string
  sniffing?: string
  ratio?: number
  total_gb?: number
  expiry_time?: string | null
  traffic_reset?: string
  remark?: string
  type?: string // user / tunnel（forward 仅存量）
  target_inbound_id?: number
  target_address?: string
  target_port?: number
  cert_id?: number
  flow?: string // 入站级流控：空=无流控 / xtls-rprx-vision
}

export function getInbounds(serverId?: number) {
  return http.get<ApiResp<{ items: InboundItem[] }>>('/admin/inbounds', {
    params: serverId ? { server_id: serverId } : {},
  })
}

export function createInbound(payload: InboundPayload) {
  return http.post<ApiResp<{ inbound: InboundItem }>>('/admin/inbounds', payload)
}

export function updateInbound(id: number, payload: Partial<InboundPayload>) {
  return http.put<ApiResp<{ inbound: InboundItem }>>(`/admin/inbounds/${id}`, payload)
}

export function deleteInbound(id: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/inbounds/${id}`)
}

export function toggleInbound(id: number) {
  return http.post<ApiResp<{ id: number; enabled: boolean }>>(`/admin/inbounds/${id}/toggle`)
}

// 证书与 CA 根证书体系
export function getCACerts() {
  return http.get<ApiResp<{ items: CACertItem[] }>>('/admin/ca-certs')
}

export function createCACert(payload: { name?: string; ca_cert_pem: string; ca_key_pem?: string; remark?: string }) {
  return http.post<ApiResp<{ ca_cert: CACertItem }>>('/admin/ca-certs', payload)
}

export function generateCACert(payload: {
  name: string
  common_name?: string
  organization?: string
  country?: string
  key_type?: string
  valid_days?: number
  remark?: string
}) {
  return http.post<ApiResp<{ ca_cert: CACertItem }>>('/admin/ca-certs/generate', payload)
}

export function issueCertFromCA(
  id: number,
  payload: {
    domain: string
    san_dns?: string[]
    san_ip?: string[]
    organization?: string
    country?: string
    key_type?: string
    valid_days?: number
    remark?: string
  },
) {
  return http.post<ApiResp<{ cert: CertItem }>>(`/admin/ca-certs/${id}/issue`, payload)
}

export function updateCACert(id: number, payload: { remark: string }) {
  return http.put<ApiResp<{ ca_cert: CACertItem }>>(`/admin/ca-certs/${id}`, payload)
}

export function deleteCACert(id: number) {
  return http.delete<ApiResp<{ ok: boolean }>>(`/admin/ca-certs/${id}`)
}

export function getCerts() {
  return http.get<ApiResp<{ items: CertItem[] }>>('/admin/certs')
}

export interface CertPayload {
  domain?: string
  cert_pem: string
  key_pem: string
  remark?: string
}

export function createCert(payload: CertPayload) {
  return http.post<ApiResp<{ cert: CertItem }>>('/admin/certs', payload)
}

export interface SelfSignedCertPayload {
  domain: string
  san_dns?: string[]
  san_ip?: string[]
  organization?: string
  country?: string
  key_type?: string
  valid_days?: number
  remark?: string
}

// 一键生成自签证书（链式代理 TLS 场景：自动生成 + pin 计算，中转出站自动注入）
export function generateSelfSignedCert(payload: SelfSignedCertPayload) {
  return http.post<ApiResp<{ cert: CertItem }>>('/admin/certs/self-signed', payload)
}

export function updateCert(id: number, payload: { remark: string }) {
  return http.put<ApiResp<{ cert: CertItem }>>(`/admin/certs/${id}`, payload)
}

export function deleteCert(id: number) {
  return http.delete<ApiResp<{ ok: boolean }>>(`/admin/certs/${id}`)
}

// Phase T：权限组
export function getPermissionGroups() {
  return http.get<ApiResp<{ items: PermissionGroup[] }>>('/admin/permission-groups')
}

/** 全量重排：ids 必须覆盖当前全部权限组（顺序即新 sort_order），页面数据过期时后端返回 400。 */
export function reorderPermissionGroups(ids: number[]) {
  return http.put<ApiResp<{ ordered: number }>>('/admin/permission-groups/order', { ids })
}

export interface PermissionGroupPayload {
  name: string
  remark?: string
  clash_template?: string
}

export function createPermissionGroup(payload: PermissionGroupPayload) {
  return http.post<ApiResp<{ group: PermissionGroup }>>('/admin/permission-groups', payload)
}

export function updatePermissionGroup(id: number, payload: Partial<PermissionGroupPayload>) {
  return http.put<ApiResp<{ group: PermissionGroup }>>(`/admin/permission-groups/${id}`, payload)
}

// 组视角原子重排：access_point_ids 数组顺序 = 组内优先级（订阅节点输出同序）
export function setPermissionGroupAccessPoints(id: number, accessPointIds: number[]) {
  return http.put<ApiResp<{ access_point_ids: number[] }>>(`/admin/permission-groups/${id}/access-points`, {
    access_point_ids: accessPointIds,
  })
}

export interface TemplatePreviewResult {
  rendered: string
  proxy_count: number
  proxy_names: string[]
  is_sample_nodes: boolean
  template_mode?: 'custom' | 'bound'
  template_source?: 'bound' | 'custom' | 'default'
  template_name?: string
}

export function previewPermissionGroupTemplate(id: number, template: string) {
  return http.post<ApiResp<TemplatePreviewResult>>(`/admin/permission-groups/${id}/preview-template`, {
    template,
  })
}

// 绑定订阅模板库条目（活引用）：绑定后该组订阅跟随模板内容更新。
export function bindPermissionGroupSubTemplate(id: number, subTemplateId: number) {
  return http.put<ApiResp<{ group: PermissionGroup }>>(`/admin/permission-groups/${id}/sub-template`, {
    sub_template_id: subTemplateId,
  })
}

// 转为自定义（空键）：服务端先把当前模板内容落进组内副本，再清空绑定。
export function clearPermissionGroupSubTemplate(id: number) {
  return http.delete<ApiResp<{ group: PermissionGroup }>>(`/admin/permission-groups/${id}/sub-template`)
}

export function deletePermissionGroup(id: number) {
  return http.delete<ApiResp<{ ok: boolean }>>(`/admin/permission-groups/${id}`)
}

// ===== 命名订阅模板库（可绑定给多个权限组） =====

export interface SubTemplate {
  id: number
  name: string
  content: string
  usage_count?: number // 绑定该模板的权限组数量
  group_names?: string[] // 绑定该模板的权限组名
  created_at: string
  updated_at: string
}

export function getSubTemplates() {
  return http.get<ApiResp<SubTemplate[]>>('/admin/sub-templates')
}

export function createSubTemplate(payload: { name: string; content: string }) {
  return http.post<ApiResp<SubTemplate>>('/admin/sub-templates', payload)
}

export function updateSubTemplate(id: number, payload: { name: string; content: string }) {
  return http.put<ApiResp<SubTemplate>>(`/admin/sub-templates/${id}`, payload)
}

export function deleteSubTemplate(id: number) {
  return http.delete<ApiResp<{ deleted: boolean; detached_group_count?: number }>>(`/admin/sub-templates/${id}`)
}

export function getXrayKeys() {
  return http.get<ApiResp<{ private_key: string; public_key: string }>>('/admin/xray/keys')
}

// VLESS Encryption（vlessenc 安全层）decryption/encryption 配对一键生成（ML-KEM-768）
export function getXrayVlessEnc() {
  return http.get<ApiResp<{ decryption: string; encryption: string }>>('/admin/xray/vlessenc')
}

export function getServerConfigPreview(serverId: number) {
  return http.get<ApiResp<{ config: string }>>(`/admin/servers/${serverId}/config-preview`)
}

// ===== M2 节点出站（3x-ui outbound） =====

export interface OutboundPayload {
  tag: string
  protocol: string
  settings_json?: string
  stream_settings_json?: string
  outbound_json?: string
  send_through?: string
  enabled?: boolean
  priority?: number
  remark?: string
  inbound_ref?: number // Phase T：引用落地入站（0/null = 手动）
}

export function getServerOutbounds(serverId: number) {
  return http.get<ApiResp<{ items: ServerOutbound[] }>>(`/admin/servers/${serverId}/outbounds`)
}

export function createServerOutbound(serverId: number, payload: OutboundPayload) {
  return http.post<ApiResp<{ outbound: ServerOutbound }>>(`/admin/servers/${serverId}/outbounds`, payload)
}

export function updateServerOutbound(serverId: number, outboundId: number, payload: Partial<OutboundPayload>) {
  return http.put<ApiResp<{ outbound: ServerOutbound }>>(
    `/admin/servers/${serverId}/outbounds/${outboundId}`,
    payload,
  )
}

export function deleteServerOutbound(serverId: number, outboundId: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/servers/${serverId}/outbounds/${outboundId}`)
}

export function reorderServerOutbounds(serverId: number, ids: number[]) {
  return http.put<ApiResp<{ ordered: number; default_outbound_tag: string }>>(
    `/admin/servers/${serverId}/outbounds/order`,
    { ids },
  )
}

// ===== M2 节点路由规则（3x-ui routing） =====

export interface RoutingRulePayload {
  outbound_tag: string
  rule_json?: string
  domain?: string
  ip?: string
  port?: string
  network?: string
  protocol?: string
  inbound_tag?: string
  enabled?: boolean
  priority?: number
  remark?: string
}

export function getServerRoutingRules(serverId: number) {
  return http.get<ApiResp<{ items: ServerRoutingRule[] }>>(`/admin/servers/${serverId}/routing`)
}

export function createServerRoutingRule(serverId: number, payload: RoutingRulePayload) {
  return http.post<ApiResp<{ rule: ServerRoutingRule }>>(`/admin/servers/${serverId}/routing`, payload)
}

export function updateServerRoutingRule(serverId: number, ruleId: number, payload: Partial<RoutingRulePayload>) {
  return http.put<ApiResp<{ rule: ServerRoutingRule }>>(
    `/admin/servers/${serverId}/routing/${ruleId}`,
    payload,
  )
}

export function deleteServerRoutingRule(serverId: number, ruleId: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/servers/${serverId}/routing/${ruleId}`)
}

export function reorderServerRoutingRules(serverId: number, ids: number[]) {
  return http.put<ApiResp<{ ordered: number }>>(`/admin/servers/${serverId}/routing/order`, { ids })
}

// ===== T8 拓扑画布：一次拉全量 =====

export interface TopologyOutbound {
  id: number
  server_id: number
  tag: string
  protocol: string
  inbound_ref?: number | null // Phase T：引用落地入站
  send_proxy_protocol?: boolean // 引用型出站向落地发送 PROXY Protocol v2（画布显示 PPv2 徽标）
  owner_inbound_id?: number // C2：直通管道派生出口归属
  has_payload?: boolean // 已配置载荷（基础 settings / 自定义 JSON）
  virtual?: boolean // direct 等虚拟出站
  enabled: boolean
  priority: number
}

export interface TopologyRule {
  id: number
  server_id: number
  inbound_tag: string
  outbound_tag: string
  enabled: boolean
}

export interface TopologyData {
  servers: ServerItem[]
  inbounds: InboundItem[]
  access_points?: UserAccessPoint[]
  outbounds: TopologyOutbound[]
  routing_rules: TopologyRule[]
}

export function getTopology() {
  return http.get<ApiResp<TopologyData>>('/admin/topology')
}

export function getAccessPoints() {
  return http.get<ApiResp<{ items: UserAccessPoint[] }>>('/admin/access-points')
}

export function createAccessPoint(payload: Partial<UserAccessPoint>) {
  return http.post<ApiResp<{ access_point: UserAccessPoint }>>('/admin/access-points', payload)
}

export function updateAccessPoint(id: number, payload: Partial<UserAccessPoint>) {
  return http.put<ApiResp<{ access_point: UserAccessPoint }>>(`/admin/access-points/${id}`, payload)
}

export function setAccessPointTarget(id: number, payload: { target_type: string; target_inbound_id?: number | null }) {
  return http.put<ApiResp<{ access_point: UserAccessPoint }>>(`/admin/access-points/${id}/target`, payload)
}

export function deleteAccessPoint(id: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/access-points/${id}`)
}

// 画布布局云端同步（盒子位置/宽度 + 内容哈希去重，跨浏览器/设备统一；settings 表存 JSON）
export interface TopologyLayout {
  hash?: string
  positions: Record<string, { x: number; y: number }>
  widths: Record<string, number>
  tag_orders?: Record<string, { inbounds?: number[]; outbounds?: string[] }>
}

export function getTopologyLayout() {
  return http.get<ApiResp<TopologyLayout>>('/admin/topology-layout')
}

export function saveTopologyLayout(payload: TopologyLayout) {
  return http.put<ApiResp<null>>('/admin/topology-layout', payload)
}

// ===== P5 套餐 / 订单 / 审计 / 入站授权 =====

export function getPlans(includeArchived = false) {
  return http.get<ApiResp<{ items: Plan[] }>>('/admin/plans', {
    params: includeArchived ? { include_archived: 1 } : undefined,
  })
}

export function createPlan(payload: Partial<Plan>) {
  return http.post<ApiResp<{ plan: Plan }>>('/admin/plans', payload)
}

/** 全量重排：ids 必须覆盖当前全部未归档套餐（顺序即新 sort_order = 商城顺序），页面数据过期时后端返回 400。 */
export function reorderPlans(ids: number[]) {
  return http.put<ApiResp<{ ordered: number }>>('/admin/plans/order', { ids })
}

export function updatePlan(id: number, payload: Partial<Plan> & { sync_users?: boolean }) {
  return http.put<ApiResp<{ plan: Plan }>>(`/admin/plans/${id}`, payload)
}

export function deletePlan(id: number) {
  return http.delete<ApiResp<{ deleted: number; archived?: boolean }>>(`/admin/plans/${id}`)
}

export function restorePlan(id: number) {
  return http.post<ApiResp<{ plan: Plan }>>(`/admin/plans/${id}/restore`)
}

export function getOrders(
  page = 1,
  size = 20,
  status?: string,
  keyword?: string,
  orderType?: string,
  extra?: { payment_method?: string; start_time?: string; end_time?: string; email?: string; user_id?: number },
) {
  return http.get<ApiResp<{ total: number; page: number; size: number; items: Order[] }>>(
    '/admin/orders',
    {
      params: {
        page,
        size,
        status: status || undefined,
        keyword: keyword || undefined,
        order_type: orderType || undefined,
        payment_method: extra?.payment_method || undefined,
        start_time: extra?.start_time || undefined,
        end_time: extra?.end_time || undefined,
        email: extra?.email || undefined,
        user_id: extra?.user_id || undefined,
      },
    },
  )
}

export function adminCancelOrder(orderNo: string) {
  return http.post<ApiResp<{ order: Order }>>(
    `/admin/orders/${encodeURIComponent(orderNo)}/cancel`,
  )
}

export interface AuditLogQueryParams {
  action?: string
  exclude_action?: string
  category?: string
  exclude_category?: string
  keyword?: string
  operator_id?: number
  exclude_operator_id?: string
  operator_type?: string
  exclude_operator_type?: string
  /** 操作人快照精确匹配（v5：写入时的邮箱） */
  operator_name?: string
  exclude_operator_name?: string
  /** 来源 IP 精确匹配 / 排除（支持逗号分隔多值） */
  ip?: string
  exclude_ip?: string
  /** 目标对象类型（user/server/inbound/...）与主键，v5 新增 */
  target_type?: string
  exclude_target_type?: string
  target_id?: number | string
  exclude_target_id?: string
  /** HTTP 状态码精确值 */
  status?: number | string
  exclude_status?: string
  /** 结果粗筛：status 2xx/3xx = success，>=400 = fail */
  result?: 'success' | 'fail'
  exclude_result?: 'success' | 'fail'
  start_time?: string
  end_time?: string
}

/** 单条完整日志（列表对 detail 做过 8 KB 截断，被截断时按需拉全文）。 */
export function getAuditLog(id: number) {
  return http.get<ApiResp<AuditLog>>(`/admin/audit-logs/${id}`)
}

/** 按当前筛选导出 CSV（后端上限 50000 行，超限返回 400 提示缩小范围）。 */
export function exportAuditLogs(params: AuditLogQueryParams) {
  return http.get<Blob>('/admin/audit-logs/export', { params, responseType: 'blob' })
}

export function getAuditLogs(page = 1, size = 20, params?: AuditLogQueryParams | string) {
  const queryParams = typeof params === 'string' ? { action: params } : (params || {})
  return http.get<ApiResp<{ total: number; page: number; size: number; items: AuditLog[] }>>(
    '/admin/audit-logs',
    { params: { page, size, ...queryParams } },
  )
}

// ===== 手动用户管理 =====

export interface CreateUserResult {
  id: number
  email: string
  uuid: string
  role: string
  status: number
}

export function createUser(payload: {
  email: string
  password: string
  plan_id?: number
  permission_group_id?: number
  expire_at?: string | null
  remark?: string
}) {
  return http.post<ApiResp<CreateUserResult>>('/admin/users', payload)
}

export function toggleUser(id: number) {
  return http.post<ApiResp<{ id: number; status: number }>>(`/admin/users/${id}/toggle`)
}

export function resetUserTraffic(id: number) {
  return http.post<ApiResp<{ ok: boolean }>>(`/admin/users/${id}/reset-traffic`)
}

export function deleteUser(id: number) {
  return http.delete<ApiResp<{ deleted: number }>>(`/admin/users/${id}`)
}

// ===== 公告管理 =====

export function getAdminNotices(params?: { keyword?: string; status?: number; category?: NoticeCategory }) {
  return http.get<ApiResp<NoticeItem[]>>('/admin/notices', { params })
}

export function createAdminNotice(payload: NoticePayload) {
  return http.post<ApiResp<NoticeItem>>('/admin/notices', payload)
}

export function updateAdminNotice(id: number, payload: NoticePayload) {
  return http.put<ApiResp<NoticeItem>>(`/admin/notices/${id}`, payload)
}

export function deleteAdminNotice(id: number) {
  return http.delete<ApiResp<{ deleted: boolean }>>(`/admin/notices/${id}`)
}

export function toggleAdminNotice(id: number, field: 'status' | 'is_pinned' | 'is_popup') {
  return http.post<ApiResp<NoticeItem>>(`/admin/notices/${id}/toggle`, { field })
}

/** 全量重排：ids 必须覆盖当前全部公告（顺序即新 sort_order），页面数据过期时后端返回 400。 */
export function reorderNotices(ids: number[]) {
  return http.put<ApiResp<{ ordered: number }>>('/admin/notices/order', { ids })
}