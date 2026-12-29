// Package models 定义全部 GORM 模型，对应《系统设计方案》§5 数据库设计。
package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// 角色 / 状态常量
const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	StatusActive   = 1 // 正常
	StatusDisabled = 0 // 禁用

	InviteUnused   = 0 // 邀请码未使用
	InviteUsed     = 1 // 邀请码已使用
	InviteDisabled = 2 // 邀请码已禁用/过期

	OrderPending   = "pending"   // 待支付
	OrderPaid      = "paid"      // 已支付
	OrderCancelled = "cancelled" // 已取消

	OrderTypePlan     = "plan"     // 套餐购买/续费订单
	OrderTypeRecharge = "recharge" // 账户充值订单

	// Phase T：入站形态（面向终端用户 / 四层直通管道 / 独立通道 / 转发代理）
	InboundTypeUser    = "user"    // 进订阅、参与用户授权与 SyncUsers（默认）
	InboundTypeRelay   = "relay"   // 已退役：仅存量数据兼容（启动迁移归正为 user），新数据不再产生
	InboundTypeTunnel  = "tunnel"  // 四层直通管道（任意门），流量透明转发到目标入站/外部端点
	InboundTypeChannel = "channel" // 独立通道入站（端口转发/SOCKS5/HTTP），由 ProxyChannel 托管
	InboundTypeForward = "forward" // 转发代理入站（SOCKS5/HTTP），已退役仅存量

	ProtocolVless    = "vless"
	ProtocolTunnel   = "tunnel"
	ProtocolHysteria = "hysteria"

	ChannelStatusExceeded = "quota_exceeded"
	ChannelStatusExpired  = "expired"
)

// ProtocolDisplayName 协议名 → 面板展示名。
// 面板自本版起统一使用 tunnel；这里保留 dokodemo-door 的映射，兼容尚未跑完启动迁移的存量行。
func ProtocolDisplayName(p string) string {
	if p == "dokodemo-door" {
		return ProtocolTunnel
	}
	return p
}

// All 返回全部模型，供 AutoMigrate 使用。
func All() []any {
	return []any{
		&User{}, &InvitationCode{}, &GiftCard{}, &BalanceLog{},
		&Server{}, &Inbound{}, &PendingConfig{}, &PendingCert{},
		&ServerOutbound{}, &ServerRoutingRule{},
		&Plan{}, &Order{}, &Cert{}, &CACert{},
		&TrafficLog{}, &TrafficDaily{}, &NodeReport{}, &TrafficBatch{},
		&ServerNICTraffic{},
		&AuditLog{}, &Setting{},
		&PermissionGroup{},
		&UserAccessPoint{}, &PermissionGroupAccessPoint{},
		&Notice{},
		&SubTemplate{},
		&NotificationDismissal{},
		&UserNotification{},
	}
}

// AutoMigrate 建表/补列（生产环境由启动时执行，后续可切换为显式迁移）。
// 先显式删除 traffic_logs 上的历史唯一索引，再由同一次 AutoMigrate 建出当前口径的复合唯一索引
// （v1 单列 idx_traffic_period → v2 三列 → v3 含 cycle_id 的四列；GORM 只补建缺失索引，
// 不改写也不删除已存在的，故每换一次口径都要显式删旧的，见 dropLegacyTrafficUniqueIndexes）。
// 2026-08-23 访问控制单点化：退役 InboundEndpoint / 入站·L4 权限白名单三表，
// 授权收口为「用户接入点（UserAccessPoint）权限组白名单」单点，旧表显式删除（GORM 只增不删）。
// 2026-08-24 L4 建模退役：l4_rule 型接入点折转为「直连目标入站 + 端点覆写」，随后删除 l4_port_rules 表。
func AutoMigrate(db *gorm.DB) error {
	if err := dropLegacyTrafficUniqueIndexes(db); err != nil {
		return err
	}
	if err := dropLegacyPendingCertIndex(db); err != nil {
		return err
	}
	if err := dropLegacyCertDomainUniqueIndex(db); err != nil {
		return err
	}
	if err := dropRetiredAccessControlTables(db); err != nil {
		return err
	}
	if err := dropLegacyAccessPointHostPort(db); err != nil {
		return err
	}
	if err := migrateL4RuleAccessPoints(db); err != nil {
		return err
	}
	if err := dropRetiredL4Tables(db); err != nil {
		return err
	}
	// v5：users.username 并入 users.email（删列 + email NOT NULL）。必须早于 AutoMigrate——
	// 模型里已无 username 字段，AutoMigrate 只管补建不会删列，整表重建要在它之前做完。
	if err := migrateUsersDropUsername(db); err != nil {
		return err
	}
	// v7：删掉 inbounds 上四个纯残留列（share_security / share_host / share_path / previous_type）。
	// 同样必须早于 AutoMigrate：模型里已无这些字段，AutoMigrate 不会替我们删列。
	if err := dropLegacyInboundColumns(db); err != nil {
		return err
	}
	// v10：接入点客户端 TLS 配置收口——先将旧 access_layers 与 inbounds 6 个分享列平滑回填到
	// user_access_points，再删除 access_layers 表、layer_id 索引与 6 列。同样须早于 AutoMigrate。
	if err := migrateV10AccessLayerAndShareToAP(db); err != nil {
		return err
	}
	// v11：服务器资产与网卡流量周期解耦 + 小时/分钟桶账本——先将 billing_cycle 并入 price、
	// 旧周期字段映射到新重置模型、旧日表迁移进 server_nic_traffic，再删旧列与旧日表。须早于 AutoMigrate。
	if err := migrateV11ServerNICAndDropBillingCycle(db); err != nil {
		return err
	}
	// v12：一次性清理 6 个已退役/恒定老字段（users.device_limit / users.plan_device_limit /
	// plans.device_limit / inbounds.internal_uuid / servers.server_type / user_access_points.target_type），
	// 删列前先完成 inbounds.internal_uuid 兜底回填与未绑定接入点孤儿引用清理。须早于 AutoMigrate。
	if err := migrateV12DropLegacyColumns(db); err != nil {
		return err
	}
	if err := db.AutoMigrate(All()...); err != nil {
		return err
	}
	if err := migrateDefaultOutboundDSIntoOutbounds(db); err != nil {
		return err
	}
	// 必须紧跟上一行：种子形态判定要读 DS 迁移后的 settings（回填会整份重写该 JSON）。
	if err := migrateFreedomFinalRules(db); err != nil {
		return err
	}
	if err := backfillPlanSnapshots(db); err != nil {
		return err
	}
	// 必须紧跟 backfillPlanSnapshots：归位判定要读快照列 plan_group_id，快照未回填时无从比较。
	if err := backfillUserFollowPlanGroup(db); err != nil {
		return err
	}
	if err := backfillTrafficBilled(db); err != nil {
		return err
	}
	if err := backfillTrafficCycleIDs(db); err != nil {
		return err
	}
	// v4 追加（2026-10-25，并入同一未发版批次）：流量明细自带上报服务器、订单自带套餐名快照。
	if err := backfillTrafficServerIDs(db); err != nil {
		return err
	}
	if err := backfillOrderPlanNames(db); err != nil {
		return err
	}
	if err := backfillGiftCardOrders(db); err != nil {
		return err
	}
	if err := migratePlanSaleFlags(db); err != nil {
		return err
	}
	if err := unbindArchivedPlanGroups(db); err != nil {
		return err
	}
	if err := migrateProxyChannelsToForwardInbounds(db); err != nil {
		return err
	}
	// 必须先于类型归一：把存量 protocol='dokodemo-door' 改名为 'tunnel'，
	// 后面的类型迁移才能用新常量匹配到它们。
	if err := migrateDokodemoProtocolToTunnel(db); err != nil {
		return err
	}
	if err := migrateTunnelInboundType(db); err != nil {
		return err
	}
	if err := cleanNonTLSInboundCertRefs(db); err != nil {
		return err
	}
	if err := migrateRelayOutboundCredentials(db); err != nil {
		return err
	}
	// 审计日志模块分类回填（v4 追加，纯加列）：旧行按 action 映射到 servers/users/...，
	// 写入方此后直接填列；幂等，无存量空分类时为空操作。
	if err := BackfillAuditCategories(db); err != nil {
		return err
	}
	// 审计日志目标/操作人快照回填（v5 追加，纯加列）：从 detail 信封提取
	// target_type/target_id/target_name/status 与 operator_name，幂等（写 settings 标记）。
	if err := BackfillAuditTargets(db); err != nil {
		return err
	}
	// 服务器排序值归一（v4 追加，纯数据且向后兼容）：把存量重复/稀疏的 sort_order
	// 压成 0..N-1。排序键仍是 (sort_order, id)，可见顺序与归一前逐台一致；
	// 幂等——已是稠密值时零写入。2026-10-28 起排序唯一入口是页面拖拽，序号不再手填。
	if err := normalizeServerSortOrder(db); err != nil {
		return err
	}
	// 公告排序值归一（与服务器同口径）：旧列表按 (is_pinned DESC, sort_order DESC, id DESC) 展示，
	// 现改为「置顶优先 + sort_order 升序 = 页面拖拽顺序」。一次性按下标压成 0..N-1，
	// 升级瞬间的可见顺序与旧版逐条一致；settings 标记保证只跑一次（否则会把之后拖好的顺序再反转）。
	if err := normalizeNoticeSortOrder(db); err != nil {
		return err
	}
	// 套餐 / 权限组排序值归一（2026-11-04，纯加列 + 纯数据）：两者的排序也改为页面拖拽维护。
	//   套餐：按商城现行可见顺序 (sort_order, price_cents, id) 压 0..N-1；
	//   权限组：新列默认 0，按 (sort_order, id) 压 —— 首次即得到与旧 id 顺序一致的稠密值。
	// 均幂等（已是稠密值时零写入），可每次启动执行。
	if err := normalizePlanSortOrder(db); err != nil {
		return err
	}
	if err := normalizePermissionGroupSortOrder(db); err != nil {
		return err
	}
	// 取消路由层 BT 隐式注入（2026-12-26）：一次性为尚未配置 bittorrent 规则的存量服务器
	// 补一条显式 BT 阻断规则，升级瞬间行为不变，管理员此后可自由拖拽/停用/删除。
	if err := migrateExplicitBTRoutingRules(db); err != nil {
		return err
	}
	// VLESS flow 默认语义变更（2026-11-04）：空值由「自动注入 vision」改为「无流控」。
	// 存量里本来在跑 vision 的入站必须固化为显式值，否则订阅链接立刻掉 flow、
	// 而服务端账号仍是 vision —— xray 对 flow 不匹配是双向硬拒绝，全部客户端握手失败。
	// 必须在任何配置生成/推送之前完成，故放在迁移链里（幂等，settings 标记）。
	if err := migrateVlessFlowExplicitVision(db); err != nil {
		return err
	}
	// 时间归一置于最后：需待全部表建好、各列迁移完成后再统一存量时间口径。
	if err := NormalizeTimesToUTC(db); err != nil {
		return err
	}
	// 审计历史噪音一次性清理（2026-11-16，settings 标记、**不升 schema 版本**）：
	// 删掉逐次认证失败/只读预览/位次布局这类历史行；失败不阻断启动。
	if err := PurgeAuditNoise(db); err != nil {
		return err
	}
	if err := BackfillAuditPolicyRetention(db); err != nil {
		return err
	}
	return migrateUserSubscribeTokens(db)
}

