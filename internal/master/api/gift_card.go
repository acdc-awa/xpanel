package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// UserBalanceLogs GET /api/v1/user/balance-logs —— 个人余额变动明细。
func (d *Deps) UserBalanceLogs(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), 20)

	list, total, err := d.GiftCard.ListBalanceLogs(uid, page, size)
	if err != nil {
		util.ServerError(c, "查询明细失败")
		return
	}
	util.OK(c, gin.H{
		"items": list,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

// AdminGiftCards GET /api/v1/admin/gift-cards —— 管理端礼品卡列表。
func (d *Deps) AdminGiftCards(c *gin.Context) {
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), 20)
	status := c.Query("status")
	search := c.Query("search")
	name := c.Query("name")
	usedBy := c.Query("used_by")

	list, total, err := d.GiftCard.ListCards(page, size, status, search, name, usedBy)
	if err != nil {
		util.ServerError(c, "查询礼品卡失败")
		return
	}

	// 批量补兑换人邮箱，前端不再显示裸编号；查询失败静默降级
	usedIDs := make([]uint64, 0, len(list))
	seenUsed := make(map[uint64]bool, len(list))
	for _, card := range list {
		if card.UsedBy != 0 && !seenUsed[card.UsedBy] {
			seenUsed[card.UsedBy] = true
			usedIDs = append(usedIDs, card.UsedBy)
		}
	}
	nameByUsed := make(map[uint64]string, len(usedIDs))
	if len(usedIDs) > 0 {
		var users []models.User
		if err := d.DB.Unscoped().Select("id", "email").Where("id IN ?", usedIDs).Find(&users).Error; err == nil {
			for _, u := range users {
				nameByUsed[u.ID] = u.Email
			}
		}
	}
	type cardView struct {
		models.GiftCard
		UsedByEmail string `json:"used_by_email"`
	}
	items := make([]cardView, 0, len(list))
	for i := range list {
		items = append(items, cardView{GiftCard: list[i], UsedByEmail: nameByUsed[list[i].UsedBy]})
	}
	util.OK(c, gin.H{
		"items": items,
		"total": total,
		"page":  page,
		"size":  size,
	})
}

// AdminBatchCreateGiftCards POST /api/v1/admin/gift-cards —— 批量生成礼品卡。
func (d *Deps) AdminBatchCreateGiftCards(c *gin.Context) {
	var req struct {
		Count          int    `json:"count" binding:"required,min=1,max=500"`
		Name           string `json:"name"`
		FaceValueCents int64  `json:"face_value_cents" binding:"required,min=1"`
		ExpiresAt      string `json:"expires_at"` // RFC3339 可选
	}
	if !util.BindJSON(c, &req) {
		return
	}

	var exp *time.Time
	if trimmedExp := strings.TrimSpace(req.ExpiresAt); trimmedExp != "" {
		t, err := time.Parse(time.RFC3339, trimmedExp)
		if err != nil {
			util.BadRequest(c, "过期时间格式无效")
			return
		}
		utc := t.UTC()
		if !utc.After(time.Now()) {
			util.BadRequest(c, "过期时间必须晚于当前时间")
			return
		}
		exp = &utc
	}

	adminID := middleware.CurrentUser(c)
	cards, err := d.GiftCard.BatchGenerate(adminID, req.Count, req.Name, req.FaceValueCents, exp)
	if err != nil {
		util.BadRequest(c, err.Error())
		return
	}

	util.OK(c, gin.H{
		"items": cards,
		"count": len(cards),
	})
}

// AdminDeleteGiftCard DELETE /api/v1/admin/gift-cards/:id —— 作废礼品卡（软作废，保留记录）。
func (d *Deps) AdminDeleteGiftCard(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	if err := d.GiftCard.Disable(id); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	util.OK(c, gin.H{"id": id, "status": models.GiftCardDisabled})
}

// AdminPurgeGiftCard DELETE /api/v1/admin/gift-cards/:id/purge —— 彻底删除（仅未使用/已作废）。
// 单独一条路由而不是 query 参数：action 由路径推导，审计里能区分「作废」与「彻底删除」。
func (d *Deps) AdminPurgeGiftCard(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	if err := d.GiftCard.Purge(id); err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	util.OK(c, gin.H{"deleted": id})
}

// AdminAdjustUserBalance POST /api/v1/admin/users/:id/balance —— 管理员调整用户余额。
func (d *Deps) AdminAdjustUserBalance(c *gin.Context) {
	targetUID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的用户 ID")
		return
	}
	var req struct {
		AmountCents int64  `json:"amount_cents" binding:"required"`
		Remark      string `json:"remark"`
	}
	if !util.BindJSON(c, &req) {
		return
	}

	adminID := middleware.CurrentUser(c)
	newBalance, err := d.GiftCard.AdminAdjustBalance(adminID, targetUID, req.AmountCents, req.Remark)
	if err != nil {
		util.BadRequest(c, err.Error())
		return
	}

	deltaText := services.FormatCentsCNY(req.AmountCents)
	if req.AmountCents > 0 {
		deltaText = "+" + deltaText
	}
	detail := fmt.Sprintf("管理员调整余额 %s，当前余额 %s", deltaText, services.FormatCentsCNY(newBalance))
	if rmk := strings.TrimSpace(req.Remark); rmk != "" {
		detail += "（备注：" + rmk + "）"
	}
	services.EmitUserNotification(d.DB, services.UserNotificationInput{
		UserID:      targetUID,
		Source:      services.UserNotifSourceSystem,
		Severity:    services.UserNotifSeverityMedium,
		Title:       "账户余额已调整",
		Detail:      detail,
		ActionPath:  "/account",
		ActionLabel: "查看余额",
	})

	util.OK(c, gin.H{
		"user_id":       targetUID,
		"new_balance":   newBalance,
		"balance_cents": newBalance,
	})
}
