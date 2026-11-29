package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/api"
	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// TestAdminUserAutoRenewRoundTrip 回归测试：
// 管理员通过 AdminUpdateUser 开关自动续费后，管理端列表（AdminUsers）、
// 管理端详情（AdminUserDetail）与用户端（Me）三处返回口径必须一致，
// 且编辑其他字段（如 remark）不得意外重置未提交的自动续费开关。
func TestAdminUserAutoRenewRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.User{}))

	u := models.User{
		Email:             "renew-user@example.com",
		UUID:              "11111111-2222-3333-4444-555555555555",
		Role:              models.RoleUser,
		Status:            models.StatusActive,
		SubscribeToken:    "tok-renew",
		TrafficCycleStart: time.Now(),
	}
	require.NoError(t, db.Create(&u).Error)

	deps := &api.Deps{DB: db, Traffic: stubTraffic{}}
	r := gin.New()
	r.GET("/api/v1/admin/users", deps.AdminUsers)
	r.GET("/api/v1/admin/users/:id", deps.AdminUserDetail)
	r.PUT("/api/v1/admin/users/:id", deps.AdminUpdateUser)
	r.GET("/api/v1/user/me", func(c *gin.Context) {
		c.Set(middleware.CtxClaimsKey, &contracts.JWTClaims{UserID: u.ID, Role: models.RoleUser})
		deps.Me(c)
	})

	putUpdate := func(payload map[string]any) (expire, exhaust bool) {
		t.Helper()
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d", u.ID), bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

		var resp struct {
			Code int `json:"code"`
			Data struct {
				User struct {
					AutoRenewExpire  bool `json:"auto_renew_expire"`
					AutoRenewExhaust bool `json:"auto_renew_exhaust"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Equal(t, 0, resp.Code)
		return resp.Data.User.AutoRenewExpire, resp.Data.User.AutoRenewExhaust
	}

	assertAllViews := func(wantExpire, wantExhaust bool, step string) {
		t.Helper()

		// 1. 管理端列表 AdminUsers
		wList := httptest.NewRecorder()
		r.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, "/api/v1/admin/users", nil))
		require.Equal(t, http.StatusOK, wList.Code)
		var listResp struct {
			Code int `json:"code"`
			Data struct {
				Items []struct {
					ID               uint64 `json:"id"`
					AutoRenewExpire  *bool  `json:"auto_renew_expire"`
					AutoRenewExhaust *bool  `json:"auto_renew_exhaust"`
				} `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(wList.Body.Bytes(), &listResp))
		require.Equal(t, 0, listResp.Code)
		require.Len(t, listResp.Data.Items, 1)
		require.NotNil(t, listResp.Data.Items[0].AutoRenewExpire, "%s: AdminUsers 必须返回 auto_renew_expire 字段", step)
		require.NotNil(t, listResp.Data.Items[0].AutoRenewExhaust, "%s: AdminUsers 必须返回 auto_renew_exhaust 字段", step)
		assert.Equal(t, wantExpire, *listResp.Data.Items[0].AutoRenewExpire, "%s: AdminUsers auto_renew_expire", step)
		assert.Equal(t, wantExhaust, *listResp.Data.Items[0].AutoRenewExhaust, "%s: AdminUsers auto_renew_exhaust", step)

		// 2. 管理端详情 AdminUserDetail
		wDetail := httptest.NewRecorder()
		r.ServeHTTP(wDetail, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/admin/users/%d", u.ID), nil))
		require.Equal(t, http.StatusOK, wDetail.Code)
		var detailResp struct {
			Code int `json:"code"`
			Data struct {
				User struct {
					AutoRenewExpire  *bool `json:"auto_renew_expire"`
					AutoRenewExhaust *bool `json:"auto_renew_exhaust"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(wDetail.Body.Bytes(), &detailResp))
		require.Equal(t, 0, detailResp.Code)
		require.NotNil(t, detailResp.Data.User.AutoRenewExpire, "%s: AdminUserDetail 必须返回 auto_renew_expire 字段", step)
		require.NotNil(t, detailResp.Data.User.AutoRenewExhaust, "%s: AdminUserDetail 必须返回 auto_renew_exhaust 字段", step)
		assert.Equal(t, wantExpire, *detailResp.Data.User.AutoRenewExpire, "%s: AdminUserDetail auto_renew_expire", step)
		assert.Equal(t, wantExhaust, *detailResp.Data.User.AutoRenewExhaust, "%s: AdminUserDetail auto_renew_exhaust", step)

		// 3. 用户端 Me
		wMe := httptest.NewRecorder()
		r.ServeHTTP(wMe, httptest.NewRequest(http.MethodGet, "/api/v1/user/me", nil))
		require.Equal(t, http.StatusOK, wMe.Code)
		var meResp struct {
			Code int `json:"code"`
			Data struct {
				AutoRenewExpire  *bool `json:"auto_renew_expire"`
				AutoRenewExhaust *bool `json:"auto_renew_exhaust"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(wMe.Body.Bytes(), &meResp))
		require.Equal(t, 0, meResp.Code)
		require.NotNil(t, meResp.Data.AutoRenewExpire, "%s: Me 必须返回 auto_renew_expire 字段", step)
		require.NotNil(t, meResp.Data.AutoRenewExhaust, "%s: Me 必须返回 auto_renew_exhaust 字段", step)
		assert.Equal(t, wantExpire, *meResp.Data.AutoRenewExpire, "%s: Me auto_renew_expire", step)
		assert.Equal(t, wantExhaust, *meResp.Data.AutoRenewExhaust, "%s: Me auto_renew_exhaust", step)
	}

	// 初始态均为 false
	assertAllViews(false, false, "初始状态")

	// 管理员开启两个开关
	gotExpire, gotExhaust := putUpdate(map[string]any{
		"auto_renew_expire":  true,
		"auto_renew_exhaust": true,
	})
	assert.True(t, gotExpire)
	assert.True(t, gotExhaust)
	assertAllViews(true, true, "开启双开关后")

	// 仅更新备注（不携带 auto_renew_*）不应重置开关
	gotExpire, gotExhaust = putUpdate(map[string]any{
		"remark": "vip",
	})
	assert.True(t, gotExpire)
	assert.True(t, gotExhaust)
	assertAllViews(true, true, "仅更新备注后")

	// 管理员关闭其中一个、再关闭全部
	gotExpire, gotExhaust = putUpdate(map[string]any{
		"auto_renew_expire": false,
	})
	assert.False(t, gotExpire)
	assert.True(t, gotExhaust)
	assertAllViews(false, true, "仅关闭到期续费后")

	gotExpire, gotExhaust = putUpdate(map[string]any{
		"auto_renew_exhaust": false,
	})
	assert.False(t, gotExpire)
	assert.False(t, gotExhaust)
	assertAllViews(false, false, "关闭全部开关后")
}