// backfillTrafficServerIDs 为存量流量明细回填上报服务器（v4，2026-10-25 追加）。
//
// 为什么需要：dashboard 的服务器流量分布原先靠 traffic_logs JOIN inbounds 反查 server_id，
// 服务器删除会级联删入站，历史明细随即失去归属。新写入的行在入库时直接写 server_id，
// 存量行需要一次性回填。
//
// 边界：入站已被删除的旧行无法推断归属，回填后仍为 0（与升级前「被 JOIN 排除」的行为一致）。
// 回填按主键区间分批（每批 5 万行）并把进度写入 settings，进程中断后从断点续跑；
// 完成后写版本标记，后续启动不再扫描。
func backfillTrafficServerIDs(db *gorm.DB) error {
	if !db.Migrator().HasTable(&TrafficLog{}) || !db.Migrator().HasTable(&Inbound{}) {
		return nil
	}
	const (
		cursorKey = "traffic_server_id_backfill_cursor"
		doneKey   = "traffic_server_id_backfill_version"
		batchSize = 50000
	)
	if readSettingValue(db, doneKey) == "1" {
		return nil
	}
	var maxID uint64
	if err := db.Model(&TrafficLog{}).Select("COALESCE(MAX(id), 0)").Scan(&maxID).Error; err != nil {
		return fmt.Errorf("读取流量明细最大 ID 失败: %w", err)
	}
	if maxID == 0 {
		return upsertSetting(db, doneKey, "1")
	}
	var start uint64
	if v := readSettingValue(db, cursorKey); v != "" {
		if n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
			start = n
		}
	}
	for start <= maxID {
		end := start + batchSize
		// COALESCE 兜住「入站已删」：子查询 NULL 时保持 0，不写 NULL（列 NOT NULL）。
		if err := db.Exec(`UPDATE traffic_logs SET server_id = COALESCE(
				(SELECT i.server_id FROM inbounds i WHERE i.id = traffic_logs.inbound_id), 0)
			WHERE id >= ? AND id < ? AND server_id = 0 AND inbound_id > 0`, start, end).Error; err != nil {
			return fmt.Errorf("回填 traffic_logs.server_id（id %d-%d）失败: %w", start, end, err)
		}
		start = end
		if err := upsertSetting(db, cursorKey, strconv.FormatUint(start, 10)); err != nil {
			return err
		}
	}
	if err := upsertSetting(db, doneKey, "1"); err != nil {
		return err
	}
	log.Printf("models: traffic_logs.server_id 回填完成（最大 ID %d）", maxID)
	return nil
}

// backfillOrderPlanNames 为存量订单回填套餐名（v4，2026-10-25 追加）。
//
// 套餐改为归档后不再物理删除，但仍不能让订单展示依赖实时 JOIN（归档套餐在常规查询里不可见）。
// 存量订单的 plan_name 为空，这里按 plan_id 一次性补齐；新订单在下单时写入。
// 归档套餐行仍在 plans 表里，子查询可正常取到名称。幂等。
func backfillOrderPlanNames(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Order{}) || !db.Migrator().HasTable(&Plan{}) {
		return nil
	}
	const doneKey = "order_plan_name_backfill_version"
	if readSettingValue(db, doneKey) == "1" {
		return nil
	}
	if err := db.Exec(`UPDATE orders SET plan_name = COALESCE(
			(SELECT p.name FROM plans p WHERE p.id = orders.plan_id), '')
		WHERE (plan_name IS NULL OR plan_name = '') AND plan_id > 0`).Error; err != nil {
		return fmt.Errorf("回填 orders.plan_name 失败: %w", err)
	}
	return upsertSetting(db, doneKey, "1")
}

// unbindArchivedPlanGroups 清理存量已归档套餐遗留的权限组绑定（2026-11-28）。
// 归档即解绑：避免已退役的归档套餐长期阻塞权限组删除。幂等。
func unbindArchivedPlanGroups(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Plan{}) {
		return nil
	}
	return db.Exec(`UPDATE plans SET permission_group_id = 0 WHERE deleted_at IS NOT NULL AND permission_group_id != 0`).Error
}

// backfillGiftCardOrders 为存量订单补齐 order_type，并将历史已核销礼品卡一次性回填为已支付充值订单（v8）。
// 幂等执行（通过 settings 标记 + trade_no 去重）。
func backfillGiftCardOrders(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Order{}) {
		return nil
	}
	// 兜底把历史空 order_type 归正为 plan
	if err := db.Exec(`UPDATE orders SET order_type = ? WHERE order_type IS NULL OR order_type = ''`, OrderTypePlan).Error; err != nil {
		return fmt.Errorf("回填 orders.order_type 失败: %w", err)
	}
	if !db.Migrator().HasTable(&GiftCard{}) {
		return nil
	}
	const doneKey = "v8_gift_card_orders_backfill_done"
	if readSettingValue(db, doneKey) == "1" {
		return nil
	}

	var usedCards []GiftCard
	if err := db.Where("status = ? AND used_by > 0", GiftCardUsed).Order("id ASC").Find(&usedCards).Error; err != nil {
		return fmt.Errorf("查询已核销礼品卡失败: %w", err)
	}
	for _, c := range usedCards {
		tradeNo := "GC-" + strconv.FormatUint(c.ID, 10)
		var existing int64
		if err := db.Model(&Order{}).Where("trade_no = ?", tradeNo).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			continue
		}
		paidAt := c.CreatedAt
		if c.UsedAt != nil {
			paidAt = *c.UsedAt
		}
		orderNo := paidAt.Format("20060102150405") + "GC" + strconv.FormatUint(c.ID, 10)
		if len(orderNo) > 32 {
			orderNo = orderNo[:32]
		}
		o := Order{
			OrderNo:        orderNo,
			OrderType:      OrderTypeRecharge,
			UserID:         c.UsedBy,
			PlanID:         0,
			PlanName:       "账户充值",
			AmountCents:    c.FaceValueCents,
			PaymentMethod:  PaymentMethodGiftCard,
			PaymentChannel: PaymentMethodGiftCard,
			TradeNo:        tradeNo,
			Status:         OrderPaid,
			CreatedAt:      paidAt,
			PaidAt:         &paidAt,
		}
		if err := db.Create(&o).Error; err != nil {
			return fmt.Errorf("回填礼品卡充值订单 #%d 失败: %w", c.ID, err)
		}
	}
	return upsertSetting(db, doneKey, "1")
}

