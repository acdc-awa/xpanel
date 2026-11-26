package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/api"
	"github.com/acdc-awa/xpanel/internal/master/billing"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/models"
)

func setupFullBillingAPITest(t *testing.T, online *stubOnlineProvider) (*gorm.DB, *api.Deps) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:mem_api_reg_%s_%d?mode=memory&cache=shared", t.Name(), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, models.AutoMigrate(db))
	require.NoError(t, db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error)

	store := gormstore.NewBillingStore(db)
	orderSvc := billing.NewOrderService(store)
	giftCardSvc := billing.NewGiftCardService(store)
	billing.RegisterBuiltinPaymentProviders(orderSvc.Payments, orderSvc, giftCardSvc)
	if online != nil {
		orderSvc.Payments.Register(online)
	}

	deps := &api.Deps{
		DB:       db,
		Audit:    &services.AuditService{DB: db},
		Order:    orderSvc,
		GiftCard: giftCardSvc,
		Payments: orderSvc.Payments,
	}
	return db, deps
}

// TestPayUserOrderOnlineDoubleClickReusesPayload 回归：在线充值单并发双击仅调用一次 provider.Initiate，后续直接复用缓存载体。
func TestPayUserOrderOnlineDoubleClickReusesPayload(t *testing.T) {
	online := &stubOnlineProvider{id: "stubpay"}
	db, deps := setupFullBillingAPITest(t, online)
	user := models.User{Email: "dbl@x.com", UUID: "uuid-dbl", SubscribeToken: "tok-dbl", Status: models.StatusActive}
	require.NoError(t, db.Create(&user).Error)

	ord, err := deps.Order.CreateRechargeOrder(user.ID, "stubpay", 5000, false)
	require.NoError(t, err)

	var wg sync.WaitGroup
	codes := make([]int, 2)
	urls := make([]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			w := callUserJSON(deps.PayUserOrder, user.ID, http.MethodPost, "/user/orders/"+ord.OrderNo+"/pay",
				gin.Params{{Key: "orderNo", Value: ord.OrderNo}}, map[string]any{"method": "stubpay"})
			codes[idx] = w.Code
			var resp struct {
				Data struct {
					PayURL string `json:"pay_url"`
				} `json:"data"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			urls[idx] = resp.Data.PayURL
		}(i)
	}
	wg.Wait()

	assert.Equal(t, http.StatusOK, codes[0])
	assert.Equal(t, http.StatusOK, codes[1])
	assert.Equal(t, 1, online.initiateCalls, "双击应仅发起一次外部网关下单")
	assert.NotEmpty(t, urls[0])
	assert.Equal(t, urls[0], urls[1])
}

// TestPaymentCallbackTimeoutReviveAndAuditOnce 回归：
// 超时单收到合法回调原子补账复活（200）、重复回调仅落 1 条审计日志、渠道不匹配回调返 400。
func TestPaymentCallbackTimeoutReviveAndAuditOnce(t *testing.T) {
	alipay := &stubOnlineProvider{id: "alipay"}
	wechat := &stubOnlineProvider{id: "wechat"}
	db, deps := setupFullBillingAPITest(t, alipay)
	deps.Payments.Register(wechat)

	user := models.User{Email: "cb@x.com", UUID: "uuid-cb", SubscribeToken: "tok-cb", Status: models.StatusActive}
	require.NoError(t, db.Create(&user).Error)

	ord, err := deps.Order.CreateRechargeOrder(user.ID, "alipay", 6600, false)
	require.NoError(t, err)
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", ord.ID).Update("expires_at", past).Error)
	_, err = deps.Order.(*billing.OrderService).ExpirePendingOrders()
	require.NoError(t, err)

	doCB := func(channel string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/payments/callback/"+channel, nil)
		c.Params = gin.Params{{Key: "channel", Value: channel}}
		deps.PaymentCallback(c)
		return w
	}

	// 1. 错误渠道回调 → 400 channel mismatch
	wechat.callbackResult = &contracts.PaymentCallbackResult{
		OrderNo: ord.OrderNo, TradeNo: "WX-BAD", AmountCents: 6600, Paid: true,
	}
	wWrong := doCB("wechat")
	assert.Equal(t, http.StatusBadRequest, wWrong.Code)
	assert.Equal(t, "channel mismatch", wWrong.Body.String())

	// 2. 正确渠道合法迟到回调 → 200 补账复活 + 计 1 条审计；再次重放 → 200 且审计仍只有 1 条
	alipay.callbackResult = &contracts.PaymentCallbackResult{
		OrderNo: ord.OrderNo, TradeNo: "ALI-OK", AmountCents: 6600, Paid: true,
	}
	assert.Equal(t, http.StatusOK, doCB("alipay").Code)
	assert.Equal(t, http.StatusOK, doCB("alipay").Code)

	var u models.User
	require.NoError(t, db.First(&u, user.ID).Error)
	assert.Equal(t, int64(6600), u.BalanceCents)

	var auditCnt int64
	require.NoError(t, db.Model(&models.AuditLog{}).Where("action = ?", "orders.recharge").Count(&auditCnt).Error)
	assert.Equal(t, int64(1), auditCnt, "重复回调只应写入 1 条充值审计日志")
}

// TestAdminCreatePlanAllowsZeroPrice 回归：允许创建 0 元免费套餐，同时继续拦截缺省字段。
func TestAdminCreatePlanAllowsZeroPrice(t *testing.T) {
	db, deps := setupFullBillingAPITest(t, nil)
	r := gin.New()
	r.POST("/admin/plans", deps.AdminCreatePlan)

	// 0 元套餐应创建成功
	wZero := httptest.NewRecorder()
	reqZero := httptest.NewRequest(http.MethodPost, "/admin/plans",
		bytes.NewBufferString(`{"name":"免费体验","price_cents":0,"traffic_gb":10,"duration_days":7}`))
	reqZero.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wZero, reqZero)
	require.Equal(t, http.StatusOK, wZero.Code, wZero.Body.String())

	var p models.Plan
	require.NoError(t, db.Where("name = ?", "免费体验").First(&p).Error)
	assert.Equal(t, int64(0), p.PriceCents)

	// 缺失 price_cents 应继续返回 400
	wMissing := httptest.NewRecorder()
	reqMissing := httptest.NewRequest(http.MethodPost, "/admin/plans",
		bytes.NewBufferString(`{"name":"缺少价格","traffic_gb":10,"duration_days":7}`))
	reqMissing.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wMissing, reqMissing)
	assert.Equal(t, http.StatusBadRequest, wMissing.Code)
}

// TestAdminBatchCreateGiftCardsInvalidExpiresAt 回归：非法或已过期的 expires_at 不得静默回退为永久有效，必须返回 400。
func TestAdminBatchCreateGiftCardsInvalidExpiresAt(t *testing.T) {
	db, deps := setupFullBillingAPITest(t, nil)

	for _, exp := range []string{"not-a-timestamp", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)} {
		w := callUserJSON(deps.AdminBatchCreateGiftCards, 1, http.MethodPost, "/admin/gift-cards", nil, map[string]any{
			"count":            1,
			"name":             "bad-exp",
			"face_value_cents": 1000,
			"expires_at":       exp,
		})
		assert.Equal(t, http.StatusBadRequest, w.Code, "expires_at=%s should fail", exp)
	}

	var cnt int64
	require.NoError(t, db.Model(&models.GiftCard{}).Count(&cnt).Error)
	assert.Zero(t, cnt)
}

// TestAdminOrdersAndGiftCardsKeepSoftDeletedUserEmailAndSort 回归：
// 已软删除用户在订单与卡密列表仍完整保留邮箱且可检索；管理端订单列表按 COALESCE(paid_at, created_at) DESC 排序。
func TestAdminOrdersAndGiftCardsKeepSoftDeletedUserEmailAndSort(t *testing.T) {
	db, deps := setupFullBillingAPITest(t, nil)
	u := models.User{Email: "gone@x.com", UUID: "uuid-gone", SubscribeToken: "tok-gone", Status: models.StatusActive}
	require.NoError(t, db.Create(&u).Error)

	cards, err := deps.GiftCard.BatchGenerate(1, 1, "del-user-card", 3000, nil)
	require.NoError(t, err)

	plan := models.Plan{Name: "月付", PriceCents: 2000, TrafficGB: 20, DurationDays: 30, Purchasable: true}
	require.NoError(t, db.Create(&plan).Error)

	planOrd, err := deps.Order.CreateOrder(u.ID, plan.ID, false)
	require.NoError(t, err)
	t1 := time.Now().UTC().Add(-10 * time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", planOrd.ID).Update("created_at", t1).Error)

	_, recOrd, _, err := deps.GiftCard.RedeemWithOrder(u.ID, cards[0].Code)
	require.NoError(t, err)
	t2 := time.Now().UTC().Add(-5 * time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", recOrd.ID).
		Updates(map[string]any{"created_at": t2, "paid_at": t2}).Error)

	_, err = deps.Order.PayOrderWithBalance(u.ID, planOrd.OrderNo)
	require.NoError(t, err)
	t3 := time.Now().UTC().Add(-1 * time.Minute)
	require.NoError(t, db.Model(&models.Order{}).Where("id = ?", planOrd.ID).Update("paid_at", t3).Error)

	// 软删除用户
	require.NoError(t, db.Delete(&u).Error)

	// 管理端订单列表按邮箱检索仍能命中且按支付时间倒序（planOrd 在前，recOrd 在后）
	wOrd := httptest.NewRecorder()
	cOrd, _ := gin.CreateTestContext(wOrd)
	cOrd.Request = httptest.NewRequest(http.MethodGet, "/admin/orders?keyword=gone@x.com", nil)
	deps.AdminOrders(cOrd)
	require.Equal(t, http.StatusOK, wOrd.Code)

	var ordResp struct {
		Data struct {
			Total int `json:"total"`
			Items []struct {
				OrderNo string `json:"order_no"`
				Email   string `json:"email"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wOrd.Body.Bytes(), &ordResp))
	assert.Equal(t, 2, ordResp.Data.Total)
	require.Len(t, ordResp.Data.Items, 2)
	assert.Equal(t, planOrd.OrderNo, ordResp.Data.Items[0].OrderNo)
	assert.Equal(t, "gone@x.com", ordResp.Data.Items[0].Email)
	assert.Equal(t, recOrd.OrderNo, ordResp.Data.Items[1].OrderNo)
	assert.Equal(t, "gone@x.com", ordResp.Data.Items[1].Email)

	// 管理端卡密列表仍保留软删除兑换人邮箱
	wGC := httptest.NewRecorder()
	cGC, _ := gin.CreateTestContext(wGC)
	cGC.Request = httptest.NewRequest(http.MethodGet, "/admin/gift-cards", nil)
	deps.AdminGiftCards(cGC)
	require.Equal(t, http.StatusOK, wGC.Code)

	var gcResp struct {
		Data struct {
			Items []struct {
				UsedByEmail string `json:"used_by_email"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wGC.Body.Bytes(), &gcResp))
	require.Len(t, gcResp.Data.Items, 1)
	assert.Equal(t, "gone@x.com", gcResp.Data.Items[0].UsedByEmail)
}

// TestAdminDashboardRevenueOrdersAndRecentEmail 回归：
// 1. 营收同时涵盖卡密充值单与在线充值单，不计未支付/已取消；
// 2. 订单数只计 paid 订单；
// 3. RecentOrders 独立回填下单用户邮箱（不依赖卡密表），并正确展示充值单名称。
func TestAdminDashboardRevenueOrdersAndRecentEmail(t *testing.T) {
	online := &stubOnlineProvider{id: "alipay"}
	db, deps := setupFullBillingAPITest(t, online)

	cardUser := models.User{Email: "card@x.com", UUID: "uuid-c", SubscribeToken: "tok-c", Status: models.StatusActive}
	buyerOnly := models.User{Email: "buyer@x.com", UUID: "uuid-b", SubscribeToken: "tok-b", BalanceCents: 8000, Status: models.StatusActive}
	require.NoError(t, db.Create(&cardUser).Error)
	require.NoError(t, db.Create(&buyerOnly).Error)

	plan := models.Plan{Name: "季度套餐", PriceCents: 3000, TrafficGB: 100, DurationDays: 90, Purchasable: true}
	require.NoError(t, db.Create(&plan).Error)

	// 1. 卡密充值（1500 分，paid）
	cards, err := deps.GiftCard.BatchGenerate(1, 1, "卡", 1500, nil)
	require.NoError(t, err)
	_, _, _, err = deps.GiftCard.RedeemWithOrder(cardUser.ID, cards[0].Code)
	require.NoError(t, err)

	// 2. 在线充值（2500 分，paid）
	rcPaid, err := deps.Order.CreateRechargeOrder(buyerOnly.ID, "alipay", 2500, false)
	require.NoError(t, err)
	_, _, err = deps.Order.CompleteRechargeOrder(rcPaid.OrderNo, "alipay", "ALI-DASH", 2500)
	require.NoError(t, err)

	// 3. 待支付与已取消废单（不得计入营收与成交订单数）
	_, err = deps.Order.CreateRechargeOrder(cardUser.ID, "alipay", 9999, false)
	require.NoError(t, err)
	pCancel, err := deps.Order.CreateOrder(cardUser.ID, plan.ID, false)
	require.NoError(t, err)
	_, err = deps.Order.CancelOrder(cardUser.ID, pCancel.OrderNo)
	require.NoError(t, err)

	// 4. 未用过卡密的用户购买套餐（3000 分，paid）
	_, err = deps.Order.PayWithBalance(buyerOnly.ID, plan.ID)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard", nil)
	deps.AdminDashboard(c)
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data api.DashboardData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	s := resp.Data.Summary
	assert.Equal(t, int64(4000), s.TodayRevenueCents, "今日营收应为 1500 卡密 + 2500 在线充值")
	assert.Equal(t, int64(2), s.TodayRechargeCount)
	assert.Equal(t, int64(1), s.TodayUsedCardsCount)
	assert.Equal(t, int64(4000), s.MonthRevenueCents)
	assert.Equal(t, int64(4000), s.TotalRevenueCents)
	assert.Equal(t, int64(3), s.TodayOrders, "今日订单数只计 3 笔已支付单")
	assert.Equal(t, int64(3), s.TotalOrders, "总订单数只计 3 笔已支付单")

	emailByOrderNo := map[string]string{}
	for _, ro := range resp.Data.RecentOrders {
		emailByOrderNo[ro.OrderNo] = ro.Email
		assert.NotEmpty(t, ro.Email, "RecentOrders 不应丢失用户邮箱: %+v", ro)
	}
	assert.Equal(t, "alipay", func() string {
		for _, ro := range resp.Data.RecentOrders {
			if ro.OrderNo == rcPaid.OrderNo {
				return ro.PaymentMethod
			}
		}
		return ""
	}())
	assert.Contains(t, emailByOrderNo[rcPaid.OrderNo], "buyer@x.com")
}

// TestLegacyBillingRoutesRetired 验证下线的两条旧 HTTP 路由均返回 404。
func TestLegacyBillingRoutesRetired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := api.NewWebRouter(&api.Deps{})
	for _, path := range []string{"/api/v1/user/orders/pay-balance", "/api/v1/user/gift-cards/redeem"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusNotFound, w.Code, "route %s should be retired", path)
	}
}
