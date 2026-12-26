package api

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
)

func newAuditQueryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.AuditLog{}))
	rows := []models.AuditLog{
		{OperatorType: "admin", OperatorID: 1, OperatorName: "a%b@x.com", Action: "users.:id", Category: "users",
			TargetType: "user", TargetID: 7, TargetName: "target_7@x.com", Status: 200, Detail: `{"v":2}`},
		{OperatorType: "admin", OperatorID: 2, OperatorName: "normal@x.com", Action: "servers.:id", Category: "servers",
			TargetType: "server", TargetID: 3, TargetName: "hk-main", Status: 400, Detail: `{"v":2,"status":400}`},
		{OperatorType: "user", OperatorID: 5, OperatorName: "user@x.com", Action: "auth.login", Category: "auth",
			Status: 200, Detail: `{"v":2,"message":"登录成功"}`},
	}
	require.NoError(t, db.Create(&rows).Error)
	return db
}

func auditQuery(t *testing.T, db *gorm.DB, rawQuery string) []models.AuditLog {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/admin/audit-logs"+rawQuery, nil)
	d := &Deps{DB: db}
	out, _, _, err := d.queryAuditLogs(c, 0, 1000, 0)
	require.NoError(t, err)
	return out
}

// LIKE 通配符必须转义：输入 % 或 _ 不能变成全表匹配。
func TestAuditKeywordEscaping(t *testing.T) {
	db := newAuditQueryDB(t)

	assert.Len(t, auditQuery(t, db, "?keyword=%25"), 1, "% 应只匹配含字面百分号的行")
	assert.Len(t, auditQuery(t, db, "?keyword=_"), 1, "_ 应只匹配含字面下划线的行")
	assert.Len(t, auditQuery(t, db, "?keyword=a%25b"), 1)
	assert.Len(t, auditQuery(t, db, "?keyword=normal"), 1)
}

// 关键词覆盖操作人快照与目标名快照：卡片上看到的邮箱/目标名都搜得到。
func TestAuditKeywordCoversSnapshots(t *testing.T) {
	db := newAuditQueryDB(t)

	got := auditQuery(t, db, "?keyword=normal@x.com")
	require.Len(t, got, 1)
	assert.Equal(t, "servers.:id", got[0].Action)

	got = auditQuery(t, db, "?keyword=hk-main")
	require.Len(t, got, 1)
	assert.EqualValues(t, 3, got[0].TargetID)
}

// 中文操作标题关键词能映射回对应 action 前缀（对齐 frontend auditRender.ts）。
func TestAuditKeywordMatchesChineseActionTitles(t *testing.T) {
	db := newAuditQueryDB(t)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "notices.:id", Category: "system", Status: 200, Detail: `{"v":2}`,
	}).Error)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "notice.create", Category: "system", Status: 200, Detail: `{"v":2,"method":"POST"}`,
	}).Error)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "notices.:id.toggle", Category: "system", Status: 200, Detail: `{"v":2}`,
	}).Error)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "notices.:id", Category: "system", Status: 200, Detail: `{"v":2,"method":"DELETE"}`,
	}).Error)

	got := auditQuery(t, db, "?keyword=发布")
	require.Len(t, got, 2)
	assert.Equal(t, "notice.create", got[0].Action)
	assert.Equal(t, "notices.:id", got[1].Action)

	got = auditQuery(t, db, "?keyword=更新公告")
	require.Len(t, got, 1)
	assert.Equal(t, "notices.:id", got[0].Action)

	got = auditQuery(t, db, "?keyword=删除系统公告")
	require.Len(t, got, 1)
	assert.Equal(t, `{"v":2,"method":"DELETE"}`, got[0].Detail)

	got = auditQuery(t, db, "?keyword=切换公告")
	require.Len(t, got, 1)
	assert.Equal(t, "notices.:id.toggle", got[0].Action)

	got = auditQuery(t, db, "?keyword=修改服务器")
	require.Len(t, got, 1)
	assert.Equal(t, "servers.:id", got[0].Action)

	got = auditQuery(t, db, "?keyword=账号登录")
	require.Len(t, got, 1)
	assert.Equal(t, "auth.login", got[0].Action)

	// 校验前端新增分支（如 Xray 报警）与摘要格式化文本（如礼品卡面值）也能直接搜到
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "system", OperatorID: 0,
		Action: "servers.1.xray_start_failed", Category: "servers", Status: 500, Detail: `{"v":2}`,
	}).Error)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "gift-cards", Category: "billing", Status: 200,
		Detail: `{"v":2,"method":"POST","body":{"count":5,"face_value_cents":10000}}`,
	}).Error)
	require.NoError(t, db.Create(&models.AuditLog{
		OperatorType: "admin", OperatorID: 1, OperatorName: "admin@x.com",
		Action: "certs", Category: "inbounds", Status: 200,
		Detail: `{"v":2,"method":"POST","body":{"domain":"a.example.com"}}`,
	}).Error)

	got = auditQuery(t, db, "?keyword=启动失败报警")
	require.Len(t, got, 1)
	assert.Equal(t, "servers.1.xray_start_failed", got[0].Action)

	got = auditQuery(t, db, "?keyword=¥100.00")
	require.Len(t, got, 1)
	assert.Equal(t, "gift-cards", got[0].Action)

	got = auditQuery(t, db, "?keyword=上传证书")
	require.Len(t, got, 1)
	assert.Equal(t, "certs", got[0].Action)
}