// migrateRelayOutboundCredentials 为引用落地入站但缺少机间凭据的 server_outbounds 补齐 UUID，
// 并将存量 relay 入站归正为普通 user 入站（存量 inbounds.internal_uuid 优先回填已前置到 v12 删列前）。幂等执行。
func migrateRelayOutboundCredentials(db *gorm.DB) error {
	var obs []ServerOutbound
	if err := db.Where("inbound_ref IS NOT NULL AND (internal_uuid IS NULL OR internal_uuid = '')").Find(&obs).Error; err != nil {
		return err
	}
	for _, ob := range obs {
		if ob.InboundRef == nil {
			continue
		}
		uid, _ := util.NewUUID()
		_ = db.Model(&ServerOutbound{}).Where("id = ?", ob.ID).Update("internal_uuid", uid).Error
	}

	// 存量 relay 入站归正为 user（previous_type 已于 v7 删除，internal_uuid 已于 v12 删除）
	_ = db.Model(&Inbound{}).Where("type = ?", "relay").Update("type", InboundTypeUser).Error

	return nil
}

// cleanNonTLSInboundCertRefs 幂等清洗存量非 TLS 入站（如从 TLS 切到 REALITY/none/tunnel 的历史行）
// 上残留的 cert_id，并同步清理已无有效 TLS 入站引用的 pending_certs，避免残留脏外键影响证书删除与 CA 下发。
func cleanNonTLSInboundCertRefs(db *gorm.DB) error {
	var inbounds []Inbound
	if err := db.Select("id", "server_id", "cert_id", "protocol", "type", "stream_settings").
		Where("cert_id IS NOT NULL AND cert_id > 0").
		Find(&inbounds).Error; err != nil {
		return err
	}
	if len(inbounds) == 0 {
		return nil
	}
	type serverCert struct {
		serverID uint64
		certID   uint64
	}
	activePairs := make(map[serverCert]bool, len(inbounds))
	staleIDs := make([]uint64, 0)
	stalePairs := make(map[serverCert]bool)
	for i := range inbounds {
		inb := &inbounds[i]
		if inb.CertID == nil || *inb.CertID == 0 {
			continue
		}
		pair := serverCert{serverID: inb.ServerID, certID: *inb.CertID}
		if inb.UsesTLS() {
			activePairs[pair] = true
			continue
		}
		staleIDs = append(staleIDs, inb.ID)
		stalePairs[pair] = true
	}
	if len(staleIDs) == 0 {
		return nil
	}
	if err := db.Model(&Inbound{}).Where("id IN ?", staleIDs).Update("cert_id", nil).Error; err != nil {
		return fmt.Errorf("清理非 TLS 入站残留 cert_id 失败: %w", err)
	}
	if db.Migrator().HasTable("pending_certs") {
		for pair := range stalePairs {
			if activePairs[pair] {
				continue
			}
			_ = db.Where("server_id = ? AND cert_id = ?", pair.serverID, pair.certID).Delete(&PendingCert{}).Error
		}
	}
	return nil
}

// migrateVlessFlowExplicitVision 把存量「旧规则下会自动注入 vision」的 VLESS 入站
// 固化为显式 flow=xtls-rprx-vision（2026-11-04）。
//
// 背景：flow 空值的语义从「TCP+REALITY 自动注入 vision」改为「无流控」。存量入站此前跑的
// 就是 vision；若直接跟随新语义，订阅链接立刻不再带 flow，而服务端配置要等下一次推送才变。
// xray 对 flow 不匹配是**双向硬拒绝**（客户端发 vision / 服务端无 flow，或反之），
// 因此在用的客户端会全部握手失败。故一次性把「旧规则命中」的行写成显式值：
// 生成的配置逐字节不变，用户无需重新订阅；之后新建的入站才默认「无」。
//
// 同时把遗留的 flow='none'（旧语义=显式关闭）归正为空，新语义下二者等价。
// 幂等：settings 标记，只跑一次（否则管理员之后手动改回「无」会被再次覆盖）。
func migrateVlessFlowExplicitVision(db *gorm.DB) error {
	const doneKey = "vless_flow_explicit_vision_version"
	if readSettingValue(db, doneKey) == "1" {
		return nil
	}
	var inbounds []Inbound
	if err := db.Where("protocol = ?", ProtocolVless).Find(&inbounds).Error; err != nil {
		return err
	}
	for _, inb := range inbounds {
		switch inb.Flow {
		case "none":
			if err := db.Model(&Inbound{}).Where("id = ?", inb.ID).Update("flow", "").Error; err != nil {
				return err
			}
		case "":
			if !legacyAutoVisionInbound(inb) {
				continue
			}
			if err := db.Model(&Inbound{}).Where("id = ?", inb.ID).
				Update("flow", "xtls-rprx-vision").Error; err != nil {
				return err
			}
		}
	}
	return upsertSetting(db, doneKey, "1")
}

// legacyAutoVisionInbound 复刻 2026-11-04 之前的自动注入条件：
// flow 为空 + network=tcp + security=reality + 未启用 VLESS Encryption。
// 解析失败一律按「不命中」处理（宁可保持空，也不误改用户的显式选择）。
func legacyAutoVisionInbound(inb Inbound) bool {
	if inb.Protocol != ProtocolVless || inb.Flow != "" {
		return false
	}
	var stream struct {
		Network  string `json:"network"`
		Security string `json:"security"`
	}
	if err := json.Unmarshal([]byte(inb.StreamSettings), &stream); err != nil {
		return false
	}
	if stream.Network != "tcp" || stream.Security != "reality" {
		return false
	}
	var settings struct {
		Decryption string `json:"decryption"`
	}
	if err := json.Unmarshal([]byte(inb.SettingsJSON), &settings); err != nil {
		return false
	}
	// vlessenc 启用时即使 flow 为空旧规则也不会注入 vision（见 protocols.vlessEncActive）
	return settings.Decryption == "" || settings.Decryption == "none"
}

// migrateProxyChannelsToForwardInbounds 将存量 ProxyChannel 记录平滑整合至底层 Inbound（type='forward'），
// 统一入口模型与表结构（schema v4，2026-09-29）。幂等执行。
func migrateProxyChannelsToForwardInbounds(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "proxy_channels_migrated_to_forward").First(&mark).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	if db.Migrator().HasTable("proxy_channels") {
		var channels []ProxyChannel
		if err := db.Find(&channels).Error; err == nil {
			for _, ch := range channels {
				var inb Inbound
				found := false
				if ch.InboundID > 0 {
					if err := db.First(&inb, ch.InboundID).Error; err == nil {
						found = true
					}
				}
				if !found {
					if err := db.Where("server_id = ? AND port = ?", ch.ServerID, ch.Port).First(&inb).Error; err == nil {
						found = true
					}
				}
				if found {
					updates := map[string]any{
						"type": InboundTypeForward,
					}
					if inb.Remark == "" && ch.Name != "" {
						updates["remark"] = ch.Name
					}
					if ch.TrafficLimitGB > 0 && inb.Total == 0 {
						// inbounds.total 的单位是 GB（与 API total_gb 同口径），这里不能乘 1024³。
						updates["total"] = ch.TrafficLimitGB
					}
					if ch.UpBytes > 0 && inb.Up == 0 {
						updates["up"] = ch.UpBytes
					}
					if ch.DownBytes > 0 && inb.Down == 0 {
						updates["down"] = ch.DownBytes
					}
					if ch.ExpiresAt != nil && inb.ExpiryTime == nil {
						updates["expiry_time"] = ch.ExpiresAt
					}
					if ch.TrafficReset != "" && inb.TrafficReset == "never" {
						updates["traffic_reset"] = ch.TrafficReset
					}
					if ch.Status == ChannelStatusExceeded || ch.Status == ChannelStatusExpired || !ch.Enabled {
						updates["enabled"] = false
					}
					_ = db.Model(&inb).Updates(updates).Error
				}
			}
		}
	}

	// 将所有遗留 type='channel' 的 Inbound 批量修正为 type='forward'
	_ = db.Model(&Inbound{}).Where("type = ?", InboundTypeChannel).Update("type", InboundTypeForward).Error

	return db.Create(&Setting{
		Key:       "proxy_channels_migrated_to_forward",
		Value:     "true",
		UpdatedAt: time.Now(),
	}).Error
}

