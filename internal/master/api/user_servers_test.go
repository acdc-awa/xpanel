package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/api"
	"github.com/acdc-awa/xpanel/internal/models"
)

// TestUserServersOmitsHost 验证用户端节点可用性：
// 1) 只返回勾选 show_in_availability=true 的服务器（默认关闭不返回）；
// 2) 按 sort_order ASC, id ASC 排序；
// 3) 设置 public_name 时优先对外展示且不泄露内部机器名；
// 4) 响应绝不暴露真实 Host/IP。
func TestUserServersOmitsHost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.Server{}))

	user := models.User{
		Email: "user@example.com", UUID: "uuid-u1", SubscribeToken: "sub-u1",
		Role: models.RoleUser, Status: models.StatusActive,
		TrafficCycleStart: time.Now(),
	}
	require.NoError(t, db.Create(&user).Error)

	now := time.Now()
	srvHidden := models.Server{
		Name: "Internal-Relay", Host: "198.51.100.1", Location: "CN", NodeID: "n-hide", Secret: "s",
		SortOrder: 0, ShowInAvailability: false, LastSeenAt: &now,
	}
	srvSecond := models.Server{
		Name: "Tokyo-01", Host: "203.0.113.88", Location: "JP", NodeID: "n-jp", Secret: "s",
		SortOrder: 2, ShowInAvailability: true, LastSeenAt: &now,
	}
	srvFirst := models.Server{
		Name: "sgp-prod-secret-01", PublicName: "新加坡直连", Host: "203.0.113.99", Location: "SG", NodeID: "n-sg", Secret: "s",
		SortOrder: 1, ShowInAvailability: true, LastSeenAt: &now,
	}
	require.NoError(t, db.Create(&srvHidden).Error)
	require.NoError(t, db.Create(&srvSecond).Error)
	require.NoError(t, db.Create(&srvFirst).Error)

	deps := &api.Deps{DB: db}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("claims", &contracts.JWTClaims{UserID: user.ID, Role: models.RoleUser, Type: "access"})
		c.Next()
	})
	r.GET("/api/v1/user/servers", deps.UserServers)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/user/servers", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Data.Items, 2, "未勾选展示的服务器不得返回")

	// 排序应跟随 sort_order ASC：srvFirst(1) 在前，srvSecond(2) 在后
	assert.Equal(t, "新加坡直连", resp.Data.Items[0]["name"])
	assert.Equal(t, "新加坡直连", resp.Data.Items[0]["public_name"])
	assert.Equal(t, "Tokyo-01", resp.Data.Items[1]["name"])
	assert.Equal(t, "", resp.Data.Items[1]["public_name"])

	for _, item := range resp.Data.Items {
		_, hasHost := item["host"]
		assert.False(t, hasHost, "用户端响应不得暴露服务器 host 字段")
	}
	body := w.Body.String()
	assert.NotContains(t, body, "203.0.113.88")
	assert.NotContains(t, body, "203.0.113.99")
	assert.NotContains(t, body, "198.51.100.1")
	assert.NotContains(t, body, "sgp-prod-secret-01", "设置对外展示名后不得泄露内部机器名")
}
