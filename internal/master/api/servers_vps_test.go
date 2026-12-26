package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/config"
	"github.com/acdc-awa/xpanel/internal/models"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

func vpsDeps(t *testing.T) *Deps {
	t.Helper()
	return &Deps{DB: setupTestDB(t), Cfg: config.Default()}
}

type vpsServerResp struct {
	Code int `json:"code"`
	Data struct {
		Server serverView `json:"server"`
	} `json:"data"`
}

func createServerReq(t *testing.T, deps *Deps, body map[string]any) (int, serverView) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal create body: %v", err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/servers", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminCreateServer(c)

	var resp vpsServerResp
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Data.Server
}

func updateServerReq(t *testing.T, deps *Deps, id uint64, body map[string]any) (int, serverView) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal update body: %v", err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(id, 10)}}
	c.Request = httptest.NewRequest(http.MethodPut, "/admin/servers/"+strconv.FormatUint(id, 10), bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminUpdateServer(c)

	var resp vpsServerResp
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Data.Server
}

func TestServerVPSFields_CreateAndUpdate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	deps := vpsDeps(t)

	// 1. 创建带有 VPS 资产与独立网卡重置规则的服务器
	code, srv := createServerReq(t, deps, map[string]any{
		"name":             "Tokyo-01",
		"host":             "tokyo01.example.com",
		"location":         "日本东京",
		"remark":           "软银线路",
		"expire_at":        "2026-10-15",
		"price":            "年付 $49.99",
		"idc_address":      "https://bwh88.net",
		"nic_reset_mode":   "monthly",
		"nic_reset_anchor": "2026-10-15 14:30",
	})
	if code != http.StatusOK {
		t.Fatalf("AdminCreateServer status = %d", code)
	}
	if srv.Name != "Tokyo-01" || srv.Price != "年付 $49.99" || srv.IDCAddress != "https://bwh88.net" || srv.ExpireAt != "2026-10-15" {
		t.Fatalf("create fields mismatch: %+v", srv)
	}
	if srv.NICResetMode != "monthly" || srv.NICResetAnchor != "2026-10-15 14:30" {
		t.Fatalf("create nic reset mismatch: %+v", srv)
	}
	serverID := srv.ID

	// 2. 更新 VPS 字段
	code, srvUpdated := updateServerReq(t, deps, serverID, map[string]any{
		"price":       "月付 ¥35.00",
		"idc_address": "https://console.cloud.tencent.com",
		"expire_at":   "2026-11-01",
	})
	if code != http.StatusOK {
		t.Fatalf("AdminUpdateServer status = %d", code)
	}
	if srvUpdated.Price != "月付 ¥35.00" || srvUpdated.IDCAddress != "https://console.cloud.tencent.com" || srvUpdated.ExpireAt != "2026-11-01" {
		t.Fatalf("update fields mismatch: %+v", srvUpdated)
	}

	// 3. 清空到期日（expire_at: null）
	code, cleared := updateServerReq(t, deps, serverID, map[string]any{"expire_at": nil})
	if code != http.StatusOK || cleared.ExpireAt != "" {
		t.Fatalf("clear expire_at failed: code=%d exp=%q", code, cleared.ExpireAt)
	}

	// 4. 三元语义：重新设置后，未提及 expire_at 的更新不应改动它
	code, _ = updateServerReq(t, deps, serverID, map[string]any{"expire_at": "2026-12-31"})
	if code != http.StatusOK {
		t.Fatalf("re-set expire_at status = %d", code)
	}
	code, untouched := updateServerReq(t, deps, serverID, map[string]any{"remark": "只改备注"})
	if code != http.StatusOK || untouched.ExpireAt != "2026-12-31" {
		t.Fatalf("partial update must not touch expire_at: code=%d exp=%q", code, untouched.ExpireAt)
	}
}

func TestServerVPSFields_DateNormalization(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"标准写法", "2026-10-15", "2026-10-15"},
		{"未补零", "2026-1-5", "2026-01-05"},
		{"斜杠分隔", "2026/10/15", "2026-10-15"},
		{"两侧空格", "  2026-10-15  ", "2026-10-15"},
		{"旧客户端完整时间戳保留到分", "2026-10-15T16:00:00Z", "2026-10-15 16:00"},
		{"空格分隔的时间戳保留到分", "2026-10-15 16:00:00", "2026-10-15 16:00"},
		{"日期加时分", "2026-10-15 16:30", "2026-10-15 16:30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := vpsDeps(t)
			code, srv := createServerReq(t, deps, map[string]any{
				"name":      "Node",
				"host":      "node.example.com",
				"expire_at": tc.in,
			})
			if code != http.StatusOK {
				t.Fatalf("create status = %d", code)
			}
			if srv.ExpireAt != tc.want {
				t.Errorf("expire_at %q → got %q, want %q", tc.in, srv.ExpireAt, tc.want)
			}
		})
	}
}

func TestServerVPSFields_InvalidDateFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	deps := vpsDeps(t)
	for _, bad := range []string{"invalid-date-string", "2026-02-30", "2026-13-01", "2026-10", "abc", "2026-10-15 25:00", "2026-10-15 16:99"} {
		code, _ := createServerReq(t, deps, map[string]any{
			"name":      "Bad",
			"host":      "bad.example.com",
			"expire_at": bad,
		})
		if code != http.StatusBadRequest {
			t.Errorf("expire_at %q: expected 400, got %d", bad, code)
		}
	}
}

func TestServerVPSFields_DateIndependentOfLocalTimezone(t *testing.T) {
	orig := time.Local
	defer func() { time.Local = orig }()

	const in = `"2026-10-15"`
	for _, tz := range []*time.Location{
		time.UTC,
		time.FixedZone("UTC+8", 8*3600),
		time.FixedZone("UTC-5", -5*3600),
		time.FixedZone("UTC+14", 14*3600),
	} {
		time.Local = tz
		got, err := parseExpireDate(json.RawMessage(in))
		if err != nil {
			t.Fatalf("local=%s: parseExpireDate(%s) error: %v", tz, in, err)
		}
		if got != "2026-10-15" {
			t.Errorf("local=%s: got %q, want 2026-10-15", tz, got)
		}
	}
}