// migrateDokodemoProtocolToTunnel 把 v4 之前写入的 xray 协议值 dokodemo-door 统一改名为 tunnel。
//
// xray 自 v25.8.3 起把 tunnel 作为 dokodemo-door 的别名（infra/conf/xray.go 中两者映射到同一个
// DokodemoConfig），面板从本版起只写 tunnel。legacy 字面量只在这里保留，用于迁移存量行。幂等。
func migrateDokodemoProtocolToTunnel(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Inbound{}) {
		return nil
	}
	return db.Model(&Inbound{}).
		Where("protocol = ?", "dokodemo-door").
		Update("protocol", ProtocolTunnel).Error
}

// migrateTunnelInboundType 幂等修正：把存量 tunnel 协议入站的 type 统一补全为 tunnel。
func migrateTunnelInboundType(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Inbound{}) {
		return nil
	}
	return db.Model(&Inbound{}).
		Where("protocol = ? AND (type IS NULL OR type = '' OR type != ?)", ProtocolTunnel, InboundTypeTunnel).
		Update("type", InboundTypeTunnel).Error
}

// migrateExplicitBTRoutingRules 取消生成器隐式注入 BT 规则前的一次性迁移：
// 为「当前没有任何 bittorrent 规则」的存量服务器自动补一条显式 BT 阻断规则，
// 位置插在第一条 priority >= 0 的规则之前（与旧隐式注入位置逐字节一致），随后重编 0..N-1。
// settings 标记保证只跑一次（否则管理员删除后重启会被重新补回来）。
func migrateExplicitBTRoutingRules(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Server{}) || !db.Migrator().HasTable(&ServerRoutingRule{}) || !db.Migrator().HasTable(&ServerOutbound{}) {
		return nil
	}
	const doneKey = "explicit_bt_routing_rule_v1"
	if readSettingValue(db, doneKey) == "1" {
		return nil
	}
	var servers []Server
	if err := db.Find(&servers).Error; err != nil {
		return fmt.Errorf("查询服务器列表失败: %w", err)
	}
	for _, srv := range servers {
		var rules []ServerRoutingRule
		if err := db.Where("server_id = ?", srv.ID).Order("priority ASC, id ASC").Find(&rules).Error; err != nil {
			return fmt.Errorf("查询服务器 %d 路由规则失败: %w", srv.ID, err)
		}
		hasBT := false
		for _, r := range rules {
			if routingRuleHasBT(r) {
				hasBT = true
				break
			}
		}
		if hasBT {
			continue
		}
		targetTag := findBlockedOutboundTag(db, srv.ID)
		if targetTag == "" {
			continue
		}
		btRule := ServerRoutingRule{
			ServerID:    srv.ID,
			OutboundTag: targetTag,
			Protocol:    "bittorrent",
			Enabled:     true,
			Priority:    0,
			Remark:      "阻断 BitTorrent P2P 下载",
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			insertAt := len(rules)
			for i, r := range rules {
				if r.Priority >= 0 {
					insertAt = i
					break
				}
			}
			if err := tx.Create(&btRule).Error; err != nil {
				return err
			}
			ordered := make([]ServerRoutingRule, 0, len(rules)+1)
			ordered = append(ordered, rules[:insertAt]...)
			ordered = append(ordered, btRule)
			ordered = append(ordered, rules[insertAt:]...)
			for i, r := range ordered {
				if r.Priority != i {
					if err := tx.Model(&ServerRoutingRule{}).Where("id = ?", r.ID).
						UpdateColumn("priority", i).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("为服务器 %d 补齐显式 BT 规则失败: %w", srv.ID, err)
		}
	}
	return upsertSetting(db, doneKey, "1")
}

func routingRuleHasBT(r ServerRoutingRule) bool {
	for _, p := range strings.Split(r.Protocol, ",") {
		if strings.EqualFold(strings.TrimSpace(p), "bittorrent") {
			return true
		}
	}
	if raw := strings.TrimSpace(r.RuleJSON); raw != "" {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err == nil {
			if arr, ok := m["protocol"].([]any); ok {
				for _, item := range arr {
					if s, ok := item.(string); ok && strings.EqualFold(strings.TrimSpace(s), "bittorrent") {
						return true
					}
				}
			}
		}
	}
	return false
}

func findBlockedOutboundTag(db *gorm.DB, serverID uint64) string {
	var obs []ServerOutbound
	if err := db.Where("server_id = ? AND tag IN ?", serverID, []string{"blocked", "blackhole"}).
		Order("id ASC").Find(&obs).Error; err != nil {
		return ""
	}
	for _, ob := range obs {
		if ob.Tag == "blocked" {
			return "blocked"
		}
	}
	if len(obs) > 0 {
		return obs[0].Tag
	}
	return ""
}

// densifySortOrder 按 orderBy 的可见顺序把模型的 sort_order 压成稠密的 0..N-1。
//
// 为什么需要：排序由页面拖拽维护后，存量库的 sort_order 大多仍是默认 0（重复值），
// 也可能有人手工改成稀疏序号。重复值本身不影响展示（列表都按 sort_order, id 取数），
// 但会让「新建追加末尾」和「重排写 0..N-1」之间出现语义不一致的过渡态。
//
// 安全性：orderBy 必须就是该表的可见顺序（含全部平局键），归一后写 0..N-1 保持同一顺序，
// 因此可见顺序不变、旧面板按原排序键读取也一致，不构成需要提升 DBMinCompatibleVersion 的不兼容变更。
// 幂等：已是稠密值时一行都不写，可每次启动执行。
// scope 限定参与的行集；传 Unscoped 时更新语句也必须同样放开，否则软删除行会被 WHERE 过滤掉。
func densifySortOrder(db *gorm.DB, model any, scope func(*gorm.DB) *gorm.DB, orderBy string) error {
	if !db.Migrator().HasTable(model) {
		return nil
	}
	apply := func(q *gorm.DB) *gorm.DB {
		if scope != nil {
			return scope(q)
		}
		return q
	}
	type sortRow struct {
		ID        uint64
		SortOrder int
	}
	var rows []sortRow
	if err := apply(db.Model(model)).
		Select("id", "sort_order").
		Order(orderBy).
		Scan(&rows).Error; err != nil {
		return fmt.Errorf("读取排序失败: %w", err)
	}
	var dirty []sortRow
	for i, row := range rows {
		if row.SortOrder != i {
			dirty = append(dirty, sortRow{ID: row.ID, SortOrder: i})
		}
	}
	if len(dirty) == 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, row := range dirty {
			if err := apply(tx.Model(model)).Where("id = ?", row.ID).
				UpdateColumn("sort_order", row.SortOrder).Error; err != nil {
				return fmt.Errorf("归一排序失败: %w", err)
			}
		}
		return nil
	})
}

// normalizeServerSortOrder 把 servers.sort_order 归一为稠密的 0..N-1（2026-10-28）。
// 可见顺序即 (sort_order, id)；软删除的服务器不参与（它们不出现在任何列表里）。
func normalizeServerSortOrder(db *gorm.DB) error {
	return densifySortOrder(db, &Server{}, nil, "sort_order ASC, id ASC")
}

// normalizePlanSortOrder 套餐排序值归一（2026-11-04，纯数据）。
// 源顺序取商城现行可见顺序 (sort_order, price_cents, id)：既保持升级瞬间商城逐条不变，
// 也顺手消掉管理端（同值回退 id）与商城（同值回退价格）的旧口径差。
// 已归档套餐一并参与（Unscoped）：它们不阻塞新序号的稠密性，恢复后仍落在原相对位置。
func normalizePlanSortOrder(db *gorm.DB) error {
	return densifySortOrder(db, &Plan{},
		func(q *gorm.DB) *gorm.DB { return q.Unscoped() },
		"sort_order ASC, price_cents ASC, id ASC")
}

