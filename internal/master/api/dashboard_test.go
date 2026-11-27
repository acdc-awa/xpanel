package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/nodegate"
	"github.com/acdc-awa/xpanel/internal/models"
)

// TestAdminDashboardNoDoubleCountToday ISSUE-06：traffic_dailies 已含今日，traffic_logs 不得再叠加。
func TestAdminDashboardNoDoubleCountToday(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 测试进程 time.Local=UTC（见 TestMain），按天口径默认取 business_timezone（Asia/Shanghai）；
	// 显式对齐为 UTC，避免 UTC 16:00–24:00 窗口内「今日」日期错位一天。
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}

	now := time.Now()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	periodStart := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())

	if err := db.Create(&models.TrafficDaily{UserID: 1, Date: today, UpBytes: 1000, DownBytes: 0}).Error; err != nil {
		t.Fatalf("create today daily: %v", err)
	}
	if err := db.Create(&models.TrafficLog{UserID: 1, InboundID: 1, UpBytes: 100, DownBytes: 0, PeriodStart: periodStart, PeriodEnd: now}).Error; err != nil {
		t.Fatalf("create today log: %v", err)
	}
	// 同月昨日流量：月合计应 = 昨日 + 今日（不含今日 log 重复叠加）
	if err := db.Create(&models.TrafficDaily{UserID: 1, Date: yesterday, UpBytes: 500, DownBytes: 0}).Error; err != nil {
		t.Fatalf("create yesterday daily: %v", err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard", nil)
	d := &Deps{DB: db}
	d.AdminDashboard(c)

	if w.Code != http.StatusOK {
		t.Fatalf("dashboard = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data DashboardData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	s := resp.Data.Summary
	if s.TodayTrafficUp != 1000 {
		t.Fatalf("today up = %d, want 1000（daily 与 log 不得叠加）", s.TodayTrafficUp)
	}
	// 月合计期望按日历月计算：月初 1 号时"昨日"属上月，不计入本月（500 只在同时月时计入）
	wantMonth := int64(1000)
	if yesterday[:7] == today[:7] {
		wantMonth += 500
	}
	if s.MonthTrafficTotal != wantMonth {
		t.Fatalf("month total = %d, want %d（昨日同月时 500 + 1000，不含重复今日 log）", s.MonthTrafficTotal, wantMonth)
	}
	for _, p := range resp.Data.TrafficTrend {
		if p.Date == today && p.UpBytes != 1000 {
			t.Fatalf("trend today up = %d, want 1000", p.UpBytes)
		}
	}
}

// dashReq 以指定查询串调用一次仪表盘，返回解析后的响应。
func dashReq(t *testing.T, db *gorm.DB, query string) DashboardData {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard"+query, nil)
	d := &Deps{DB: db}
	d.AdminDashboard(c)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard%s = %d, want 200, body=%s", query, w.Code, w.Body.String())
	}
	var resp struct {
		Data DashboardData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return resp.Data
}

// TestAdminDashboardRankWindow 时间口径排行榜与节点流量分布（2026-09-17）：
// rank_period 三档（today/7d/month）驱动 user_rank 与 server_rank/server_breakdown 同源切换；
// 节点流量按 traffic_logs.inbound_id → inbounds.server_id 归集，而非入站累计计数器。
func TestAdminDashboardRankWindow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}

	now := time.Now()
	today := now.Format("2006-01-02")
	older := now.AddDate(0, 0, -2)
	olderDate := older.Format("2006-01-02")

	// 两台服务器、各一个入站；用户 1/2 分别落在 s1/s2 的入站上
	s1 := models.Server{Name: "节点一", Host: "1.1.1.1", NodeID: "n1", Secret: "s", Status: 1}
	s2 := models.Server{Name: "节点二", Host: "2.2.2.2", NodeID: "n2", Secret: "s", Status: 1}
	for _, s := range []*models.Server{&s1, &s2} {
		if err := db.Create(s).Error; err != nil {
			t.Fatalf("create server: %v", err)
		}
	}
	inb1 := models.Inbound{ServerID: s1.ID, Tag: "in-1", Protocol: "vless", Port: 443}
	inb2 := models.Inbound{ServerID: s2.ID, Tag: "in-2", Protocol: "vless", Port: 443}
	for _, i := range []*models.Inbound{&inb1, &inb2} {
		if err := db.Create(i).Error; err != nil {
			t.Fatalf("create inbound: %v", err)
		}
	}

	u1 := models.User{Email: "u1@x.com", UUID: "uuid-1", PasswordHash: "h", Role: models.RoleUser, Status: models.StatusActive, SubscribeToken: "t1"}
	u2 := models.User{Email: "u2@x.com", UUID: "uuid-2", PasswordHash: "h", Role: models.RoleUser, Status: models.StatusActive, SubscribeToken: "t2"}
	for _, u := range []*models.User{&u1, &u2} {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
	}

	logAt := func(uid, iid uint64, up int64, at time.Time) {
		if err := db.Create(&models.TrafficLog{
			UserID: uid, InboundID: iid, UpBytes: up,
			PeriodStart: at, PeriodEnd: at.Add(time.Hour),
		}).Error; err != nil {
			t.Fatalf("create log: %v", err)
		}
	}
	dayStart := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 8, 0, 0, 0, t.Location())
	}
	// 今日：u1 走 s1 的入站 100；u2 走 s2 的入站 300
	logAt(u1.ID, inb1.ID, 100, dayStart(now))
	logAt(u2.ID, inb2.ID, 300, dayStart(now))
	// 2 天前：u1 走 s1 的入站 1000（7d 覆盖、today 不覆盖）
	logAt(u1.ID, inb1.ID, 1000, dayStart(older))

	// 每日汇总与明细同值（避免 max 修正干扰窗口断言）
	for _, d := range []struct {
		uid  uint64
		date string
		up   int64
	}{{u1.ID, today, 100}, {u2.ID, today, 300}, {u1.ID, olderDate, 1000}} {
		if err := db.Create(&models.TrafficDaily{UserID: d.uid, Date: d.date, UpBytes: d.up}).Error; err != nil {
			t.Fatalf("create daily: %v", err)
		}
	}

	// ---- 今日：只看今日流量，u2(300) 领先 u1(100) ----
	todayData := dashReq(t, db, "?rank_period=today")
	if todayData.RankPeriod != "today" || todayData.RankLabel != "今日" {
		t.Fatalf("today 口径回显错误: period=%q label=%q", todayData.RankPeriod, todayData.RankLabel)
	}
	if len(todayData.UserRank) != 2 || todayData.UserRank[0].Email != "u2@x.com" || todayData.UserRank[0].TotalBytes != 300 {
		t.Fatalf("today 用户排行错误: %+v", todayData.UserRank)
	}
	if todayData.UserRank[1].Email != "u1@x.com" || todayData.UserRank[1].TotalBytes != 100 {
		t.Fatalf("today 用户排行第二位错误: %+v", todayData.UserRank[1])
	}
	// 节点榜：s2=300 > s1=100
	if len(todayData.ServerRank) != 2 || todayData.ServerRank[0].Name != "节点二" || todayData.ServerRank[0].TotalBytes != 300 {
		t.Fatalf("today 节点排行错误: %+v", todayData.ServerRank)
	}
	if todayData.ServerRank[1].Name != "节点一" || todayData.ServerRank[1].TotalBytes != 100 {
		t.Fatalf("today 节点排行第二位错误: %+v", todayData.ServerRank[1])
	}
	// 分布与排行同源：s1=100/(100+300)=25%
	var s1Pct float64
	for _, b := range todayData.ServerBreakdown {
		if b.ServerID == s1.ID {
			s1Pct = b.Percent
		}
	}
	if s1Pct < 24.9 || s1Pct > 25.1 {
		t.Fatalf("today 分布占比错误: s1=%.2f%% want 25%%", s1Pct)
	}

	// ---- 近 7 天：纳入 2 天前的 1000，u1(1100) 反超 u2(300) ----
	weekData := dashReq(t, db, "?rank_period=7d")
	if weekData.RankPeriod != "7d" || weekData.RankLabel != "近 7 天" {
		t.Fatalf("7d 口径回显错误: period=%q label=%q", weekData.RankPeriod, weekData.RankLabel)
	}
	if len(weekData.UserRank) != 2 || weekData.UserRank[0].Email != "u1@x.com" || weekData.UserRank[0].TotalBytes != 1100 {
		t.Fatalf("7d 用户排行错误: %+v", weekData.UserRank)
	}
	if len(weekData.ServerRank) == 0 || weekData.ServerRank[0].Name != "节点一" || weekData.ServerRank[0].TotalBytes != 1100 {
		t.Fatalf("7d 节点排行错误: %+v", weekData.ServerRank)
	}

	// ---- 近 30 天（同时兼容旧 month 参数）：纳入 2 天前的 1000，u1 为 1100 ----
	thirtyDayData := dashReq(t, db, "?rank_period=30d")
	if thirtyDayData.RankPeriod != "30d" || thirtyDayData.RankLabel != "近 30 天" {
		t.Fatalf("30d 口径回显错误: period=%q label=%q", thirtyDayData.RankPeriod, thirtyDayData.RankLabel)
	}
	var gotU1 int64
	for _, r := range thirtyDayData.UserRank {
		if r.Email == "u1@x.com" {
			gotU1 = r.TotalBytes
		}
	}
	if gotU1 != 1100 {
		t.Fatalf("30d 用户 u1 用量 = %d, want 1100", gotU1)
	}

	// 兼容旧参数 month 回退至 30d
	monthData := dashReq(t, db, "?rank_period=month")
	if monthData.RankPeriod != "30d" || monthData.RankLabel != "近 30 天" {
		t.Fatalf("month 别名口径回显错误: period=%q label=%q", monthData.RankPeriod, monthData.RankLabel)
	}

	// 缺省/非法参数回退今日，且不得 500
	defData := dashReq(t, db, "")
	if defData.RankPeriod != "today" {
		t.Fatalf("缺省口径应为 today，实际 %q", defData.RankPeriod)
	}
	if bad := dashReq(t, db, "?rank_period=bogus"); bad.RankPeriod != "today" {
		t.Fatalf("非法口径应回退 today，实际 %q", bad.RankPeriod)
	}
}

