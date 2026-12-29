package models

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// 数据库协议版本（schema versioning）。
//
// 目的有两个：
//  1. 向前兼容：新面板能迁移老库（AutoMigrate 补列/补表 + 幂等回填），老库无需人工干预即可被读取；
//  2. 降级护栏：若某次迁移做了「向后不兼容」的改动（删列/改列语义/删表），把老面板放回新库上运行
//     会读错甚至写坏数据。版本号让老面板在启动时就能识别并拒绝运行，而不是静默损坏。
//
// 两个维度：
//   - DBSchemaVersion：当前代码写入的 schema 版本。任何结构或数据语义变更都 +1。
//   - DBMinCompatibleVersion：能安全读取「该库」的最老面板 schema 版本。仅当这次迁移不向后兼容时
//     才提升到 DBSchemaVersion；纯增量（加列/加表/回填、且老代码能容忍）保持不变，
//     从而仍允许回滚到旧面板。
//
// 首次实际提升发生在 v2（2026-09-17，删列 + 两处一次性语义回填）；v1 时期的迁移（删表/删列）
// 都发生在版本号引入之前，当时无记录可写，故历史上的库与面板一律记为 v1。
//
// 启动顺序：CheckSchemaCompat（迁移前，拒绝旧面板跑新库）→ DeclareSchemaMinCompatible（迁移前，
// 先落下护栏标记，失败致命）→ AutoMigrate → RecordSchemaVersion（补记版本号与写入者，失败仅记日志）。
const (
	// DBSchemaVersion 当前面板写入的数据库 schema 版本。变更表结构/数据语义时 +1。
	//
	// v2（2026-09-17）：servers.default_outbound_domain_strategy 退役（存量非 AsIs 值并入目标
	// freedom 出站的 settings.domainStrategy 后删列），并新增两处一次性数据语义回填——
	// freedom 出站 finalRules 归一（migrateFreedomFinalRules）、users.permission_group_id
	// 假自定义归位（backfillUserFollowPlanGroup）。
	//
	// v3（2026-09-20，流量计费审计 F1/F2/F3）：traffic_logs 加 cycle_id 列、唯一索引由
	// (user_id, inbound_id, period_start) 扩为含 cycle_id 的四列，新增 traffic_batches 去重表，
	// users 加 traffic_cycle_id 并回填为 1。计费口径从「period_start >= traffic_cycle_start」
	// 改为「cycle_id = 用户当前账期」（cycle_id=0 的存量/旧 agent 行零值回退，见 models.CycleUsageSQL）。
	//
	// v4（2026-09-29，入站与直通模型统一）：一次升级包含以下变更——
	//  ① 四层直通派生对象落库：server_outbounds 与 server_routing_rules 各加一列 owner_inbound_id
	//     （0 = 普通行；>0 = 由该四层直通入站自动维护），并把四层直通的派生出站 out-<tag> 与转发规则
	//     从「生成期现场派生」改为库内真行；
	//  ② 退役 proxy_channels：Inbound 加 Remark 备注列，存量 ProxyChannel 账本数据
	//     （配额/重置/账密/状态）平滑迁入底层 Inbound（type='forward'），遗留 type='channel' 归一化为
	//     'forward'，两套实体与表单合二为一；
	//  ③ 协议值统一：inbounds.protocol 的 dokodemo-door 改名为 tunnel（xray 自 v25.8.3 起两者映射到
	//     同一个 DokodemoConfig，属于别名；生成配置也改写 tunnel），消除面板内两个名字并存。
	//  ④ 删除语义归档化（2026-10-25 追加，并入本步；原拟单独记 v5）——
	//     服务器删除改为软删除（servers.deleted_at）：入站/配置/上报仍硬删，但保留服务器行，
	//     使历史流量可继续按服务器归集，并避免 SQLite 主键复用导致的新旧服务器归因混淆；
	//     套餐删除改为归档（plans.deleted_at）：默认列表与商城隐藏，管理端可查看/恢复；
	//     订单自带套餐快照（orders.plan_name / plan_snapshot），套餐归档或改名后历史订单仍可读；
	//     traffic_logs 增加 server_id（入库时按上报节点写入），并回填存量行。
	//  ⑤ 订阅模板绑定（2026-10-26 追加，并入本步）：permission_groups 加 sub_template_id（nullable +
	//     索引）。NULL = 自定义（空键，生效内容读 clash_template）；非空 = 绑定模板库条目
	//     （SubTemplate.Content 活引用）。纯加列、不回填：存量组全部保持自定义，订阅输出不变；
	//     删除被引用模板时由应用层把模板当前内容落回 clash_template 再清空绑定（无数据库外键/级联）。
	//     只影响订阅生成，不涉及配置下发；也不改变 v4 已定的 Min=4 口径。
	//  ⑥ 出站级 PROXY Protocol 发送开关（2026-10-27 追加，并入本步）：server_outbounds 加
	//     send_proxy_protocol（not null default false）。纯加列、不回填：存量出站全部关闭，
	//     生成结果与升级前逐字节一致。开启后由生成器内联派生一个不落库的 freedom（pp-<tag>）
	//     并通过 sockopt.dialerProxy 接入，属于纯生成期编排，不影响任何其它表。
	//  ⑦ 审计日志模块分类（2026-10-28 追加，并入本步）：audit_logs 加 category（默认 ''，带索引），
	//     写入时由 models.AuditCategory 单源判定；存量行由启动迁移按 action 回填（幂等）。
	//     纯加列，不回填语义变化；列表筛选从「按 action 前缀 LIKE」改为按列精确匹配，
	//     旧面板读该列无副作用（不认识但不会写坏），故不改变 v4 已定的 Min=4 口径。
	//  ⑧ 服务器排序值归一（2026-10-28 追加，并入本步）：servers.sort_order 由手工输入改为页面拖拽，
	//     启动迁移把存量重复/稀疏值按 (sort_order, id) 压成 0..N-1。纯数据归一、无结构变更；
	//     可见顺序与归一前逐台一致（排序键相同），旧面板按原键读取结果不变，故不改变 Min=4 口径。
	// 注：Mixed / SOCKS5 / HTTP 协议与 ForwardUser 实体已在本版本发布前移除，从未在任何线上库建表。
	//
	// v4 是一整步**未发版**升级（生产库仍在 v3）：本步在开发期曾拆记 v4 / v5 / v6，各批都未单独
	// 发版，故按「不让运维面对跳号」的既有口径合并为单步 v3 → v4（见 UPGRADE.md §4.6 / §4.8 / §4.9）。
	//
	// v5（2026-11-01，审计日志重构 + 身份键统一）：
	//  ① users.username 并入 users.email——删列 + email 改 NOT NULL（SQLite 整表重建），
	//     登录/查重/展示/唯一冲突判定全部只看 email；存量空邮箱先按 username 回填，仍空的兜底
	//     user<id>@panel.local；
	//  ② audit_logs 补审计事件字段：operator_name（写入时快照，替代实时 join users）、
	//     target_type / target_id / target_name（目标对象）、status（HTTP 状态），
	//     并给 created_at 与 (target_type,target_id) 加索引；存量行由启动迁移从 detail 信封回填；
	//  ③ audit detail 上限由 2 KB 提到 32 KB（base64/二进制转 sha256 摘要），正文不再摘要化。
	//
	// v6（2026-11-15，服务器网卡周期流量）：纯增量，不提升 Min——
	// 新增 server_nic_traffic_daily 日聚合表（server_id,date 唯一），servers 加
	// nic_cycle_start / nic_cycle_days / nic_quota_gb / nic_quota_direction 四列。
	// 旧面板不认识新表/新列但不会写坏；日表由主控按累计网卡字节差分维护，
	// 首次升级从 node_reports 保留期一次性回填（失败中止启动，重试幂等）。
	//
	// v7（2026-11-16，流量重置周期与计费周期解耦 + 死列清理）：两步并于同一步发版——
	//  ① 纯增量：servers 加 nic_reset_period（''=跟随计费周期 / natural_month / 1m / 3m / 6m），
	//     让「年付但每月重置流量」这类机器不必再靠「自定义起点 + 天数」曲线表达；
	//  ② 删列（向后不兼容）：inbounds 删掉 share_security / share_host / share_path / previous_type
	//     四个纯残留列（明细见 migrate_v7_inbounds.go）。旧面板的入站读写会显式带这些列，
	//     删列后直接报 "no such column"，属硬故障 ⇒ Min 与 DBSchemaVersion 同步提升，拒绝回滚。
	// v8（2026-11-19，统一充值入口与订单模型）：纯增量，不提升 Min——
	// orders 新增 order_type（默认 'plan'）、payment_channel、pay_payload 三列，
	// 并把历史已核销礼品卡一次性回填为 order_type='recharge'、status='paid' 订单。
	//
	// v9（2026-12-01，用户端通知收件箱）：纯增量，不提升 Min——
	// 新增 user_notifications 表承载账务/订阅/管理调账等事件类通知（已读满 30 天自动清理）；
	// 派生提醒与系统公告复用 notification_dismissals 表，并新增 hidden 列支持已读项手动隐藏。
	//
	// v10（2026-12-10，接入点客户端 TLS 配置收口与 UDS 监听）：向后不兼容，提升 Min=10——
	//  ① user_access_points 新增 client_tls_json 列承载结构化客户端 TLS 配置（SNI/ALPN/uTLS/Pin/VCN/ECH）；
	//  ② 退役 access_layers 表与 inbounds 上 6 个订阅/分享列（layer_id / share_addr_strategy /
	//     share_addr / share_port / share_sni / share_allow_insecure）：启动迁移先将旧生效值幂等回填至
	//     关联接入点，再删除表、索引与列（详见 migrate_v10_access_points.go）。
	//
	// v11（2026-12-23，服务器资产与网卡流量周期解耦 + 小时/分钟桶账本）：向后不兼容，提升 Min=11——
	//  ① servers 退役 billing_cycle / nic_reset_period / nic_cycle_start / nic_cycle_days 四列
	//     （billing_cycle 合并进 price，旧周期规则迁移至 nic_reset_mode / nic_reset_anchor / nic_reset_days）；
	//  ② servers 新增 nic_interfaces（手动指定统计网卡）与 nic_cal_cycle_start / nic_cal_rx_offset /
	//     nic_cal_tx_offset（本周期手动校准，跨周期自动失效）；
	//  ③ 退役 server_nic_traffic_daily 日表，迁移至 server_nic_traffic（UTC 时间戳小时桶 + 重置分钟自动切桶 +
	//     单口基线/boot_id JSON），并统一切换服务器网卡额度与展示为 1000 进制 GB；
	//  ④ 套餐库存上限与接入点 IP 版本（2026-12-26 追加，并入本未发版步）：plans 新增 capacity_limit 列
	//     （default 0，0=不限量）；user_access_points 新增 ip_version 列（default ''，可选 mihomo ip-version）；
	//     同步取消路由层 BT 隐式注入并由启动迁移为存量无 BT 服务器补显式规则。
	// v12（2026-12-27，一次性移除 6 个已退役/恒定老字段）：向后不兼容，提升 Min=12——
	//  ① 删除已下线的设备数限制三列：users.device_limit / users.plan_device_limit / plans.device_limit；
	//  ② 删除旧 relay 模型残留列：inbounds.internal_uuid（删列前先将极老库可能残留的值回填至
	//     引用它的 server_outbounds.internal_uuid；server_outbounds.internal_uuid 为现役凭据保留）；
	//  ③ 删除已退役 L4 建模残留的两列：servers.server_type（恒为 xray）与 user_access_points.target_type
	//     （仅剩 inbound/空，统一改为直接以 target_inbound_id 非空表达绑定；删列前先清空未绑定行的残留引用）。
	DBSchemaVersion = 12

	// DBMinCompatibleVersion 能安全读取当前 schema 的最老面板 schema 版本。
	// 注意：做了不向后兼容的迁移时才与 DBSchemaVersion 同步提升。
	//
	// v2 与 DBSchemaVersion 同步提升，依据是「回滚后无法自愈」而非「v1 读不了」：v1 面板实测
	// 仍能启动并读写该库（GORM 会把被删的列补回来），但一次回滚会留下两处再无人修的分叉——
	//  ① v1 购买路径重新写入 permission_group_id 假自定义，而归位迁移的 settings 标记已消费，
	//     再升级不会重跑；
	//  ② 回滚期间写入的服务器级解析策略，会在下次升级时被「出站自有值优先」跳过，随后列被删除，
	//     该值静默消失（出站卡片不展示生效值，界面无从察觉）。
	// 按取舍从严：宁可拒绝回滚，也不接受静默分叉。代价是「在面板里安装历史版本」降到 v1 时会被
	// 本护栏拒绝启动；出路是前进到 v2，或从升级前备份恢复（备份恢复路径同样比对本版本号，
	// 见 backup/restore.go）。
	//
	// v3 与 DBSchemaVersion 同步提升，依据是**硬故障**而非静默分叉：v2 面板的落库 upsert 以
	// 三列唯一索引为冲突目标，而 v3 迁移把该索引换成了四列——v2 面板回滚上来后每次流量写入都会
	// 报 "ON CONFLICT clause does not match any PRIMARY KEY or UNIQUE constraint"，节点流量
	// 全部丢弃。同时 v2 面板写入的行不带 cycle_id（恒 0），在 v3 口径下按「未知账期」回退归属，
	// 会与切换后的新账期混算。故拒绝回滚，出路是前进到 v3 或从升级前备份恢复。
	//
	// v4 与 DBSchemaVersion 同步提升，依据有两重，任何一重都指向拒绝回滚：
	//  ① **类型语义阻断**：旧版（v3）面板不识别 type=forward（四层直通/独立通道），
	//     配置生成器会把未知类型归一化为 user 走 VLESS clients 分支，向无用户维度的通道入站
	//     注入用户数组，生成的配置与 v4 语义不一致。
	//  ② **语义静默失效**：v3 面板把直通规则固定注入在全部节点规则之前，于是管理员在 v4 上
	//     「把某条规则（如按来源封禁）排到直通规则之前」的安全语义在回滚后会静默失效——规则仍在
	//     库里、界面也照常显示，实际不再命中（与 v2 同类取舍）。
	// 出路是前进到 v4，或从升级前备份恢复。
	//
	// 删除语义归档化（2026-10-25）已并入本步，不再单独占用版本号：它自身只是加列 + 回填，
	// 但与本步一起升级后同样不可回滚到 v3（Min 已由上面的两重依据拉到 4）。
	//
	// v5 与 DBSchemaVersion 同步提升，依据是**硬故障**：v5 删掉了 users.username 列，
	// 旧面板的注册/建用户/改邮箱都会显式写该列（INSERT/UPDATE 报 "no such column"），
	// 登录也按 username 查询——回滚后整套账号体系直接不可用。不存在「读错但能跑」的中间态，
	// 故必须 fail-closed。出路：前进到 v5，或停服用升级前备份恢复（见 UPGRADE.md）。
	//
	// v7 与 DBSchemaVersion 同步提升，依据同样是**硬故障**：v7 删掉了 inbounds 上的
	// share_security / share_host / share_path / previous_type 四列，v6 面板的入站保存
	// （GORM 整结构 UPDATE）与列表查询（SELECT *）都会因缺列直接报错——不是「读错但能跑」，
	// 而是入站页与配置下发全链不可用。出路：前进到 v7，或停服用升级前备份恢复。
	//
	// v10 与 DBSchemaVersion 同步提升，依据同样是**硬故障**：v10 删掉了 access_layers 表与
	// inbounds 上 layer_id / share_addr_strategy / share_addr / share_port / share_sni /
	// share_allow_insecure 六列，v9 面板对 inbounds / access_layers 的读写都会报 "no such table /
	// no such column"。出路：前进到 v10，或停服用升级前备份恢复。
	//
	// v11 与 DBSchemaVersion 同步提升，依据同样是**硬故障**：v11 删掉了 server_nic_traffic_daily 表与
	// servers 上 billing_cycle / nic_reset_period / nic_cycle_start / nic_cycle_days 四列，
	// v10 面板对 servers / server_nic_traffic_daily 的读写会直接报 "no such table / no such column"。
	// 出路：前进到 v11，或停服用升级前备份恢复。
	//
	// v12 与 DBSchemaVersion 同步提升，依据同样是**硬故障**：v12 删掉了 users(device_limit/plan_device_limit)、
	// plans(device_limit)、inbounds(internal_uuid)、servers(server_type)、user_access_points(target_type)
	// 六列，v11（v0.4.3）及更老面板对这 5 张表的读写均会显式引用被删列并报 "no such column"。
	// 出路：前进到 v12，或停服用升级前备份恢复。
	DBMinCompatibleVersion = 12
)

