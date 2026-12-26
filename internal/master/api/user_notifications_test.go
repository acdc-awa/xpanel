package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/billing"
	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/master/store/gormstore"
	"github.com/acdc-awa/xpanel/internal/models"
)

func listUserNotifications(t *testing.T, d *Deps, userID uint64) ([]userNotificationItem, int) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/notifications", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: userID, Role: models.RoleUser})
	d.UserListNotifications(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Items       []userNotificationItem `json:"items"`
			Total       int                    `json:"total"`
			UnreadCount int                    `json:"unread_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Total != len(resp.Data.Items) {
		t.Fatalf("total=%d != len(items)=%d", resp.Data.Total, len(resp.Data.Items))
	}
	return resp.Data.Items, resp.Data.UnreadCount
}

func markUserNotificationRead(t *testing.T, d *Deps, userID uint64, key string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/user/notifications/"+key+"/read", nil)
	c.Params = gin.Params{{Key: "key", Value: key}}
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: userID, Role: models.RoleUser})
	d.UserMarkNotificationRead(c)
	return rec.Code
}

func userNotifByKey(items []userNotificationItem) map[string]userNotificationItem {
	out := make(map[string]userNotificationItem, len(items))
	for _, it := range items {
		out[it.Key] = it
	}
	return out
}

func seedUserAndPlan(t *testing.T, db *gorm.DB, email string, balanceCents int64, autoRenew bool, expireAt *time.Time, planPrice int64, renewable bool) (models.User, models.Plan) {
	t.Helper()
	plan := models.Plan{
		Name:         "标准月付",
		PriceCents:   planPrice,
		DurationDays: 30,
		Purchasable:  true,
		Renewable:    renewable,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}
	user := models.User{
		Email:           email,
		PasswordHash:    "hash",
		Role:            models.RoleUser,
		Status:          models.StatusActive,
		UUID:            "uuid-" + email,
		SubscribeToken:  "sub-" + email,
		PlanID:          plan.ID,
		BalanceCents:    balanceCents,
		AutoRenewExpire: autoRenew,
		ExpireAt:        expireAt,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user, plan
}

// 1. 套餐到期与自动续费余额不足派生（含：已开自动续费且余额充足时抑制到期提醒）。
func TestUserNotificationsPlanDerivedAndSuppression(t *testing.T) {
	db, d := setupNotificationsTest(t)
	now := time.Now().UTC()
	expSoon := now.Add(48 * time.Hour) // 2 天后到期 → high

	// 场景 A：未开自动续费 → 产生 plan-expiring(high)，无 autorenew-low-balance
	uA, pA := seedUserAndPlan(t, db, "a@test.local", 0, false, &expSoon, 1990, true)
	items, unread := listUserNotifications(t, d, uA.ID)
	m := userNotifByKey(items)
	if unread != 1 || len(items) != 1 {
		t.Fatalf("user A got unread=%d items=%+v", unread, items)
	}
	it, ok := m[fmt.Sprintf("plan-expiring:%d", pA.ID)]
	if !ok || it.Severity != notifSeverityHigh || it.Source != services.UserNotifSourceSystem {
		t.Fatalf("unexpected plan-expiring item: %+v", it)
	}

	// 场景 B：开启自动续费且余额充足（2000 >= 1990）→ 抑制 plan-expiring，也不产生余额不足
	uB, _ := seedUserAndPlan(t, db, "b@test.local", 2000, true, &expSoon, 1990, true)
	items, unread = listUserNotifications(t, d, uB.ID)
	if len(items) != 0 || unread != 0 {
		t.Fatalf("auto-renew ready user should get 0 reminders, got %+v", items)
	}

	// 场景 C：开启自动续费但余额不足（500 < 1990）且距到期 ≤7 天 → 产生 plan-expiring(high) + autorenew-low-balance(high)
	uC, pC := seedUserAndPlan(t, db, "c@test.local", 500, true, &expSoon, 1990, true)
	items, unread = listUserNotifications(t, d, uC.ID)
	m = userNotifByKey(items)
	if len(items) != 2 || unread != 2 {
		t.Fatalf("low-balance auto-renew user got %d/%d: %+v", len(items), unread, items)
	}
	lowItem := m[fmt.Sprintf("autorenew-low-balance:%d", pC.ID)]
	if lowItem.Severity != notifSeverityHigh || lowItem.ActionPath != "/account" {
		t.Fatalf("unexpected low-balance item: %+v", lowItem)
	}
}

// 2. 系统公告联动：过滤 guide/草稿、标记已读后沉底、公告编辑 updated_at 后恢复未读。
func TestUserNotificationsNoticeSyncAndReUnreadOnEdit(t *testing.T) {
	db, d := setupNotificationsTest(t)
	u, _ := seedUserAndPlan(t, db, "n@test.local", 0, false, nil, 1000, true)

	nPub := models.Notice{Title: "维护通知", Content: "## 今晚维护\n预计 10 分钟", Category: "notice", Status: models.StatusActive, IsPinned: true}
	nGuide := models.Notice{Title: "使用指南", Content: "步骤一", Category: "guide", Status: models.StatusActive}
	nAlert := models.Notice{Title: "主页提示", Content: "顶部横幅提示", Category: "alert", AlertType: "warning", Status: models.StatusActive}
	nDraft := models.Notice{Title: "草稿公告", Content: "未发布", Category: "notice", Status: models.StatusActive}
	for _, n := range []*models.Notice{&nPub, &nGuide, &nAlert, &nDraft} {
		if err := db.Create(n).Error; err != nil {
			t.Fatalf("create notice: %v", err)
		}
	}
	if err := db.Model(&models.Notice{}).Where("id = ?", nDraft.ID).Update("status", models.StatusDisabled).Error; err != nil {
		t.Fatalf("set draft status: %v", err)
	}

	items, unread := listUserNotifications(t, d, u.ID)
	if len(items) != 1 || unread != 1 {
		t.Fatalf("want 1 published notice, got len=%d unread=%d items=%+v", len(items), unread, items)
	}
	noticeKey := fmt.Sprintf("notice:%d", nPub.ID)
	if items[0].Key != noticeKey || items[0].Source != services.UserNotifSourceNotice || items[0].NoticeID != nPub.ID || items[0].Severity != notifSeverityMedium {
		t.Fatalf("unexpected notice item: %+v", items[0])
	}

	// 标记已读
	if code := markUserNotificationRead(t, d, u.ID, noticeKey); code != http.StatusOK {
		t.Fatalf("mark notice read code=%d", code)
	}
	items, unread = listUserNotifications(t, d, u.ID)
	if len(items) != 1 || unread != 0 || !items[0].Read {
		t.Fatalf("notice should be read=true unread=0, got unread=%d items=%+v", unread, items)
	}

	// 管理员编辑公告（updated_at 变化）→ 自动恢复未读
	if err := db.Model(&models.Notice{}).Where("id = ?", nPub.ID).Updates(map[string]any{
		"content":    "维护延后至明晚",
		"updated_at": time.Now().UTC().Add(2 * time.Second),
	}).Error; err != nil {
		t.Fatalf("update notice: %v", err)
	}
	items, unread = listUserNotifications(t, d, u.ID)
	if len(items) != 1 || unread != 1 || items[0].Read {
		t.Fatalf("edited notice should become unread again, got unread=%d items=%+v", unread, items)
	}
}

// 3. 事件通知读写、越权 IDOR 防护、全部已读与 30 天自动清理。
func TestUserNotificationsEventsIDORReadAllAndPurge(t *testing.T) {
	db, d := setupNotificationsTest(t)
	u1, _ := seedUserAndPlan(t, db, "u1@test.local", 0, false, nil, 1000, true)
	u2, _ := seedUserAndPlan(t, db, "u2@test.local", 0, false, nil, 1000, true)

	services.EmitUserNotification(db, services.UserNotificationInput{
		UserID: u1.ID, Severity: services.UserNotifSeverityLow, Title: "充值已到账", Detail: "¥10.00", ActionPath: "/account",
	})
	services.EmitUserNotification(db, services.UserNotificationInput{
		UserID: u2.ID, Severity: services.UserNotifSeverityHigh, Title: "自动续费失败", Detail: "余额不足", ActionPath: "/account",
	})

	items1, unread1 := listUserNotifications(t, d, u1.ID)
	items2, _ := listUserNotifications(t, d, u2.ID)
	if len(items1) != 1 || unread1 != 1 || len(items2) != 1 {
		t.Fatalf("unexpected counts u1=%d/%d u2=%d", len(items1), unread1, len(items2))
	}

	// 越权：u1 试图标记 u2 的 event:<id> 已读 → 必须返回 404，u2 仍未读
	if code := markUserNotificationRead(t, d, u1.ID, items2[0].Key); code != http.StatusNotFound {
		t.Fatalf("cross-user mark read code=%d, want 404", code)
	}
	_, unread2 := listUserNotifications(t, d, u2.ID)
	if unread2 != 1 {
		t.Fatalf("u2 unread changed after cross-user attempt: %d", unread2)
	}

	// u1 调用全部已读
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/user/notifications/read-all", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: u1.ID, Role: models.RoleUser})
	d.UserMarkAllNotificationsRead(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("read-all code=%d body=%s", rec.Code, rec.Body.String())
	}
	items1, unread1 = listUserNotifications(t, d, u1.ID)
	if unread1 != 0 || !items1[0].Read {
		t.Fatalf("u1 should be all read: unread=%d items=%+v", unread1, items1)
	}

	// 30 天清理验证：
	// - 已读 31 天前 → 应删除
	// - 已读 10 天前 → 应保留
	// - 未读 40 天前 → 应保留
	now := time.Now().UTC()
	oldRead := now.AddDate(0, 0, -31)
	recentRead := now.AddDate(0, 0, -10)
	oldUnread := now.AddDate(0, 0, -40)

	evOldRead := models.UserNotification{UserID: u1.ID, Source: "system", Severity: "low", Title: "old-read", ReadAt: &oldRead, CreatedAt: oldRead}
	evRecentRead := models.UserNotification{UserID: u1.ID, Source: "system", Severity: "low", Title: "recent-read", ReadAt: &recentRead, CreatedAt: recentRead}
	evOldUnread := models.UserNotification{UserID: u1.ID, Source: "system", Severity: "low", Title: "old-unread", ReadAt: nil, CreatedAt: oldUnread}
	for _, ev := range []*models.UserNotification{&evOldRead, &evRecentRead, &evOldUnread} {
		if err := db.Create(ev).Error; err != nil {
			t.Fatalf("create ev: %v", err)
		}
	}

	purged, err := services.PurgeExpiredUserNotifications(db, now)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged=%d, want 1", purged)
	}
	var cnt int64
	db.Model(&models.UserNotification{}).Where("id = ?", evOldRead.ID).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("evOldRead should be deleted")
	}
	db.Model(&models.UserNotification{}).Where("id IN ?", []uint64{evRecentRead.ID, evOldUnread.ID}).Count(&cnt)
	if cnt != 2 {
		t.Fatalf("recent read and old unread should be preserved, got %d", cnt)
	}
}

// 4. 事件写入钩子集成验证：管理员调账、改套餐/到期（含同值不误报）、自动续费失败与到期退订。
func TestUserNotificationEventHooks(t *testing.T) {
	db, d := setupNotificationsTest(t)
	store := gormstore.NewBillingStore(db)
	orderSvc := billing.NewOrderService(store)
	d.Order = orderSvc
	d.GiftCard = billing.NewGiftCardService(store)

	past := time.Now().UTC().Add(-time.Hour)
	u, plan := seedUserAndPlan(t, db, "hook@test.local", 100, true, &past, 1990, true)

	// (a) 自动续费余额不足失败 + 到期退订
	autoRenew := billing.NewAutoRenewService(db, orderSvc)
	autoRenew.RunExpiryOnce(context.Background())

	items, _ := listUserNotifications(t, d, u.ID)
	titles := make(map[string]bool)
	for _, it := range items {
		titles[it.Title] = true
	}
	if !titles["自动续费失败"] || !titles["套餐已到期退订"] {
		t.Fatalf("expected renew-failed & expired-cleared notifications, got %+v", items)
	}

	// (b) 管理员调账
	body, _ := json.Marshal(map[string]any{"amount_cents": 5000, "remark": "补偿"})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/balance", u.ID), bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", u.ID)}}
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: 1, Role: models.RoleAdmin})
	d.AdminAdjustUserBalance(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("adjust balance code=%d body=%s", rec.Code, rec.Body.String())
	}

	// (c) 管理员给用户重新分配套餐 → 写入一条；再次提交相同套餐与到期时间 → 不误报
	newExp := time.Now().UTC().AddDate(0, 1, 0).Truncate(time.Second)
	updateReq := func(payload map[string]any) {
		b, _ := json.Marshal(payload)
		r := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(r)
		ctx.Request = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d", u.ID), bytes.NewReader(b))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", u.ID)}}
		ctx.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: 1, Role: models.RoleAdmin})
		d.AdminUpdateUser(ctx)
		if r.Code != http.StatusOK {
			t.Fatalf("admin update user code=%d body=%s", r.Code, r.Body.String())
		}
	}
	updateReq(map[string]any{"plan_id": plan.ID, "expire_at": newExp})
	var afterFirst int64
	db.Model(&models.UserNotification{}).Where("user_id = ? AND title = ?", u.ID, "套餐或有效期已调整").Count(&afterFirst)
	if afterFirst != 1 {
		t.Fatalf("expected 1 plan-change notification, got %d", afterFirst)
	}
	// 同值重复提交不应再产生通知
	updateReq(map[string]any{"plan_id": plan.ID, "expire_at": newExp, "remark": "仅改备注"})
	var afterSecond int64
	db.Model(&models.UserNotification{}).Where("user_id = ? AND title = ?", u.ID, "套餐或有效期已调整").Count(&afterSecond)
	if afterSecond != 1 {
		t.Fatalf("unchanged plan/expire should not emit duplicate notification, got %d", afterSecond)
	}

	// 验证余额调账通知已落库
	var balCnt int64
	db.Model(&models.UserNotification{}).Where("user_id = ? AND title = ?", u.ID, "账户余额已调整").Count(&balCnt)
	if balCnt != 1 {
		t.Fatalf("expected 1 balance-adjust notification, got %d", balCnt)
	}
}

// 5. 用户端手动删除（仅已读可删、越权拒绝、公告隐藏后编辑重现）+ 按 scope 清空已读 + Markdown 图片摘要清理。
func TestUserNotificationsDeleteClearReadAndMarkdownSummary(t *testing.T) {
	db, d := setupNotificationsTest(t)
	u1, _ := seedUserAndPlan(t, db, "del1@test.local", 0, false, nil, 0, false)
	u2, _ := seedUserAndPlan(t, db, "del2@test.local", 0, false, nil, 0, false)

	// 两条事件 + 一条含图片和链接的公告
	services.EmitUserNotification(db, services.UserNotificationInput{
		UserID: u1.ID, Source: services.UserNotifSourceSystem, Severity: services.UserNotifSeverityLow,
		Title: "已读事件", Detail: "detail1", ActionPath: "/orders", ActionLabel: "查看订单",
	})
	services.EmitUserNotification(db, services.UserNotificationInput{
		UserID: u1.ID, Source: services.UserNotifSourceSystem, Severity: services.UserNotifSeverityLow,
		Title: "未读事件", Detail: "detail2", ActionPath: "/orders", ActionLabel: "查看订单",
	})
	services.EmitUserNotification(db, services.UserNotificationInput{
		UserID: u2.ID, Source: services.UserNotifSourceSystem, Severity: services.UserNotifSeverityLow,
		Title: "u2事件", Detail: "detail3", ActionPath: "/orders", ActionLabel: "查看订单",
	})

	n := models.Notice{
		Title:    "带图公告",
		Content:  "hello 121212 ![图片](/media/aeb1557c3618800d48cb364a.webp) 查看 [说明](https://example.com)",
		Category: "notice",
		Status:   models.StatusActive,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create notice: %v", err)
	}
	noticeKey := fmt.Sprintf("notice:%d", n.ID)

	items1, _ := listUserNotifications(t, d, u1.ID)
	var readEvKey, noticeDetail string
	for _, it := range items1 {
		switch it.Title {
		case "已读事件":
			readEvKey = it.Key
		case "带图公告":
			noticeDetail = it.Detail
		}
	}
	if strings.Contains(noticeDetail, "/media/") || strings.Contains(noticeDetail, "https://") || !strings.Contains(noticeDetail, "hello 121212") || !strings.Contains(noticeDetail, "说明") {
		t.Fatalf("markdown summary leaked url or dropped text: %q", noticeDetail)
	}

	items2, _ := listUserNotifications(t, d, u2.ID)
	var u2EvKey string
	for _, it := range items2 {
		if it.Title == "u2事件" {
			u2EvKey = it.Key
		}
	}

	deleteUserNotif := func(uid uint64, key string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/user/notifications/"+key, nil)
		c.Params = gin.Params{{Key: "key", Value: key}}
		c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: uid, Role: models.RoleUser})
		d.UserDeleteNotification(c)
		return rec.Code
	}

	clearUserRead := func(uid uint64, scope string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/user/notifications/clear-read?scope="+scope, nil)
		c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: uid, Role: models.RoleUser})
		d.UserClearReadNotifications(c)
		return rec.Code
	}

	// 未读事件与未读公告均不可删 → 400；越权删除 u2 事件 → 404
	if code := deleteUserNotif(u1.ID, readEvKey); code != http.StatusBadRequest {
		t.Fatalf("delete unread event got %d, want 400", code)
	}
	if code := deleteUserNotif(u1.ID, noticeKey); code != http.StatusBadRequest {
		t.Fatalf("delete unread notice got %d, want 400", code)
	}
	if code := deleteUserNotif(u1.ID, u2EvKey); code != http.StatusNotFound {
		t.Fatalf("cross-user delete event got %d, want 404", code)
	}

	// 标记 readEvKey 和 noticeKey 已读
	if code := markUserNotificationRead(t, d, u1.ID, readEvKey); code != http.StatusOK {
		t.Fatalf("mark read event failed: %d", code)
	}
	if code := markUserNotificationRead(t, d, u1.ID, noticeKey); code != http.StatusOK {
		t.Fatalf("mark read notice failed: %d", code)
	}

	// scope=notice 清空已读：隐藏 noticeKey，保留 readEvKey（已读系统事件）与 unreadEvKey（未读）
	if code := clearUserRead(u1.ID, "notice"); code != http.StatusOK {
		t.Fatalf("clear-read notice got %d, want 200", code)
	}
	items1, _ = listUserNotifications(t, d, u1.ID)
	if len(items1) != 2 {
		t.Fatalf("after clear-read notice want 2 items, got %+v", items1)
	}

	// 公告被编辑更新 updated_at → 在 u1 收件箱自动以未读重现
	later := time.Now().UTC().Add(5 * time.Second)
	if err := db.Model(&models.Notice{}).Where("id = ?", n.ID).Update("updated_at", later).Error; err != nil {
		t.Fatalf("update notice updated_at: %v", err)
	}
	items1, unread1 := listUserNotifications(t, d, u1.ID)
	if len(items1) != 3 || unread1 != 2 {
		t.Fatalf("edited notice should reappear as unread: len=%d unread=%d", len(items1), unread1)
	}

	// 单条删除已读事件 → 物理删除
	if code := deleteUserNotif(u1.ID, readEvKey); code != http.StatusOK {
		t.Fatalf("delete read event got %d, want 200", code)
	}
	items1, _ = listUserNotifications(t, d, u1.ID)
	if len(items1) != 2 {
		t.Fatalf("after deleting read event want 2 items, got %+v", items1)
	}
	var cnt int64
	db.Model(&models.UserNotification{}).Where("user_id = ? AND title = ?", u1.ID, "已读事件").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("deleted event should be physically removed, got %d", cnt)
	}
}
