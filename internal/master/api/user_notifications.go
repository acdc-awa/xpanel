package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

const (
	// userPlanExpiringWindowDays 用户套餐到期预警窗口（天）。
	userPlanExpiringWindowDays = 7
	// userEventNotifLimit 单次拉取用户事件通知的最大条数。
	userEventNotifLimit = 100
)

// userNotificationItem 用户端通知收件箱条目（聚合派生状态提醒 + 落库事件 + 系统公告）。
type userNotificationItem struct {
	Key         string `json:"key"`
	Source      string `json:"source"`   // system | notice | ticket(预留)
	Severity    string `json:"severity"` // critical | high | medium | low
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	ActionPath  string `json:"action_path,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
	NoticeID    uint64 `json:"notice_id,omitempty"`
	Read        bool   `json:"read"`
	CreatedAt   string `json:"created_at,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// UserListNotifications GET /api/v1/user/notifications
// 聚合当前用户的系统状态提醒、落库事件通知与已发布系统公告（不含使用指南），未读置顶、已读沉底。
func (d *Deps) UserListNotifications(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	items := d.buildUserNotifications(uid)
	unread := 0
	for _, it := range items {
		if !it.Read {
			unread++
		}
	}
	util.OK(c, gin.H{
		"items":        items,
		"total":        len(items),
		"unread_count": unread,
		"generated_at": time.Now().Format(time.RFC3339),
	})
}

// UserMarkNotificationRead POST /api/v1/user/notifications/:key/read
// 标记单条用户通知已读：event:<id> 更新 user_notifications.read_at（校验归属）；
// 其余派生/公告 key 写入 notification_dismissals。
func (d *Deps) UserMarkNotificationRead(c *gin.Context) {
	key := strings.TrimSpace(c.Param("key"))
	if key == "" || len(key) > 128 {
		util.BadRequest(c, "无效的通知 ID")
		return
	}
	uid := middleware.CurrentUser(c)

	if strings.HasPrefix(key, "event:") {
		idStr := strings.TrimPrefix(key, "event:")
		eventID, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil || eventID == 0 {
			util.BadRequest(c, "无效的事件通知 ID")
			return
		}
		var row models.UserNotification
		if err := d.DB.Where("id = ? AND user_id = ?", eventID, uid).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				util.Fail(c, http.StatusNotFound, "通知不存在")
				return
			}
			log.Printf("[notifications] 查询用户事件通知失败: %v", err)
			util.Fail(c, http.StatusInternalServerError, "标记已读失败")
			return
		}
		if row.ReadAt == nil {
			now := time.Now().UTC()
			if err := d.DB.Model(&models.UserNotification{}).
				Where("id = ? AND user_id = ? AND read_at IS NULL", eventID, uid).
				Update("read_at", now).Error; err != nil {
				log.Printf("[notifications] 更新用户事件已读状态失败: %v", err)
				util.Fail(c, http.StatusInternalServerError, "标记已读失败")
				return
			}
		}
		util.OK(c, gin.H{"read": true})
		return
	}

	// 派生提醒与系统公告：核对当前生效指纹
	fingerprint := ""
	for _, item := range d.buildUserDerivedAndNoticeItems(uid) {
		if item.Key == key {
			fingerprint = item.Fingerprint
			break
		}
	}
	if fingerprint == "" {
		if err := d.DB.Where("admin_id = ? AND key = ?", uid, key).Delete(&models.NotificationDismissal{}).Error; err != nil {
			log.Printf("[notifications] 清理用户已读记录失败: %v", err)
		}
		util.OK(c, gin.H{"read": false})
		return
	}

	if err := upsertNotificationRead(d.DB, uid, key, fingerprint); err != nil {
		log.Printf("[notifications] 写入用户已读记录失败: %v", err)
		util.Fail(c, http.StatusInternalServerError, "标记已读失败")
		return
	}
	util.OK(c, gin.H{"read": true})
}

// UserMarkAllNotificationsRead POST /api/v1/user/notifications/read-all
// 批量标记当前用户所有未读事件、派生提醒与系统公告为已读。
func (d *Deps) UserMarkAllNotificationsRead(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	derived := d.buildUserDerivedAndNoticeItems(uid)
	now := time.Now().UTC()
	var marked int64

	err := d.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.UserNotification{}).
			Where("user_id = ? AND read_at IS NULL", uid).
			Update("read_at", now)
		if res.Error != nil {
			return res.Error
		}
		marked += res.RowsAffected

		for _, item := range derived {
			if err := upsertNotificationRead(tx, uid, item.Key, item.Fingerprint); err != nil {
				return err
			}
		}
		marked += int64(len(derived))
		return nil
	})
	if err != nil {
		log.Printf("[notifications] 用户批量标记已读失败: %v", err)
		util.Fail(c, http.StatusInternalServerError, "批量标记已读失败")
		return
	}
	util.OK(c, gin.H{"marked": marked})
}