// normalizePermissionGroupSortOrder 权限组排序值归一（2026-11-04，纯加列）。
// 新列 sort_order 存量全为 0，同值按 id 回退 —— 首次执行即得到与旧列表 (id ASC) 完全一致的 0..N-1。
func normalizePermissionGroupSortOrder(db *gorm.DB) error {
	return densifySortOrder(db, &PermissionGroup{}, nil, "sort_order ASC, id ASC")
}

// normalizeNoticeSortOrder 公告排序值一次性归一：旧口径按 (is_pinned DESC, sort_order DESC, id DESC)
// 展示，新口径是「置顶优先 + sort_order 升序」，即 sort_order 就是页面拖拽后的下标。
// 按旧口径的可见顺序重写 0..N-1，升级瞬间顺序与旧版逐条一致；之后由拖拽维护。
// settings 标记保证只跑一次（幂等标记在，重复执行会把管理员后来拖好的顺序再反转）。
func normalizeNoticeSortOrder(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "notice_sort_order_normalized").First(&mark).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err := densifySortOrder(db, &Notice{}, nil, "is_pinned DESC, sort_order DESC, id DESC"); err != nil {
		return err
	}
	return db.Create(&Setting{Key: "notice_sort_order_normalized", Value: "1"}).Error
}

// backfillTrafficBilled 流量计费两列一次性回填（2026-09-06 倍率计费）：
// 存量行按 1:1 回填（billed = 原始字节，等价倍率 1）——历史消费不追溯倍率。
// settings 标记保证只跑一次：新版本落库路径恒写两列（含 ratio=0 的免费行 billed=0），
// 重跑会把免费行错误抬回原值。幂等。
func backfillTrafficBilled(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "traffic_billed_backfilled").First(&mark).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err := db.Exec("UPDATE traffic_logs SET billed_up = up_bytes, billed_down = down_bytes").Error; err != nil {
		return fmt.Errorf("回填流量计费两列失败: %w", err)
	}
	return db.Create(&Setting{Key: "traffic_billed_backfilled", Value: "1"}).Error
}

// migratePlanSaleFlags 套餐销售两属性一次性迁移（2026-09-03 enabled → purchasable/renewable）：
// 旧库按 enabled 原值映射（1 → 双 true，0 → 双 false，语义无损），随后删除遗留 enabled 列。
// settings 标记保证映射只跑一次（AutoMigrate 已先补出两列，默认 false）。幂等。
func migratePlanSaleFlags(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "plan_sale_flags_backfilled").First(&mark).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if db.Migrator().HasTable(&Plan{}) && db.Migrator().HasColumn(&Plan{}, "enabled") {
			if err := db.Exec("UPDATE plans SET purchasable = 1, renewable = 1 WHERE enabled = 1").Error; err != nil {
				return fmt.Errorf("回填套餐销售两属性失败: %w", err)
			}
		}
		if err := db.Create(&Setting{Key: "plan_sale_flags_backfilled", Value: "1"}).Error; err != nil {
			return err
		}
	}
	m := db.Migrator()
	if !m.HasTable(&Plan{}) || !m.HasColumn(&Plan{}, "enabled") {
		return nil
	}
	// DROP COLUMN 写法同 migrateDefaultOutboundDSIntoOutbounds（glebarez Migrator().DropColumn 对裸列名静默失效）
	if err := db.Exec("ALTER TABLE plans DROP COLUMN enabled").Error; err != nil {
		return fmt.Errorf("删除 plans 遗留列 enabled 失败: %w", err)
	}
	return nil
}

// backfillPlanSnapshots 套餐快照一次性回填（2026-09-01 Xboard 式隔离）：
// 存量用户按其当前套餐写入快照两列（plan_traffic_bytes/plan_group_id；device_limit 已于 v12 移除），
// 与新购/续费/分配路径同口径。settings 标记保证只跑一次——若每次启动都回填，
// 「改套餐未同步 + 面板重启」会把存量快照冲掉，隔离语义失效。幂等。
func backfillPlanSnapshots(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "plan_snapshot_backfilled").First(&mark).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var plans []Plan
	if err := db.Find(&plans).Error; err != nil {
		return err
	}
	for _, p := range plans {
		updates := PlanSnapshotColumns(&p)
		updates["plan_id"] = p.ID
		if err := db.Model(&User{}).Where("plan_id = ?", p.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("回填套餐 %d 用户快照失败: %w", p.ID, err)
		}
	}
	return db.Create(&Setting{Key: "plan_snapshot_backfilled", Value: "1"}).Error
}

// backfillUserFollowPlanGroup 权限组跟随套餐一次性归位（2026-09-17）：
// 旧购买路径把 plan.PermissionGroupID 直接写入用户的 permission_group_id（自定义列），
// 于是「套餐绑组」的用户被写成了与套餐同值的「假自定义」——生效组当时正确，但此后管理员
// 改套餐权限组时，该用户因 EffectiveGroupID 的「自定义优先」不再跟随（面板恒显示「(自定义)」）。
// 归位条件严格限定 permission_group_id = plan_group_id（套餐快照）：归零后生效组由快照回落，
// 权限完全不变，仅显示语义回到「(套餐继承)」；两值不同者为管理员真实自定义分组，保持不动。
// settings 标记保证只跑一次；幂等。
func backfillUserFollowPlanGroup(db *gorm.DB) error {
	var mark Setting
	err := db.Where("key = ?", "user_follow_plan_group_backfilled").First(&mark).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	m := db.Migrator()
	// 空库/仅迁移了部分表时无用户列可比，直接落标记。
	if m.HasTable(&User{}) && m.HasColumn(&User{}, "permission_group_id") && m.HasColumn(&User{}, "plan_group_id") {
		if err := db.Model(&User{}).
			Where("permission_group_id > 0 AND permission_group_id = plan_group_id").
			Update("permission_group_id", 0).Error; err != nil {
			return fmt.Errorf("权限组跟随套餐归位失败: %w", err)
		}
	}
	return db.Create(&Setting{Key: "user_follow_plan_group_backfilled", Value: "1"}).Error
}

// legacyServerDSRow 迁移读取结构：服务器级出站解析策略列已从模型移除，用裸表结构读存量值。
type legacyServerDSRow struct {
	ID                 uint64
	DefaultOutboundTag string
	DS                 string
}

// migrateDefaultOutboundDSIntoOutbounds 服务器级出站解析策略并退出站（2026-09-17 唯一入口收口）：
// 出站域名解析策略（freedom settings.domainStrategy）是出站级属性，唯一入口已收口到出站编辑器，
// servers.default_outbound_domain_strategy 列移除。迁移按「行为等价」原则处理存量：
//   - 旧生成器只在该列非空且非 AsIs 时，才把值注入 default_outbound_tag 指向的 freedom 出站，
//     且仅当该出站自己的 domainStrategy 为空或 AsIs（出站自有值优先）。此处用同一优先级写入，
//     保证升级前后的下发配置逐字节一致——直接删列会让这些服务器的域名解析行为静默退回 AsIs。
//   - default_outbound_tag 指向的出站非 freedom（如 vless 中转）、或为停用（旧生成器不合并停用出站）、
//     或 settings_json 为空/无 settings（旧注入同样跳过）时，该值本就未生效，迁移不动数据。
//   - 该列非 AsIs 只可能由 PUT /admin/servers/:id 写入，而路由页加载即建默认出站行（EnsureDefaultServerOutbounds），
//     故目标出站行必然存在；确无匹配行则跳过（该服务器此前也读不到该列的值）。
//
// 两个历史列名都要处理：default_outbound_domain_strategy（现行）与 default_outbound_ds（2026-08-31 前的
// GORM 缩写推导列）。优先读现行列，回填完成后两列一并删除。幂等（列不存在即跳过，不重复注入）。
func migrateDefaultOutboundDSIntoOutbounds(db *gorm.DB) error {
	m := db.Migrator()
	if !m.HasTable(&Server{}) {
		return nil
	}
	// 取值列：现行列优先，退化为 2026-08-31 前的遗留列
	dsCol := ""
	for _, col := range []string{"default_outbound_domain_strategy", "default_outbound_ds"} {
		if m.HasColumn(&Server{}, col) {
			dsCol = col
			break
		}
	}
	if dsCol != "" {
		var rows []legacyServerDSRow
		q := "SELECT id, default_outbound_tag, " + dsCol + " AS ds FROM servers WHERE " + dsCol + " IS NOT NULL AND " + dsCol + " != '' AND " + dsCol + " != 'AsIs'"
		if err := db.Raw(q).Scan(&rows).Error; err != nil {
			return fmt.Errorf("读取 servers.%s 存量值失败: %w", dsCol, err)
		}
		for _, r := range rows {
			if err := moveServerDSIntoOutbound(db, r); err != nil {
				return err
			}
		}
	}
	// 删列：glebarez Migrator().DropColumn 对裸列名静默失效，须原生 ALTER（同 migratePlanSaleFlags）
	for _, col := range []string{"default_outbound_domain_strategy", "default_outbound_ds"} {
		if !m.HasColumn(&Server{}, col) {
			continue
		}
		if err := db.Exec("ALTER TABLE servers DROP COLUMN " + col).Error; err != nil {
			return fmt.Errorf("删除 servers 遗留列 %s 失败: %w", col, err)
		}
	}
	return nil
}

