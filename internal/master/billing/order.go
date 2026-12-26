// Package billing 承载订单、余额、礼品卡等资金/账务领域逻辑。
package billing

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// OrderService 订单服务（余额直付：购买/续费套餐即时生效）。
// 2026-08-14 方向④：人工确认收款（manual 订单）已整体去除，充值=兑换码、购买=余额。
// 2026-08-23 Stage 8：存储访问收口 contracts.BillingStore（GORM 实现见 store/gormstore）。
// Events（Stage 5）：事务提交后发布 OrderPaidEvent；nil 时不发布（兼容测试与旧构造）。
type OrderService struct {
	store    contracts.BillingStore
	Events   contracts.EventPublisher
	Payments *contracts.PaymentRegistry
}

// NewOrderService 构造订单服务。
func NewOrderService(store contracts.BillingStore) *OrderService {
	return &OrderService{
		store:    store,
		Payments: contracts.NewPaymentRegistry(),
	}
}

// payIdempotentWindow 余额直付幂等窗口：同用户+同套餐在此窗口内已支付则直接复用订单，防重放双扣款。
const payIdempotentWindow = 30 * time.Second

// 支付门控哨兵错误：自动续费 cron 据此区分「业务性拒绝」（余额不足/停续/套餐不存在，
// 可安全退订）与「瞬时错误」（数据库抖动等，下一轮重试，不得误清套餐）。
// 文案与对外提示保持一致，API 仍按 err.Error() 展示。
var (
	ErrPlanNotFound        = errors.New("套餐不存在")
	ErrUserNotFound        = errors.New("用户不存在")
	ErrInsufficientBalance = errors.New("账户余额不足，请先充值")
	ErrPlanRenewalStopped  = errors.New("该套餐已停止续费")
	ErrPlanNotPurchasable  = errors.New("该套餐已停售")
	ErrPlanSoldOut         = errors.New("该套餐已售罄")
	// ErrPlanChanged 自动续费期间用户套餐已被改动：调用方跳过，下一轮按新套餐重新判定。
	ErrPlanChanged        = errors.New("套餐已变更")
	ErrOrderNotFound      = errors.New("订单不存在")
	ErrOrderNotPending       = errors.New("订单当前状态不可支付或取消")
	ErrOrderExpired          = errors.New("订单已超时关闭")
	ErrPendingOrderExists    = errors.New("您有一笔待支付订单，请先完成支付或取消后再下单")
	ErrInvalidRechargeAmount = errors.New("充值金额必须大于 0")
	ErrUnsupportedChannel    = errors.New("不支持的支付渠道")
	ErrChannelDisabled       = errors.New("该支付渠道暂未启用")
	ErrChannelMismatch       = errors.New("支付渠道与订单不匹配")
	ErrAmountMismatch        = errors.New("支付金额与订单金额不一致")
	ErrUnsupportedOrderPay   = errors.New("当前订单类型不支持该支付方式")
	ErrInvalidPlanSnapshot   = errors.New("订单套餐快照无效")
)

// OrderPendingTTL 待支付订单默认有效期（30 分钟）。
const OrderPendingTTL = 30 * time.Minute

// IsRenewalRejection 是否为可确定的业务性拒绝（调用方据此决定到期退订）。
// ErrPlanChanged 不算：套餐刚被改动时应重试而不是退订。
func IsRenewalRejection(err error) bool {
	return errors.Is(err, ErrPlanNotFound) ||
		errors.Is(err, ErrUserNotFound) ||
		errors.Is(err, ErrInsufficientBalance) ||
		errors.Is(err, ErrPlanRenewalStopped) ||
		errors.Is(err, ErrPlanNotPurchasable) ||
		errors.Is(err, ErrPlanSoldOut)
}

// PayWithBalance 用户使用账户余额直接支付套餐（原子扣款、生成已支付订单、重算套餐周期、记流水）。
// 幂等：同用户+同套餐在 payIdempotentWindow 内已有 paid 订单 → 直接返回该订单（不重复扣款）。
func (s *OrderService) PayWithBalance(userID, planID uint64) (*models.Order, error) {
	o, _, err := s.pay(userID, planID, false)
	return o, err
}