// TestAdminDashboardRankTodayUsesMaxNotSum 今日修正取 max(daily, logs) 而非相加：
// traffic_dailies 每 5 分钟聚合，最近窗口尚未落盘时 logs 领先——
// 榜单须取两者较大值，否则今日用量被双计。
func TestAdminDashboardRankTodayUsesMaxNotSum(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}
	now := time.Now()
	today := now.Format("2006-01-02")
	u := models.User{Email: "solo@x.com", UUID: "uuid-s", PasswordHash: "h", Role: models.RoleUser, Status: models.StatusActive, SubscribeToken: "ts"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	// 汇总落后于明细：daily=100（上一聚合周期），logs=250（已累计到当前）
	if err := db.Create(&models.TrafficDaily{UserID: u.ID, Date: today, UpBytes: 100}).Error; err != nil {
		t.Fatalf("create daily: %v", err)
	}
	if err := db.Create(&models.TrafficLog{
		UserID: u.ID, InboundID: 0, UpBytes: 250,
		PeriodStart: time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location()),
	}).Error; err != nil {
		t.Fatalf("create log: %v", err)
	}

	data := dashReq(t, db, "?rank_period=today")
	if len(data.UserRank) != 1 {
		t.Fatalf("应恰好 1 条排行，实际 %+v", data.UserRank)
	}
	if got := data.UserRank[0].TotalBytes; got != 250 {
		t.Fatalf("今日用量应取 max(daily=100, logs=250)=250，实际 %d（350=双计）", got)
	}
}

