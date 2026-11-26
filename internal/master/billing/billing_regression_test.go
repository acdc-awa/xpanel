package billing

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/models"
)

func setupBillingRegressionDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:mem_reg_%s_%d?mode=memory&cache=shared", t.Name(), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, models.AutoMigrate(db))
	return db
}

// TestOrderListOrderingAndPagination 验证两段式流程下的订单排序与服务端分页：
// 先建待支付套餐单 → 卡密充值产新单 → 余额结清旧套餐单，列表应按 COALESCE(paid_at, created_at) DESC 排列
// （成交的扣款单在前、充值单在后），且超时取消的旧单留在原下单位置不上浮。
func TestOrderListOrderingAndPagination(t *testing.T) {
	db := setupBillingRegressionDB(t)
	store := gormstore.NewBillingStore(db)
	orderSvc := NewOrderService(store)
	gcSvc := NewGiftCardService(store)

	user := models.User{Email: "sort@x.com", UUID: "uuid-sort", SubscribeToken: "tok-sort", Status: models.StatusActive}
	require.NoError(t, db.Create(&user).Error)
	plan := models.Plan{Name: "排序套餐", PriceCents: 2000, TrafficGB: 50, DurationDays: 30, Purchasable: true, Renewable: true}
	require.NoError(t, db.Create(&plan).Error)

	base := time.Now().UTC().Add(-2 * time.Hour)
	cancelAt := base.Add(90 * time.Minute)
	cancelledOrder := models.Order{
		OrderNo:      "ORD-TIMEOUT-OLD",
		OrderType:    models.OrderTypePlan,
		UserID:       user.ID,
		PlanID:       plan.ID,
		PlanName:     plan.Name,
		AmountCents:  2000,
		Status:       models.OrderCancelled,
		CancelReason: "timeout",
		CreatedAt:    base,
		CancelledAt:  &cancelAt,
	}
	require.NoError(t, db.Create(&cancelledOrder).Error)

	// 1. 用户先点下单建出套餐单（pending）
	planOrder, err := orderSvc.CreateOrder(user.ID, plan.ID, false)
	require.NoError(t, err)
	t1 := base.Add(30 * time.Minute).UTC()
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", planOrder.ID).Update("created_at", t1).Error)

	// 2. 再去用卡密充值（创建编号更大的充值单）
	cards, err := gcSvc.BatchGenerate(1, 1, "sort-card", 3000, nil)
	require.NoError(t, err)
	_, rechargeOrder, _, err := gcSvc.RedeemWithOrder(user.ID, cards[0].Code)
	require.NoError(t, err)
	t2 := base.Add(40 * time.Minute).UTC()
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", rechargeOrder.ID).
		Updates(map[string]any{"created_at": t2, "paid_at": t2}).Error)

	// 3. 回收银台用余额支付前面建好的套餐单（paid_at 晚于充值单）
	_, err = orderSvc.PayOrderWithBalance(user.ID, planOrder.OrderNo)
	require.NoError(t, err)
	t3 := base.Add(50 * time.Minute).UTC()
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", planOrder.ID).Update("paid_at", t3).Error)

	items, total, err := orderSvc.ListByUserPaged(user.ID, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, items, 2)
	assert.Equal(t, planOrder.OrderNo, items[0].OrderNo, "后支付的套餐单应排在最上方")
	assert.Equal(t, rechargeOrder.OrderNo, items[1].OrderNo, "先入账的卡密充值单应紧随其后")

	page2, total2, err := orderSvc.ListByUserPaged(user.ID, 2, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total2)
	require.Len(t, page2, 1)
	assert.Equal(t, cancelledOrder.OrderNo, page2[0].OrderNo, "超时取消单应按 created_at 留在末尾不上浮")
}