// RenewWithBalance 自动续费专用：仅当用户当前仍持有 planID 时扣款。
// 扫描到扣款之间用户可能已改套餐（手动购买/管理员调整），按旧套餐扣款会把它当成新购卖出
// 并覆盖刚生效的新套餐；此时返回 ErrPlanChanged 让调用方跳过，下一轮按新套餐重新判定。
func (s *OrderService) RenewWithBalance(userID, planID uint64) (*models.Order, error) {
	o, _, err := s.pay(userID, planID, true)
	return o, err
}

// RenewWithBalanceEx 自动续费扩展版：额外返回 charged 标记本次是否真实新扣款（幂等复用为 false）。
func (s *OrderService) RenewWithBalanceEx(userID, planID uint64) (*models.Order, bool, error) {
	return s.pay(userID, planID, true)
}

func (s *OrderService) pay(userID, planID uint64, renewalOnly bool) (*models.Order, bool, error) {
	var order *models.Order
	paid := false // 本次是否真实扣款（幂等复用旧订单不算新支付，不发布事件）
	ctx := context.Background()
	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		plan, err := tx.GetPlan(ctx, planID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPlanNotFound
			}
			return err
		}

		// 先锁用户行：序列化同一用户的并发支付。
		// 方言差异在 pkg/db.LockForUpdate 收口：SQLite 由单连接池串行兜底，MySQL 真实行锁。
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return ErrUserNotFound
		}

		// 自动续费路径：锁内确认持有关系未变（否则会把旧套餐当新购卖出）。
		if renewalOnly && user.PlanID != planID {
			return ErrPlanChanged
		}

		// 销售两属性兜底门控（2026-09-03 替代 enabled；商店列表已按身份过滤，此处防手搓请求）：
		// 持有该套餐（user.PlanID 相同）= 续费 → 查 renewable；未持有 = 新购 → 查 purchasable。
		// 与 PublicPlans 身份感知过滤同一矩阵。
		isRenewal := user.PlanID > 0 && user.PlanID == planID
		isActiveHolder := isRenewal && (user.ExpireAt == nil || time.Now().Before(*user.ExpireAt))
		if isRenewal {
			if !plan.Renewable {
				return ErrPlanRenewalStopped
			}
		} else if !plan.Purchasable {
			return ErrPlanNotPurchasable
		}

		// 幂等：窗口内已支付同套餐 → 直接复用。
		// 必须在行锁之后检查：MySQL 并发事务各自持旧快照，锁前检查会双双通过（TOCTOU 双扣款）；
		// 锁后由 InnoDB 等待-提交顺序保证看到对方已提交的订单。
		recent, err := tx.FindRecentPaidOrder(ctx, userID, planID, time.Now().Add(-payIdempotentWindow))
		if err != nil {
			return err
		}
		if recent != nil {
			order = recent
			return nil
		}

		// 库存门控：有效持有者续费不占新名额；非持有者（或已过期）校验时排除自身待支付单防自撞。
		if !isActiveHolder && plan.CapacityLimit > 0 {
			occ, err := tx.GetPlanOccupancy(ctx, planID, time.Now(), userID)
			if err != nil {
				return err
			}
			if occ.SoldOut(plan.CapacityLimit) {
				return ErrPlanSoldOut
			}
		}

		if user.BalanceCents < plan.PriceCents {
			return ErrInsufficientBalance
		}

		now := time.Now()
		newBalance := user.BalanceCents - plan.PriceCents
		if err := tx.UpdateBalance(ctx, userID, newBalance); err != nil {
			return err
		}

		orderNo := now.Format("20060102150405") + util.RandomID(4)
		order = &models.Order{
			OrderNo:        orderNo,
			OrderType:      models.OrderTypePlan,
			UserID:         userID,
			PlanID:         planID,
			PlanName:       plan.Name,
			PlanSnapshot:   models.PlanOrderSnapshot(plan),
			AmountCents:    plan.PriceCents,
			PaymentMethod:  models.PaymentMethodBalance,
			PaymentChannel: models.PaymentMethodBalance,
			Status:         models.OrderPaid,
			PaidAt:         &now,
		}
		if err := tx.CreateOrder(ctx, order); err != nil {
			return err
		}

		// 记录扣款流水
		entry := models.BalanceLog{
			UserID:       userID,
			AmountCents:  -plan.PriceCents,
			BalanceAfter: newBalance,
			Type:         models.BalanceLogOrderPayment,
			RelatedID:    order.ID,
			Remark:       "余额购买套餐 #" + strconv.FormatUint(plan.ID, 10) + " (" + plan.Name + ")",
			CreatedAt:    now,
		}
		if err := tx.CreateBalanceLog(ctx, &entry); err != nil {
			return err
		}

		// 时长计算（2026-09-04 拍板，二改统一）：购买一律作废现有剩余时长，自购买时刻重新起算；
		// 流量周期同步重置（cycleStart=now）。isRenewal 仅用于销售门控（renewable/purchasable）。
		base := now
		newExpire := base.AddDate(0, 0, plan.DurationDays)
		// 不再传 plan.PermissionGroupID：权限组跟随套餐由快照列承担（2026-09-17 拍板）。
		if err := tx.UpdateSubscription(ctx, userID, plan, newExpire, now); err != nil {
			return err
		}
		// 清理该用户残留的待支付套餐单，防止自动续费/直付成交后用户回到收银台二次扣款。
		if _, err := tx.CancelPendingPlanOrdersByUser(ctx, userID, "replaced", now); err != nil {
			return err
		}

		paid = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	// Stage 5：事务提交后发布支付事件（如热更新用户到在线节点）。
	// 事件失败不回滚已提交事务，仅记录日志（验收：事件发布不改变支付事务语义）。
	if paid && s.Events != nil {
		ev := contracts.OrderPaidEvent{
			OrderID: order.ID,
			OrderNo: order.OrderNo,
			UserID:  userID,
			PlanID:  planID,
			PaidAt:  *order.PaidAt,
		}
		if err := s.Events.Publish(context.Background(), ev); err != nil {
			log.Printf("billing: 订单 #%s 支付事件发布失败（订单已生效）: %v", order.OrderNo, err)
		}
	}
	return order, paid, nil
}