// 目标与结果筛选（v5 新增列）。
func TestAuditTargetAndResultFilters(t *testing.T) {
	db := newAuditQueryDB(t)

	assert.Len(t, auditQuery(t, db, "?target_type=user&target_id=7"), 1)
	assert.Len(t, auditQuery(t, db, "?result=fail"), 1)
	assert.Len(t, auditQuery(t, db, "?result=success"), 2)
	assert.Len(t, auditQuery(t, db, "?status=400"), 1)
	assert.Len(t, auditQuery(t, db, "?operator_name=user@x.com"), 1)
}

// CSV 身份列与列表同口径：名字 + #id（同邮箱重建后只能靠 id 区分）。
func TestAuditCSVRowIdentity(t *testing.T) {
	l := models.AuditLog{
		ID: 9, OperatorType: "admin", OperatorID: 4, OperatorName: "op@x.com",
		Action: "users.:id", Category: "users", TargetType: "user", TargetID: 43,
		TargetName: "dup@x.com", Status: 200, Detail: `{"v":2}`, IP: "127.0.0.1",
	}
	row := auditCSVRow(l, "")
	assert.Equal(t, "op@x.com #4", row[2])
	assert.Equal(t, "dup@x.com #43", row[5])
	assert.Equal(t, "200", row[6])

	// 没有名字时至少留 #id；两者都空则留空（如 settings 类无目标操作）
	l.TargetName = ""
	l.OperatorName = ""
	assert.Equal(t, "op@x.com #4", auditCSVRow(l, "op@x.com")[2], "回查到的操作人邮箱同样带 #id")
	assert.Equal(t, "#43", auditCSVRow(l, "")[5])
	l.OperatorID = 0
	l.TargetID = 0
	assert.Equal(t, "", auditCSVRow(l, "")[2])
	assert.Equal(t, "", auditCSVRow(l, "")[5])
}

// 列表截断：超过 8 KB 的 detail 缩到 8 KB 并打标记，完整内容走详情接口。
func TestAuditListDetailTruncated(t *testing.T) {
	long := ""
	for i := 0; i < 9000; i++ {
		long += "日志"
	}
	cut, truncated := truncateAuditDetail(long)
	assert.True(t, truncated)
	assert.LessOrEqual(t, len(cut), auditListDetailCap)
	assert.Equal(t, cut, string([]rune(cut)), "截断不得切出半个汉字")

	short, truncated := truncateAuditDetail(`{"v":2}`)
	assert.False(t, truncated)
	assert.Equal(t, `{"v":2}`, short)
}

// 来源 IP 筛选与反选（exclude_*）：支持单值、逗号多值、重复参数及组合过滤。
func TestAuditIPAndExcludeFilters(t *testing.T) {
	db := newAuditQueryDB(t)
	require.NoError(t, db.Create([]models.AuditLog{
		{OperatorType: "user", OperatorID: 10, OperatorName: "u1@x.com", Action: "auth.login", Category: "auth", Status: 200, IP: "1.1.1.1", Detail: `{"v":2}`},
		{OperatorType: "user", OperatorID: 11, OperatorName: "u2@x.com", Action: "auth.login", Category: "auth", Status: 200, IP: "2.2.2.2", Detail: `{"v":2}`},
		{OperatorType: "user", OperatorID: 12, OperatorName: "u3@x.com", Action: "auth.login", Category: "auth", Status: 401, IP: "2001:db8::1", Detail: `{"v":2}`},
	}).Error)

	// IPv4 / IPv6 精确匹配
	got := auditQuery(t, db, "?ip=1.1.1.1")
	require.Len(t, got, 1)
	assert.Equal(t, "u1@x.com", got[0].OperatorName)

	got = auditQuery(t, db, "?ip=2001:db8::1")
	require.Len(t, got, 1)
	assert.Equal(t, "u3@x.com", got[0].OperatorName)

	// 典型场景：查找异常登录 IP（category=auth 且排除已知 IP）
	got = auditQuery(t, db, "?category=auth&exclude_ip=1.1.1.1,2.2.2.2")
	require.Len(t, got, 2) // 2001:db8::1 以及无 IP 的原有 auth.login
	for _, row := range got {
		assert.NotEqual(t, "1.1.1.1", row.IP)
		assert.NotEqual(t, "2.2.2.2", row.IP)
	}

	// 重复参数形式的 exclude_ip
	got = auditQuery(t, db, "?category=auth&exclude_ip=1.1.1.1&exclude_ip=2001:db8::1")
	require.Len(t, got, 2)

	// 其他字段反选
	got = auditQuery(t, db, "?exclude_category=auth,servers")
	require.Len(t, got, 1)
	assert.Equal(t, "users", got[0].Category)

	got = auditQuery(t, db, "?category=auth&exclude_result=fail")
	for _, row := range got {
		assert.Less(t, row.Status, 400)
	}

	got = auditQuery(t, db, "?exclude_operator_name=u1@x.com,u2@x.com&category=auth")
	require.Len(t, got, 2)

	got = auditQuery(t, db, "?exclude_status=400,401")
	for _, row := range got {
		assert.NotEqual(t, 400, row.Status)
		assert.NotEqual(t, 401, row.Status)
	}
}