// TestCompleteRechargeOrderChannelMismatchReviveAndIdempotent 验证在线充值结算的渠道校验、
// timeout 超时单收到合法回调后的原子补账复活、手动取消拒绝，以及重复回调的幂等返回值。
func TestCompleteRechargeOrderChannelMismatchReviveAndIdempotent(t *testing.T) {
	db := setupBillingRegressionDB(t)
	store := gormstore.NewBillingStore(db)
	orderSvc := NewOrderService(store)
	orderSvc.Payments.Register(&mockOnlineProvider{id: "alipay"})
	orderSvc.Payments.Register(&mockOnlineProvider{id: "wechat"})

	user := models.User{Email: "revive@x.com", UUID: "uuid-revive", SubscribeToken: "tok-revive", Status: models.StatusActive}
	require.NoError(t, db.Create(&user).Error)

	// 1. 创建充值单并模拟已过期 → 定时关单为 timeout
	ord, err := orderSvc.CreateRechargeOrder(user.ID, "alipay", 5000, false)
	require.NoError(t, err)
	pastExp := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", ord.ID).Update("expires_at", pastExp).Error)

	closed, err := orderSvc.ExpirePendingOrders()
	require.NoError(t, err)
	assert.Equal(t, int64(1), closed)

	// 2. 渠道不匹配回调 → ErrChannelMismatch，不入账
	_, _, err = orderSvc.CompleteRechargeOrder(ord.OrderNo, "wechat", "WX-1", 5000)
	assert.ErrorIs(t, err, ErrChannelMismatch)

	// 3. 渠道与金额均合法的 timeout 迟到回调 → 原子补账复活为 paid，清零 cancel 标记，余额与流水准确
	settled, settledNow, err := orderSvc.CompleteRechargeOrder(ord.OrderNo, "alipay", "ALI-1", 5000)
	require.NoError(t, err)
	assert.True(t, settledNow)
	assert.Equal(t, models.OrderPaid, settled.Status)
	assert.Empty(t, settled.CancelReason)
	assert.Nil(t, settled.CancelledAt)
	assert.NotNil(t, settled.PaidAt)

	var refreshedUser models.User
	require.NoError(t, db.First(&refreshedUser, user.ID).Error)
	assert.Equal(t, int64(5000), refreshedUser.BalanceCents)

	var logs []models.BalanceLog
	require.NoError(t, db.Where("user_id = ?", user.ID).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Remark, "超时回调补账")

	// 4. 重复回调 → 幂等返回 settledNow=false，不重复加钱、不写第二条流水
	_, dupNow, err := orderSvc.CompleteRechargeOrder(ord.OrderNo, "alipay", "ALI-1", 5000)
	require.NoError(t, err)
	assert.False(t, dupNow)
	require.NoError(t, db.First(&refreshedUser, user.ID).Error)
	assert.Equal(t, int64(5000), refreshedUser.BalanceCents)

	// 5. 手动取消（user_cancel）的单收到回调仍必须拒绝
	manualOrd, err := orderSvc.CreateRechargeOrder(user.ID, "alipay", 2000, false)
	require.NoError(t, err)
	_, err = orderSvc.CancelOrder(user.ID, manualOrd.OrderNo)
	require.NoError(t, err)
	_, _, err = orderSvc.CompleteRechargeOrder(manualOrd.OrderNo, "alipay", "ALI-2", 2000)
	assert.ErrorIs(t, err, ErrOrderNotPending)
	require.NoError(t, db.First(&refreshedUser, user.ID).Error)
	assert.Equal(t, int64(5000), refreshedUser.BalanceCents)
}

// TestGiftCardDisablePurgeTransactionGuard 验证礼品卡作废/删除与兑换并发时不会产生已兑换卡被作废或物理删除断账。
func TestGiftCardDisablePurgeTransactionGuard(t *testing.T) {
	db := setupBillingRegressionDB(t)
	store := gormstore.NewBillingStore(db)
	gcSvc := NewGiftCardService(store)

	user := models.User{Email: "race@x.com", UUID: "uuid-race", SubscribeToken: "tok-race", Status: models.StatusActive}
	require.NoError(t, db.Create(&user).Error)

	for i := 0; i < 8; i++ {
		cards, err := gcSvc.BatchGenerate(1, 1, fmt.Sprintf("race-%d", i), 1000, nil)
		require.NoError(t, err)
		card := cards[0]

		var wg sync.WaitGroup
		var redeemErr, mutErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _, redeemErr = gcSvc.Redeem(user.ID, card.Code)
			_ = redeemErr
		}()
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				mutErr = gcSvc.Disable(card.ID)
			} else {
				mutErr = gcSvc.Purge(card.ID)
			}
		}(i)
		wg.Wait()

		var got models.GiftCard
		findErr := db.First(&got, card.ID).Error
		if redeemErr == nil {
			// 兑换成功 → 卡必须留在库中且状态为 used，作废/删除操作必须已失败
			require.NoError(t, findErr)
			assert.Equal(t, models.GiftCardUsed, got.Status)
			assert.Error(t, mutErr)
		} else {
			// 兑换失败 → 作废或删除成功
			require.NoError(t, mutErr)
			if i%2 == 0 {
				require.NoError(t, findErr)
				assert.Equal(t, models.GiftCardDisabled, got.Status)
			} else {
				assert.ErrorIs(t, findErr, gorm.ErrRecordNotFound)
			}
		}
	}

	// 核对用户余额与已兑换礼品卡张数严格相等
	var usedCount int64
	require.NoError(t, db.Model(&models.GiftCard{}).Where("status = ?", models.GiftCardUsed).Count(&usedCount).Error)
	var refreshed models.User
	require.NoError(t, db.First(&refreshed, user.ID).Error)
	assert.Equal(t, usedCount*1000, refreshed.BalanceCents)
}