// ClearExpiredSubscription 到期退订（幂等）：清空套餐、快照与生效权限组，并归零当前账期用量。
//
// 必须在行锁内复核「仍持有套餐或手动授权且已到期」才写库：用户可能在本轮扫描出候选后完成支付
// （expire_at 已推进到未来）或管理员刚换了套餐，此时直接调用方看到的旧候选清空会吞掉
// 已付费用的权益。复核不通过返回 false，调用方按「无需处理」对待。
func (s *OrderService) ClearExpiredSubscription(userID uint64) (bool, error) {
	cleared := false
	ctx := context.Background()
	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		if (user.PlanID == 0 && user.PermissionGroupID == 0) || user.ExpireAt == nil || time.Now().Before(*user.ExpireAt) {
			return nil
		}
		if err := tx.ClearSubscription(ctx, userID); err != nil {
			return err
		}
		cleared = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return cleared, nil
}

// ListByUser 用户订单列表。
func (s *OrderService) ListByUser(userID uint64) ([]models.Order, error) {
	return s.store.ListOrdersByUser(context.Background(), userID, 50)
}

// ListByUserPaged 用户订单分页列表。
func (s *OrderService) ListByUserPaged(userID uint64, page, size int) ([]models.Order, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	return s.store.ListOrdersByUserPaged(context.Background(), userID, page, size)
}