// TestAdminDashboardRelayInboundBreakdown 验证转发服务器（relay 入站）的流量被正确纳入流量分布饼图和排行，
// 且全站今日吞吐与用户排行不受 relay 内部流量（user_id=0）双计影响。
func TestAdminDashboardRelayInboundBreakdown(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}

	now := time.Now()
	periodStart := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())

	// 服务器 1：仅转发入口/落地服务器
	srv1 := models.Server{Name: "转发服务器", Host: "relay.host", Status: 1, NodeID: "node-relay-1"}
	if err := db.Create(&srv1).Error; err != nil {
		t.Fatal(err)
	}
	relayInb := models.Inbound{
		ServerID: srv1.ID, Tag: "in-relay-1", Protocol: "vless", Port: 20086,
		Type: models.InboundTypeRelay, InternalUUID: "relay-uuid-xyz", Enabled: true,
	}
	if err := db.Create(&relayInb).Error; err != nil {
		t.Fatal(err)
	}

	// 服务器 2：常规前台服务器
	srv2 := models.Server{Name: "常规节点", Host: "user.host", Status: 1, NodeID: "node-user-2"}
	if err := db.Create(&srv2).Error; err != nil {
		t.Fatal(err)
	}
	userInb := models.Inbound{
		ServerID: srv2.ID, Tag: "in-user-2", Protocol: "vless", Port: 20087,
		Type: models.InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&userInb).Error; err != nil {
		t.Fatal(err)
	}

	// 真实用户 1
	u1 := models.User{Email: "c1@test.com", UUID: "uuid-c1", PasswordHash: "h", Role: models.RoleUser, Status: models.StatusActive}
	if err := db.Create(&u1).Error; err != nil {
		t.Fatal(err)
	}

	// 写入流水：
	// 1. relay 入站流量（user_id = 0）：上行 4000，下行 6000，总计 10000
	if err := db.Create(&models.TrafficLog{
		UserID: 0, InboundID: relayInb.ID, UpBytes: 4000, DownBytes: 6000,
		PeriodStart: periodStart, PeriodEnd: now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 2. user 入站流量（user_id = u1.ID）：上行 10000，下行 10000，总计 20000
	if err := db.Create(&models.TrafficLog{
		UserID: u1.ID, InboundID: userInb.ID, UpBytes: 10000, DownBytes: 10000,
		PeriodStart: periodStart, PeriodEnd: now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	data := dashReq(t, db, "?rank_period=today")

	// 1. 验证 server_breakdown 包含两台服务器
	var s1Breakdown, s2Breakdown *ServerTrafficItem
	for i := range data.ServerBreakdown {
		if data.ServerBreakdown[i].ServerID == srv1.ID {
			s1Breakdown = &data.ServerBreakdown[i]
		}
		if data.ServerBreakdown[i].ServerID == srv2.ID {
			s2Breakdown = &data.ServerBreakdown[i]
		}
	}
	if s1Breakdown == nil || s2Breakdown == nil {
		t.Fatalf("server_breakdown must contain both srv1 and srv2, got: %+v", data.ServerBreakdown)
	}
	if s1Breakdown.TotalBytes != 10000 {
		t.Fatalf("srv1 total bytes = %d, want 10000", s1Breakdown.TotalBytes)
	}
	if s2Breakdown.TotalBytes != 20000 {
		t.Fatalf("srv2 total bytes = %d, want 20000", s2Breakdown.TotalBytes)
	}
	if s1Breakdown.Percent < 33.3 || s1Breakdown.Percent > 33.4 {
		t.Fatalf("srv1 percent = %f, want ~33.33%%", s1Breakdown.Percent)
	}

	// 2. 验证 server_rank 包含两台服务器，且 srv2 排第 1，srv1 排第 2
	if len(data.ServerRank) != 2 {
		t.Fatalf("server_rank len = %d, want 2", len(data.ServerRank))
	}
	if data.ServerRank[0].ServerID != srv2.ID || data.ServerRank[1].ServerID != srv1.ID {
		t.Fatalf("server_rank order wrong, got: %+v", data.ServerRank)
	}

	// 3. 验证全站今日吞吐仅包含真实用户流量（20000），不双计中转流量（10000）
	if data.Summary.TodayTrafficTotal != 20000 {
		t.Fatalf("today traffic total = %d, want 20000 (must not double-count relay)", data.Summary.TodayTrafficTotal)
	}

	// 4. 验证 user_rank 仅包含真实用户 u1，绝不包含 user_id=0
	if len(data.UserRank) != 1 || data.UserRank[0].UserID != u1.ID {
		t.Fatalf("user_rank must only contain u1, got: %+v", data.UserRank)
	}
}

// TestAdminDashboardForwardUserTraffic 验证自用代理流量计入今日总流量与服务器承载分布，消除口径不一致，且不混入商业用户套餐排行。
func TestAdminDashboardRealtime(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	srv1 := models.Server{ID: 101, Name: "香港-1", Host: "hk1.node", NodeID: "n-hk1", Secret: "s", Status: 1}
	srv2 := models.Server{ID: 102, Name: "日本-1", Host: "jp1.node", NodeID: "n-jp1", Secret: "s", Status: 0}
	if err := db.Create(&srv1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&srv2).Error; err != nil {
		t.Fatal(err)
	}

	h := nodegate.NewHub(db, nil, nil)
	// 注入 srv1 模拟在线与内存快照
	now := time.Now()
	h.SetOnlineForTest(srv1.ID, now)
	h.SetMetricsForTest(srv1.ID, &nodegate.NodeMetricsSnapshot{
		ServerID:    srv1.ID,
		CPU:         25.0,
		Mem:         1024 * 1024 * 500,
		MemTotal:    1024 * 1024 * 2000,
		Disk:        1024 * 1024 * 5000,
		DiskTotal:   1024 * 1024 * 50000,
		RxRate:      50 * 1024 * 1024,
		TxRate:      10 * 1024 * 1024,
		OnlineUsers: 4,
		XrayRunning: true,
		ReportedAt:  now,
	})

	// 注入 srv2 模拟离线节点在内存中的静态指标快照
	h.SetMetricsForTest(srv2.ID, &nodegate.NodeMetricsSnapshot{
		ServerID:    srv2.ID,
		CPU:         15.0,
		Mem:         1024 * 1024 * 300,
		MemTotal:    1024 * 1024 * 1000,
		Disk:        1024 * 1024 * 2000,
		DiskTotal:   1024 * 1024 * 20000,
		RxRate:      80 * 1024 * 1024, // 离线时会被置 0
		TxRate:      20 * 1024 * 1024,
		OnlineUsers: 2,
		XrayRunning: false,
		ReportedAt:  now.Add(-10 * time.Minute),
	})

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard?scope=realtime", nil)
	d := &Deps{DB: db, Hub: h}
	d.AdminDashboard(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int                   `json:"code"`
		Data DashboardRealtimeData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.TotalServers != 2 {
		t.Fatalf("total_servers = %d, want 2", resp.Data.TotalServers)
	}
	if resp.Data.OnlineServers != 1 {
		t.Fatalf("online_servers = %d, want 1", resp.Data.OnlineServers)
	}
	if resp.Data.RealtimeRxRate != 50*1024*1024 {
		t.Fatalf("realtime_rx_rate = %v, want 50MB/s", resp.Data.RealtimeRxRate)
	}
	if len(resp.Data.ServerMatrix) != 2 {
		t.Fatalf("server_matrix len = %d, want 2", len(resp.Data.ServerMatrix))
	}

	// 验证 srv2 (离线节点) 保留 CPU/Mem 静态硬件负载，但速率与在线人数归零
	var srv2Item *ServerMatrixItem
	for i := range resp.Data.ServerMatrix {
		if resp.Data.ServerMatrix[i].ID == srv2.ID {
			srv2Item = &resp.Data.ServerMatrix[i]
		}
	}
	if srv2Item == nil {
		t.Fatal("srv2 not in server_matrix")
	}
	if srv2Item.Status != 0 {
		t.Fatalf("srv2 status = %d, want 0 (offline)", srv2Item.Status)
	}
	if srv2Item.CPU != 15.0 || srv2Item.MemTotal != 1024*1024*1000 {
		t.Fatalf("srv2 CPU/Mem not preserved: CPU=%v, MemTotal=%v", srv2Item.CPU, srv2Item.MemTotal)
	}
	if srv2Item.RxRate != 0 || srv2Item.TxRate != 0 || srv2Item.OnlineUsers != 0 {
		t.Fatalf("srv2 offline rates/users not zeroed: Rx=%v, Users=%v", srv2Item.RxRate, srv2Item.OnlineUsers)
	}
}

// 服务器删除后历史流量仍按服务器归集（2026-10-25）。
// 这是删除语义改造的核心回归：旧实现用 traffic_logs JOIN inbounds，服务器一删入站随之消失，
// 明细被 INNER JOIN 过滤；新实现读 traffic_logs.server_id，必须仍能看到「已删除」条目。
func TestAdminDashboardKeepsDeletedServerTraffic(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}

	srv := models.Server{Name: "退场机", Host: "1.2.3.4", NodeID: "node-retired", Secret: "s"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}
	inb := models.Inbound{ServerID: srv.ID, Tag: "in-retired", Protocol: "vless", Type: models.InboundTypeUser, Port: 443, Enabled: true}
	if err := db.Create(&inb).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	now := time.Now().UTC()
	periodStart := now.Truncate(time.Hour)
	if err := db.Create(&models.TrafficLog{
		UserID: 1, ServerID: srv.ID, InboundID: inb.ID,
		UpBytes: 1024, DownBytes: 2048,
		PeriodStart: periodStart, PeriodEnd: now,
	}).Error; err != nil {
		t.Fatalf("create traffic log: %v", err)
	}
	// 迁移前旧行：server_id=0，只能靠 LEFT JOIN inbounds 回退归集。
	if err := db.Create(&models.TrafficLog{
		UserID: 2, ServerID: 0, InboundID: inb.ID,
		UpBytes: 100, DownBytes: 200,
		PeriodStart: periodStart, PeriodEnd: now,
	}).Error; err != nil {
		t.Fatalf("create legacy traffic log: %v", err)
	}

	deps := &Deps{DB: db}
	fetchDashboard := func() DashboardData {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard?rank_period=today", nil)
		deps.AdminDashboard(c)
		if w.Code != http.StatusOK {
			t.Fatalf("dashboard = %d, body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Data DashboardData `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return resp.Data
	}
	findItem := func(items []ServerTrafficItem) *ServerTrafficItem {
		for i := range items {
			if items[i].ServerID == srv.ID {
				return &items[i]
			}
		}
		return nil
	}

	// 删除前：新行按 server_id 归集、旧行按入站回退，两者都计入。
	beforeData := fetchDashboard()
	beforeItem := findItem(beforeData.ServerBreakdown)
	if beforeItem == nil || beforeItem.TotalBytes != 3372 {
		t.Fatalf("删除前分布 = %+v, want 3372（server_id 行 + 旧行回退）", beforeData.ServerBreakdown)
	}
	if beforeItem.Deleted {
		t.Fatal("未删除服务器不应标记 deleted")
	}

	delW := httptest.NewRecorder()
	delC, _ := gin.CreateTestContext(delW)
	delC.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/servers/1", nil)
	delC.Params = gin.Params{{Key: "id", Value: "1"}}
	deps.AdminDeleteServer(delC)
	if delW.Code != http.StatusOK {
		t.Fatalf("delete server = %d, body=%s", delW.Code, delW.Body.String())
	}

	resp := fetchDashboard()

	item := findItem(resp.ServerBreakdown)
	if item == nil {
		t.Fatalf("已删除服务器的流量未出现在分布中: %+v", resp.ServerBreakdown)
	}
	if !item.Deleted {
		t.Fatal("已删除服务器应标记 deleted=true")
	}
	// 删除后旧行（server_id=0 且入站已不存在）无法再归集，只剩新行 3072。
	if item.TotalBytes != 3072 {
		t.Fatalf("total_bytes = %d, want 3072（删除服务器不应丢 server_id 历史）", item.TotalBytes)
	}
	if item.Percent != 100 {
		t.Fatalf("percent = %v, want 100（唯一服务器应占 100%%）", item.Percent)
	}

	foundRank := false
	for _, r := range resp.ServerRank {
		if r.ServerID == srv.ID && r.Deleted {
			foundRank = true
		}
	}
	if !foundRank {
		t.Fatalf("已删除服务器未进入排行: %+v", resp.ServerRank)
	}

	// 健康度矩阵仍只列活跃服务器：归档服务器不能以「离线卡片」形式复活。
	for _, m := range resp.ServerMatrix {
		if m.ID == srv.ID {
			t.Fatal("归档服务器不应出现在健康度矩阵")
		}
	}
}

// TestAdminDashboardRevenueTrendAndBreakdown 验证收入分布与按日堆叠趋势：
// 仅统计已支付充值单（order_type=recharge & status=paid），按 rank_period 联动日期窗口与渠道拆色，
// 并排除待支付/已取消/套餐消费订单，避免实收现金流被重复或误计。
func TestAdminDashboardRevenueTrendAndBreakdown(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Setting{Key: "business_timezone", Value: "UTC"}).Error; err != nil {
		t.Fatalf("seed timezone: %v", err)
	}

	now := time.Now().UTC()
	todayAt := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)
	twoDaysAgoAt := todayAt.AddDate(0, 0, -2)

	paidTodayGift := todayAt
	paidTodayAlipay := todayAt.Add(time.Hour)
	paidOlderAlipay := twoDaysAgoAt
	paidOlderPlan := todayAt

	seedOrders := []models.Order{
		{
			OrderNo: "R-TODAY-GIFT", OrderType: models.OrderTypeRecharge, UserID: 1,
			AmountCents: 3000, PaymentMethod: models.PaymentMethodGiftCard, PaymentChannel: models.PaymentMethodGiftCard,
			Status: models.OrderPaid, PaidAt: &paidTodayGift,
		},
		{
			OrderNo: "R-TODAY-ALI", OrderType: models.OrderTypeRecharge, UserID: 1,
			AmountCents: 7000, PaymentMethod: "alipay", PaymentChannel: "alipay",
			Status: models.OrderPaid, PaidAt: &paidTodayAlipay,
		},
		{
			OrderNo: "R-OLDER-ALI", OrderType: models.OrderTypeRecharge, UserID: 2,
			AmountCents: 5000, PaymentMethod: "alipay", PaymentChannel: "alipay",
			Status: models.OrderPaid, PaidAt: &paidOlderAlipay,
		},
		// 干扰项：待支付充值、套餐余额购买，均不得计入实收现金流
		{
			OrderNo: "R-PENDING", OrderType: models.OrderTypeRecharge, UserID: 1,
			AmountCents: 9900, PaymentMethod: "alipay", PaymentChannel: "alipay",
			Status: models.OrderPending,
		},
		{
			OrderNo: "P-PAID", OrderType: models.OrderTypePlan, UserID: 1, PlanID: 1,
			AmountCents: 2000, PaymentMethod: models.PaymentMethodBalance, PaymentChannel: models.PaymentMethodBalance,
			Status: models.OrderPaid, PaidAt: &paidOlderPlan,
		},
	}
	for i := range seedOrders {
		if err := db.Create(&seedOrders[i]).Error; err != nil {
			t.Fatalf("seed order %s: %v", seedOrders[i].OrderNo, err)
		}
	}

	// 1. 今日口径：仅含今日两笔（alipay 7000=70%，gift_card 3000=30%），trend 长度为 1
	todayData := dashReq(t, db, "?rank_period=today")
	if len(todayData.RevenueTrend) != 1 {
		t.Fatalf("today revenue_trend len = %d, want 1", len(todayData.RevenueTrend))
	}
	if todayData.RevenueTrend[0].TotalCents != 10000 {
		t.Fatalf("today revenue total = %d, want 10000", todayData.RevenueTrend[0].TotalCents)
	}
	if len(todayData.RevenueBreakdown) != 2 {
		t.Fatalf("today revenue_breakdown len = %d, want 2: %+v", len(todayData.RevenueBreakdown), todayData.RevenueBreakdown)
	}
	if todayData.RevenueBreakdown[0].Channel != "alipay" || todayData.RevenueBreakdown[0].AmountCents != 7000 {
		t.Fatalf("top channel = %+v, want alipay 7000", todayData.RevenueBreakdown[0])
	}
	if todayData.RevenueBreakdown[1].Channel != "gift_card" || todayData.RevenueBreakdown[1].ChannelName != "卡密兑换" {
		t.Fatalf("second channel = %+v, want gift_card 卡密兑换", todayData.RevenueBreakdown[1])
	}

	// 2. 近 7 天口径：纳入 2 天前的 alipay 5000，trend 连续 7 天
	weekData := dashReq(t, db, "?rank_period=7d")
	if len(weekData.RevenueTrend) != 7 {
		t.Fatalf("7d revenue_trend len = %d, want 7", len(weekData.RevenueTrend))
	}
	if weekData.RevenueBreakdown[0].Channel != "alipay" || weekData.RevenueBreakdown[0].AmountCents != 12000 {
		t.Fatalf("7d alipay total = %+v, want 12000", weekData.RevenueBreakdown[0])
	}
	olderDateStr := twoDaysAgoAt.Format("2006-01-02")
	var foundOlder bool
	for _, pt := range weekData.RevenueTrend {
		if pt.Date == olderDateStr {
			foundOlder = true
			if pt.TotalCents != 5000 || len(pt.ByChannel) != 1 || pt.ByChannel[0].Channel != "alipay" {
				t.Fatalf("older day point = %+v, want 5000 alipay", pt)
			}
		}
	}
	if !foundOlder {
		t.Fatalf("7d revenue_trend missing %s", olderDateStr)
	}
}