// TestPayWithBalanceAndAutoRenewRegression 验证：
// 1. 30s 幂等窗口按 paid_at 判定（而不是创建后久未支付的 created_at）；
// 2. 余额直付/自动续费成交时自动清理该用户残留的 pending 套餐单；
// 3. RunExhaustOnce 命中幂等窗口不写重复 auto_renew 审计；exhaustCandidates 过滤软删与已到期用户；
// 4. RunExpiryOnce 清理无套餐但挂了手动权限组的到期用户。
func TestPayWithBalanceAndAutoRenewRegression(t *testing.T) {
	db := setupBillingRegressionDB(t)
	store := gormstore.NewBillingStore(db)
	orderSvc := NewOrderService(store)

	bus := contracts.NewEventBus()
	var cleared []uint64
	bus.Subscribe(contracts.EventSubscriptionCleared, func(_ context.Context, ev contracts.DomainEvent) error {
		if e, ok := ev.(contracts.SubscriptionClearedEvent); ok {
			cleared = append(cleared, e.UserIDs...)
		}
		return nil
	})
	orderSvc.Events = bus
	renewSvc := NewAutoRenewService(db, orderSvc)
	ctx := context.Background()

	plan := models.Plan{Name: "主套餐", PriceCents: 1000, TrafficGB: 10, DurationDays: 30, Purchasable: true, Renewable: true, PermissionGroupID: 5}
	require.NoError(t, db.Create(&plan).Error)

	// 1. paid_at 幂等判定 + 清理残留 pending 套餐单
	u1 := models.User{Email: "u1@x.com", UUID: "uuid-u1", SubscribeToken: "tok-u1", BalanceCents: 5000, Status: models.StatusActive}
	require.NoError(t, db.Create(&u1).Error)

	oldCreated := time.Now().UTC().Add(-10 * time.Minute)
	recentPaid := time.Now().UTC().Add(-5 * time.Second)
	exp := time.Now().UTC().Add(20 * time.Minute)
	prePaidOrder := models.Order{
		OrderNo:       "OLD-CREATE-RECENT-PAY",
		OrderType:     models.OrderTypePlan,
		UserID:        u1.ID,
		PlanID:        plan.ID,
		PlanName:      plan.Name,
		AmountCents:   1000,
		PaymentMethod: models.PaymentMethodBalance,
		Status:        models.OrderPaid,
		CreatedAt:     oldCreated,
		PaidAt:        &recentPaid,
	}
	require.NoError(t, db.Create(&prePaidOrder).Error)

	gotIdem, err := orderSvc.PayWithBalance(u1.ID, plan.ID)
	require.NoError(t, err)
	assert.Equal(t, prePaidOrder.ID, gotIdem.ID, "created_at 较早但 paid_at 在 30s 内应命中幂等")

	// 把支付单移出窗口，同时挂一个 pending 套餐单，再直付 → 应扣款并自动关闭该 pending 单
	outOfWin := time.Now().UTC().Add(-2 * time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", prePaidOrder.ID).Update("paid_at", outOfWin).Error)
	stalePending := models.Order{
		OrderNo:   "STALE-PEND-1",
		OrderType: models.OrderTypePlan,
		UserID:    u1.ID,
		PlanID:    plan.ID,
		PlanName:  plan.Name,
		Status:    models.OrderPending,
		ExpiresAt: &exp,
	}
	require.NoError(t, db.Create(&stalePending).Error)

	paidNew, err := orderSvc.PayWithBalance(u1.ID, plan.ID)
	require.NoError(t, err)
	assert.NotEqual(t, prePaidOrder.ID, paidNew.ID)

	var afterPending models.Order
	require.NoError(t, db.First(&afterPending, stalePending.ID).Error)
	assert.Equal(t, models.OrderCancelled, afterPending.Status)
	assert.Equal(t, "replaced", afterPending.CancelReason)

	// 2. RunExhaustOnce：幂等命中不写假审计，且 exhaustCandidates 过滤已到期与已软删用户
	future := time.Now().UTC().Add(5 * 24 * time.Hour)
	past := time.Now().UTC().Add(-time.Hour)
	uExhaustIdem := models.User{
		Email: "idem@x.com", UUID: "uuid-idem", SubscribeToken: "tok-idem",
		BalanceCents: 5000, Status: models.StatusActive, PlanID: plan.ID,
		PlanTrafficBytes: 1024, ExpireAt: &future, AutoRenewExhaust: true, TrafficCycleID: 1,
	}
	uExhaustExpired := models.User{
		Email: "exhexp@x.com", UUID: "uuid-exhexp", SubscribeToken: "tok-exhexp",
		BalanceCents: 5000, Status: models.StatusActive, PlanID: plan.ID,
		PlanTrafficBytes: 1024, ExpireAt: &past, AutoRenewExhaust: true, TrafficCycleID: 1,
	}
	uExhaustDeleted := models.User{
		Email: "exhdel@x.com", UUID: "uuid-exhdel", SubscribeToken: "tok-exhdel",
		BalanceCents: 5000, Status: models.StatusActive, PlanID: plan.ID,
		PlanTrafficBytes: 1024, ExpireAt: &future, AutoRenewExhaust: true, TrafficCycleID: 1,
	}
	for _, u := range []*models.User{&uExhaustIdem, &uExhaustExpired, &uExhaustDeleted} {
		require.NoError(t, db.Create(u).Error)
		mkTrafficLog(t, db, u.ID, 4096)
	}
	require.NoError(t, db.Delete(&uExhaustDeleted).Error)
	// 为 uExhaustIdem 造一笔刚在 30s 内支付过的同套餐订单，触发 RenewWithBalanceEx 幂等命中
	justNow := time.Now().UTC()
	require.NoError(t, db.Create(&models.Order{
		OrderNo:       "EXH-IDEM-1",
		OrderType:     models.OrderTypePlan,
		UserID:        uExhaustIdem.ID,
		PlanID:        plan.ID,
		PlanName:      plan.Name,
		AmountCents:   plan.PriceCents,
		PaymentMethod: models.PaymentMethodBalance,
		Status:        models.OrderPaid,
		PaidAt:        &justNow,
	}).Error)

	// RunExhaustOnce 前 uExhaustExpired & uExhaustDeleted 都不该进候选；uExhaustIdem 幂等也不记审计
	renewSvc.RunExhaustOnce(ctx)
	assert.Zero(t, auditCount(t, db, "auto_renew"), "幂等命中与被过滤用户都不应产生 auto_renew 审计")

	// 3. RunExpiryOnce：无套餐但挂了手动权限组且已到期 → 清理权限组且不扣款
	uManual := models.User{
		Email: "manual@x.com", UUID: "uuid-manual", SubscribeToken: "tok-manual",
		BalanceCents: 5000, Status: models.StatusActive, PlanID: 0,
		PermissionGroupID: 9, ExpireAt: &past, AutoRenewExpire: true, TrafficCycleID: 1,
	}
	require.NoError(t, db.Create(&uManual).Error)

	renewSvc.RunExpiryOnce(ctx)
	var afterManual models.User
	require.NoError(t, db.First(&afterManual, uManual.ID).Error)
	assert.Equal(t, uint64(0), afterManual.PermissionGroupID)
	assert.Equal(t, int64(5000), afterManual.BalanceCents)
	assert.Equal(t, uint64(2), afterManual.TrafficCycleID)
	assert.Contains(t, cleared, uManual.ID)
}
