package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/models"
)

func TestAdminReorderServerOutbounds(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	srv := models.Server{
		Name: "S1", Host: "1.1.1.1", NodeID: "n1", Secret: "s", Status: 1,
		DefaultOutboundTag: "direct",
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	EnsureDefaultServerOutbounds(db, srv.ID)

	var direct, blocked models.ServerOutbound
	if err := db.Where("server_id = ? AND tag = ?", srv.ID, "direct").First(&direct).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("server_id = ? AND tag = ?", srv.ID, "blocked").First(&blocked).Error; err != nil {
		t.Fatal(err)
	}
	proxy := models.ServerOutbound{
		ServerID: srv.ID, Tag: "proxy-a", Protocol: "freedom", Enabled: true, Priority: 2,
	}
	disabled := models.ServerOutbound{
		ServerID: srv.ID, Tag: "disabled-top", Protocol: "freedom", Enabled: true, Priority: 3,
	}
	if err := db.Create(&proxy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&disabled).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&disabled).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	callReorder := func(ids []uint64) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"ids": ids})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(srv.ID, 10)}}
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/servers/1/outbounds/order", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		deps.AdminReorderServerOutbounds(c)
		return w
	}

	// 1. 缺行必须返回 400 且不修改顺序
	if w := callReorder([]uint64{direct.ID, proxy.ID}); w.Code != http.StatusBadRequest {
		t.Fatalf("stale reorder want 400, got %d body=%s", w.Code, w.Body.String())
	}

	// 2. 把已停用出站拖到首位、proxy-a 排第二：
	//    priority 按完整数组下标落库，default_outbound_tag 应同步为首个【已启用】出站 proxy-a。
	order := []uint64{disabled.ID, proxy.ID, direct.ID, blocked.ID}
	if w := callReorder(order); w.Code != http.StatusOK {
		t.Fatalf("reorder want 200, got %d body=%s", w.Code, w.Body.String())
	}

	var got []models.ServerOutbound
	if err := db.Where("server_id = ?", srv.ID).Order("priority ASC, id ASC").Find(&got).Error; err != nil {
		t.Fatal(err)
	}
	for i, wantID := range order {
		if got[i].ID != wantID || got[i].Priority != i {
			t.Fatalf("pos %d: got id=%d priority=%d, want id=%d priority=%d", i, got[i].ID, got[i].Priority, wantID, i)
		}
	}

	var gotSrv models.Server
	if err := db.First(&gotSrv, srv.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotSrv.DefaultOutboundTag != "proxy-a" {
		t.Fatalf("default_outbound_tag = %q, want %q", gotSrv.DefaultOutboundTag, "proxy-a")
	}
}

func TestAdminCreateServerRoutingRuleDefaultPriority(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	srv := models.Server{
		Name: "S1", Host: "1.1.1.1", NodeID: "n1", Secret: "s", Status: 1,
		DefaultOutboundTag: "direct",
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	// 故意让出站最大 priority = 10，确保新建路由规则不会误读 ServerOutbound 表。
	if err := db.Create(&models.ServerOutbound{
		ServerID: srv.ID, Tag: "direct", Protocol: "freedom", Enabled: true, Priority: 10,
	}).Error; err != nil {
		t.Fatal(err)
	}

	callCreate := func(domain string) models.ServerRoutingRule {
		body, _ := json.Marshal(map[string]any{
			"outbound_tag": "direct",
			"domain":       domain,
		})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(srv.ID, 10)}}
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/servers/1/routing", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		deps.AdminCreateServerRoutingRule(c)
		if w.Code != http.StatusOK {
			t.Fatalf("create routing rule want 200, got %d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Data struct {
				Rule models.ServerRoutingRule `json:"rule"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data.Rule
	}

	// 场景 1：0 条路由规则（尽管出站有 priority=10）→ 应从 0 开始
	r1 := callCreate("domain:example.com")
	if r1.Priority != 0 {
		t.Fatalf("first routing rule priority = %d, want 0", r1.Priority)
	}

	// 场景 2：已有路由规则 priority=5（小于出站 priority=10）→ 应追加为 6
	if err := db.Model(&models.ServerRoutingRule{}).Where("id = ?", r1.ID).Update("priority", 5).Error; err != nil {
		t.Fatal(err)
	}
	r2 := callCreate("domain:example.org")
	if r2.Priority != 6 {
		t.Fatalf("second routing rule priority = %d, want 6", r2.Priority)
	}
}
