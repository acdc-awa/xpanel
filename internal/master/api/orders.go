package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/contracts"
	"github.com/acdc-awa/xpanel/internal/master/billing"
	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

type orderView struct {
	ID             uint64     `json:"id"`
	OrderNo        string     `json:"order_no"`
	OrderType      string     `json:"order_type"`
	UserID         uint64     `json:"user_id"`
	Email          string     `json:"email"`
	PlanID         uint64     `json:"plan_id"`
	PlanName       string     `json:"plan_name"`
	AmountCents    int64      `json:"amount_cents"`
	PaymentMethod  string     `json:"payment_method"`
	PaymentChannel string     `json:"payment_channel,omitempty"`
	PayPayload     string     `json:"pay_payload,omitempty"`
	Status         string     `json:"status"`
	CancelReason   string     `json:"cancel_reason,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	PaidAt         *time.Time `json:"paid_at"`
	CancelledAt    *time.Time `json:"cancelled_at,omitempty"`
}

func (d *Deps) toOrderViews(orders []models.Order) []orderView {
	items := make([]orderView, 0, len(orders))
	if len(orders) == 0 {
		return items
	}
	userIDs := make([]uint64, 0, len(orders))
	userSeen := make(map[uint64]bool, len(orders))
	planIDs := make([]uint64, 0, len(orders))
	planSeen := make(map[uint64]bool, len(orders))
	for i := range orders {
		o := &orders[i]
		if o.UserID > 0 && !userSeen[o.UserID] {
			userSeen[o.UserID] = true
			userIDs = append(userIDs, o.UserID)
		}
		if o.PlanName == "" && o.PlanID > 0 && !planSeen[o.PlanID] {
			planSeen[o.PlanID] = true
			planIDs = append(planIDs, o.PlanID)
		}
	}

	emailByID := make(map[uint64]string, len(userIDs))
	if len(userIDs) > 0 {
		var users []models.User
		if err := d.DB.Unscoped().Select("id, email").Where("id IN ?", userIDs).Find(&users).Error; err == nil {
			for _, u := range users {
				emailByID[u.ID] = u.Email
			}
		}
	}

	// 套餐名优先用订单快照（2026-10-25）：套餐可归档，归档行在常规查询里不可见，
	// 实时 JOIN 会拿不到名称。旧订单若快照为空，仍批量 Unscoped 回落查询。
	planByID := make(map[uint64]string, len(planIDs))
	if len(planIDs) > 0 {
		var plans []models.Plan
		if err := d.DB.Unscoped().Select("id, name").Where("id IN ?", planIDs).Find(&plans).Error; err == nil {
			for _, p := range plans {
				planByID[p.ID] = p.Name
			}
		}
	}

	for i := range orders {
		o := &orders[i]
		orderType := o.OrderType
		if orderType == "" {
			orderType = models.OrderTypePlan
		}
		planName := o.PlanName
		if planName == "" {
			if orderType == models.OrderTypeRecharge {
				planName = "账户充值"
			} else {
				planName = planByID[o.PlanID]
			}
		}
		items = append(items, orderView{
			ID: o.ID, OrderNo: o.OrderNo, OrderType: orderType, UserID: o.UserID, Email: emailByID[o.UserID],
			PlanID: o.PlanID, PlanName: planName, AmountCents: o.AmountCents,
			PaymentMethod: o.PaymentMethod, PaymentChannel: o.PaymentChannel, PayPayload: o.PayPayload,
			Status: o.Status, CancelReason: o.CancelReason,
			ExpiresAt: o.ExpiresAt, CreatedAt: o.CreatedAt, PaidAt: o.PaidAt, CancelledAt: o.CancelledAt,
		})
	}
	return items
}

// UserOrders GET /api/v1/user/orders —— 我的订单（支持服务端分页，按成交/下单时间倒序）。
func (d *Deps) UserOrders(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	defaultSize := 50
	if c.Query("page") != "" || c.Query("size") != "" {
		defaultSize = 20
	}
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), defaultSize)
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = defaultSize
	}
	list, total, err := d.Order.ListByUserPaged(uid, page, size)
	if err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	util.OK(c, gin.H{
		"items": d.toOrderViews(list),
		"total": total,
		"page":  page,
		"size":  size,
	})
}

// AdminOrders GET /api/v1/admin/orders —— 订单列表（分页）。
func (d *Deps) AdminOrders(c *gin.Context) {
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), 20)
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	q := d.DB.Model(&models.Order{})
	if ot := strings.TrimSpace(c.Query("order_type")); ot != "" {
		q = q.Where("order_type = ?", ot)
	}
	if st := c.Query("status"); st != "" {
		q = q.Where("status = ?", st)
	}
	if pm := strings.TrimSpace(c.Query("payment_method")); pm != "" {
		if pm == "online" {
			q = q.Where("payment_method NOT IN (?, ?, '')", "balance", "gift_card")
		} else {
			q = q.Where("payment_method = ?", pm)
		}
	}
	if st := strings.TrimSpace(c.Query("start_time")); st != "" {
		if t, err := time.Parse(time.RFC3339, st); err == nil {
			q = q.Where("created_at >= ?", t.UTC())
		}
	}
	if et := strings.TrimSpace(c.Query("end_time")); et != "" {
		if t, err := time.Parse(time.RFC3339, et); err == nil {
			q = q.Where("created_at <= ?", t.UTC())
		}
	}
	if uidStr := strings.TrimSpace(c.Query("user_id")); uidStr != "" {
		if uid, err := strconv.ParseUint(uidStr, 10, 64); err == nil && uid > 0 {
			q = q.Where("user_id = ?", uid)
		}
	}
	if em := strings.TrimSpace(c.Query("email")); em != "" {
		pat := "%" + em + "%"
		q = q.Where("user_id IN (SELECT id FROM users WHERE email LIKE ?)", pat)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		// 用子查询匹配邮箱（含已软删用户的历史订单），避免把命中的用户 ID 全量拉回再拼 IN
		pat := "%" + kw + "%"
		q = q.Where(
			"(order_no LIKE ? OR user_id IN (SELECT id FROM users WHERE email LIKE ?))",
			pat, pat,
		)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	var list []models.Order
	if err := q.Order("COALESCE(paid_at, created_at) DESC, id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	util.OK(c, gin.H{"total": total, "page": page, "size": size, "items": d.toOrderViews(list)})
}

type createOrderReq struct {
	PlanID         uint64 `json:"plan_id" binding:"required"`
	ReplacePending bool   `json:"replace_pending"`
}

// CreateUserOrder POST /api/v1/user/orders —— 创建待支付订单（0元套餐自动完成）。
func (d *Deps) CreateUserOrder(c *gin.Context) {
	var req createOrderReq
	if !util.BindJSON(c, &req) {
		return
	}
	uid := middleware.CurrentUser(c)
	order, err := d.Order.CreateOrder(uid, req.PlanID, req.ReplacePending)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrPendingOrderExists):
			pendingNo := ""
			if order != nil {
				pendingNo = order.OrderNo
			}
			c.JSON(http.StatusConflict, gin.H{
				"code":             http.StatusConflict,
				"message":          err.Error(),
				"pending_order_no": pendingNo,
			})
		case errors.Is(err, billing.ErrPlanNotFound),
			errors.Is(err, billing.ErrPlanNotPurchasable),
			errors.Is(err, billing.ErrPlanRenewalStopped),
			errors.Is(err, billing.ErrPlanSoldOut):
			util.BadRequest(c, err.Error())
		default:
			util.ServerError(c, "创建订单失败")
		}
		return
	}
	views := d.toOrderViews([]models.Order{*order})
	if order.Status == models.OrderPaid {
		services.EmitUserNotification(d.DB, services.UserNotificationInput{
			UserID:      uid,
			Source:      services.UserNotifSourceSystem,
			Severity:    services.UserNotifSeverityLow,
			Title:       "订单支付成功",
			Detail:      fmt.Sprintf("套餐「%s」已生效（金额 %s，订单号 %s）", order.PlanName, services.FormatCentsCNY(order.AmountCents), order.OrderNo),
			ActionPath:  "/orders",
			ActionLabel: "查看订单",
		})
	}
	util.OK(c, gin.H{"order": views[0]})
}

func (d *Deps) enabledChannelsForPurpose(purpose string) []contracts.PaymentChannelInfo {
	providers := d.Payments.List()
	out := make([]contracts.PaymentChannelInfo, 0, len(providers))
	for _, p := range providers {
		if !p.Enabled() {
			continue
		}
		info := p.Info()
		switch purpose {
		case "recharge":
			if !info.SupportsRecharge {
				continue
			}
		case "recharge_checkout":
			// 待支付充值订单已有固定金额，仅允许需要指定金额的在线渠道，禁止卡密等免金额同步渠道
			if !info.SupportsRecharge || !info.RequiresAmount {
				continue
			}
		case "plan":
			// 严格两段式资金流：外部资产仅经充值入口进余额，套餐消费只走账户余额
			if !info.SupportsPlanPay || info.ID != models.PaymentMethodBalance {
				continue
			}
		}
		out = append(out, info)
	}
	return out
}

// UserPaymentChannels GET /api/v1/user/payment-channels —— 获取当前启用的支付/充值渠道列表。
func (d *Deps) UserPaymentChannels(c *gin.Context) {
	purpose := strings.TrimSpace(c.Query("purpose"))
	util.OK(c, gin.H{"items": d.enabledChannelsForPurpose(purpose)})
}

type createRechargeReq struct {
	Channel        string `json:"channel" binding:"required"`
	AmountCents    int64  `json:"amount_cents"`
	Code           string `json:"code"`
	ReplacePending bool   `json:"replace_pending"`
}

// CreateUserRecharge POST /api/v1/user/recharges —— 统一充值入口。
// 卡密渠道直接原子核销并生成已支付充值订单；在线支付渠道创建待支付充值订单并进收银台。
func (d *Deps) CreateUserRecharge(c *gin.Context) {
	var req createRechargeReq
	if !util.BindJSON(c, &req) {
		return
	}
	uid := middleware.CurrentUser(c)
	channel := strings.TrimSpace(req.Channel)

	provider, ok := d.Payments.Get(channel)
	if !ok {
		util.BadRequest(c, "不支持的充值渠道")
		return
	}
	info := provider.Info()
	if !provider.Enabled() || !info.SupportsRecharge {
		util.BadRequest(c, "该充值渠道暂未启用")
		return
	}

	// 同步免金额渠道（如卡密兑换）：直接核销并生成已支付充值订单
	if info.FlowType == contracts.PaymentFlowSync && !info.RequiresAmount {
		if channel == models.PaymentMethodGiftCard {
			card, order, newBalance, err := d.GiftCard.RedeemWithOrder(uid, req.Code)
			if err != nil {
				util.BadRequest(c, err.Error())
				return
			}
			d.auditGiftCardRedeemed(c, uid, card, order.OrderNo)
			services.EmitUserNotification(d.DB, services.UserNotificationInput{
				UserID:      uid,
				Source:      services.UserNotifSourceSystem,
				Severity:    services.UserNotifSeverityLow,
				Title:       "充值已到账",
				Detail:      fmt.Sprintf("礼品卡「%s」兑换成功，入账 %s，当前余额 %s", card.Name, services.FormatCentsCNY(card.FaceValueCents), services.FormatCentsCNY(newBalance)),
				ActionPath:  "/account",
				ActionLabel: "查看余额",
			})
			views := d.toOrderViews([]models.Order{*order})
			util.OK(c, gin.H{
				"order":            views[0],
				"paid":             true,
				"face_value_cents": card.FaceValueCents,
				"balance_cents":    newBalance,
			})
			return
		}
		util.BadRequest(c, "不支持的同步充值渠道")
		return
	}

	// 在线支付渠道：按指定金额创建待支付充值订单
	order, err := d.Order.CreateRechargeOrder(uid, channel, req.AmountCents, req.ReplacePending)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrPendingOrderExists):
			pendingNo := ""
			if order != nil {
				pendingNo = order.OrderNo
			}
			c.JSON(http.StatusConflict, gin.H{
				"code":             http.StatusConflict,
				"message":          err.Error(),
				"pending_order_no": pendingNo,
			})
		case errors.Is(err, billing.ErrInvalidRechargeAmount),
			errors.Is(err, billing.ErrUnsupportedChannel),
			errors.Is(err, billing.ErrChannelDisabled):
			util.BadRequest(c, err.Error())
		default:
			util.ServerError(c, "创建充值订单失败")
		}
		return
	}
	views := d.toOrderViews([]models.Order{*order})
	util.OK(c, gin.H{
		"order": views[0],
		"paid":  false,
	})
}

// GetUserOrder GET /api/v1/user/orders/:orderNo —— 收银台拉取订单详情与可用支付方式。
func (d *Deps) GetUserOrder(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	orderNo := strings.TrimSpace(c.Param("orderNo"))
	order, err := d.Order.GetOrder(uid, orderNo)
	if err != nil {
		if errors.Is(err, billing.ErrOrderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": err.Error()})
			return
		}
		util.ServerError(c, "查询订单失败")
		return
	}
	var user models.User
	_ = d.DB.Select("balance_cents").Where("id = ?", uid).First(&user).Error
	views := d.toOrderViews([]models.Order{*order})
	purpose := "plan"
	if views[0].OrderType == models.OrderTypeRecharge {
		purpose = "recharge_checkout"
	}
	channels := d.enabledChannelsForPurpose(purpose)
	availableMethods := make([]string, 0, len(channels))
	for _, ch := range channels {
		availableMethods = append(availableMethods, ch.ID)
	}
	util.OK(c, gin.H{
		"order":             views[0],
		"balance_cents":     user.BalanceCents,
		"available_methods": availableMethods,
		"channels":          channels,
	})
}

type payOrderReq struct {
	Method string `json:"method" binding:"required"`
	Code   string `json:"code"`
}

// PayUserOrder POST /api/v1/user/orders/:orderNo/pay —— 收银台支付订单。
func (d *Deps) PayUserOrder(c *gin.Context) {
	var req payOrderReq
	if !util.BindJSON(c, &req) {
		return
	}
	uid := middleware.CurrentUser(c)
	orderNo := strings.TrimSpace(c.Param("orderNo"))
	method := strings.TrimSpace(req.Method)

	order, err := d.Order.GetOrder(uid, orderNo)
	if err != nil {
		handleOrderPayError(c, err)
		return
	}
	// 前置状态门控：已支付幂等返回（不重复调插件/不核销卡密），已取消/超时直接拒绝
	if order.Status == models.OrderPaid {
		views := d.toOrderViews([]models.Order{*order})
		util.OK(c, gin.H{"order": views[0], "paid": true})
		return
	}
	if order.Status != models.OrderPending {
		util.BadRequest(c, billing.ErrOrderNotPending.Error())
		return
	}

	// 充值订单支付分支：走标准 PaymentProvider 插件（仅允许需要指定金额的在线渠道，按订单号加锁防双击重复建单）
	if order.OrderType == models.OrderTypeRecharge {
		if method == models.PaymentMethodBalance {
			util.BadRequest(c, "充值订单不支持余额支付")
			return
		}
		provider, ok := d.Payments.Get(method)
		if !ok || !provider.Enabled() || !provider.Info().SupportsRecharge {
			util.BadRequest(c, "不支持的充值渠道")
			return
		}
		if !provider.Info().RequiresAmount {
			util.BadRequest(c, "该渠道仅支持通过充值入口直接兑换，不能用于支付待支付充值订单")
			return
		}

		unlock := d.lockOrderPay(orderNo)
		defer unlock()

		order, err = d.Order.GetOrder(uid, orderNo)
		if err != nil {
			handleOrderPayError(c, err)
			return
		}
		if order.Status == models.OrderPaid {
			views := d.toOrderViews([]models.Order{*order})
			util.OK(c, gin.H{"order": views[0], "paid": true})
			return
		}
		if order.Status != models.OrderPending {
			util.BadRequest(c, billing.ErrOrderNotPending.Error())
			return
		}
		if order.PayPayload != "" && order.PaymentChannel == method {
			var cached contracts.PaymentInitiateResult
			if json.Unmarshal([]byte(order.PayPayload), &cached) == nil &&
				(cached.PayURL != "" || cached.QRCode != "" || cached.HTML != "") {
				views := d.toOrderViews([]models.Order{*order})
				util.OK(c, gin.H{
					"order":   views[0],
					"paid":    false,
					"flow":    cached.Flow,
					"pay_url": cached.PayURL,
					"qr_code": cached.QRCode,
					"html":    cached.HTML,
				})
				return
			}
		}

		res, err := provider.Initiate(c.Request.Context(), contracts.PaymentInitiateRequest{
			Order:  order,
			UserID: uid,
			Code:   strings.TrimSpace(req.Code),
		})
		if err != nil {
			util.BadRequest(c, err.Error())
			return
		}
		if res.Paid {
			settled, settledNow, err := d.Order.CompleteRechargeOrder(orderNo, method, res.TradeNo, order.AmountCents)
			if err != nil {
				handleOrderPayError(c, err)
				return
			}
			if settledNow {
				d.auditRechargeCompleted(c, "user", uid, settled, method)
				services.EmitUserNotification(d.DB, services.UserNotificationInput{
					UserID:      uid,
					Source:      services.UserNotifSourceSystem,
					Severity:    services.UserNotifSeverityLow,
					Title:       "充值已到账",
					Detail:      fmt.Sprintf("在线充值 %s 已入账（订单号 %s）", services.FormatCentsCNY(settled.AmountCents), settled.OrderNo),
					ActionPath:  "/account",
					ActionLabel: "查看余额",
				})
			}
			views := d.toOrderViews([]models.Order{*settled})
			util.OK(c, gin.H{"order": views[0], "paid": true, "flow": res.Flow})
			return
		}
		payloadBytes, _ := json.Marshal(res)
		_ = d.Order.UpdateOrderPaymentInfo(order.ID, method, method, res.TradeNo, string(payloadBytes))
		updated, err := d.Order.GetOrder(uid, orderNo)
		if err == nil {
			order = updated
		}
		views := d.toOrderViews([]models.Order{*order})
		util.OK(c, gin.H{
			"order":   views[0],
			"paid":    false,
			"flow":    res.Flow,
			"pay_url": res.PayURL,
			"qr_code": res.QRCode,
			"html":    res.HTML,
		})
		return
	}

	switch method {
	case models.PaymentMethodBalance:
		paidOrder, err := d.Order.PayOrderWithBalance(uid, orderNo)
		if err != nil {
			handleOrderPayError(c, err)
			return
		}
		views := d.toOrderViews([]models.Order{*paidOrder})
		d.auditPlanOrderPaid(c, uid, paidOrder, views[0])
		services.EmitUserNotification(d.DB, services.UserNotificationInput{
			UserID:      uid,
			Source:      services.UserNotifSourceSystem,
			Severity:    services.UserNotifSeverityLow,
			Title:       "订单支付成功",
			Detail:      fmt.Sprintf("套餐「%s」支付成功（金额 %s，订单号 %s）", paidOrder.PlanName, services.FormatCentsCNY(paidOrder.AmountCents), paidOrder.OrderNo),
			ActionPath:  "/orders",
			ActionLabel: "查看订单",
		})
		util.OK(c, gin.H{"order": views[0], "paid": true})
	default:
		util.BadRequest(c, "套餐订单仅支持账户余额支付，请先通过充值入口充值")
	}
}

// PaymentCallback ANY /api/v1/payments/callback/:channel —— 第三方支付异步回调统一入口。
func (d *Deps) PaymentCallback(c *gin.Context) {
	channel := strings.TrimSpace(c.Param("channel"))
	provider, ok := d.Payments.Get(channel)
	if !ok || !provider.Enabled() {
		c.String(http.StatusNotFound, "unknown channel")
		return
	}
	cb, err := provider.VerifyCallback(c.Request.Context(), c.Request)
	if err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}
	if cb != nil && cb.Paid && cb.OrderNo != "" {
		settled, settledNow, err := d.Order.CompleteRechargeOrder(cb.OrderNo, channel, cb.TradeNo, cb.AmountCents)
		if err != nil {
			switch {
			case errors.Is(err, billing.ErrAmountMismatch):
				log.Printf("payment callback rejected (amount mismatch): channel=%s order_no=%s trade_no=%s paid_cents=%d",
					channel, cb.OrderNo, cb.TradeNo, cb.AmountCents)
				c.String(http.StatusBadRequest, "amount mismatch")
			case errors.Is(err, billing.ErrChannelMismatch):
				log.Printf("payment callback rejected (channel mismatch): channel=%s order_no=%s trade_no=%s",
					channel, cb.OrderNo, cb.TradeNo)
				c.String(http.StatusBadRequest, "channel mismatch")
			case errors.Is(err, billing.ErrOrderNotPending), errors.Is(err, billing.ErrOrderNotFound):
				log.Printf("payment callback rejected (order not pending): channel=%s order_no=%s trade_no=%s err=%v",
					channel, cb.OrderNo, cb.TradeNo, err)
				c.String(http.StatusBadRequest, "order not pending")
			default:
				log.Printf("payment callback settle failed: channel=%s order_no=%s trade_no=%s err=%v",
					channel, cb.OrderNo, cb.TradeNo, err)
				c.String(http.StatusInternalServerError, "settle failed")
			}
			return
		}
		if settledNow {
			d.auditRechargeCompleted(c, "system", settled.UserID, settled, channel)
			services.EmitUserNotification(d.DB, services.UserNotificationInput{
				UserID:      settled.UserID,
				Source:      services.UserNotifSourceSystem,
				Severity:    services.UserNotifSeverityLow,
				Title:       "充值已到账",
				Detail:      fmt.Sprintf("在线充值 %s 已入账（订单号 %s）", services.FormatCentsCNY(settled.AmountCents), settled.OrderNo),
				ActionPath:  "/account",
				ActionLabel: "查看余额",
			})
		}
	}
	status := http.StatusOK
	body := "success"
	if cb != nil {
		if cb.AckStatus > 0 {
			status = cb.AckStatus
		}
		if cb.AckBody != "" {
			body = cb.AckBody
		}
	}
	c.String(status, body)
}

func handleOrderPayError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, billing.ErrOrderNotFound):
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": err.Error()})
	case errors.Is(err, billing.ErrInsufficientBalance),
		errors.Is(err, billing.ErrOrderNotPending),
		errors.Is(err, billing.ErrOrderExpired),
		errors.Is(err, billing.ErrPlanNotFound),
		errors.Is(err, billing.ErrPlanSoldOut),
		errors.Is(err, billing.ErrAmountMismatch),
		errors.Is(err, billing.ErrChannelMismatch),
		errors.Is(err, billing.ErrUnsupportedOrderPay),
		errors.Is(err, billing.ErrInvalidPlanSnapshot):
		util.BadRequest(c, err.Error())
	default:
		util.ServerError(c, "支付失败")
	}
}

// CancelUserOrder POST /api/v1/user/orders/:orderNo/cancel —— 手动取消待支付订单。
func (d *Deps) CancelUserOrder(c *gin.Context) {
	uid := middleware.CurrentUser(c)
	orderNo := strings.TrimSpace(c.Param("orderNo"))
	order, err := d.Order.CancelOrder(uid, orderNo)
	if err != nil {
		if errors.Is(err, billing.ErrOrderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": err.Error()})
			return
		}
		if errors.Is(err, billing.ErrOrderNotPending) {
			util.BadRequest(c, err.Error())
			return
		}
		util.ServerError(c, "取消订单失败")
		return
	}
	views := d.toOrderViews([]models.Order{*order})
	util.OK(c, gin.H{"order": views[0]})
}

// AdminCancelOrder POST /api/v1/admin/orders/:orderNo/cancel —— 管理员手动取消待支付订单。
func (d *Deps) AdminCancelOrder(c *gin.Context) {
	orderNo := strings.TrimSpace(c.Param("orderNo"))
	order, err := d.Order.AdminCancelOrder(orderNo)
	if err != nil {
		if errors.Is(err, billing.ErrOrderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": err.Error()})
			return
		}
		if errors.Is(err, billing.ErrOrderNotPending) {
			util.BadRequest(c, err.Error())
			return
		}
		util.ServerError(c, "取消订单失败")
		return
	}
	views := d.toOrderViews([]models.Order{*order})
	util.OK(c, gin.H{"order": views[0]})
}

func (d *Deps) auditPlanOrderPaid(c *gin.Context, uid uint64, paidOrder *models.Order, ov orderView) {
	if paidOrder == nil {
		return
	}
	detail := "余额支付购买套餐"
	if ov.PlanName != "" {
		detail += "「" + ov.PlanName + "」"
	}
	if paidOrder.PlanID > 0 {
		detail += " #" + strconv.FormatUint(paidOrder.PlanID, 10)
	}
	detail += " (订单 #" + paidOrder.OrderNo + ")"
	d.Audit.LogEvent(services.AuditEvent{
		OperatorType: "user",
		OperatorID:   uid,
		Action:       "order.pay_balance",
		TargetType:   "order",
		TargetID:     paidOrder.ID,
		TargetName:   paidOrder.OrderNo,
		Status:       http.StatusOK,
		Message:      detail,
		IP:           util.ClientIPFromContext(c),
	})
}

func (d *Deps) auditGiftCardRedeemed(c *gin.Context, uid uint64, card *models.GiftCard, orderNo string) {
	if card == nil {
		return
	}
	msg := "兑换礼品卡 " + card.Code + " (+¥" + strconv.FormatFloat(float64(card.FaceValueCents)/100, 'f', 2, 64) + ")"
	if orderNo != "" {
		msg += " (订单 #" + orderNo + ")"
	}
	d.Audit.LogEvent(services.AuditEvent{
		OperatorType: "user",
		OperatorID:   uid,
		Action:       "gift_card.redeem",
		TargetType:   "gift_card",
		TargetID:     card.ID,
		TargetName:   card.Code,
		Status:       http.StatusOK,
		Message:      msg,
		IP:           util.ClientIPFromContext(c),
	})
}

func (d *Deps) auditRechargeCompleted(c *gin.Context, opType string, uid uint64, settled *models.Order, channel string) {
	if settled == nil {
		return
	}
	msg := "在线充值到账 +¥" + strconv.FormatFloat(float64(settled.AmountCents)/100, 'f', 2, 64) +
		" (渠道 " + channel + "，订单 #" + settled.OrderNo + ")"
	d.Audit.LogEvent(services.AuditEvent{
		OperatorType: opType,
		OperatorID:   uid,
		Action:       "orders.recharge",
		TargetType:   "order",
		TargetID:     settled.ID,
		TargetName:   settled.OrderNo,
		Status:       http.StatusOK,
		Message:      msg,
		IP:           util.ClientIPFromContext(c),
	})
}
