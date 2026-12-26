package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
)

func newAuditPolicyTestEnv(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Setting{}, &models.AuditLog{}, &models.TrafficLog{}, &models.NodeReport{}, &models.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	deps := &Deps{DB: db}
	r := gin.New()
	admin := r.Group("/api/v1/admin")
	admin.Use(middleware.Audit(db))
	admin.GET("/data/log-stats", deps.AdminLogStats)
	admin.GET("/data/audit-cleanup-preview", deps.AdminAuditCleanupPreview)
	admin.POST("/data/logs/cleanup", deps.AdminCleanupLogs)
	admin.PUT("/data/audit-policy", deps.AdminUpdateAuditPolicy)
	admin.POST("/inbounds", func(c *gin.Context) { c.JSON(200, gin.H{"code": 0}) })
	admin.POST("/servers/command", func(c *gin.Context) { c.JSON(200, gin.H{"code": 0}) })
	admin.POST("/plans", func(c *gin.Context) { c.JSON(200, gin.H{"code": 0}) })
	return r, db
}

func makeTestRetentionMap(def int) map[string]int {
	m := make(map[string]int, len(models.AllAuditCategories()))
	for _, c := range models.AllAuditCategories() {
		m[c.Code] = def
	}
	return m
}

func TestAuditPolicyEndpointsAndMiddleware(t *testing.T) {
	r, db := newAuditPolicyTestEnv(t)

	// 1. 拒绝关闭 billing
	badBody, _ := json.Marshal(models.AuditPolicy{
		DisabledCategories: []string{"billing"},
		RetentionDays:      makeTestRetentionMap(180),
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/data/audit-policy", bytes.NewReader(badBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when disabling billing, got %d body=%s", w.Code, w.Body.String())
	}

	// 2. 保存策略：关闭 inbounds 与 settings，忽略 restart_xray，并设置完整分类保留天数
	ret := makeTestRetentionMap(180)
	ret["inbounds"] = 7
	ret["billing"] = 365
	okBody, _ := json.Marshal(models.AuditPolicy{
		DisabledCategories: []string{"inbounds", "settings"},
		SkipRestartXray:    true,
		RetentionDays:      ret,
	})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/data/audit-policy", bytes.NewReader(okBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	// 3. 触发各类请求：inbounds 与 restart_xray 应跳过；plans、upgrade_xray 与受保护的 audit-policy 必须留痕
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v1/admin/inbounds", `{}`},
		{"/api/v1/admin/servers/command", `{"type":"restart_xray"}`},
		{"/api/v1/admin/servers/command", `{"type":"upgrade_xray"}`},
		{"/api/v1/admin/plans", `{}`},
	} {
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
	}

	var rows []models.AuditLog
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("find audit logs: %v", err)
	}
	want := []struct {
		action string
		status int
	}{
		{"data.audit-policy", http.StatusBadRequest},
		{"data.audit-policy", http.StatusOK},
		{"servers.command", http.StatusOK},
		{"plans", http.StatusOK},
	}
	if len(rows) != len(want) {
		t.Fatalf("expected %d audit rows, got %d: %+v", len(want), len(rows), rows)
	}
	for i, w := range want {
		if rows[i].Action != w.action || rows[i].Status != w.status {
			t.Fatalf("row %d: expected (%s, %d), got (%s, %d)", i, w.action, w.status, rows[i].Action, rows[i].Status)
		}
	}

	// 4. 服务侧 LogEvent 同样遵守策略
	svc := &services.AuditService{DB: db}
	svc.LogEvent(services.AuditEvent{OperatorType: "admin", Action: "inbounds.1", Status: 200})
	svc.LogEvent(services.AuditEvent{OperatorType: "user", Action: "order.pay_balance", Status: 200})
	var cntInb, cntBill int64
	db.Model(&models.AuditLog{}).Where("action = ?", "inbounds.1").Count(&cntInb)
	db.Model(&models.AuditLog{}).Where("action = ?", "order.pay_balance").Count(&cntBill)
	if cntInb != 0 || cntBill != 1 {
		t.Fatalf("unexpected service LogEvent counts: inbounds=%d billing=%d", cntInb, cntBill)
	}
}

func TestCleanupAuditLogsPreviewByCategoryAndRetention(t *testing.T) {
	r, db := newAuditPolicyTestEnv(t)
	now := time.Now().UTC()
	seed := []models.AuditLog{
		{Action: "inbounds.1", Category: models.AuditCategoryInbounds, CreatedAt: now.AddDate(0, 0, -10)},
		{Action: "inbounds.2", Category: models.AuditCategoryInbounds, CreatedAt: now.AddDate(0, 0, -2)},
		{Action: "plans.1", Category: models.AuditCategoryBilling, CreatedAt: now.AddDate(0, 0, -10)},
		{Action: "legacy.empty", Category: "", CreatedAt: now.AddDate(0, 0, -10)},
		{Action: "other.1", Category: models.AuditCategoryOther, CreatedAt: now.AddDate(0, 0, -10)},
	}
	if err := db.Create(&seed).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	cutoff := now.AddDate(0, 0, -5).Format("2006-01-02")

	// 预览接口：应精确统计截止日前各分类条数（空分类归入 other）
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/data/audit-cleanup-preview?before="+cutoff, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("preview expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var prev struct {
		Data struct {
			Total  int64            `json:"total"`
			Counts map[string]int64 `json:"counts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &prev); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if prev.Data.Total != 4 || prev.Data.Counts["inbounds"] != 1 || prev.Data.Counts["billing"] != 1 || prev.Data.Counts["other"] != 2 {
		t.Fatalf("unexpected preview data: %+v", prev.Data)
	}

	// 非 audit_logs 传 categories 应拒绝
	badBody := `{"table":"node_reports","before":"` + now.Format("2006-01-02") + `","categories":["inbounds"]}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/data/logs/cleanup", bytes.NewBufferString(badBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-audit categories, got %d", w.Code)
	}

	// 按分类清理 inbounds + other（应同时清掉空分类历史行，且保留 billing 与 2 天内的 inbounds）
	body := `{"table":"audit_logs","before":"` + cutoff + `","categories":["inbounds","other"]}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/data/logs/cleanup", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Deleted int64 `json:"deleted"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Deleted != 3 {
		t.Fatalf("expected 3 deleted (old inbound + other + empty), got %d", resp.Data.Deleted)
	}

	// 测试按分类自动保留天数（inbounds=1 天，billing=30 天）
	ret := makeTestRetentionMap(180)
	ret[models.AuditCategoryInbounds] = 1
	ret[models.AuditCategoryBilling] = 30
	if err := models.SaveAuditPolicy(db, models.AuditPolicy{RetentionDays: ret}); err != nil {
		t.Fatalf("save policy: %v", err)
	}
	deleted, err := services.CleanupExpiredAuditLogs(db, now)
	if err != nil {
		t.Fatalf("cleanup expired: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 expired inbound deleted, got %d", deleted)
	}
	var billLeft int64
	db.Model(&models.AuditLog{}).Where("category = ?", models.AuditCategoryBilling).Count(&billLeft)
	if billLeft != 1 {
		t.Fatalf("expected billing log preserved, got %d", billLeft)
	}
}
