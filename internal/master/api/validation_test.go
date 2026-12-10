package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
)

func validationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&models.Server{}, &models.Inbound{}, &models.Plan{},
		&models.ServerOutbound{}, &models.ServerRoutingRule{},
		&models.PermissionGroup{}, &models.User{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedServer(t *testing.T, db *gorm.DB) models.Server {
	t.Helper()
	s := models.Server{Name: "srv", Host: "127.0.0.1", NodeID: "node-1", Secret: "secret-1"}
	if err := db.Create(&s).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}
	return s
}

func TestAdminUpdatePlanRejectsNegativeValues(t *testing.T) {
	db := validationTestDB(t)
	plan := models.Plan{Name: "p", PriceCents: 100, TrafficGB: 10, DurationDays: 30}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.PUT("/api/v1/admin/plans/:id", d.AdminUpdatePlan)
	id := strconv.FormatUint(plan.ID, 10)

	for _, body := range []string{
		`{"price_cents":-1}`,
		`{"traffic_gb":-5}`,
		`{"duration_days":-1}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/plans/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s => HTTP %d, want 400", body, w.Code)
		}
	}
	var after models.Plan
	db.First(&after, plan.ID)
	if after.PriceCents != 100 || after.TrafficGB != 10 || after.DurationDays != 30 {
		t.Fatalf("无效的值不应入库: %+v", after)
	}
}

func TestAdminCreateInboundSemanticValidation(t *testing.T) {
	db := validationTestDB(t)
	srv := seedServer(t, db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/inbounds", d.AdminCreateInbound)
	sid := strconv.FormatUint(srv.ID, 10)

	bad := []string{
		`{"server_id":` + sid + `,"tag":"bad-port","protocol":"vless","port":70000}`,
		`{"server_id":` + sid + `,"tag":"bad-type","protocol":"vless","port":443,"type":"magic"}`,
		`{"server_id":` + sid + `,"tag":"bad-flow","protocol":"vless","port":443,"flow":"magic"}`,
		`{"server_id":` + sid + `,"tag":"bad-uds-non-vless","protocol":"hysteria","port":0,"listen":"/dev/shm/hy2.sock"}`,
		`{"server_id":` + sid + `,"tag":"bad-uds-path","protocol":"vless","port":0,"listen":"/dev/shm/a.sock,0999"}`,
	}
	for _, body := range bad {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/inbounds", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s => HTTP %d, want 400, resp=%s", body, w.Code, w.Body.String())
		}
	}
}

// TestAdminCreateInboundRejectsUnsupportedProtocol vmess/trojan/ss 订阅导出未实现，
// 创建时直接拒绝（P1-6），避免"能建但订阅静默丢弃"。
func TestAdminCreateInboundRejectsUnsupportedProtocol(t *testing.T) {
	db := validationTestDB(t)
	srv := seedServer(t, db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/inbounds", d.AdminCreateInbound)
	sid := strconv.FormatUint(srv.ID, 10)

	for _, proto := range []string{"vmess", "trojan", "ss"} {
		body := `{"server_id":` + sid + `,"tag":"proto-` + proto + `","protocol":"` + proto + `","port":443}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/inbounds", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("protocol=%s => HTTP %d, want 400, resp=%s", proto, w.Code, w.Body.String())
		}
	}
}

