package contracts

import (
	"context"
	"time"

	"github.com/acdc-awa/xpanel/internal/models"
)

// GiftCardQuery 礼品卡列表查询（Page/Size 由调用方归一化，1-based）。
type GiftCardQuery struct {
	Status string // 空 = 全部
	Search string // code/name 模糊匹配
	Name   string // 批次名称模糊匹配
	UsedBy string // 兑换用户邮箱模糊匹配或用户 ID
	Page   int
	Size   int
}

// BillingStore 资金域仓储接口（Stage 8 数据库适配层首个落地域）。
// 方法语义化而非 SQL 化；事务经 Transaction 回调绑定（回调入参为事务内仓储）。
// 方言差异（行锁/错误文本）由实现层经 pkg/db 接缝消化，业务代码零感知。
// 返回错误约定：记录不存在返回底层 ErrRecordNotFound（GORM 实现即 gorm.ErrRecordNotFound），
// 由服务层翻译为业务文案。
type BillingStore interface {
	// Transaction 在单事务内执行 fn；fn 收到的仓储已绑定该事务。
	Transaction(ctx context.Context, fn func(tx BillingStore) error) error

	// 套餐
	GetPlan(ctx context.Context, id uint64) (*models.Plan, error)
	// GetPlanOccupancy 统计指定套餐的实时库存占用（excludeUserID > 0 时排除该用户自身）。
	GetPlanOccupancy(ctx context.Context, planID uint64, now time.Time, excludeUserID uint64) (models.PlanOccupancy, error)

	// 用户（资金视角）
	LockUser(ctx context.Context, id uint64) (*models.User, error) // 行锁读取（方言接缝内消化）
	UpdateBalance(ctx context.Context, userID uint64, newBalanceCents int64) error
	// UpdateSubscription 写入套餐并重算周期：购买即跟随套餐权限组（2026-09-17 拍板），
	// 实现须清空用户的 permission_group_id（自定义列），使生效组回落到套餐快照 plan_group_id。
	// 不得写入 plan.PermissionGroupID——那会把「与套餐同值的假自定义」固化下来，
	// 此后管理员改套餐权限组时该用户因「自定义优先」不再跟随（面板显示为「(自定义)」）。
	// plan 提供本次购买/续费的套餐实体，快照两列（plan_traffic_bytes/plan_group_id）
	// 在同一事务内按其当前值写入（2026-09-01 Xboard 式隔离：分配即快照；device_limit 已于 v12 移除）。
	UpdateSubscription(ctx context.Context, userID uint64, plan *models.Plan, expireAt, cycleStart time.Time) error
	// ClearSubscription 到期退订：plan_id=0、快照两列归零、permission_group_id=0，
	// 并把当前账期用量归零（traffic_cycle_id + 1、周期起点对齐整点、清无账期标记的整点桶）。
	// 不改 expire_at（保留过去的到期时间，既留审计痕迹也作二重拦截），
	// 不动余额/自动续费开关（设备限制字段已于 2026-10-27 下线）。
	ClearSubscription(ctx context.Context, userID uint64) error

	// 订单
	FindRecentPaidOrder(ctx context.Context, userID, planID uint64, since time.Time) (*models.Order, error) // 无记录返回 nil,nil
	FindPendingOrderByUser(ctx context.Context, userID uint64) (*models.Order, error)                    // 无记录返回 nil,nil
	FindPendingOrderByUserAndType(ctx context.Context, userID uint64, orderType string) (*models.Order, error)
	GetOrderByNo(ctx context.Context, orderNo string) (*models.Order, error)
	CreateOrder(ctx context.Context, o *models.Order) error
	UpdateOrderPaymentInfo(ctx context.Context, id uint64, method, channel, tradeNo, payPayload string) error
	MarkOrderPaid(ctx context.Context, id uint64, method, tradeNo string, paidAt time.Time) (bool, error)
	ReviveAndMarkOrderPaid(ctx context.Context, id uint64, method, tradeNo string, paidAt time.Time) (bool, error)
	CancelOrder(ctx context.Context, id uint64, reason string, at time.Time) (bool, error)
	CancelPendingPlanOrdersByUser(ctx context.Context, userID uint64, reason string, at time.Time) (int64, error)
	ExpirePendingOrders(ctx context.Context, now time.Time) (int64, error)
	ListOrdersByUser(ctx context.Context, userID uint64, limit int) ([]models.Order, error)
	ListOrdersByUserPaged(ctx context.Context, userID uint64, page, size int) ([]models.Order, int64, error)

	// 礼品卡
	CreateGiftCard(ctx context.Context, card *models.GiftCard) error
	LockGiftCardByCode(ctx context.Context, code string) (*models.GiftCard, error) // 行锁读取
	LockGiftCardByID(ctx context.Context, id uint64) (*models.GiftCard, error)     // 行锁读取
	MarkGiftCardUsed(ctx context.Context, id, userID uint64, at time.Time) error
	GetGiftCard(ctx context.Context, id uint64) (*models.GiftCard, error)
	DisableGiftCard(ctx context.Context, id uint64) (bool, error)
	DeleteGiftCard(ctx context.Context, id uint64) (bool, error)
	ListGiftCards(ctx context.Context, q GiftCardQuery) ([]models.GiftCard, int64, error)

	// 余额流水
	CreateBalanceLog(ctx context.Context, l *models.BalanceLog) error
	ListBalanceLogs(ctx context.Context, userID uint64, page, size int) ([]models.BalanceLog, int64, error)
}