// settings 键（复用既有 settings 键值表，避免新表）。
const (
	settingSchemaVersion       = "schema_version"
	settingSchemaMinCompatible = "schema_min_compatible"
	settingSchemaMigratedBy    = "schema_migrated_by"
)

// SchemaInfo 数据库记录的协议版本信息（系统状态页展示用；缺失字段为空串）。
type SchemaInfo struct {
	Version       string `json:"version"`        // 库当前 schema 版本
	MinCompatible string `json:"min_compatible"` // 能安全读取该库的最老面板 schema 版本
	MigratedBy    string `json:"migrated_by"`    // 最后写入该库的面板版本
	Expected      int    `json:"expected"`       // 当前面板期望的 schema 版本
}

// CheckSchemaCompat 在 AutoMigrate 之前校验：当前面板能否安全读取该数据库。
// 仅当「库记录的最低兼容版本 > 当前面板 schema 版本」时拒绝启动——这正是「用新库回滚到旧面板」
// 的场景。全新库、以及引入版本号之前的老库（无记录）一律放行，交由 AutoMigrate 向前迁移。
func CheckSchemaCompat(db *gorm.DB) error {
	return checkSchemaCompat(db, DBSchemaVersion)
}

// checkSchemaCompat 按指定的面板 schema 版本执行校验，供测试模拟「旧面板读新库」。
func checkSchemaCompat(db *gorm.DB, panelVersion int) error {
	if !db.Migrator().HasTable(&Setting{}) {
		return nil // 全新库：尚无任何记录
	}
	raw, ok, err := readSetting(db, settingSchemaMinCompatible)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil // 老库（无记录）或读取失败：放行，避免误锁死
	}
	min, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return nil // 记录损坏：放行
	}
	if min > panelVersion {
		return fmt.Errorf(
			"数据库 schema 版本不兼容：该库由更新版本的面板迁移过（最低兼容 schema v%d），当前面板 schema v%d 过旧，"+
				"继续运行可能读错或写坏数据。请升级面板至不低于该版本，或从升级前的数据库备份恢复后再启动",
			min, panelVersion)
	}
	return nil
}

