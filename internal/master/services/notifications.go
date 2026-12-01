package services

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
)

// 用户端通知来源与严重度常量（跨 api / billing 共用）。
const (
	UserNotifSourceSystem = "system"
	UserNotifSourceNotice = "notice"
	UserNotifSourceTicket = "ticket" // 预留

	UserNotifSeverityCritical = "critical"
	UserNotifSeverityHigh     = "high"
	UserNotifSeverityMedium   = "medium"
	UserNotifSeverityLow      = "low"

	// UserNotifReadRetentionDays 已读事件通知自动清理保留天数（未读事件不自动删）。
	UserNotifReadRetentionDays = 30
)

// UserNotificationInput 写入一条用户事件通知的参数。
type UserNotificationInput struct {
	UserID      uint64
	Source      string
	Severity    string
	Title       string
	Detail      string
	ActionPath  string
	ActionLabel string
}

// EmitUserNotification 写入一条用户端事件通知。
// 写入失败只记日志，绝不阻断核心交易/订阅事务。
func EmitUserNotification(db *gorm.DB, in UserNotificationInput) {
	if db == nil || in.UserID == 0 {
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = UserNotifSourceSystem
	}
	severity := strings.TrimSpace(in.Severity)
	if severity == "" {
		severity = UserNotifSeverityLow
	}
	row := models.UserNotification{
		UserID:      in.UserID,
		Source:      source,
		Severity:    severity,
		Title:       truncateRunes(title, 200),
		Detail:      truncateRunes(strings.TrimSpace(in.Detail), 500),
		ActionPath:  truncateRunes(strings.TrimSpace(in.ActionPath), 200),
		ActionLabel: truncateRunes(strings.TrimSpace(in.ActionLabel), 64),
	}
	if err := db.Create(&row).Error; err != nil {
		log.Printf("[notifications] 写入用户事件通知失败 user=%d title=%q: %v", in.UserID, row.Title, err)
	}
}

// PurgeExpiredUserNotifications 清理已读满 30 天的用户事件通知（未读事件保留）。
func PurgeExpiredUserNotifications(db *gorm.DB, now time.Time) (int64, error) {
	if db == nil {
		return 0, nil
	}
	cutoff := now.AddDate(0, 0, -UserNotifReadRetentionDays)
	res := db.Where("read_at IS NOT NULL AND read_at < ?", cutoff).Delete(&models.UserNotification{})
	return res.RowsAffected, res.Error
}

// StartUserNotificationCleanupCron 启动已读事件通知定时清理任务（每 6 小时一次）。
func StartUserNotificationCleanupCron(ctx context.Context, db *gorm.DB) {
	if db == nil {
		return
	}
	sweep := func() {
		n, err := PurgeExpiredUserNotifications(db, time.Now())
		if err != nil {
			log.Printf("[notifications] 清理过期已读事件通知失败: %v", err)
			return
		}
		if n > 0 {
			log.Printf("[notifications] 已自动清理 %d 条已读超过 %d 天的用户事件通知", n, UserNotifReadRetentionDays)
		}
	}
	sweep()
	ticker := time.NewTicker(6 * time.Hour)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// FormatCentsCNY 将分格式化为人民币金额（如 1990 → "¥19.90"，-500 → "-¥5.00"）。
func FormatCentsCNY(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s¥%d.%02d", sign, cents/100, cents%100)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
