package models

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupAuditTargetDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Setting{}, &User{}, &AuditLog{}))
	return db
}

func TestBackfillAuditTargetsV2(t *testing.T) {
	db := setupAuditTargetDB(t)
	u := User{Email: "alice@example.com", PasswordHash: "x", UUID: "u-1", SubscribeToken: "t-1"}
	require.NoError(t, db.Create(&u).Error)

	// 模拟已跑过 v1 回填的存量库
	require.NoError(t, upsertSetting(db, auditBackfillDoneKey, "1"))

	rows := []AuditLog{
		{
			OperatorType: "system",
			Action:       "subscription_expired",
			Category:     AuditCategoryBilling,
			Detail:       "套餐到期自动退订：用户 #1 套餐「标准月付」 #2（原因：未开启自动续费）",
		},
		{
			OperatorType: "system",
			Action:       "auto_renew",
			Category:     AuditCategoryBilling,
			Detail:       "自动续费触发（套餐到期）：用户 #1 套餐「标准月付」 #2 订单 ORD-1",
		},
		{
			OperatorType: "system",
			Action:       "servers.xray_start_failed",
			Category:     AuditCategoryServers,
			Detail:       "服务器「香港 01」(#3) xray 连续 5 次启动失败，已停止自动拉起：port in use",
		},
		{
			OperatorType: "user",
			OperatorID:   u.ID,
			Action:       "otp.enable",
			Category:     AuditCategoryAuth,
			Status:       200,
			Detail:       `{"v":2,"message":"开启两步验证","status":200}`,
		},
		{
			OperatorType: "admin",
			OperatorID:   u.ID,
			Action:       "media.:filename",
			Category:     AuditCategorySettings,
			Status:       200,
			Detail:       `{"v":2,"path":"/api/v1/admin/media/logo.png","params":{"filename":"logo.png"},"status":200}`,
		},
	}
	require.NoError(t, db.Create(&rows).Error)

	require.NoError(t, BackfillAuditTargets(db))

	var got []AuditLog
	require.NoError(t, db.Order("id ASC").Find(&got).Error)
	require.Len(t, got, 5)

	// 1. subscription_expired
	assert.Equal(t, "user", got[0].TargetType)
	assert.Equal(t, u.ID, got[0].TargetID)
	assert.Equal(t, "alice@example.com", got[0].TargetName)
	assert.Equal(t, 200, got[0].Status)

	// 2. auto_renew
	assert.Equal(t, "user", got[1].TargetType)
	assert.Equal(t, u.ID, got[1].TargetID)
	assert.Equal(t, "alice@example.com", got[1].TargetName)
	assert.Equal(t, 200, got[1].Status)

	// 3. servers.xray_start_failed
	assert.Equal(t, "server", got[2].TargetType)
	assert.Equal(t, uint64(3), got[2].TargetID)
	assert.Equal(t, "香港 01", got[2].TargetName)
	assert.Equal(t, 500, got[2].Status)

	// 4. 用户自助操作
	assert.Equal(t, "alice@example.com", got[3].OperatorName)
	assert.Equal(t, "user", got[3].TargetType)
	assert.Equal(t, u.ID, got[3].TargetID)
	assert.Equal(t, "alice@example.com", got[3].TargetName)

	// 5. media.:filename
	assert.Equal(t, "media", got[4].TargetType)
	assert.Equal(t, "logo.png", got[4].TargetName)

	// 版本号推进到 2，二次执行幂等
	assert.Equal(t, "2", readSettingValue(db, auditBackfillDoneKey))
	require.NoError(t, BackfillAuditTargets(db))
}