// CreateOrder 创建待支付订单（下单即锁价；0 元套餐自动完成支付）。
func (s *OrderService) CreateOrder(userID, planID uint64, replacePending bool) (*models.Order, error) {
	ctx := context.Background()
	var order *models.Order
	var zeroAutoPaid bool

	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		plan, err := tx.GetPlan(ctx, planID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPlanNotFound
			}
			return err
		}
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return ErrUserNotFound
		}

		isRenewal := user.PlanID > 0 && user.PlanID == planID
		isActiveHolder := isRenewal && (user.ExpireAt == nil || time.Now().Before(*user.ExpireAt))
		if isRenewal {
			if !plan.Renewable {
				return ErrPlanRenewalStopped
			}
		} else if !plan.Purchasable {
			return ErrPlanNotPurchasable
		}

		now := time.Now()
		pending, err := tx.FindPendingOrderByUserAndType(ctx, userID, models.OrderTypePlan)
		if err != nil {
			return err
		}
		if pending != nil {
			if pending.ExpiresAt != nil && !now.Before(*pending.ExpiresAt) {
				_, _ = tx.CancelOrder(ctx, pending.ID, "timeout", now)
			} else if !replacePending {
				order = pending
				return ErrPendingOrderExists
			} else {
				_, _ = tx.CancelOrder(ctx, pending.ID, "replaced", now)
			}
		}

		// 库存门控：有效持有者续费不占新名额；新购或更换时校验（排除本人既有预占，防替换同套餐自撞）。
		if !isActiveHolder && plan.CapacityLimit > 0 {
			occ, err := tx.GetPlanOccupancy(ctx, planID, now, userID)
			if err != nil {
				return err
			}
			if occ.SoldOut(plan.CapacityLimit) {
				return ErrPlanSoldOut
			}
		}

		if plan.PriceCents == 0 {
			zeroAutoPaid = true
			return nil
		}

		exp := now.Add(OrderPendingTTL)
		orderNo := now.Format("20060102150405") + util.RandomID(4)
		order = &models.Order{
			OrderNo:        orderNo,
			OrderType:      models.OrderTypePlan,
			UserID:         userID,
			PlanID:         planID,
			PlanName:       plan.Name,
			PlanSnapshot:   models.PlanOrderSnapshot(plan),
			AmountCents:    plan.PriceCents,
			PaymentMethod:  models.PaymentMethodBalance,
			PaymentChannel: models.PaymentMethodBalance,
			Status:         models.OrderPending,
			ExpiresAt:      &exp,
		}
		return tx.CreateOrder(ctx, order)
	})
	if err != nil {
		return order, err
	}
	if zeroAutoPaid {
		return s.PayWithBalance(userID, planID)
	}
	return order, nil
}

