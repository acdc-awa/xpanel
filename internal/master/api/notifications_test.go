package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/config"
	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
)

const notificationsTestAdminID = 7

func setupNotificationsTest(t *testing.T) (*gorm.DB, *Deps) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite memory db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	// 固定业务时区，让「今天」在测试里是确定的 UTC 日历日。
	if err := db.Create(&models.Setting{Key: services.SettingBusinessTimezone, Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}
	d := &Deps{DB: db, Cfg: &config.Config{Update: config.Update{Enabled: true, Repo: "acdc-awa/xpanel"}}}
	return db, d
}

// setProbes 直接写入探测缓存（不触网），并在用例结束后清空。
func setProbes(t *testing.T, panel, agent releaseProbe) {
	t.Helper()
	reset := func() {
		releaseProbeMu.Lock()
		panelReleaseProbe = releaseProbe{}
		agentReleaseProbe = releaseProbe{}
		xrayReleaseProbe = releaseProbe{}
		releaseProbeMu.Unlock()
	}
	reset()
	t.Cleanup(reset)

	releaseProbeMu.Lock()
	panelReleaseProbe = panel
	agentReleaseProbe = agent
	releaseProbeMu.Unlock()
}

func setXrayProbe(t *testing.T, probe releaseProbe) {
	t.Helper()
	t.Cleanup(func() {
		releaseProbeMu.Lock()
		xrayReleaseProbe = releaseProbe{}
		releaseProbeMu.Unlock()
	})
	releaseProbeMu.Lock()
	xrayReleaseProbe = probe
	releaseProbeMu.Unlock()
}

func createServer(t *testing.T, db *gorm.DB, name, nodeID, expireAt, agentVersion string, status int) models.Server {
	t.Helper()
	srv := models.Server{
		Name:         name,
		Host:         name + ".example.com",
		NodeID:       nodeID,
		ExpireAt:     expireAt,
		AgentVersion: agentVersion,
		Status:       status,
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatalf("create server %s: %v", name, err)
	}
	return srv
}

