package api

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
)

// 服务器列表的网卡周期流量 + 额度进度（1000 进制 GB，精确到分钟，含本周期手动校准）。
func TestAdminServersNICTrafficAndCalibration(t *testing.T) {
	deps := vpsDeps(t)
	if err := services.SetSetting(deps.DB, services.SettingBusinessTimezone, "UTC"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	start1 := now.Add(-10 * 24 * time.Hour)
	const gb = services.NICBytesPerGB // 1,000,000,000

	s1 := models.Server{Name: "s1", Host: "h1", NodeID: "n1", Secret: "x",
		NICResetMode: services.NICResetModeFixedDays, NICResetAnchor: start1.Format("2006-01-02 15:04"),
		NICResetDays: 30, NICQuotaGB: 100, NICQuotaDirection: "total"}
	s2 := models.Server{Name: "s2", Host: "h2", NodeID: "n2", Secret: "x",
		NICResetMode: services.NICResetModeFixedDays, NICResetAnchor: now.Add(-40 * 24 * time.Hour).Format("2006-01-02 15:04"),
		NICResetDays: 30}
	s3 := models.Server{Name: "s3", Host: "h3", NodeID: "n3", Secret: "x",
		NICResetMode: services.NICResetModeFixedDays, NICResetAnchor: start1.Format("2006-01-02 15:04"),
		NICResetDays: 30, NICQuotaGB: 100, NICQuotaDirection: "rx"}
	s4 := models.Server{Name: "s4", Host: "h4", NodeID: "n4", Secret: "x",
		NICResetMode: services.NICResetModeFixedDays, NICResetAnchor: start1.Format("2006-01-02 15:04"),
		NICResetDays: 30, NICQuotaGB: 100, NICQuotaDirection: "max"}
	for _, s := range []*models.Server{&s1, &s2, &s3, &s4} {
		if err := deps.DB.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}

	rows := []models.ServerNICTraffic{
		// s1：周期外 1 分钟前（999GB）+ 周期内 3GB 下行 + 3GB 上行
		{ServerID: s1.ID, BucketStart: start1.Add(-time.Minute).Unix(), RxBytes: 999 * gb},
		{ServerID: s1.ID, BucketStart: start1.Unix(), RxBytes: 1 * gb},
		{ServerID: s1.ID, BucketStart: now.Add(-2 * time.Hour).Unix(), TxBytes: 3 * gb},
		{ServerID: s1.ID, BucketStart: now.Add(-time.Hour).Unix(), RxBytes: 2 * gb},
		// s2：只有 1 小时前的数据，周期起点更早 → partial
		{ServerID: s2.ID, BucketStart: now.Add(-time.Hour).Unix(), RxBytes: 1 * gb},
		// s3：额度只看 rx
		{ServerID: s3.ID, BucketStart: now.Add(-time.Hour).Unix(), RxBytes: 80 * gb, TxBytes: 1 * gb},
		// s4：额度看双向较大值，tx 超额
		{ServerID: s4.ID, BucketStart: now.Add(-time.Hour).Unix(), RxBytes: 20 * gb, TxBytes: 120 * gb},
	}
	for i := range rows {
		if err := deps.DB.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/servers", nil)
	deps.AdminServers(c)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			Items []serverView `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v body=%s", err, w.Body.String())
	}
	byID := map[uint64]serverView{}
	for _, v := range resp.Data.Items {
		byID[v.ID] = v
	}

	t1 := byID[s1.ID].NICTraffic
	if t1 == nil {
		t.Fatal("s1 缺少 nic_traffic")
	}
	if t1.RxBytes != 3*gb || t1.TxBytes != 3*gb || t1.TotalBytes != 6*gb {
		t.Fatalf("s1 用量 = %+v, want rx=3GB tx=3GB total=6GB", t1)
	}
	if t1.CycleStart != start1.Format("2006-01-02 15:04") || t1.CycleEnd != start1.AddDate(0, 0, 30).Format("2006-01-02 15:04") {
		t.Fatalf("s1 周期 = %s → %s", t1.CycleStart, t1.CycleEnd)
	}
	if t1.Partial {
		t.Fatalf("s1 不应为 partial: %+v", t1)
	}
	if t1.QuotaGB != 100 || t1.QuotaBytes != 100*gb || t1.QuotaUsedBytes != 6*gb ||
		math.Abs(t1.QuotaPercent-6) > 0.05 || t1.QuotaState != "ok" {
		t.Fatalf("s1 额度 = %+v", t1)
	}

	t2 := byID[s2.ID].NICTraffic
	if t2 == nil || !t2.Partial {
		t.Fatalf("s2 应为 partial: %+v", t2)
	}

	t3 := byID[s3.ID].NICTraffic
	if t3 == nil || t3.QuotaDirection != "rx" || t3.QuotaUsedBytes != 80*gb ||
		math.Abs(t3.QuotaPercent-80) > 0.05 || t3.QuotaState != "warning" {
		t.Fatalf("s3 额度 = %+v", t3)
	}

	t4 := byID[s4.ID].NICTraffic
	if t4 == nil || t4.QuotaDirection != "max" || t4.QuotaUsedBytes != 120*gb ||
		math.Abs(t4.QuotaPercent-120) > 0.05 || t4.QuotaState != "exceeded" {
		t.Fatalf("s4 额度 = %+v", t4)
	}

	// 测试本周期手动校准（把 s1 实测 6GB 校准到 50GB，再清除恢复 6GB）
	calReq := func(payload map[string]any) *nicTrafficView {
		raw, _ := json.Marshal(payload)
		rw := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rw)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(s1.ID, 10)}}
		ctx.Request = httptest.NewRequest(http.MethodPut, "/admin/servers/1/nic-calibration", bytes.NewReader(raw))
		ctx.Request.Header.Set("Content-Type", "application/json")
		deps.AdminCalibrateServerNIC(ctx)
		if rw.Code != http.StatusOK {
			t.Fatalf("calibrate status=%d body=%s", rw.Code, rw.Body.String())
		}
		var cr struct {
			Data struct {
				NICTraffic *nicTrafficView `json:"nic_traffic"`
			} `json:"data"`
		}
		_ = json.Unmarshal(rw.Body.Bytes(), &cr)
		return cr.Data.NICTraffic
	}

	calView := calReq(map[string]any{"mode": "total", "used_gb": 50})
	if !calView.Calibrated || calView.TotalBytes != 50*gb || calView.RawRxBytes+calView.RawTxBytes != 6*gb {
		t.Fatalf("校准后应为 50GB（原始仍为 6GB）: %+v", calView)
	}
	clearedView := calReq(map[string]any{"clear": true})
	if clearedView.Calibrated || clearedView.TotalBytes != 6*gb {
		t.Fatalf("清除校准后应恢复 6GB: %+v", clearedView)
	}
}

// 创建/更新接口：独立重置模式与网卡覆盖列表校验。
func TestServerNICCycleValidation(t *testing.T) {
	deps := vpsDeps(t)

	// fixed_days 缺起点或天数非法 → 400
	code, _ := createServerReq(t, deps, map[string]any{
		"name": "bad", "host": "h", "nic_reset_mode": "fixed_days", "nic_reset_days": 30,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("fixed_days 无起点应 400，实际 %d", code)
	}

	code, srv := createServerReq(t, deps, map[string]any{
		"name": "good", "host": "h",
		"nic_reset_mode":      "fixed_days",
		"nic_reset_anchor":    "2026-11-01 14:30",
		"nic_reset_days":      30,
		"nic_interfaces":      []string{"eth0", "ens4"},
		"nic_quota_gb":        2000,
		"nic_quota_direction": "tx",
	})
	if code != http.StatusOK {
		t.Fatalf("create 失败: %d", code)
	}
	if srv.NICResetMode != "fixed_days" || srv.NICResetAnchor != "2026-11-01 14:30" || srv.NICResetDays != 30 ||
		srv.NICQuotaGB != 2000 || srv.NICQuotaDirection != "tx" || len(srv.NICInterfaces) != 2 {
		t.Fatalf("create 回显 = %+v", srv)
	}

	// 只传天数、沿用库内锚点 → 合法
	code, _ = updateServerReq(t, deps, srv.ID, map[string]any{"nic_reset_days": 60})
	if code != http.StatusOK {
		t.Fatalf("沿用锚点改天数应成功，实际 %d", code)
	}

	// 切换回自然月 08:00 并清空网卡覆盖
	code, srv2 := updateServerReq(t, deps, srv.ID, map[string]any{
		"nic_reset_mode":   "natural_month",
		"nic_reset_anchor": "08:00",
		"nic_interfaces":   []string{},
	})
	if code != http.StatusOK {
		t.Fatalf("切换自然月应成功，实际 %d", code)
	}
	if srv2.NICResetMode != "natural_month" || srv2.NICResetAnchor != "08:00" || srv2.NICResetDays != 0 || len(srv2.NICInterfaces) != 0 {
		t.Fatalf("切换自然月回显不符: %+v", srv2)
	}

	// 非法模式直接拒绝
	code, _ = updateServerReq(t, deps, srv.ID, map[string]any{"nic_reset_mode": "weekly"})
	if code != http.StatusBadRequest {
		t.Fatalf("非法模式应 400，实际 %d", code)
	}

	// 网卡覆盖列表按排序规范化：顺序不同视作一致
	code, srv3 := updateServerReq(t, deps, srv.ID, map[string]any{
		"nic_interfaces": []string{"ens4", "eth0"},
	})
	if code != http.StatusOK {
		t.Fatalf("更新网卡列表失败: %d", code)
	}
	if len(srv3.NICInterfaces) != 2 || srv3.NICInterfaces[0] != "ens4" || srv3.NICInterfaces[1] != "eth0" {
		t.Fatalf("网卡列表应排序为 [ens4 eth0]: %+v", srv3.NICInterfaces)
	}
}

// 回归测试：校准 mode 非法返回 400（避免静默按 total=0 清零），同周期改额度口径自动清除旧校准。
func TestAdminCalibrateServerNIC_InvalidModeAndDirectionReset(t *testing.T) {
	deps := vpsDeps(t)
	if err := services.SetSetting(deps.DB, services.SettingBusinessTimezone, "UTC"); err != nil {
		t.Fatal(err)
	}
	const gb = services.NICBytesPerGB
	now := time.Now().UTC().Truncate(time.Minute)
	srv := models.Server{
		Name: "cal-test", Host: "h", NodeID: "n-cal", Secret: "x",
		NICResetMode:      services.NICResetModeNaturalMonth,
		NICResetAnchor:    "00:00",
		NICQuotaGB:        100,
		NICQuotaDirection: "total",
	}
	if err := deps.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	if err := deps.DB.Create(&models.ServerNICTraffic{
		ServerID: srv.ID, BucketStart: now.Add(-time.Hour).Unix(), RxBytes: 4 * gb, TxBytes: 6 * gb,
	}).Error; err != nil {
		t.Fatal(err)
	}

	callCal := func(payload map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(payload)
		rw := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rw)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(srv.ID, 10)}}
		ctx.Request = httptest.NewRequest(http.MethodPut, "/admin/servers/1/nic-calibration", bytes.NewReader(raw))
		ctx.Request.Header.Set("Content-Type", "application/json")
		deps.AdminCalibrateServerNIC(ctx)
		return rw
	}

	// 非法 mode 必须返回 400，不得静默清零
	if rw := callCal(map[string]any{"mode": "tot", "rx_gb": 10, "tx_gb": 20}); rw.Code != http.StatusBadRequest {
		t.Fatalf("非法校准 mode 应返回 400，实际 %d body=%s", rw.Code, rw.Body.String())
	}

	// 正常按 total 校准至 50GB
	if rw := callCal(map[string]any{"mode": "total", "used_gb": 50}); rw.Code != http.StatusOK {
		t.Fatalf("正常校准失败: %d body=%s", rw.Code, rw.Body.String())
	}

	// 同周期内修改 nic_quota_direction（total → rx）应自动清除旧校准偏移
	code, updated := updateServerReq(t, deps, srv.ID, map[string]any{"nic_quota_direction": "rx"})
	if code != http.StatusOK {
		t.Fatalf("修改额度口径失败: %d", code)
	}
	if updated.NICQuotaDirection != "rx" {
		t.Fatalf("额度口径应更新为 rx: %+v", updated)
	}
	var got models.Server
	if err := deps.DB.First(&got, srv.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.NICCalCycleStart != "" || got.NICCalRxOffset != 0 || got.NICCalTxOffset != 0 {
		t.Fatalf("变更额度口径后应清除本周期校准: start=%q rxOff=%d txOff=%d",
			got.NICCalCycleStart, got.NICCalRxOffset, got.NICCalTxOffset)
	}
}