// moveServerDSIntoOutbound 把单台服务器的存量服务器级解析策略并入其默认出口出站。
func moveServerDSIntoOutbound(db *gorm.DB, r legacyServerDSRow) error {
	tag := r.DefaultOutboundTag
	if tag == "" {
		tag = "direct"
	}
	var obs []ServerOutbound
	if err := db.Where("server_id = ? AND tag = ? AND protocol = ? AND enabled = ?", r.ID, tag, "freedom", true).
		Order("id ASC").Find(&obs).Error; err != nil {
		return fmt.Errorf("查询服务器 %d 的默认出口出站失败: %w", r.ID, err)
	}
	if len(obs) == 0 {
		// 该值本就未生效（旧生成器同样跳过），但列删除后这份存量偏好再无痕迹，留一行日志备查。
		log.Printf("[migrate] 服务器 %d 的服务器级解析策略 %s 无可用 freedom 出口出站（tag=%s），随列删除丢弃",
			r.ID, r.DS, tag)
		return nil
	}
	ob := obs[0]
	if strings.TrimSpace(ob.SettingsJSON) == "" {
		return nil
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(ob.SettingsJSON), &settings); err != nil {
		return nil // 非法 JSON：旧生成器同样不会写入，交由出站编辑器修正
	}
	cur := ""
	if v, _ := settings["domainStrategy"].(string); v != "" {
		cur = v
	} else if raw := strings.TrimSpace(ob.StreamSettingsJSON); raw != "" {
		var stream map[string]any
		if err := json.Unmarshal([]byte(raw), &stream); err == nil {
			if sockopt, ok := stream["sockopt"].(map[string]any); ok {
				cur, _ = sockopt["domainStrategy"].(string)
			}
		}
	}
	if cur != "" && cur != "AsIs" {
		// 出站自有非 AsIs 值优先，旧生成器亦不覆盖。此处必须记日志：该值随后随列删除消失，
		// 而出站卡片不展示生效值，界面无从察觉——静默丢弃是这条路径最容易埋下的坑。
		log.Printf("[migrate] 服务器 %d 的服务器级解析策略 %s 与出站 %d(#%s) 自有值 %s 冲突，按出站优先丢弃",
			r.ID, r.DS, ob.ID, ob.Tag, cur)
		return nil
	}
	// 写官方位置 streamSettings.sockopt.domainStrategy（settings.domainStrategy 自 xray v26.9.8 起废弃）。
	return updateOutboundSockoptDomainStrategy(db, &ob, r.DS)
}

// migrateFreedomFinalRules freedom 出站私网拦截下沉 + 黑洞延迟 / firewall / proxyProtocol 归一：
//   - 2026-09-17：路由层私网规则移除，下沉至 freedom 出站规则；
//   - 2026-11-17：xray v26.11 起 blockDelay 键名统一为 delay；
//   - 2026-12-23：xray v26.12.22（#7281）起 finalRules 改名 firewall，freedom.settings.proxyProtocol
//     迁至 streamSettings.finalmask.tcp 的 proxy-protocol。
//
// 幂等：已完成归一的行重复运行无匹配项、不触发写库。
func migrateFreedomFinalRules(db *gorm.DB) error {
	if !db.Migrator().HasTable(&ServerOutbound{}) {
		return nil
	}
	var obs []ServerOutbound
	if err := db.Where("protocol = ?", "freedom").Find(&obs).Error; err != nil {
		return fmt.Errorf("查询 freedom 出站失败: %w", err)
	}
	for i := range obs {
		ob := obs[i]
		if strings.TrimSpace(ob.SettingsJSON) == "" {
			continue
		}
		var settings map[string]any
		if err := json.Unmarshal([]byte(ob.SettingsJSON), &settings); err != nil {
			continue // 非法 JSON：交由出站编辑器修正
		}

		// 1. 种子形态：仅 domainStrategy 一个键 → 回填 canonical（firewall）+ 搬运 sockopt.domainStrategy。
		if len(settings) == 1 {
			if ds, ok := settings["domainStrategy"].(string); ok {
				var canon map[string]any
				if err := json.Unmarshal([]byte(DefaultFreedomDirectSettingsJSON), &canon); err != nil {
					return fmt.Errorf("解析 canonical freedom 默认 settings 失败: %w", err)
				}
				if err := updateOutboundSettings(db, ob.ID, canon); err != nil {
					return err
				}
				if ds != "" && !strings.EqualFold(ds, "AsIs") {
					if err := updateOutboundSockoptDomainStrategy(db, &ob, ds); err != nil {
						return err
					}
				}
				continue
			}
		}

		changed := false

		// 2. settings.proxyProtocol（1/2）→ streamSettings.finalmask.tcp 的 proxy-protocol
		if rawPP, hasPP := settings["proxyProtocol"]; hasPP {
			delete(settings, "proxyProtocol")
			changed = true
			var ver int
			switch v := rawPP.(type) {
			case float64:
				ver = int(v)
			case int:
				ver = v
			}
			if ver == 1 || ver == 2 {
				if err := updateOutboundProxyProtocolMask(db, &ob, ver); err != nil {
					return err
				}
			}
		}

		// 3. finalRules → firewall（已有 firewall 时丢弃旧键，以 firewall 为准）
		if oldRules, hasOld := settings["finalRules"]; hasOld {
			delete(settings, "finalRules")
			if _, hasNew := settings["firewall"]; !hasNew {
				settings["firewall"] = oldRules
			}
			changed = true
		}

		// 4. 归一 firewall 的黑洞延迟：blockDelay → delay；私网拦截缺延迟补 "0"。
		if rules, ok := settings["firewall"].([]any); ok {
			for _, r := range rules {
				m, ok := r.(map[string]any)
				if !ok {
					continue
				}
				if action, _ := m["action"].(string); action != "block" {
					continue
				}
				if old, has := m["blockDelay"]; has {
					delete(m, "blockDelay")
					if _, hasNew := m["delay"]; !hasNew {
						m["delay"] = old
					}
					changed = true
				}
				if _, hasDelay := m["delay"]; hasDelay {
					continue
				}
				if ips, ok := m["ip"].([]any); !ok || len(ips) == 0 || ips[0] != "geoip:private" {
					continue
				}
				m["delay"] = "0"
				changed = true
			}
			if changed {
				settings["firewall"] = rules
			}
		}

		if !changed {
			continue
		}
		if err := updateOutboundSettings(db, ob.ID, settings); err != nil {
			return err
		}
	}
	return nil
}