// GetOrder 获取用户指定订单（含惰性超时关单）。
func (s *OrderService) GetOrder(userID uint64, orderNo string) (*models.Order, error) {
	ctx := context.Background()
	o, err := s.store.GetOrderByNo(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	if o == nil || o.UserID != userID {
		return nil, ErrOrderNotFound
	}
	now := time.Now()
	if o.Status == models.OrderPending && o.ExpiresAt != nil && !now.Before(*o.ExpiresAt) {
		ok, err := s.store.CancelOrder(ctx, o.ID, "timeout", now)
		if err == nil && ok {
			o.Status = models.OrderCancelled
			o.CancelReason = "timeout"
			o.CancelledAt = &now
		}
	}
	return o, nil
}

// PayOrderWithBalance 使用账户余额支付指定待支付订单（按订单快照金额结算）。
func (s *OrderService) PayOrderWithBalance(userID uint64, orderNo string) (*models.Order, error) {
	ctx := context.Background()
	var order *models.Order
	paid := false

	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return ErrUserNotFound
		}
		o, err := tx.GetOrderByNo(ctx, orderNo)
		if err != nil {
			return err
		}
		if o == nil || o.UserID != userID {
			return ErrOrderNotFound
		}
		if o.OrderType == models.OrderTypeRecharge {
			return ErrUnsupportedOrderPay
		}
		order = o

		if o.Status == models.OrderPaid {
			return nil
		}
		if o.Status != models.OrderPending {
			return ErrOrderNotPending
		}
		now := time.Now()
		if o.ExpiresAt != nil && !now.Before(*o.ExpiresAt) {
			_, _ = tx.CancelOrder(ctx, o.ID, "timeout", now)
			return ErrOrderExpired
		}

		if user.BalanceCents < o.AmountCents {
			return ErrInsufficientBalance
		}

		plan, err := resolveOrderPlan(ctx, tx, o)
		if err != nil {
			return err
		}

		// 实时库存复核（读当前套餐行的 CapacityLimit，而非历史订单快照）：
		// 有效持有者续费不拦；非持有者排除本人预占后校验是否已满。
		isActiveHolder := user.PlanID > 0 && user.PlanID == o.PlanID && (user.ExpireAt == nil || now.Before(*user.ExpireAt))
		if !isActiveHolder && o.PlanID > 0 {
			if livePlan, lpErr := tx.GetPlan(ctx, o.PlanID); lpErr == nil && livePlan.CapacityLimit > 0 {
				occ, occErr := tx.GetPlanOccupancy(ctx, o.PlanID, now, userID)
				if occErr != nil {
					return occErr
				}
				if occ.SoldOut(livePlan.CapacityLimit) {
					return ErrPlanSoldOut
				}
			}
		}

		newBalance := user.BalanceCents - o.AmountCents
		if err := tx.UpdateBalance(ctx, userID, newBalance); err != nil {
			return err
		}

		ok, err := tx.MarkOrderPaid(ctx, o.ID, models.PaymentMethodBalance, "", now)
		if err != nil {
			return err
		}
		if !ok {
			return ErrOrderNotPending
		}

		o.Status = models.OrderPaid
		o.PaymentMethod = models.PaymentMethodBalance
		o.PaidAt = &now

		entry := models.BalanceLog{
			UserID:       userID,
			AmountCents:  -o.AmountCents,
			BalanceAfter: newBalance,
			Type:         models.BalanceLogOrderPayment,
			RelatedID:    o.ID,
			Remark:       "余额支付订单 #" + o.OrderNo + " (" + o.PlanName + ")",
			CreatedAt:    now,
		}
		if err := tx.CreateBalanceLog(ctx, &entry); err != nil {
			return err
		}

		newExpire := now.AddDate(0, 0, plan.DurationDays)
		if err := tx.UpdateSubscription(ctx, userID, plan, newExpire, now); err != nil {
			return err
		}

		paid = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if paid && s.Events != nil {
		ev := contracts.OrderPaidEvent{
			OrderID: order.ID,
			OrderNo: order.OrderNo,
			UserID:  userID,
			PlanID:  order.PlanID,
			PaidAt:  *order.PaidAt,
		}
		if err := s.Events.Publish(context.Background(), ev); err != nil {
			log.Printf("billing: 订单 #%s 支付事件发布失败（订单已生效）: %v", order.OrderNo, err)
		}
	}
	return order, nil
}

// resolveOrderPlan 按订单锁定的 PlanSnapshot 解析履约套餐（快照为空的历史旧单平滑回退 GetPlan）。
func resolveOrderPlan(ctx context.Context, tx contracts.BillingStore, o *models.Order) (*models.Plan, error) {
	if strings.TrimSpace(o.PlanSnapshot) != "" {
		plan, err := models.ParsePlanOrderSnapshot(o.PlanSnapshot)
		if err != nil {
			return nil, ErrInvalidPlanSnapshot
		}
		if o.PlanID > 0 && plan.ID != o.PlanID {
			return nil, ErrInvalidPlanSnapshot
		}
		if plan.Name == "" {
			plan.Name = o.PlanName
		}
		return plan, nil
	}
	plan, err := tx.GetPlan(ctx, o.PlanID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPlanNotFound
		}
		return nil, err
	}
	return plan, nil
}

