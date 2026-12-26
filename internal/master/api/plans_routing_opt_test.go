package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/billing"
	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/models"
)

func TestPlanCapacityOccupancyAndGating(t *testing.T) {
	db := orderTestDB(t, "file:mem_plan_capacity?mode=memory&cache=shared")
	now := time.Now()
	future := now.Add(24 * time.Hour)
	past := now.Add(-24 * time.Hour)

	plan := models.Plan{
		Name:          "限量版",
		PriceCents:    1000,
		TrafficGB:     100,
		DurationDays:  30,
		CapacityLimit: 2,
		Purchasable:   true,
		Renewable:     true,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}

	u1 := models.User{Email: "u1@test.com", UUID: "uuid-cap-1", SubscribeToken: "tok-cap-1", PasswordHash: "x", PlanID: plan.ID, ExpireAt: &future, BalanceCents: 5000}
	u2 := models.User{Email: "u2@test.com", UUID: "uuid-cap-2", SubscribeToken: "tok-cap-2", PasswordHash: "x", BalanceCents: 5000}
	u3 := models.User{Email: "u3@test.com", UUID: "uuid-cap-3", SubscribeToken: "tok-cap-3", PasswordHash: "x", BalanceCents: 5000}
	uExpired := models.User{Email: "exp@test.com", UUID: "uuid-cap-4", SubscribeToken: "tok-cap-4", PasswordHash: "x", PlanID: plan.ID, ExpireAt: &past, BalanceCents: 5000}
	for _, u := range []*models.User{&u1, &u2, &u3, &uExpired} {
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}

	// u1（已是活跃持有者）再挂一笔待支付续费单 → 必须去重只算 1 份
	if err := db.Create(&models.Order{
		OrderNo: "ORD-U1-PEND", OrderType: models.OrderTypePlan, UserID: u1.ID,
		PlanID: plan.ID, PlanName: plan.Name, PlanSnapshot: models.PlanOrderSnapshot(&plan),
		AmountCents: plan.PriceCents, Status: models.OrderPending, ExpiresAt: &future,
	}).Error; err != nil {
		t.Fatal(err)
	}
	// 一笔已超时的待支付单 → 不占库存
	if err := db.Create(&models.Order{
		OrderNo: "ORD-TIMEOUT", OrderType: models.OrderTypePlan, UserID: u3.ID,
		PlanID: plan.ID, PlanName: plan.Name, PlanSnapshot: models.PlanOrderSnapshot(&plan),
		AmountCents: plan.PriceCents, Status: models.OrderPending, ExpiresAt: &past,
	}).Error; err != nil {
		t.Fatal(err)
	}

	svc := billing.NewOrderService(gormstore.NewBillingStore(db))

	// 当前占用应为 1（仅 u1；uExpired 已过期、ORD-TIMEOUT 已超时、ORD-U1-PEND 与 u1 去重）
	occMap, err := models.QueryPlanOccupancy(db, []uint64{plan.ID}, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	occ := occMap[plan.ID]
	if occ.ActiveCount != 1 || occ.PendingCount != 0 || occ.UsedCount != 1 {
		t.Fatalf("unexpected initial occupancy: %+v", occ)
	}

	// u2 创建待支付订单占掉最后 1 份名额（总量 2，已占 2）
	o2, err := svc.CreateOrder(u2.ID, plan.ID, false)
	if err != nil {
		t.Fatalf("u2 CreateOrder failed: %v", err)
	}
	occMap, _ = models.QueryPlanOccupancy(db, []uint64{plan.ID}, time.Now(), 0)
	occ = occMap[plan.ID]
	if occ.ActiveCount != 1 || occ.PendingCount != 1 || occ.UsedCount != 2 || !occ.SoldOut(plan.CapacityLimit) {
		t.Fatalf("expected sold out after u2 pending order, got %+v", occ)
	}

	// u3 新购 / 下单均被拦截
	if _, err := svc.CreateOrder(u3.ID, plan.ID, false); !errors.Is(err, billing.ErrPlanSoldOut) {
		t.Fatalf("u3 CreateOrder want ErrPlanSoldOut, got %v", err)
	}
	if _, err := svc.PayWithBalance(u3.ID, plan.ID); !errors.Is(err, billing.ErrPlanSoldOut) {
		t.Fatalf("u3 PayWithBalance want ErrPlanSoldOut, got %v", err)
	}

	// u1 是有效持有者，售罄状态下仍可续费
	if _, err := svc.PayWithBalance(u1.ID, plan.ID); err != nil {
		t.Fatalf("u1 renewal should succeed even when sold out: %v", err)
	}

	// u2 支付自己预占的那笔待支付订单 → 不得因自撞被拦
	if _, err := svc.PayOrderWithBalance(u2.ID, o2.OrderNo); err != nil {
		t.Fatalf("u2 PayOrderWithBalance should succeed without self-blocking: %v", err)
	}
	// 验证 uExpired（已过期未清）也不允许新购绕过库存
	if _, err := svc.PayWithBalance(uExpired.ID, plan.ID); !errors.Is(err, billing.ErrPlanSoldOut) {
		t.Fatalf("uExpired should be blocked when sold out, got %v", err)
	}
}

func TestRoutingRulesReorderAndStaleCheck(t *testing.T) {
	db := orderTestDB(t, "file:mem_routing_reorder?mode=memory&cache=shared")
	srv := models.Server{Name: "s1", Host: "1.1.1.1", NodeID: "node-1", Secret: "sec"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&models.ServerOutbound{ServerID: srv.ID, Tag: "direct", Protocol: "freedom", Enabled: true})
	db.Create(&models.ServerOutbound{ServerID: srv.ID, Tag: "blocked", Protocol: "blackhole", Enabled: true})

	r1 := models.ServerRoutingRule{ServerID: srv.ID, OutboundTag: "direct", Domain: "a.com", Enabled: true, Priority: -100, OwnerInboundID: 99}
	r2 := models.ServerRoutingRule{ServerID: srv.ID, OutboundTag: "blocked", Protocol: "bittorrent", Enabled: true, Priority: 0}
	r3 := models.ServerRoutingRule{ServerID: srv.ID, OutboundTag: "direct", Domain: "b.com", Enabled: true, Priority: 1}
	for _, r := range []*models.ServerRoutingRule{&r1, &r2, &r3} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	d := &Deps{DB: db}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.PUT("/api/v1/admin/servers/:id/routing/order", d.AdminReorderServerRoutingRules)
	router.GET("/api/v1/admin/servers/:id/routing", d.AdminGetServerRoutingRules)

	// 缺行请求必须 400 拒绝
	badBody, _ := json.Marshal(map[string]any{"ids": []uint64{r3.ID, r2.ID}})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/servers/1/routing/order", bytes.NewReader(badBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("stale reorder want 400, got %d body=%s", w.Code, w.Body.String())
	}

	// 允许把普通规则拖到直通规则之前，全量按用户顺序重排
	okBody, _ := json.Marshal(map[string]any{"ids": []uint64{r3.ID, r1.ID, r2.ID}})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/servers/1/routing/order", bytes.NewReader(okBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reorder want 200, got %d body=%s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/servers/1/routing", nil))
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Items []models.ServerRoutingRule `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	got := resp.Data.Items
	if len(got) != 3 || got[0].ID != r3.ID || got[1].ID != r1.ID || got[2].ID != r2.ID {
		t.Fatalf("unexpected order after reorder: %+v", got)
	}
	if got[0].Priority != 0 || got[1].Priority != 1 || got[2].Priority != 2 {
		t.Fatalf("expected dense priorities 0..2, got %d, %d, %d", got[0].Priority, got[1].Priority, got[2].Priority)
	}
}
