package models

import "time"

// NotificationDismissal 用户/管理员对某条派生提醒或系统公告的已读/隐藏记录（两端共用，AdminID 存 user_id）。
//
// 派生提醒与公告本身不单独落收件箱表，由当前状态现算；
//   - 命中 key && fingerprint && !Hidden：展示为已读（沉底）；
//   - 命中 key && fingerprint && Hidden：从收件箱列表隐藏（用户/管理员手动删除已读项）；
//   - 当条件升级（例如到期 7 天进入 3 天、公告被编辑 updated_at 变化）时指纹变化，自动恢复未读并重新展示。
type NotificationDismissal struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	AdminID     uint64    `gorm:"uniqueIndex:idx_notification_dismissal_admin_key,priority:1" json:"admin_id"`
	Key         string    `gorm:"size:128;uniqueIndex:idx_notification_dismissal_admin_key,priority:2" json:"key"`
	Fingerprint string    `gorm:"size:64" json:"fingerprint"`
	Hidden      bool      `gorm:"not null;default:false" json:"hidden"`
	CreatedAt   time.Time `json:"created_at"`
}

// TableName 显式命名，避免 GORM 复数化规则变化影响存量表。
func (NotificationDismissal) TableName() string { return "notification_dismissals" }

// UserNotification 用户端事件类通知（账务/订阅/管理端调账等瞬时事件落库，预留 ticket 等扩展来源）。
// 已读事件由后台定时任务在 read_at 满 30 天后自动清理；未读事件长期保留。
type UserNotification struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	UserID      uint64     `gorm:"index:idx_user_notif_user_created,priority:1" json:"user_id"`
	Source      string     `gorm:"size:32;not null;default:'system'" json:"source"` // system | ticket(预留)
	Severity    string     `gorm:"size:16;not null;default:'low'" json:"severity"`  // critical | high | medium | low
	Title       string     `gorm:"size:200;not null" json:"title"`
	Detail      string     `gorm:"size:500" json:"detail"`
	ActionPath  string     `gorm:"size:200" json:"action_path"`
	ActionLabel string     `gorm:"size:64" json:"action_label"`
	ReadAt      *time.Time `gorm:"index" json:"read_at,omitempty"`
	CreatedAt   time.Time  `gorm:"index:idx_user_notif_user_created,priority:2" json:"created_at"`
}

// TableName 显式命名，避免 GORM 复数化规则变化。
func (UserNotification) TableName() string { return "user_notifications" }