// CancelOrder 用户手动取消待支付订单。
func (s *OrderService) CancelOrder(userID uint64, orderNo string) (*models.Order, error) {
	ctx := context.Background()
	o, err := s.store.GetOrderByNo(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	if o == nil || o.UserID != userID {
		return nil, ErrOrderNotFound
	}
	if o.Status != models.OrderPending {
		return nil, ErrOrderNotPending
	}
	now := time.Now()
	ok, err := s.store.CancelOrder(ctx, o.ID, "user_cancel", now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrOrderNotPending
	}
	o.Status = models.OrderCancelled
	o.CancelReason = "user_cancel"
	o.CancelledAt = &now
	return o, nil
}

// AdminCancelOrder 管理员手动取消待支付订单（不可被迟到回调自动复活）。
func (s *OrderService) AdminCancelOrder(orderNo string) (*models.Order, error) {
	ctx := context.Background()
	o, err := s.store.GetOrderByNo(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, ErrOrderNotFound
	}
	if o.Status != models.OrderPending {
		return nil, ErrOrderNotPending
	}
	now := time.Now()
	ok, err := s.store.CancelOrder(ctx, o.ID, "admin_cancel", now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrOrderNotPending
	}
	o.Status = models.OrderCancelled
	o.CancelReason = "admin_cancel"
	o.CancelledAt = &now
	return o, nil
}

// ExpirePendingOrders 批量关闭已超时的待支付订单。
func (s *OrderService) ExpirePendingOrders() (int64, error) {
	return s.store.ExpirePendingOrders(context.Background(), time.Now())
}

const orderExpireSweepInterval = time.Minute

// StartExpireCron 启动待支付订单超时关单定时任务（每分钟一次）。
func (s *OrderService) StartExpireCron(ctx context.Context) {
	if s == nil {
		return
	}
	sweep := func() {
		n, err := s.ExpirePendingOrders()
		if err != nil {
			log.Printf("billing: 关闭超时待支付订单失败: %v", err)
			return
		}
		if n > 0 {
			log.Printf("billing: 已自动关闭 %d 笔超时待支付订单", n)
		}
	}
	sweep()
	ticker := time.NewTicker(orderExpireSweepInterval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// CreateRechargeOrder 创建待支付充值订单（按 recharge 类型独立互斥）。
func (s *OrderService) CreateRechargeOrder(userID uint64, channel string, amountCents int64, replacePending bool) (*models.Order, error) {
	if amountCents <= 0 {
		return nil, ErrInvalidRechargeAmount
	}
	provider, ok := s.Payments.Get(channel)
	if !ok {
		return nil, ErrUnsupportedChannel
	}
	info := provider.Info()
	if !provider.Enabled() || !info.SupportsRecharge {
		return nil, ErrChannelDisabled
	}
	if !info.RequiresAmount {
		return nil, ErrUnsupportedChannel
	}
	if info.MinAmountCents > 0 && amountCents < info.MinAmountCents {
		return nil, ErrInvalidRechargeAmount
	}
	if info.MaxAmountCents > 0 && amountCents > info.MaxAmountCents {
		return nil, ErrInvalidRechargeAmount
	}

	ctx := context.Background()
	var order *models.Order
	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		if _, err := tx.LockUser(ctx, userID); err != nil {
			return ErrUserNotFound
		}
		now := time.Now()
		pending, err := tx.FindPendingOrderByUserAndType(ctx, userID, models.OrderTypeRecharge)
		if err != nil {
			return err
		}
		if pending != nil {
			if pending.ExpiresAt != nil && !now.Before(*pending.ExpiresAt) {
				_, _ = tx.CancelOrder(ctx, pending.ID, "timeout", now)
			} else if !replacePending {
				order = pending
				return ErrPendingOrderExists
			} else {
				_, _ = tx.CancelOrder(ctx, pending.ID, "replaced", now)
			}
		}

		exp := now.Add(OrderPendingTTL)
		orderNo := now.Format("20060102150405") + util.RandomID(4)
		order = &models.Order{
			OrderNo:        orderNo,
			OrderType:      models.OrderTypeRecharge,
			UserID:         userID,
			PlanID:         0,
			PlanName:       "账户充值",
			AmountCents:    amountCents,
			PaymentMethod:  channel,
			PaymentChannel: channel,
			Status:         models.OrderPending,
			ExpiresAt:      &exp,
		}
		return tx.CreateOrder(ctx, order)
	})
	if err != nil {
		return order, err
	}
	return order, nil
}

// UpdateOrderPaymentInfo 更新订单的支付渠道与异步支付载体（pay_url / qr_code 等）。
func (s *OrderService) UpdateOrderPaymentInfo(orderID uint64, method, channel, tradeNo, payPayload string) error {
	return s.store.UpdateOrderPaymentInfo(context.Background(), orderID, method, channel, tradeNo, payPayload)
}

// CompleteRechargeOrder 结算待支付充值订单（幂等：已支付直接返回 settledNow=false；支持回调或主动查单触发）。
// paidAmountCents 为外部实际支付金额（分），必须严格大于 0 且等于订单金额，否则拒绝入账；
// 对因 timeout 超时自动关闭后才到达的合法回调（渠道匹配且金额一致），允许原子补账复活为 paid。
func (s *OrderService) CompleteRechargeOrder(orderNo, channel, tradeNo string, paidAmountCents int64) (*models.Order, bool, error) {
	ctx := context.Background()
	var order *models.Order
	settledNow := false
	revived := false

	err := s.store.Transaction(ctx, func(tx contracts.BillingStore) error {
		o, err := tx.GetOrderByNo(ctx, orderNo)
		if err != nil {
			return err
		}
		if o == nil || o.OrderType != models.OrderTypeRecharge {
			return ErrOrderNotFound
		}
		order = o
		if o.PaymentChannel != "" && channel != "" && o.PaymentChannel != channel {
			return ErrChannelMismatch
		}
		if paidAmountCents <= 0 || paidAmountCents != o.AmountCents {
			return ErrAmountMismatch
		}
		if o.Status == models.OrderPaid {
			return nil
		}

		switch {
		case o.Status == models.OrderPending:
		case o.Status == models.OrderCancelled && o.CancelReason == "timeout":
			revived = true
		default:
			return ErrOrderNotPending
		}

		user, err := tx.LockUser(ctx, o.UserID)
		if err != nil {
			return ErrUserNotFound
		}
		now := time.Now()
		method := channel
		if method == "" {
			method = o.PaymentMethod
		}
		var ok bool
		if revived {
			ok, err = tx.ReviveAndMarkOrderPaid(ctx, o.ID, method, tradeNo, now)
		} else {
			ok, err = tx.MarkOrderPaid(ctx, o.ID, method, tradeNo, now)
		}
		if err != nil {
			return err
		}
		if !ok {
			return ErrOrderNotPending
		}

		newBalance := user.BalanceCents + o.AmountCents
		if err := tx.UpdateBalance(ctx, o.UserID, newBalance); err != nil {
			return err
		}

		o.Status = models.OrderPaid
		o.PaymentMethod = method
		if tradeNo != "" {
			o.TradeNo = tradeNo
		}
		o.PaidAt = &now
		if revived {
			o.CancelReason = ""
			o.CancelledAt = nil
		}

		remark := "在线充值订单 #" + o.OrderNo
		if revived {
			remark += "（超时回调补账）"
		}
		entry := models.BalanceLog{
			UserID:       o.UserID,
			AmountCents:  o.AmountCents,
			BalanceAfter: newBalance,
			Type:         "recharge_" + method,
			RelatedID:    o.ID,
			Remark:       remark,
			CreatedAt:    now,
		}
		if err := tx.CreateBalanceLog(ctx, &entry); err != nil {
			return err
		}
		settledNow = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if settledNow && revived {
		log.Printf("billing: 超时充值订单 #%s 收到合法回调，已补账复活（channel=%s trade=%s）", order.OrderNo, order.PaymentMethod, order.TradeNo)
	}
	return order, settledNow, nil
}