// UserDeleteNotification DELETE /api/v1/user/notifications/:key
// 删除单条已读用户通知：
//   - event:<id>：校验归属与已读状态后物理删除；
//   - 派生提醒/系统公告：在当前条件指纹匹配且已读的前提下置 hidden=true（从收件箱隐藏，不影响首页公告栏，条件升级或公告编辑后自动重现）。
func (d *Deps) UserDeleteNotification(c *gin.Context) {
	key := strings.TrimSpace(c.Param("key"))
	if key == "" || len(key) > 128 {
		util.BadRequest(c, "无效的通知 ID")
		return
	}
	uid := middleware.CurrentUser(c)

	if strings.HasPrefix(key, "event:") {
		idStr := strings.TrimPrefix(key, "event:")
		eventID, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil || eventID == 0 {
			util.BadRequest(c, "无效的事件通知 ID")
			return
		}
		var row models.UserNotification
		if err := d.DB.Where("id = ? AND user_id = ?", eventID, uid).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				util.Fail(c, http.StatusNotFound, "通知不存在")
				return
			}
			log.Printf("[notifications] 查询用户事件通知失败: %v", err)
			util.Fail(c, http.StatusInternalServerError, "删除通知失败")
			return
		}
		if row.ReadAt == nil {
			util.BadRequest(c, "仅支持删除已读通知")
			return
		}
		if err := d.DB.Where("id = ? AND user_id = ?", eventID, uid).Delete(&models.UserNotification{}).Error; err != nil {
			log.Printf("[notifications] 删除用户事件通知失败: %v", err)
			util.Fail(c, http.StatusInternalServerError, "删除通知失败")
			return
		}
		util.OK(c, gin.H{"deleted": true})
		return
	}

	fingerprint := ""
	for _, item := range d.buildUserDerivedAndNoticeItems(uid) {
		if item.Key == key {
			fingerprint = item.Fingerprint
			break
		}
	}
	if fingerprint == "" {
		if err := d.DB.Where("admin_id = ? AND key = ?", uid, key).Delete(&models.NotificationDismissal{}).Error; err != nil {
			log.Printf("[notifications] 清理用户已读记录失败: %v", err)
		}
		util.OK(c, gin.H{"deleted": true})
		return
	}

	_, notRead, err := hideReadNotification(d.DB, uid, key, fingerprint)
	if err != nil {
		log.Printf("[notifications] 隐藏用户已读通知失败: %v", err)
		util.Fail(c, http.StatusInternalServerError, "删除通知失败")
		return
	}
	if notRead {
		util.BadRequest(c, "仅支持删除已读通知")
		return
	}
	util.OK(c, gin.H{"deleted": true})
}