// DeclareSchemaMinCompatible 在**执行任何结构迁移之前**落下最低兼容版本标记（= 本面板的
// DBMinCompatibleVersion）。调用方须在 CheckSchemaCompat 通过之后、AutoMigrate 之前调用，
// 且**必须把失败当作致命错误**：标记写不上却继续改结构，等于先把护栏关掉再动手。
//
// 为什么必须早于迁移：CheckSchemaCompat 读的正是这个键，它是「旧面板读新库」的唯一拦截点。
// 若沿用「迁移全部跑完才写」的顺序，就存在一个「结构已改成 v3、标记仍是 v2」的窗口，窗口内
// 启动的旧面板会被护栏放行，而它的三列 upsert 在四列唯一索引上找不到冲突目标，每次流量写入
// 都硬失败（见 dropLegacyTrafficUniqueIndexes 的说明）。
//
// 这个窗口不是理论问题：面板内自更新的 entrypoint 会在新版本启动失败时自动回滚旧二进制
// （deploy/master/entrypoint.sh），于是「新面板迁移到一半失败 → 自动回滚 → 旧面板带病启动」
// 是一条真实路径；此外 RecordSchemaVersion 的失败只记日志不中止启动，进程在两步之间被 kill
// 也会留下同一状态。先声明即 fail-closed：崩溃后留下的库旧面板读不了（拒绝启动并给出出路），
// 而新面板能幂等续跑完迁移。
//
// 代价是「声明已写但迁移未跑完」时旧面板同样被拒——这正是不可逆迁移的应有语义（见 UPGRADE.md
// §4「跨越 DBMinCompatibleVersion 提升的版本不可回退」），出路是前进到新版或从升级前备份恢复。
//
// 幂等。settings 表不存在（全新库）时先建该表：它是与版本无关的键值表，提前建出不参与任何
// 迁移判定，也不会影响随后 AutoMigrate 的结果。
func DeclareSchemaMinCompatible(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Setting{}) {
		if err := db.AutoMigrate(&Setting{}); err != nil {
			return fmt.Errorf("建 settings 表失败: %w", err)
		}
	}
	if err := upsertSetting(db, settingSchemaMinCompatible, strconv.Itoa(DBMinCompatibleVersion)); err != nil {
		return fmt.Errorf("声明最低兼容 schema 版本失败: %w", err)
	}
	return nil
}

