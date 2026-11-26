package billing

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/models"
)

// 下单即固化套餐快照（并入 v4，2026-10-25）：套餐之后被归档或改名，旧订单仍能读出
// 当时购买的套餐名与配置，不依赖实时 JOIN plans。
func TestPayWithBalanceSnapshotsPlanOnOrder(t *testing.T) {
	db := orderTestDB(t)
	svc := NewOrderService(gormstore.NewBillingStore(db))

	plan := models.Plan{
		Name: "快照套餐", PriceCents: 1200, TrafficGB: 200, DurationDays: 30,
		PermissionGroupID: 7, Purchasable: true, Renewable: true,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}
	user := models.User{
		Email: "snap@test.local", UUID: "uuid-snap",
		SubscribeToken: "tok-snap", BalanceCents: 1_000_000,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	if _, err := svc.PayWithBalance(user.ID, plan.ID); err != nil {
		t.Fatalf("pay: %v", err)
	}

	var order models.Order
	if err := db.Where("user_id = ?", user.ID).First(&order).Error; err != nil {
		t.Fatalf("load order: %v", err)
	}
	if order.PlanName != "快照套餐" {
		t.Fatalf("order.plan_name = %q, want 快照套餐", order.PlanName)
	}
	if !strings.Contains(order.PlanSnapshot, `"traffic_gb":200`) ||
		!strings.Contains(order.PlanSnapshot, `"duration_days":30`) {
		t.Fatalf("plan_snapshot 不完整: %s", order.PlanSnapshot)
	}
	var snap struct {
		Name              string `json:"name"`
		PriceCents        int64  `json:"price_cents"`
		PermissionGroupID uint64 `json:"permission_group_id"`
	}
	if err := json.Unmarshal([]byte(order.PlanSnapshot), &snap); err != nil {
		t.Fatalf("snapshot json: %v", err)
	}
	if snap.Name != "快照套餐" || snap.PriceCents != 1200 || snap.PermissionGroupID != 7 {
		t.Fatalf("snapshot = %+v", snap)
	}

	// 归档套餐后订单字段仍然自持可读（不依赖 plans 行是否可见）。
	if err := db.Delete(&plan).Error; err != nil {
		t.Fatalf("archive plan: %v", err)
	}
	var after models.Order
	if err := db.First(&after, order.ID).Error; err != nil {
		t.Fatalf("load order after archive: %v", err)
	}
	if after.PlanName != "快照套餐" || after.PlanSnapshot != order.PlanSnapshot {
		t.Fatalf("归档后订单快照被改写: name=%q snapshot=%q", after.PlanName, after.PlanSnapshot)
	}
}

// TestPayOrderWithBalanceUsesPlanSnapshotAfterPlanModified 验证待支付订单在套餐改配后，
// PayOrderWithBalance 仍严格按订单创建时锁定的 PlanSnapshot 发放流量、天数与权限组。
func TestPayOrderWithBalanceUsesPlanSnapshotAfterPlanModified(t *testing.T) {
	db := orderTestDB(t)
	svc := NewOrderService(gormstore.NewBillingStore(db))

	plan := models.Plan{
		Name: "原版套餐", PriceCents: 1500, TrafficGB: 200, DurationDays: 30,
		PermissionGroupID: 7, Purchasable: true, Renewable: true,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}
	user := models.User{
		Email: "snap-mod@test.local", UUID: "uuid-snap-mod",
		SubscribeToken: "tok-snap-mod", BalanceCents: 5000, PermissionGroupID: 99,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	order, err := svc.CreateOrder(user.ID, plan.ID, false)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	// 下单后管理员修改实时套餐的价格、流量、天数与权限组
	if err := db.Model(&models.Plan{}).Where("id = ?", plan.ID).Updates(map[string]any{
		"name":                "改配后套餐",
		"price_cents":         9999,
		"traffic_gb":          10,
		"duration_days":       7,
		"permission_group_id": 88,
	}).Error; err != nil {
		t.Fatalf("update plan: %v", err)
	}

	paid, err := svc.PayOrderWithBalance(user.ID, order.OrderNo)
	if err != nil {
		t.Fatalf("PayOrderWithBalance failed: %v", err)
	}
	if paid.Status != models.OrderPaid {
		t.Fatalf("order status = %q, want paid", paid.Status)
	}

	var gotUser models.User
	if err := db.First(&gotUser, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if gotUser.BalanceCents != 3500 {
		t.Fatalf("balance = %d, want 3500 (locked order amount 1500)", gotUser.BalanceCents)
	}
	wantTraffic := int64(200) * 1024 * 1024 * 1024
	if gotUser.PlanID != plan.ID || gotUser.PlanTrafficBytes != wantTraffic || gotUser.PlanGroupID != 7 {
		t.Fatalf("subscription mismatch: plan_id=%d traffic=%d group=%d, want plan_id=%d traffic=%d group=7",
			gotUser.PlanID, gotUser.PlanTrafficBytes, gotUser.PlanGroupID, plan.ID, wantTraffic)
	}
	if gotUser.PermissionGroupID != 0 || gotUser.EffectiveGroupID() != 7 {
		t.Fatalf("effective group = %d (custom=%d), want 7 (custom=0)", gotUser.EffectiveGroupID(), gotUser.PermissionGroupID)
	}
	if gotUser.ExpireAt == nil {
		t.Fatal("expire_at should not be nil")
	}
	wantExpire := time.Now().AddDate(0, 0, 30)
	if d := gotUser.ExpireAt.Sub(wantExpire); d > 5*time.Second || d < -5*time.Second {
		t.Fatalf("expire_at = %v, want ≈ %v (30 days from snapshot, not 7 days)", gotUser.ExpireAt, wantExpire)
	}
}

// TestPayOrderWithBalanceSucceedsWhenPlanDisabledOrSoftDeleted 验证待支付订单在套餐停售/停续或软删除后，
// 未过期订单仍可严格按 PlanSnapshot 履约成功。
func TestPayOrderWithBalanceSucceedsWhenPlanDisabledOrSoftDeleted(t *testing.T) {
	t.Run("disabled_purchasable_and_renewable", func(t *testing.T) {
		db := orderTestDB(t)
		svc := NewOrderService(gormstore.NewBillingStore(db))

		plan := models.Plan{
			Name: "停售套餐", PriceCents: 1200, TrafficGB: 150, DurationDays: 45,
			PermissionGroupID: 5, Purchasable: true, Renewable: true,
		}
		if err := db.Create(&plan).Error; err != nil {
			t.Fatalf("create plan: %v", err)
		}
		user := models.User{
			Email: "snap-off@test.local", UUID: "uuid-snap-off",
			SubscribeToken: "tok-snap-off", BalanceCents: 2000,
		}
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
		order, err := svc.CreateOrder(user.ID, plan.ID, false)
		if err != nil {
			t.Fatalf("create order: %v", err)
		}

		if err := db.Model(&models.Plan{}).Where("id = ?", plan.ID).Updates(map[string]any{
			"purchasable": false,
			"renewable":   false,
		}).Error; err != nil {
			t.Fatalf("disable plan: %v", err)
		}

		if _, err := svc.PayOrderWithBalance(user.ID, order.OrderNo); err != nil {
			t.Fatalf("PayOrderWithBalance should succeed when plan disabled: %v", err)
		}
		var got models.User
		if err := db.First(&got, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.PlanTrafficBytes != 150*1024*1024*1024 || got.PlanGroupID != 5 {
			t.Fatalf("snapshot entitlements not applied: traffic=%d group=%d", got.PlanTrafficBytes, got.PlanGroupID)
		}
	})

	t.Run("soft_deleted_plan", func(t *testing.T) {
		db := orderTestDB(t)
		svc := NewOrderService(gormstore.NewBillingStore(db))

		plan := models.Plan{
			Name: "待归档套餐", PriceCents: 2000, TrafficGB: 300, DurationDays: 60,
			PermissionGroupID: 9, Purchasable: true, Renewable: true,
		}
		if err := db.Create(&plan).Error; err != nil {
			t.Fatalf("create plan: %v", err)
		}
		user := models.User{
			Email: "snap-del@test.local", UUID: "uuid-snap-del",
			SubscribeToken: "tok-snap-del", BalanceCents: 3000,
		}
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
		order, err := svc.CreateOrder(user.ID, plan.ID, false)
		if err != nil {
			t.Fatalf("create order: %v", err)
		}

		if err := db.Delete(&plan).Error; err != nil {
			t.Fatalf("soft delete plan: %v", err)
		}

		if _, err := svc.PayOrderWithBalance(user.ID, order.OrderNo); err != nil {
			t.Fatalf("PayOrderWithBalance should succeed after plan soft-deleted: %v", err)
		}
		var got models.User
		if err := db.First(&got, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.PlanID != plan.ID || got.PlanTrafficBytes != 300*1024*1024*1024 || got.PlanGroupID != 9 {
			t.Fatalf("snapshot entitlements not applied after soft-delete: plan=%d traffic=%d group=%d",
				got.PlanID, got.PlanTrafficBytes, got.PlanGroupID)
		}
		wantExpire := time.Now().AddDate(0, 0, 60)
		if got.ExpireAt == nil || got.ExpireAt.Sub(wantExpire) > 5*time.Second || got.ExpireAt.Sub(wantExpire) < -5*time.Second {
			t.Fatalf("expire_at = %v, want ≈ %v", got.ExpireAt, wantExpire)
		}
	})
}

// TestPayOrderWithBalanceLegacyFallbackAndInvalidSnapshot 验证历史空快照旧单回退 GetPlan，
// 以及损坏或缺少必要字段的快照拒绝履约且不扣款。
func TestPayOrderWithBalanceLegacyFallbackAndInvalidSnapshot(t *testing.T) {
	t.Run("legacy_empty_snapshot_falls_back_to_get_plan", func(t *testing.T) {
		db := orderTestDB(t)
		svc := NewOrderService(gormstore.NewBillingStore(db))

		plan := models.Plan{
			Name: "旧单套餐", PriceCents: 1000, TrafficGB: 50, DurationDays: 15,
			PermissionGroupID: 3, Purchasable: true, Renewable: true,
		}
		if err := db.Create(&plan).Error; err != nil {
			t.Fatal(err)
		}
		user := models.User{
			Email: "legacy@test.local", UUID: "uuid-legacy-order",
			SubscribeToken: "tok-legacy-order", BalanceCents: 2000,
		}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		exp := time.Now().Add(30 * time.Minute)
		legacyOrder := models.Order{
			OrderNo: "LEGACY-EMPTY-SNAP-1", OrderType: models.OrderTypePlan,
			UserID: user.ID, PlanID: plan.ID, PlanName: plan.Name, PlanSnapshot: "",
			AmountCents: 1000, PaymentMethod: models.PaymentMethodBalance,
			Status: models.OrderPending, ExpiresAt: &exp,
		}
		if err := db.Create(&legacyOrder).Error; err != nil {
			t.Fatal(err)
		}

		if _, err := svc.PayOrderWithBalance(user.ID, legacyOrder.OrderNo); err != nil {
			t.Fatalf("legacy order fallback failed: %v", err)
		}
		var got models.User
		if err := db.First(&got, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.PlanTrafficBytes != 50*1024*1024*1024 || got.PlanGroupID != 3 {
			t.Fatalf("legacy fallback entitlements mismatch: traffic=%d group=%d", got.PlanTrafficBytes, got.PlanGroupID)
		}
	})

	t.Run("invalid_snapshot_rejected_without_charging", func(t *testing.T) {
		db := orderTestDB(t)
		svc := NewOrderService(gormstore.NewBillingStore(db))

		user := models.User{
			Email: "badsnap@test.local", UUID: "uuid-bad-snap",
			SubscribeToken: "tok-bad-snap", BalanceCents: 2000,
		}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		exp := time.Now().Add(30 * time.Minute)
		badOrder := models.Order{
			OrderNo: "BAD-SNAP-1", OrderType: models.OrderTypePlan,
			UserID: user.ID, PlanID: 1, PlanName: "坏快照",
			PlanSnapshot: `{"id":1,"name":"坏快照","price_cents":1000,"traffic_gb":100,"duration_days":0}`,
			AmountCents:  1000, PaymentMethod: models.PaymentMethodBalance,
			Status: models.OrderPending, ExpiresAt: &exp,
		}
		if err := db.Create(&badOrder).Error; err != nil {
			t.Fatal(err)
		}

		_, err := svc.PayOrderWithBalance(user.ID, badOrder.OrderNo)
		if !errors.Is(err, ErrInvalidPlanSnapshot) {
			t.Fatalf("err = %v, want ErrInvalidPlanSnapshot", err)
		}
		var got models.User
		if err := db.First(&got, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.BalanceCents != 2000 {
			t.Fatalf("balance changed on invalid snapshot: %d", got.BalanceCents)
		}
	})
}