// UserClearReadNotifications POST /api/v1/user/notifications/clear-read
// 清空当前用户已读通知；支持 scope（query 或 JSON body）：all（默认）| system | notice。
func (d *Deps) UserClearReadNotifications(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	scope := strings.TrimSpace(c.Query("scope"))
	if scope == "" && c.Request.ContentLength > 0 {
		var body struct {
			Scope string `json:"scope"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			scope = strings.TrimSpace(body.Scope)
		}
	}
	switch scope {
	case "", "all":
		scope = "all"
	case "system", "notice":
	default:
		util.BadRequest(c, "无效的清空范围")
		return
	}

	derived := d.buildUserDerivedAndNoticeItems(uid)
	states := loadNotificationStates(d.DB, uid)
	var keysToHide []string
	for _, item := range derived {
		if scope == "notice" && item.Source != services.UserNotifSourceNotice {
			continue
		}
		if scope == "system" && item.Source == services.UserNotifSourceNotice {
			continue
		}
		if st, ok := states[item.Key]; ok && st.Fingerprint == item.Fingerprint && !st.Hidden {
			keysToHide = append(keysToHide, item.Key)
		}
	}

	var deleted int64
	err := d.DB.Transaction(func(tx *gorm.DB) error {
		if scope == "all" || scope == "system" {
			res := tx.Where("user_id = ? AND read_at IS NOT NULL", uid).Delete(&models.UserNotification{})
			if res.Error != nil {
				return res.Error
			}
			deleted += res.RowsAffected
		}
		if len(keysToHide) > 0 {
			res := tx.Model(&models.NotificationDismissal{}).
				Where("admin_id = ? AND key IN ? AND hidden = ?", uid, keysToHide, false).
				Update("hidden", true)
			if res.Error != nil {
				return res.Error
			}
			deleted += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		log.Printf("[notifications] 清空用户已读通知失败: %v", err)
		util.Fail(c, http.StatusInternalServerError, "清空已读失败")
		return
	}
	util.OK(c, gin.H{"deleted": deleted})
}

func (d *Deps) buildUserNotifications(uid uint64) []userNotificationItem {
	if d.DB == nil || uid == 0 {
		return nil
	}

	states := loadNotificationStates(d.DB, uid)
	derived := d.buildUserDerivedAndNoticeItems(uid)
	visibleDerived := make([]userNotificationItem, 0, len(derived))
	for _, it := range derived {
		if st, ok := states[it.Key]; ok && st.Fingerprint == it.Fingerprint {
			if st.Hidden {
				continue
			}
			it.Read = true
		}
		visibleDerived = append(visibleDerived, it)
	}

	var events []models.UserNotification
	if err := d.DB.Where("user_id = ?", uid).
		Order("created_at DESC, id DESC").
		Limit(userEventNotifLimit).
		Find(&events).Error; err != nil {
		log.Printf("[notifications] 读取用户事件通知失败: %v", err)
	}

	items := make([]userNotificationItem, 0, len(visibleDerived)+len(events))
	items = append(items, visibleDerived...)
	for _, ev := range events {
		items = append(items, userNotificationItem{
			Key:         fmt.Sprintf("event:%d", ev.ID),
			Source:      ev.Source,
			Severity:    ev.Severity,
			Title:       ev.Title,
			Detail:      ev.Detail,
			ActionPath:  ev.ActionPath,
			ActionLabel: ev.ActionLabel,
			Read:        ev.ReadAt != nil,
			CreatedAt:   ev.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Read != items[j].Read {
			return !items[i].Read
		}
		ri, rj := severityRank(items[i].Severity), severityRank(items[j].Severity)
		if ri != rj {
			return ri < rj
		}
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt > items[j].CreatedAt
		}
		return items[i].Key < items[j].Key
	})
	return items
}

// buildUserDerivedAndNoticeItems 生成当前用户的派生系统提醒与已发布系统公告（不含事件表，未叠加已读状态）。
func (d *Deps) buildUserDerivedAndNoticeItems(uid uint64) []userNotificationItem {
	if d.DB == nil || uid == 0 {
		return nil
	}
	items := make([]userNotificationItem, 0, 8)
	items = append(items, d.userPlanDerivedItems(uid)...)
	items = append(items, d.userNoticeItems()...)
	return items
}

// userPlanDerivedItems 派生用户套餐相关提醒：
//  1. 套餐即将到期（≤7 天）：若已开自动续费且套餐可续费且余额 ≥ 续费价，则抑制不打扰；
//  2. 自动续费余额不足：开启自动续费且套餐可续费，但余额不足以支付续费价。
func (d *Deps) userPlanDerivedItems(uid uint64) []userNotificationItem {
	var user models.User
	if err := d.DB.First(&user, uid).Error; err != nil || user.PlanID == 0 {
		return nil
	}
	var plan models.Plan
	hasPlan := d.DB.Unscoped().First(&plan, user.PlanID).Error == nil

	bizLoc := services.BusinessLocation(d.DB)
	now := time.Now()
	nowBiz := now.In(bizLoc)

	var items []userNotificationItem
	planName := ""
	if hasPlan {
		planName = plan.Name
	}
	if planName == "" {
		planName = fmt.Sprintf("套餐 #%d", user.PlanID)
	}

	autoRenewReady := user.AutoRenewExpire && hasPlan && plan.Renewable && user.BalanceCents >= plan.PriceCents

	daysLeft := -1
	hasValidExpiry := false
	expireDate := ""
	if user.ExpireAt != nil {
		expireDate = user.ExpireAt.In(bizLoc).Format("2006-01-02")
		if d, ok := daysUntilCalendarDay(expireDate, nowBiz); ok && d >= 0 && user.ExpireAt.After(now) {
			daysLeft = d
			hasValidExpiry = true
		}
	}

	// 1. 套餐即将到期（≤7 天，且非「自动续费已就绪」）
	if hasValidExpiry && daysLeft <= userPlanExpiringWindowDays && !autoRenewReady {
		severity := notifSeverityMedium
		if daysLeft <= 3 {
			severity = notifSeverityHigh
		}
		title := fmt.Sprintf("套餐「%s」还有 %d 天到期", planName, daysLeft)
		if daysLeft == 0 {
			title = fmt.Sprintf("套餐「%s」今日到期", planName)
		}
		items = append(items, userNotificationItem{
			Key:         fmt.Sprintf("plan-expiring:%d", user.PlanID),
			Source:      services.UserNotifSourceSystem,
			Severity:    severity,
			Title:       title,
			Detail:      fmt.Sprintf("到期日 %s，请及时续费以免服务中断", expireDate),
			ActionPath:  "/shop",
			ActionLabel: "续费/购买",
			CreatedAt:   now.UTC().Format(time.RFC3339),
			Fingerprint: fmt.Sprintf("plan-expiring:%d:%s:%d:%s", user.PlanID, expireDate, daysLeft, severity),
		})
	}

	// 2. 自动续费余额不足
	if user.AutoRenewExpire && hasPlan && plan.Renewable && plan.PriceCents > 0 && user.BalanceCents < plan.PriceCents &&
		(user.ExpireAt == nil || user.ExpireAt.After(now)) {
		severity := notifSeverityMedium
		if hasValidExpiry && daysLeft <= userPlanExpiringWindowDays {
			severity = notifSeverityHigh
		}
		detail := fmt.Sprintf("套餐「%s」续费需 %s，当前余额 %s，请及时充值以免自动续费失败",
			planName, services.FormatCentsCNY(plan.PriceCents), services.FormatCentsCNY(user.BalanceCents))
		items = append(items, userNotificationItem{
			Key:         fmt.Sprintf("autorenew-low-balance:%d", user.PlanID),
			Source:      services.UserNotifSourceSystem,
			Severity:    severity,
			Title:       "自动续费余额不足",
			Detail:      detail,
			ActionPath:  "/account",
			ActionLabel: "前往充值",
			CreatedAt:   now.UTC().Format(time.RFC3339),
			Fingerprint: fmt.Sprintf("autorenew-low:%d:%d:%s", user.PlanID, plan.PriceCents, severity),
		})
	}

	return items
}

// userNoticeItems 将已发布的系统公告（仅 category='notice'，排除 guide 与 alert）映射为收件箱条目。
func (d *Deps) userNoticeItems() []userNotificationItem {
	var notices []models.Notice
	if err := d.DB.Where("status = ? AND category = ?", models.StatusActive, "notice").
		Order("is_pinned DESC, sort_order ASC, id DESC").
		Find(&notices).Error; err != nil {
		log.Printf("[notifications] 读取用户公告失败: %v", err)
		return nil
	}
	items := make([]userNotificationItem, 0, len(notices))
	for _, n := range notices {
		sev := notifSeverityLow
		if n.IsPinned {
			sev = notifSeverityMedium
		}
		ts := n.UpdatedAt
		if ts.IsZero() {
			ts = n.CreatedAt
		}
		items = append(items, userNotificationItem{
			Key:         fmt.Sprintf("notice:%d", n.ID),
			Source:      services.UserNotifSourceNotice,
			Severity:    sev,
			Title:       n.Title,
			Detail:      summarizeNoticeMarkdown(n.Content, 80),
			ActionLabel: "查看公告",
			NoticeID:    n.ID,
			CreatedAt:   ts.UTC().Format(time.RFC3339),
			Fingerprint: ts.UTC().Format(time.RFC3339Nano),
		})
	}
	return items
}

var reMarkdownImage = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
var reMarkdownLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
var reMarkdownSyntax = regexp.MustCompile(`[#*_` + "`" + `>\[\]\(\)!~|-]+`)
var reMultiSpace = regexp.MustCompile(`\s+`)

func summarizeNoticeMarkdown(md string, maxRunes int) string {
	s := reMarkdownImage.ReplaceAllString(md, " ")
	s = reMarkdownLink.ReplaceAllString(s, "$1")
	s = reMarkdownSyntax.ReplaceAllString(s, " ")
	s = strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}