// RecordSchemaVersion 在 AutoMigrate 成功后写入/更新版本记录（幂等 upsert）。
// appVersion 记录写入者身份，便于排查「哪次升级改了库」。
//
// 承重的 settingSchemaMinCompatible 已由 DeclareSchemaMinCompatible 在迁移前落下（且失败致命），
// 故本函数写的是「迁移已跑完」的最终状态与展示信息；它的失败只需记日志，不会打开护栏缺口。
func RecordSchemaVersion(db *gorm.DB, appVersion string) error {
	for k, v := range map[string]string{
		settingSchemaVersion:       strconv.Itoa(DBSchemaVersion),
		settingSchemaMinCompatible: strconv.Itoa(DBMinCompatibleVersion),
		settingSchemaMigratedBy:    appVersion,
	} {
		if err := upsertSetting(db, k, v); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", k, err)
		}
	}
	return nil
}

// ReadSchemaInfo 读取库记录的版本信息（供系统状态页展示）。
func ReadSchemaInfo(db *gorm.DB) SchemaInfo {
	return SchemaInfo{
		Version:       readSettingValue(db, settingSchemaVersion),
		MinCompatible: readSettingValue(db, settingSchemaMinCompatible),
		MigratedBy:    readSettingValue(db, settingSchemaMigratedBy),
		Expected:      DBSchemaVersion,
	}
}

func readSettingValue(db *gorm.DB, key string) string {
	raw, ok, err := readSetting(db, key)
	if err != nil || !ok {
		return ""
	}
	return strings.TrimSpace(raw)
}

func readSetting(db *gorm.DB, key string) (string, bool, error) {
	var s Setting
	err := db.Where("key = ?", key).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return s.Value, true, nil
}

func upsertSetting(db *gorm.DB, key, value string) error {
	var s Setting
	err := db.Where("key = ?", key).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(&Setting{Key: key, Value: value}).Error
	}
	if err != nil {
		return err
	}
	return db.Model(&Setting{}).Where("key = ?", key).Update("value", value).Error
}