// updateOutboundProxyProtocolMask 把旧 freedom.settings.proxyProtocol 迁入
// streamSettings.finalmask.tcp 的 proxy-protocol（幂等，不重复追加）。
func updateOutboundProxyProtocolMask(db *gorm.DB, ob *ServerOutbound, version int) error {
	stream := map[string]any{}
	if raw := strings.TrimSpace(ob.StreamSettingsJSON); raw != "" {
		if err := json.Unmarshal([]byte(raw), &stream); err != nil {
			return nil
		}
	}
	fm, _ := stream["finalmask"].(map[string]any)
	if fm == nil {
		fm = map[string]any{}
		stream["finalmask"] = fm
	}
	tcpMasks, _ := fm["tcp"].([]any)
	for _, entry := range tcpMasks {
		if m, ok := entry.(map[string]any); ok {
			if typ, _ := m["type"].(string); strings.EqualFold(strings.TrimSpace(typ), "proxy-protocol") {
				return nil
			}
		}
	}
	fm["tcp"] = append(tcpMasks, map[string]any{
		"type":     "proxy-protocol",
		"settings": map[string]any{"version": version},
	})
	raw, err := json.Marshal(stream)
	if err != nil {
		return fmt.Errorf("序列化出站 %d streamSettings 失败: %w", ob.ID, err)
	}
	if err := db.Model(&ServerOutbound{}).Where("id = ?", ob.ID).Update("stream_settings_json", string(raw)).Error; err != nil {
		return fmt.Errorf("回填出站 %d streamSettings 失败: %w", ob.ID, err)
	}
	ob.StreamSettingsJSON = string(raw)
	return nil
}

// updateOutboundSettings 序列化并写回出站 settings_json。
func updateOutboundSettings(db *gorm.DB, id uint64, settings map[string]any) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("序列化出站 %d settings 失败: %w", id, err)
	}
	if err := db.Model(&ServerOutbound{}).Where("id = ?", id).Update("settings_json", string(raw)).Error; err != nil {
		return fmt.Errorf("回填出站 %d settings 失败: %w", id, err)
	}
	return nil
}

// updateOutboundSockoptDomainStrategy 把出站域名解析策略写入 streamSettings.sockopt.domainStrategy
// （xray v26.9.8 起 freedom 的 settings.domainStrategy 已废弃，唯一有效位置是 sockopt）。
// 既有的其它 sockopt 键原样保留；StreamSettingsJSON 非法时不动它，交给出站编辑器修正。
func updateOutboundSockoptDomainStrategy(db *gorm.DB, ob *ServerOutbound, ds string) error {
	stream := map[string]any{}
	if raw := strings.TrimSpace(ob.StreamSettingsJSON); raw != "" {
		if err := json.Unmarshal([]byte(raw), &stream); err != nil {
			return nil
		}
	}
	sockopt, _ := stream["sockopt"].(map[string]any)
	if sockopt == nil {
		sockopt = map[string]any{}
		stream["sockopt"] = sockopt
	}
	sockopt["domainStrategy"] = ds
	raw, err := json.Marshal(stream)
	if err != nil {
		return fmt.Errorf("序列化出站 %d streamSettings 失败: %w", ob.ID, err)
	}
	if err := db.Model(&ServerOutbound{}).Where("id = ?", ob.ID).Update("stream_settings_json", string(raw)).Error; err != nil {
		return fmt.Errorf("回填出站 %d streamSettings 失败: %w", ob.ID, err)
	}
	ob.StreamSettingsJSON = string(raw)
	return nil
}

// legacyL4RuleAP 退役 L4 建模迁移的临时读取结构（user_access_points 中 l4_rule 型存量记录）。
// UserAccessPoint 模型已移除 TargetL4RuleID 字段（数据库列保留、迁移时清空），故用裸表结构读取。
type legacyL4RuleAP struct {
	ID              uint64
	CustomHost      string
	CustomPort      int
	Remark          string
	TargetL4RuleID  *uint64 `gorm:"column:target_l4_rule_id"`
	TargetInboundID *uint64 `gorm:"column:target_inbound_id"`
}

// legacyL4Rule 退役 L4 建模迁移的临时读取结构（l4_port_rules 存量表）。
type legacyL4Rule struct {
	ID              uint64
	ServerID        uint64
	ListenPort      int
	TargetServerID  uint64
	TargetInboundID uint64
}

// migrateL4RuleAccessPoints L4 建模退役一次性迁移（2026-08-24 拍板，选项 A：中转入站解挂层）：
// L4 中转语义由「AP 直连目标入站 + CustomHost/CustomPort 覆写为转发端点」等价表达——
// 原链路 L4 决议的 (中转机 Host, 监听端口) 本就是 AP 覆写的缺省值，且 L4 不改变任何客户端流参数
// （security/sni/path 全继承目标入站），故折转后订阅输出逐字段一致。
// 附：迁入站若是曾挂层的 L4 目标，解挂该层（层从未沿四层链路生效，避免折直连后层接管 security/SNI 造成行为漂移）；
// 退役存量 l4_relay 服务器（带外设施不再登记进面板，端点信息已折入 AP）。幂等。
func migrateL4RuleAccessPoints(db *gorm.DB) error {
	if !db.Migrator().HasTable("l4_port_rules") {
		return nil
	}
	if db.Migrator().HasTable("user_access_points") && db.Migrator().HasColumn("user_access_points", "target_type") {
		var aps []legacyL4RuleAP
		if err := db.Table("user_access_points").Where("target_type = ?", "l4_rule").Find(&aps).Error; err != nil {
			return fmt.Errorf("查询 l4_rule 型接入点失败: %w", err)
		}
		for i := range aps {
			ap := &aps[i]
			updates := map[string]any{"target_l4_rule_id": nil}
			var rule legacyL4Rule
			if ap.TargetL4RuleID != nil {
				err := db.Table("l4_port_rules").First(&rule, *ap.TargetL4RuleID).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return fmt.Errorf("查询 L4 规则 %d 失败: %w", *ap.TargetL4RuleID, err)
				}
			}
			// 规则或目标入站缺失 → 折为「待连线」空 AP，不产出错误节点
			if rule.TargetInboundID == 0 {
				updates["target_type"] = ""
				updates["target_inbound_id"] = nil
				if err := db.Table("user_access_points").Where("id = ?", ap.ID).Updates(updates).Error; err != nil {
					return fmt.Errorf("折转接入点 %d 失败: %w", ap.ID, err)
				}
				continue
			}
			var inb Inbound
			if err := db.First(&inb, rule.TargetInboundID).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				updates["target_type"] = ""
				updates["target_inbound_id"] = nil
				if err := db.Table("user_access_points").Where("id = ?", ap.ID).Updates(updates).Error; err != nil {
					return fmt.Errorf("折转接入点 %d 失败: %w", ap.ID, err)
				}
				continue
			}
			updates["target_type"] = "inbound"
			updates["target_inbound_id"] = rule.TargetInboundID
			var l4Srv Server
			if err := db.First(&l4Srv, rule.ServerID).Error; err == nil {
				if ap.CustomHost == "" {
					updates["custom_host"] = l4Srv.Host
				}
				if ap.CustomPort == 0 {
					updates["custom_port"] = rule.ListenPort
				}
				if strings.TrimSpace(ap.CustomHost) == "" && ap.CustomPort == 0 && ap.Remark == "" {
					// 可追溯性：原带外中转信息折入备注（仅原本无覆写/备注的接入点）
					updates["remark"] = fmt.Sprintf("原L4中转：%s（%s:%d）", l4Srv.Name, l4Srv.Host, rule.ListenPort)
				}
			}
			if err := db.Table("user_access_points").Where("id = ?", ap.ID).Updates(updates).Error; err != nil {
				return fmt.Errorf("折转接入点 %d 失败: %w", ap.ID, err)
			}
			// 选项 A：若旧列 layer_id 仍在，解挂被 L4 指向的入站所挂接入层（v10 删列前兼容路径）
			if db.Migrator().HasColumn("inbounds", "layer_id") {
				if err := db.Table("inbounds").Where("id = ? AND layer_id IS NOT NULL", inb.ID).Update("layer_id", nil).Error; err != nil {
					return fmt.Errorf("解挂入站 %d 接入层失败: %w", inb.ID, err)
				}
			}
		}
	}

	if err := retireL4RelayServers(db); err != nil {
		return err
	}
	return nil
}

// retireL4RelayServers 退役存量 l4_relay 服务器：清理其关联数据后删除
// （纯四层中转机为带外设施，删除后带外转发不受影响，面板不再登记）。
func retireL4RelayServers(db *gorm.DB) error {
	if !db.Migrator().HasTable("servers") || !db.Migrator().HasColumn("servers", "server_type") {
		return nil
	}
	var relayIDs []uint64
	if err := db.Table("servers").Where("server_type = ?", "l4_relay").Pluck("id", &relayIDs).Error; err != nil {
		return err
	}
	for _, id := range relayIDs {
		if db.Migrator().HasTable("access_layers") {
			if err := db.Exec("DELETE FROM `access_layers` WHERE `server_id` = ?", id).Error; err != nil {
				return fmt.Errorf("清理 l4_relay 服务器 %d 旧接入层失败: %w", id, err)
			}
		}
		for _, m := range []any{
			&PendingConfig{}, &PendingCert{}, &NodeReport{},
			&ServerOutbound{}, &ServerRoutingRule{}, &Inbound{},
		} {
			if !db.Migrator().HasTable(m) {
				continue // 迁移先行阶段部分表尚未建立（如全新库），无可清理
			}
			if err := db.Where("server_id = ?", id).Delete(m).Error; err != nil {
				return fmt.Errorf("清理 l4_relay 服务器 %d 关联数据失败: %w", id, err)
			}
		}
		if err := db.Delete(&Server{}, id).Error; err != nil {
			return fmt.Errorf("删除 l4_relay 服务器 %d 失败: %w", id, err)
		}
	}
	return nil
}