// TestAdminCreateUserValidatesRefs 创建用户时 plan_id/permission_group_id 必须存在（P1-5），
// 且邮箱统一小写化落库（与 Register/AdminUpdateUser 对齐）。
func TestAdminCreateUserValidatesRefs(t *testing.T) {
	db := validationTestDB(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/users", d.AdminCreateUser)

	// 缺失引用 → 400
	bad := []string{
		`{"email":"u1@x.com","password":"password123","plan_id":99999}`,
		`{"email":"u1@x.com","password":"password123","permission_group_id":99999}`,
	}
	for _, body := range bad {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s => HTTP %d, want 400, resp=%s", body, w.Code, w.Body.String())
		}
	}

	// 合法引用 + 邮箱大小写归一 → 200 且引用生效
	plan := models.Plan{Name: "p1", PriceCents: 100, TrafficGB: 100, DurationDays: 30}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	pg := models.PermissionGroup{Name: "pg1"}
	if err := db.Create(&pg).Error; err != nil {
		t.Fatal(err)
	}
	body := `{"email":"Foo@X.COM","password":"password123","plan_id":` +
		strconv.FormatUint(plan.ID, 10) + `,"permission_group_id":` + strconv.FormatUint(pg.ID, 10) + `}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid refs => HTTP %d, want 200, resp=%s", w.Code, w.Body.String())
	}
	var created models.User
	if err := db.Where("email = ?", "foo@x.com").First(&created).Error; err != nil {
		t.Fatalf("邮箱未小写化落库: %v", err)
	}
	if created.PlanID != plan.ID || created.PermissionGroupID != pg.ID {
		t.Fatalf("引用未生效: plan=%d pg=%d", created.PlanID, created.PermissionGroupID)
	}
}

// TestAdminUpdateUserValidatesRefs 更新用户时 plan_id/permission_group_id 必须存在（P1-5）；
// 0 表示无套餐/跟随套餐，放行。
func TestAdminUpdateUserValidatesRefs(t *testing.T) {
	db := validationTestDB(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.PUT("/api/v1/admin/users/:id", d.AdminUpdateUser)

	u := models.User{
		Email: "u@x.com",
		UUID: "11111111-1111-1111-1111-111111111111", Status: models.StatusActive,
	}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatUint(u.ID, 10)

	assert := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("body=%s => HTTP %d, want %d, resp=%s", body, w.Code, want, w.Body.String())
		}
	}
	assert(`{"plan_id":99999}`, http.StatusBadRequest)
	assert(`{"permission_group_id":99999}`, http.StatusBadRequest)
	assert(`{"plan_id":0}`, http.StatusOK) // 0 = 无套餐语义，放行

	plan := models.Plan{Name: "p1", PriceCents: 100, TrafficGB: 100, DurationDays: 30}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	assert(`{"plan_id":`+strconv.FormatUint(plan.ID, 10)+`}`, http.StatusOK)
	var updated models.User
	if err := db.First(&updated, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.PlanID != plan.ID {
		t.Fatalf("更新后 plan_id = %d, want %d", updated.PlanID, plan.ID)
	}
}

func TestAdminCreateRoutingRuleValidatesOutbound(t *testing.T) {
	db := validationTestDB(t)
	srv := seedServer(t, db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/servers/:id/routing", d.AdminCreateServerRoutingRule)

	body := `{"outbound_tag":"missing","rule_json":"{\"domain\":[\"example.com\"]}"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/servers/"+strconv.FormatUint(srv.ID, 10)+"/routing", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing outbound => HTTP %d, want 400", w.Code)
	}
}

func TestAdminCreateOutboundTagUnique(t *testing.T) {
	db := validationTestDB(t)
	srv := seedServer(t, db)
	if err := db.Create(&models.ServerOutbound{ServerID: srv.ID, Tag: "proxy", Protocol: "freedom", SettingsJSON: `{}`}).Error; err != nil {
		t.Fatalf("create outbound: %v", err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/servers/:id/outbounds", d.AdminCreateServerOutbound)

	body := `{"tag":"proxy","protocol":"freedom","settings_json":"{}"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/servers/"+strconv.FormatUint(srv.ID, 10)+"/outbounds", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate tag => HTTP %d, want 400, resp=%s", w.Code, w.Body.String())
	}
}

func TestAdminPlanDescriptionCreateAndUpdate(t *testing.T) {
	db := validationTestDB(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	d := &Deps{DB: db}
	r.POST("/api/v1/admin/plans", d.AdminCreatePlan)
	r.PUT("/api/v1/admin/plans/:id", d.AdminUpdatePlan)

	// Create with description
	createBody := `{"name":"VIP Plan","description":"Line 1\nLine 2","price_cents":5000,"traffic_gb":100,"duration_days":30}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/plans", strings.NewReader(createBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create plan => HTTP %d, resp=%s", w.Code, w.Body.String())
	}

	var plan models.Plan
	if err := db.First(&plan, "name = ?", "VIP Plan").Error; err != nil {
		t.Fatalf("find plan: %v", err)
	}
	if plan.Description != "Line 1\nLine 2" {
		t.Fatalf("plan description = %q, want %q", plan.Description, "Line 1\nLine 2")
	}

	// Update description
	updateBody := `{"description":"Updated description line"}`
	idStr := strconv.FormatUint(plan.ID, 10)
	req2 := httptest.NewRequest(http.MethodPut, "/api/v1/admin/plans/"+idStr, strings.NewReader(updateBody))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("update plan => HTTP %d, resp=%s", w2.Code, w2.Body.String())
	}

	db.First(&plan, plan.ID)
	if plan.Description != "Updated description line" {
		t.Fatalf("updated plan description = %q, want %q", plan.Description, "Updated description line")
	}
}