func listNotifications(t *testing.T, d *Deps) []notificationItem {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/notifications", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: notificationsTestAdminID, Role: models.RoleAdmin})
	d.AdminListNotifications(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Items []notificationItem `json:"items"`
			Total int                `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Total != len(resp.Data.Items) {
		t.Fatalf("total = %d, items = %d", resp.Data.Total, len(resp.Data.Items))
	}
	return resp.Data.Items
}

func dismissNotification(t *testing.T, d *Deps, key string) bool {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/notifications/"+key+"/read", nil)
	c.Params = gin.Params{{Key: "key", Value: key}}
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: notificationsTestAdminID, Role: models.RoleAdmin})
	d.AdminMarkNotificationRead(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Dismissed bool `json:"dismissed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return resp.Data.Dismissed
}

func keysOf(items []notificationItem) map[string]notificationItem {
	out := make(map[string]notificationItem, len(items))
	for _, it := range items {
		out[it.Key] = it
	}
	return out
}

// 四类提醒的派生 + 严重度排序。
func TestAdminListNotificationsDerivesItems(t *testing.T) {
	db, d := setupNotificationsTest(t)
	prevPanel := PanelVersion
	PanelVersion = "v0.1.0"
	t.Cleanup(func() { PanelVersion = prevPanel })

	today := time.Now().UTC()
	expired := today.AddDate(0, 0, -2).Format("2006-01-02")
	soon := today.AddDate(0, 0, 2).Format("2006-01-02")
	far := today.AddDate(0, 0, 20).Format("2006-01-02")

	createServer(t, db, "expired", "node-expired", expired, "", 1)
	createServer(t, db, "soon", "node-soon", soon, "", 1)
	createServer(t, db, "far", "node-far", far, "", 1)
	createServer(t, db, "outdated", "node-outdated", "", "v0.1.0", 1)
	createServer(t, db, "legacy", "node-legacy", "", "", 1)

	setProbes(t,
		releaseProbe{Version: "v0.1.1", Verified: true},
		releaseProbe{Version: "v0.2.0", Verified: true},
	)

	items := listNotifications(t, d)
	byKey := keysOf(items)

	if len(items) != 4 {
		t.Fatalf("got %d items, want 4: %+v", len(items), byKey)
	}
	if _, ok := byKey["server-expired:1"]; !ok {
		t.Fatalf("missing expired item: %+v", byKey)
	}
	if byKey["server-expired:1"].Severity != notifSeverityCritical {
		t.Fatalf("expired severity = %q", byKey["server-expired:1"].Severity)
	}
	if byKey["server-expiring:2"].Severity != notifSeverityHigh {
		t.Fatalf("soon severity = %q", byKey["server-expiring:2"].Severity)
	}
	if _, ok := byKey["agent-outdated:4"]; !ok {
		t.Fatalf("missing agent item: %+v", byKey)
	}
	if _, ok := byKey["panel-outdated"]; !ok {
		t.Fatalf("missing panel item: %+v", byKey)
	}
	// 排序：critical → high → medium → low
	wantOrder := []string{"server-expired:1", "server-expiring:2", "agent-outdated:4", "panel-outdated"}
	for i, want := range wantOrder {
		if items[i].Key != want {
			t.Fatalf("order[%d] = %q, want %q (all=%v)", i, items[i].Key, want, keysOf(items))
		}
	}
}

// 探测未通过资产校验时不能提示版本落后（release 资产可能还没上传完）。
func TestVersionItemsRequireVerifiedProbe(t *testing.T) {
	db, d := setupNotificationsTest(t)
	prevPanel := PanelVersion
	PanelVersion = "v0.1.0"
	t.Cleanup(func() { PanelVersion = prevPanel })

	createServer(t, db, "outdated", "node-outdated", "", "v0.1.0", 1)
	setProbes(t,
		releaseProbe{Version: "v0.1.1", Verified: false},
		releaseProbe{Version: "v0.2.0", Verified: false},
	)

	if items := listNotifications(t, d); len(items) != 0 {
		t.Fatalf("got %d items, want 0: %+v", len(items), keysOf(items))
	}
}

// 已读语义：条件不变时条目保留但 read=true；条件升级重新变为 read=false；条件解除时已读记录被清理。
func TestDismissReappearsWhenConditionChanges(t *testing.T) {
	db, d := setupNotificationsTest(t)
	setProbes(t, releaseProbe{}, releaseProbe{})

	today := time.Now().UTC()
	soon := today.AddDate(0, 0, 5).Format("2006-01-02")
	srv := createServer(t, db, "soon", "node-soon", soon, "", 1)
	key := "server-expiring:" + strconv.FormatUint(srv.ID, 10)

	if !dismissNotification(t, d, key) {
		t.Fatalf("dismiss should report dismissed=true for an active item")
	}
	items := listNotifications(t, d)
	if len(items) != 1 || items[0].Key != key || !items[0].Read {
		t.Fatalf("marked item should remain visible with read=true, got %+v", items)
	}

	// 条件升级：5 天 → 1 天，指纹变化，提醒自动恢复未读。
	tighter := today.AddDate(0, 0, 1).Format("2006-01-02")
	if err := db.Model(&models.Server{}).Where("id = ?", srv.ID).Update("expire_at", tighter).Error; err != nil {
		t.Fatalf("update expire_at: %v", err)
	}
	items = listNotifications(t, d)
	if len(items) != 1 || items[0].Key != key || items[0].Read {
		t.Fatalf("escalated condition should become unread again, got %+v", items)
	}

	// 条件解除：到期日清空后条目消失，标已读接口返回 dismissed=false 并清理记录。
	if err := db.Model(&models.Server{}).Where("id = ?", srv.ID).Update("expire_at", "").Error; err != nil {
		t.Fatalf("clear expire_at: %v", err)
	}
	if dismissNotification(t, d, key) {
		t.Fatalf("dismiss on a cleared condition should report dismissed=false")
	}
	var count int64
	if err := db.Model(&models.NotificationDismissal{}).Where("key = ?", key).Count(&count).Error; err != nil {
		t.Fatalf("count dismissals: %v", err)
	}
	if count != 0 {
		t.Fatalf("cleared condition should drop its dismissal, got %d rows", count)
	}
}

func listNotificationsForAdmin(t *testing.T, d *Deps, adminID uint64) ([]notificationItem, int) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/notifications", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: adminID, Role: models.RoleAdmin})
	d.AdminListNotifications(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Items       []notificationItem `json:"items"`
			Total       int                `json:"total"`
			UnreadCount int                `json:"unread_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return resp.Data.Items, resp.Data.UnreadCount
}

// 未读置顶、已读沉底 + 全部已读 + 多管理员隔离。
func TestAdminNotificationsReadAllAndMultiAdminIsolation(t *testing.T) {
	db, d := setupNotificationsTest(t)
	setProbes(t, releaseProbe{}, releaseProbe{})

	today := time.Now().UTC()
	srvA := createServer(t, db, "expired", "node-a", today.AddDate(0, 0, -1).Format("2006-01-02"), "", 1)
	srvB := createServer(t, db, "soon", "node-b", today.AddDate(0, 0, 5).Format("2006-01-02"), "", 1)
	keyA := "server-expired:" + strconv.FormatUint(srvA.ID, 10)
	keyB := "server-expiring:" + strconv.FormatUint(srvB.ID, 10)

	// 管理员 7 标记严重度更高的 keyA 已读：列表里未读的 keyB 应排到已读的 keyA 前面。
	if !dismissNotification(t, d, keyA) {
		t.Fatalf("mark read failed")
	}
	items7, unread7 := listNotificationsForAdmin(t, d, 7)
	if len(items7) != 2 || unread7 != 1 {
		t.Fatalf("admin 7 got len=%d unread=%d, want 2/1", len(items7), unread7)
	}
	if items7[0].Key != keyB || items7[0].Read || items7[1].Key != keyA || !items7[1].Read {
		t.Fatalf("unread should sort ahead of read: %+v", items7)
	}

	// 管理员 8 视角不受影响：两条均未读，且按严重度 keyA 在前。
	items8, unread8 := listNotificationsForAdmin(t, d, 8)
	if len(items8) != 2 || unread8 != 2 || items8[0].Key != keyA || items8[0].Read {
		t.Fatalf("admin 8 should be isolated: unread=%d items=%+v", unread8, items8)
	}

	// 管理员 7 调用 read-all，全部已读；管理员 8 仍为 2 条未读。
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/notifications/read-all", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: 7, Role: models.RoleAdmin})
	d.AdminMarkAllNotificationsRead(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("read-all status = %d, body=%s", rec.Code, rec.Body.String())
	}
	_, unread7 = listNotificationsForAdmin(t, d, 7)
	_, unread8 = listNotificationsForAdmin(t, d, 8)
	if unread7 != 0 || unread8 != 2 {
		t.Fatalf("after read-all: unread7=%d unread8=%d, want 0/2", unread7, unread8)
	}
}

// 管理端已读删除与清空已读：未读不可删、已读删除后隐藏且不影响其他管理员、条件升级后自动重现、clear-read 仅清已读。
func TestAdminNotificationsDeleteAndClearRead(t *testing.T) {
	db, d := setupNotificationsTest(t)
	setProbes(t, releaseProbe{}, releaseProbe{})

	today := time.Now().UTC()
	srvA := createServer(t, db, "expired", "node-a", today.AddDate(0, 0, -1).Format("2006-01-02"), "", 1)
	srvB := createServer(t, db, "soon", "node-b", today.AddDate(0, 0, 5).Format("2006-01-02"), "", 1)
	keyA := "server-expired:" + strconv.FormatUint(srvA.ID, 10)
	keyB := "server-expiring:" + strconv.FormatUint(srvB.ID, 10)

	deleteReq := func(adminID uint64, key string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/notifications/"+key, nil)
		c.Params = gin.Params{{Key: "key", Value: key}}
		c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: adminID, Role: models.RoleAdmin})
		d.AdminDeleteNotification(c)
		return rec.Code
	}

	// 未读直接删 → 400
	if code := deleteReq(7, keyB); code != http.StatusBadRequest {
		t.Fatalf("delete unread got %d, want 400", code)
	}

	// 标记 keyB 已读后删除 → 管理员 7 看不到 keyB，管理员 8 仍看到 2 条
	if !dismissNotification(t, d, keyB) {
		t.Fatalf("mark read keyB failed")
	}
	if code := deleteReq(7, keyB); code != http.StatusOK {
		t.Fatalf("delete read keyB got %d, want 200", code)
	}
	items7, unread7 := listNotificationsForAdmin(t, d, 7)
	if len(items7) != 1 || items7[0].Key != keyA || unread7 != 1 {
		t.Fatalf("admin 7 after delete keyB: len=%d unread=%d items=%+v", len(items7), unread7, items7)
	}
	items8, _ := listNotificationsForAdmin(t, d, 8)
	if len(items8) != 2 {
		t.Fatalf("admin 8 should still see 2 items, got %d", len(items8))
	}

	// 管理员 7 调 read-all：不应把已隐藏的 keyB 拉回来，仅把 keyA 标为已读
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/notifications/read-all", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: 7, Role: models.RoleAdmin})
	d.AdminMarkAllNotificationsRead(c)
	items7, unread7 = listNotificationsForAdmin(t, d, 7)
	if len(items7) != 1 || items7[0].Key != keyA || !items7[0].Read || unread7 != 0 {
		t.Fatalf("read-all should not unhide keyB: items=%+v unread=%d", items7, unread7)
	}

	// keyB 条件升级（5 天 → 1 天）：指纹变化后自动以未读重现
	tighter := today.AddDate(0, 0, 1).Format("2006-01-02")
	if err := db.Model(&models.Server{}).Where("id = ?", srvB.ID).Update("expire_at", tighter).Error; err != nil {
		t.Fatalf("update expire_at: %v", err)
	}
	items7, unread7 = listNotificationsForAdmin(t, d, 7)
	if len(items7) != 2 || unread7 != 1 || items7[0].Key != keyB || items7[0].Read {
		t.Fatalf("escalated keyB should reappear as unread: items=%+v unread=%d", items7, unread7)
	}

	// clear-read：只清空已读的 keyA，未读的 keyB 保留
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/notifications/clear-read", nil)
	c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: 7, Role: models.RoleAdmin})
	d.AdminClearReadNotifications(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear-read status=%d body=%s", rec.Code, rec.Body.String())
	}
	items7, unread7 = listNotificationsForAdmin(t, d, 7)
	if len(items7) != 1 || items7[0].Key != keyB || unread7 != 1 {
		t.Fatalf("after clear-read: items=%+v unread=%d", items7, unread7)
	}
}

// Xray 内核落后聚合成一条；空版本不参与，全部最新时不产出。
func TestXrayVersionItemAggregates(t *testing.T) {
	db, d := setupNotificationsTest(t)
	setProbes(t, releaseProbe{}, releaseProbe{})
	setXrayProbe(t, releaseProbe{Version: "v26.11.5", Verified: true})

	a := createServer(t, db, "a", "node-a", "", "", 1)
	b := createServer(t, db, "b", "node-b", "", "", 1)
	c := createServer(t, db, "c", "node-c", "", "", 1)
	createServer(t, db, "unknown", "node-unknown", "", "", 1)
	for id, version := range map[uint64]string{a.ID: "26.10.29", b.ID: "26.10.29", c.ID: "26.11.5"} {
		if err := db.Model(&models.Server{}).Where("id = ?", id).Update("xray_version", version).Error; err != nil {
			t.Fatalf("update xray_version: %v", err)
		}
	}

	items := listNotifications(t, d)
	if len(items) != 1 || items[0].Key != "xray-outdated" {
		t.Fatalf("got %+v, want only xray-outdated", keysOf(items))
	}
	if items[0].Detail != "2 台服务器当前 26.10.29，最新 v26.11.5" {
		t.Fatalf("detail = %q", items[0].Detail)
	}

	// 剩下两台也升到最新后条目消失。
	if err := db.Model(&models.Server{}).Where("id IN ?", []uint64{a.ID, b.ID}).Update("xray_version", "26.11.5").Error; err != nil {
		t.Fatalf("update xray_version: %v", err)
	}
	if items := listNotifications(t, d); len(items) != 0 {
		t.Fatalf("got %+v, want none", keysOf(items))
	}
}

// 资产齐备判定：只有成对存在才算「这个版本可以下载」。
func TestReleaseAssetChecks(t *testing.T) {
	panelTarball := "xpanel-master-v1.0.0-linux-" + runtime.GOARCH + ".tar.gz"

	panelOK := map[string]bool{panelTarball: true, panelTarball + ".sha256": true}
	if !panelAssetsComplete("v1.0.0", panelOK) {
		t.Fatalf("panel assets should be complete: %v", panelOK)
	}
	if panelAssetsComplete("v1.0.0", map[string]bool{panelTarball: true}) {
		t.Fatalf("panel assets missing .sha256 should not be complete")
	}

	agentOK := map[string]bool{"checksums.txt": true, "xray-agent-linux-arm64": true}
	if !agentAssetsComplete(agentOK) {
		t.Fatalf("agent assets should be complete: %v", agentOK)
	}
	if agentAssetsComplete(map[string]bool{"xray-agent-linux-amd64": true}) {
		t.Fatalf("agent assets missing checksums.txt should not be complete")
	}

	xrayOK := map[string]bool{"Xray-linux-64.zip": true, "Xray-linux-64.zip.dgst": true}
	if !xrayAssetsComplete(xrayOK) {
		t.Fatalf("xray assets should be complete: %v", xrayOK)
	}
	if xrayAssetsComplete(map[string]bool{"Xray-linux-64.zip": true}) {
		t.Fatalf("xray assets missing .dgst should not be complete")
	}
	if xrayAssetsComplete(map[string]bool{"Xray-windows-64.zip": true, "Xray-windows-64.zip.dgst": true}) {
		t.Fatalf("xray requires a linux artifact")
	}
}

// 日历日差：不受时区/夏令时影响，过期日为负。
func TestDaysUntilCalendarDay(t *testing.T) {
	loc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatalf("load UTC: %v", err)
	}
	now := time.Date(2026, 11, 1, 23, 30, 0, 0, loc)

	cases := []struct {
		expire string
		want   int
		ok     bool
	}{
		{"2026-11-01", 0, true},
		{"2026-11-02", 1, true},
		{"2026-10-30", -2, true},
		{"", 0, false},
		{"2026-13-01", 0, false},
		{"garbage", 0, false},
	}
	for _, tc := range cases {
		got, ok := daysUntilCalendarDay(tc.expire, now)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("daysUntilCalendarDay(%q) = (%d,%v), want (%d,%v)", tc.expire, got, ok, tc.want, tc.ok)
		}
	}
}

// TestCertExpiryItems 证书到期提醒只覆盖仍在链路里的证书：
// leaf 看入站引用，CA 看签发记录；窗口外与未使用的不报。
func TestCertExpiryItems(t *testing.T) {
	db, d := setupNotificationsTest(t)
	setProbes(t, releaseProbe{}, releaseProbe{})

	srv := createServer(t, db, "cert-host", "node-cert", "", "", 1)
	now := time.Now()

	mkCert := func(domain string, notAfter time.Time) models.Cert {
		t.Helper()
		c := models.Cert{Domain: domain, NotAfter: notAfter}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("create cert %s: %v", domain, err)
		}
		return c
	}

	certExpired := mkCert("expired.local", now.Add(-48*time.Hour))
	certSoon := mkCert("soon.local", now.Add(3*24*time.Hour))
	certLater := mkCert("later.local", now.Add(20*24*time.Hour))
	certFar := mkCert("far.local", now.Add(90*24*time.Hour))
	certUnused := mkCert("unused.local", now.Add(-48*time.Hour))
	certStaleNonTLS := mkCert("stale-reality.local", now.Add(-48*time.Hour))

	for i, c := range []models.Cert{certExpired, certSoon, certLater, certFar} {
		inb := models.Inbound{
			ServerID: srv.ID, Tag: "in-" + strconv.Itoa(i), Protocol: "vless", Port: 443 + i,
			CertID: &c.ID, StreamSettings: `{"network":"tcp","security":"tls"}`,
		}
		if err := db.Create(&inb).Error; err != nil {
			t.Fatalf("create inbound: %v", err)
		}
	}
	// 非 TLS 入站残留 cert_id 不应触发证书过期告警
	if err := db.Create(&models.Inbound{
		ServerID: srv.ID, Tag: "in-reality-stale", Protocol: "vless", Port: 8443,
		CertID: &certStaleNonTLS.ID, StreamSettings: `{"network":"tcp","security":"reality"}`,
	}).Error; err != nil {
		t.Fatalf("create stale non-tls inbound: %v", err)
	}

	caExpired := models.CACert{Name: "ca-expired", CACertPEM: "x", NotAfter: now.Add(-time.Hour), HasKey: true}
	caSoon := models.CACert{Name: "ca-soon", CACertPEM: "x", NotAfter: now.Add(10 * 24 * time.Hour), HasKey: false}
	caUnused := models.CACert{Name: "ca-unused", CACertPEM: "x", NotAfter: now.Add(-time.Hour), HasKey: true}
	for _, ca := range []*models.CACert{&caExpired, &caSoon, &caUnused} {
		if err := db.Create(ca).Error; err != nil {
			t.Fatalf("create ca: %v", err)
		}
	}
	// 两个 CA 各挂一张签发记录；certUnused 本身未被引用，但仍算 CA 的签发历史。
	db.Model(&models.Cert{}).Where("id = ?", certUnused.ID).Update("ca_id", caExpired.ID)
	db.Model(&models.Cert{}).Where("id = ?", certFar.ID).Update("ca_id", caSoon.ID)

	items := listNotifications(t, d)
	byKey := keysOf(items)

	want := map[string]string{
		fmt.Sprintf("cert-expired:%d", certExpired.ID): notifSeverityCritical,
		fmt.Sprintf("cert-expiring:%d", certSoon.ID):   notifSeverityHigh,
		fmt.Sprintf("cert-expiring:%d", certLater.ID):  notifSeverityMedium,
		fmt.Sprintf("ca-expired:%d", caExpired.ID):     notifSeverityCritical,
		fmt.Sprintf("ca-expiring:%d", caSoon.ID):       notifSeverityMedium,
	}
	if len(items) != len(want) {
		t.Fatalf("got %d items, want %d: %v", len(items), len(want), byKey)
	}
	for key, severity := range want {
		item, ok := byKey[key]
		if !ok {
			t.Fatalf("missing %s: %v", key, byKey)
		}
		if item.Severity != severity {
			t.Errorf("%s severity = %q, want %q", key, item.Severity, severity)
		}
		if item.Category != notifCategoryCert || item.ActionPath != "/admin/certs" {
			t.Errorf("%s category/action = %q/%q", key, item.Category, item.ActionPath)
		}
	}
	if _, ok := byKey[fmt.Sprintf("cert-expired:%d", certUnused.ID)]; ok {
		t.Error("未被引用的证书不应提醒")
	}
	if _, ok := byKey[fmt.Sprintf("cert-expired:%d", certStaleNonTLS.ID)]; ok {
		t.Error("仅被非 TLS 入站残留引用的过期证书不应提醒")
	}
	if _, ok := byKey[fmt.Sprintf("ca-expired:%d", caUnused.ID)]; ok {
		t.Error("未签发过证书的 CA 不应提醒")
	}
}