// migrateUserSubscribeTokens 订阅 token 回填一次性迁移（2026-08-24）：
// 早期建库的存量用户（含初始管理员）subscribe_token 为空，登录后订阅中心拿不到订阅地址
// （前端 token 为空串时显示「加载中…」）。为所有空 token 用户补齐 64 位 hex token，
// 与注册/新建/受控创建路径（auth.go Register / admin.go / ensureAdmin）同源生成。幂等。
func migrateUserSubscribeTokens(db *gorm.DB) error {
	var ids []uint64
	if err := db.Model(&User{}).Where("subscribe_token = '' OR subscribe_token IS NULL").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		token, err := util.NewSubscribeToken()
		if err != nil {
			return err
		}
		if err := db.Model(&User{}).Where("id = ?", id).Update("subscribe_token", token).Error; err != nil {
			return fmt.Errorf("回填用户 %d 订阅 token 失败: %w", id, err)
		}
	}
	return nil
}

// dropRetiredL4Tables 幂等删除已退役的 L4 建模表（迁移先行折转，再删表）。
func dropRetiredL4Tables(db *gorm.DB) error {
	if err := db.Migrator().DropTable("l4_port_rules"); err != nil {
		return fmt.Errorf("删除已退役表 l4_port_rules 失败: %w", err)
	}
	return nil
}

// dropLegacyAccessPointHostPort 幂等删除早期接入点模型遗留的 host/port 列
// （管道收口前的中途设计存在 host NOT NULL；GORM AutoMigrate 只增不删，需显式删除）。
// 注意：glebarez/sqlite 的 Migrator().DropColumn 对未加反引号的旧列静默失效，
// 故用原生 ALTER TABLE DROP COLUMN（SQLite ≥3.35 与 MySQL 均支持，幂等由 HasColumn 保证）。
func dropLegacyAccessPointHostPort(db *gorm.DB) error {
	m := db.Migrator()
	if !m.HasTable(&UserAccessPoint{}) {
		return nil
	}
	table := (&UserAccessPoint{}).TableName()
	for _, col := range []string{"host", "port"} {
		if !m.HasColumn(&UserAccessPoint{}, col) {
			continue
		}
		if err := db.Exec("ALTER TABLE " + table + " DROP COLUMN " + col).Error; err != nil {
			return fmt.Errorf("删除 user_access_points 遗留列 %s 失败: %w", col, err)
		}
	}
	return nil
}

// dropRetiredAccessControlTables 幂等删除已退役的接入控制旧表（授权单点化迁移）。
func dropRetiredAccessControlTables(db *gorm.DB) error {
	for _, table := range []string{
		"inbound_endpoints",
		"permission_group_endpoints",
		"permission_group_l4_rules",
		"permission_group_inbounds",
	} {
		if err := db.Migrator().DropTable(table); err != nil {
			return fmt.Errorf("删除已退役表 %s 失败: %w", table, err)
		}
	}
	return nil
}

// legacyTrafficUniqueIndexes traffic_logs 上需幂等删除的历史唯一索引。
// GORM AutoMigrate 只补建缺失的索引，既不改写也不删除已存在的索引（含同名但列集合不同的）。
//
//   - idx_traffic_period：v1 的单列唯一索引；
//   - idx_traffic_uid_inb_period：v2 的 (user_id, inbound_id, period_start) 三列唯一索引。
//
// v3 起唯一键扩为含 cycle_id 的四列（同小时跨账期的两行必须能共存，见 TrafficLog.CycleID）。
// 不删旧索引的后果是**硬故障**而非静默错误：落库 upsert 以四列为冲突目标，库里若还留着旧索引，
// SQLite 会报 "ON CONFLICT clause does not match any PRIMARY KEY or UNIQUE constraint"，
// 节点流量全部写不进去。删除后由同一次 AutoMigrate 建出新的四列索引。
func dropLegacyTrafficUniqueIndexes(db *gorm.DB) error {
	if !db.Migrator().HasTable(&TrafficLog{}) {
		return nil
	}
	for _, legacy := range []string{"idx_traffic_period", "idx_traffic_uid_inb_period"} {
		if !db.Migrator().HasIndex(&TrafficLog{}, legacy) {
			continue
		}
		if err := db.Migrator().DropIndex(&TrafficLog{}, legacy); err != nil {
			return fmt.Errorf("删除旧唯一索引 %s 失败: %w", legacy, err)
		}
	}
	return nil
}

// dropLegacyPendingCertIndex 删除 pending_certs 上的单列唯一索引（旧口径：每节点只能有一条待推证书）。
//
// 当前口径是 (server_id, cert_id) 复合唯一：同一节点离线期间可能变更多张证书，单列唯一会
// 让后写的覆盖先写的，上线后只补推最后一张。GORM AutoMigrate 只补建缺失索引、不删除旧索引，
// 所以必须先显式删掉旧的 idx_pending_certs_server_id，再由同一次 AutoMigrate 建出复合索引。
func dropLegacyPendingCertIndex(db *gorm.DB) error {
	if !db.Migrator().HasTable(&PendingCert{}) {
		return nil
	}
	const legacy = "idx_pending_certs_server_id"
	if !db.Migrator().HasIndex(&PendingCert{}, legacy) {
		return nil
	}
	if err := db.Migrator().DropIndex(&PendingCert{}, legacy); err != nil {
		return fmt.Errorf("删除旧唯一索引 %s 失败: %w", legacy, err)
	}
	return nil
}

// dropLegacyCertDomainUniqueIndex 删除 certs.domain 上的历史唯一索引（旧口径：每域名仅允许一张证书）。
//
// 当前口径为不可变证书模型：允许同域名共存多张证书（上传/签发新证 → 入站切绑 → 旧证 0 引用后删除），
// 节点磁盘目录按 cert-<id> 隔离。幂等：仅当 idx_certs_domain 仍为唯一索引时删除，随后由 AutoMigrate 重建普通索引。
func dropLegacyCertDomainUniqueIndex(db *gorm.DB) error {
	if !db.Migrator().HasTable(&Cert{}) {
		return nil
	}
	indexes, err := db.Migrator().GetIndexes(&Cert{})
	if err != nil {
		return nil
	}
	for _, idx := range indexes {
		isUnique, ok := idx.Unique()
		if !ok || !isUnique {
			continue
		}
		cols := idx.Columns()
		if len(cols) == 1 && strings.EqualFold(cols[0], "domain") {
			if err := db.Migrator().DropIndex(&Cert{}, idx.Name()); err != nil {
				return fmt.Errorf("删除 certs.domain 旧唯一索引 %s 失败: %w", idx.Name(), err)
			}
		}
	}
	return nil
}

// backfillTrafficCycleIDs 账期 ID 一次性回填（v3）：存量用户一律置 1。
//
// 语义约定：traffic_cycle_id ≥ 1 恒成立，0 只用于 traffic_logs.cycle_id 表示「未知账期」
// （旧 agent 未打标 / v3 之前的历史行，按 period_start 归属）。用户侧若留 0，则其历史行
// （cycle_id=0）会同时命中「等于当前账期」分支，把旧账期消费算进新周期。
// 加列时 DB 默认值已覆盖存量行，此处再显式兜一遍（部分驱动的 ADD COLUMN DEFAULT 不回填旧行）。
// 幂等。
func backfillTrafficCycleIDs(db *gorm.DB) error {
	if !db.Migrator().HasTable(&User{}) {
		return nil
	}
	if err := db.Model(&User{}).Where("traffic_cycle_id IS NULL OR traffic_cycle_id = 0").
		Update("traffic_cycle_id", 1).Error; err != nil {
		return fmt.Errorf("回填用户账期 ID 失败: %w", err)
	}
	return nil
}
