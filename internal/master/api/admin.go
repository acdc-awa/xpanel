package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/db"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// AdminUsers GET /api/v1/admin/users —— 用户列表（分页）。
func (d *Deps) AdminUsers(c *gin.Context) {
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), 20)
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}

	keyword := strings.TrimSpace(c.Query("keyword"))
	base := d.DB.Model(&models.User{})
	if keyword != "" {
		like := "%" + keyword + "%"
		base = base.Where("email LIKE ? OR uuid LIKE ? OR remark LIKE ?", like, like, like)
	}
	if statusStr := strings.TrimSpace(c.Query("status")); statusStr == "0" || statusStr == "1" {
		if statusStr == "1" {
			base = base.Where("status = ?", models.StatusActive)
		} else {
			base = base.Where("status = ?", models.StatusDisabled)
		}
	}
	if planStr := strings.TrimSpace(c.Query("plan_id")); planStr != "" {
		if planID, err := strconv.ParseUint(planStr, 10, 64); err == nil {
			base = base.Where("plan_id = ?", planID)
		}
	}
	if groupStr := strings.TrimSpace(c.Query("group_id")); groupStr != "" {
		if groupID, err := strconv.ParseUint(groupStr, 10, 64); err == nil {
			if groupID == 0 {
				base = base.Where("permission_group_id = 0 AND plan_group_id = 0")
			} else {
				base = base.Where("(permission_group_id = ? OR (permission_group_id = 0 AND plan_group_id = ?))", groupID, groupID)
			}
		}
	}
	if role := strings.TrimSpace(c.Query("role")); role == models.RoleUser || role == models.RoleAdmin {
		base = base.Where("role = ?", role)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	var users []models.User
	if err := base.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&users).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}

	userIDs := make([]uint64, len(users))
	for i := range users {
		userIDs[i] = users[i].ID
	}
	billedMap := map[uint64][2]int64{}
	if d.Traffic != nil && len(userIDs) > 0 {
		if m, berr := d.Traffic.UsersBilled(userIDs); berr == nil {
			billedMap = m
		}
	}

	list := make([]gin.H, 0, len(users))
	for _, u := range users {
		// 额度口径（2026-09-07）：读 billed 两列，与管理端本页展示的「已用/剩余/进度条」
		// 和用户侧主页、Subscription-Userinfo、节点摘除/403 判定严格同源——倍率只作用于
		// 套餐内用量扣减，不代表真实流量；真实流量统计在 dashboard/入站计数（原始口径）。
		pair := billedMap[u.ID]
		up, down := pair[0], pair[1]
		used := up + down
		// 快照化（2026-09-01）：total/生效组读用户行快照列（用户自定义优先），
		// 不再实时 join plans——与生成/订阅/用户侧同口径。
		totalBytes := u.EffectiveTrafficBytes()
		effectiveGroupID := u.EffectiveGroupID()
		list = append(list, gin.H{
			"id": u.ID, "email": u.Email,
			"uuid": u.UUID, "remark": u.Remark,
			"role": u.Role, "status": u.Status, "plan_id": u.PlanID,
			"permission_group_id": u.PermissionGroupID,
			"effective_group_id":  effectiveGroupID,
			"expire_at":           u.ExpireAt, "balance_cents": u.BalanceCents, "created_at": u.CreatedAt,
			"auto_renew_expire": u.AutoRenewExpire, "auto_renew_exhaust": u.AutoRenewExhaust,
			"up_bytes": up, "down_bytes": down,
			"used_bytes": used, "total_bytes": totalBytes,
		})
	}
	util.OK(c, gin.H{"total": total, "page": page, "size": size, "items": list})
}

// AdminUserDetail GET /api/v1/admin/users/:id —— 单个用户详情（与列表行同口径）。
func (d *Deps) AdminUserDetail(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		util.BadRequest(c, "无效的用户 ID")
		return
	}
	var u models.User
	if err := d.DB.First(&u, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	var up, down int64
	if d.Traffic != nil {
		if m, berr := d.Traffic.UsersBilled([]uint64{u.ID}); berr == nil {
			pair := m[u.ID]
			up, down = pair[0], pair[1]
		}
	}
	util.OK(c, gin.H{
		"user": gin.H{
			"id": u.ID, "email": u.Email,
			"uuid": u.UUID, "remark": u.Remark,
			"role": u.Role, "status": u.Status, "plan_id": u.PlanID,
			"permission_group_id": u.PermissionGroupID,
			"effective_group_id":  u.EffectiveGroupID(),
			"expire_at":           u.ExpireAt, "balance_cents": u.BalanceCents, "created_at": u.CreatedAt,
			"auto_renew_expire": u.AutoRenewExpire, "auto_renew_exhaust": u.AutoRenewExhaust,
			"up_bytes": up, "down_bytes": down,
			"used_bytes": up + down, "total_bytes": u.EffectiveTrafficBytes(),
		},
	})
}

// AdminInvitations GET /api/v1/admin/invitations —— 邀请码列表。
// 未使用且未过期的排最前（过期不落库，需按 expires_at 现场推导），组内按 id 倒序。
// 时间字面量由 Go 生成（无用户输入）；须与库内实际存储格式一致（models.FormatDBTime），
// 否则 SQLite 按文本字面量比较会恒真/恒假（如空格分隔 vs 'T' 分隔）。
func (d *Deps) AdminInvitations(c *gin.Context) {
	var list []models.InvitationCode
	orderExpr := fmt.Sprintf(
		"CASE WHEN status = %d AND (expires_at IS NULL OR expires_at > '%s') THEN 0 ELSE 1 END, id DESC",
		models.InviteUnused, models.FormatDBTime(time.Now()))
	if err := d.DB.Order(orderExpr).Limit(200).Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	util.OK(c, gin.H{"items": list})
}

// AdminCreateInvitations POST /api/v1/admin/invitations —— 批量生成邀请码。
func (d *Deps) AdminCreateInvitations(c *gin.Context) {
	var req struct {
		Count   int    `json:"count" binding:"required,min=1,max=100"`
		Expires string `json:"expires"` // RFC3339 可选；空 = 永不过期
	}
	if !util.BindJSON(c, &req) {
		return
	}
	adminID := middleware.CurrentUser(c)

	var expires *time.Time
	if req.Expires != "" {
		t, err := time.Parse(time.RFC3339, req.Expires)
		if err != nil {
			util.BadRequest(c, "expires 需为 RFC3339 格式")
			return
		}
		expires = utcPtr(&t)
	}

	codes := make([]models.InvitationCode, 0, req.Count)
	codeStrs := make([]string, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		code, err := util.NewInviteCode()
		if err != nil {
			util.ServerError(c, "生成邀请码失败")
			return
		}
		codes = append(codes, models.InvitationCode{
			Code:      code,
			CreatedBy: adminID,
			ExpiresAt: expires,
			Status:    models.InviteUnused,
		})
		codeStrs = append(codeStrs, code)
	}
	if err := d.DB.Create(&codes).Error; err != nil {
		util.ServerError(c, "保存邀请码失败")
		return
	}
	util.OK(c, gin.H{"codes": codeStrs})
}

// AdminRevokeInvitation DELETE /api/v1/admin/invitations/:id —— 作废未使用的邀请码（ISSUE-17）。
func (d *Deps) AdminRevokeInvitation(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的邀请码 ID")
		return
	}
	var inv models.InvitationCode
	if err := d.DB.First(&inv, id).Error; err != nil {
		util.Fail(c, 404, "邀请码不存在")
		return
	}
	if inv.Status != models.InviteUnused {
		util.BadRequest(c, "仅未使用的邀请码可作废")
		return
	}
	if err := d.DB.Model(&inv).Update("status", models.InviteDisabled).Error; err != nil {
		util.ServerError(c, "作废失败")
		return
	}
	util.OK(c, gin.H{"id": id, "status": models.InviteDisabled})
}

// AdminCreateUser POST /api/v1/admin/users —— 管理员手动创建用户。
// 2026-08-14 方向④：余额只来自兑换码/调账，创建用户不再支持初始余额。
// validateUserRefs 校验套餐/权限组引用存在性（P1-5；值为 0 = 不使用该引用，跳过）。
// 返回错误文案，空字符串 = 通过。
func (d *Deps) validateUserRefs(planID, permGroupID uint64) string {
	if planID > 0 {
		var n int64
		if err := d.DB.Model(&models.Plan{}).Where("id = ?", planID).Count(&n).Error; err != nil || n == 0 {
			return "套餐不存在"
		}
	}
	if permGroupID > 0 {
		var n int64
		if err := d.DB.Model(&models.PermissionGroup{}).Where("id = ?", permGroupID).Count(&n).Error; err != nil || n == 0 {
			return fmt.Sprintf("权限组不存在: %d", permGroupID)
		}
	}
	return ""
}

func (d *Deps) AdminCreateUser(c *gin.Context) {
	var req struct {
		Email             string     `json:"email" binding:"required,email"`
		Password          string     `json:"password" binding:"required,min=8"`
		PlanID            uint64     `json:"plan_id"`
		PermissionGroupID uint64     `json:"permission_group_id"`
		ExpireAt          *time.Time `json:"expire_at"`
		Remark            string     `json:"remark"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if len([]rune(strings.TrimSpace(req.Remark))) > 255 {
		util.BadRequest(c, "备注最多 255 字")
		return
	}
	// P1-5：套餐/权限组存在性校验——不存在则明确拒绝，避免"配额检查被跳过→无上限用量"
	if msg := d.validateUserRefs(req.PlanID, req.PermissionGroupID); msg != "" {
		util.BadRequest(c, msg)
		return
	}
	// 与 Register/AdminUpdateUser 对齐：邮箱统一小写
	email := strings.ToLower(strings.TrimSpace(req.Email))
	hash, err := argon2id.CreateHash(req.Password, argon2id.DefaultParams)
	if err != nil {
		util.ServerError(c, "密码加密失败")
		return
	}
	uuid, err := util.NewUUID()
	if err != nil {
		util.ServerError(c, "生成 UUID 失败")
		return
	}
	token, err := util.NewSubscribeToken()
	if err != nil {
		util.ServerError(c, "生成订阅 token 失败")
		return
	}

	user := models.User{
		Email:             email,
		UUID:              uuid,
		PasswordHash:      hash,
		Role:              models.RoleUser,
		Status:            models.StatusActive,
		SubscribeToken:    token,
		PlanID:            req.PlanID,
		PermissionGroupID: req.PermissionGroupID,
		ExpireAt:          utcPtr(req.ExpireAt),
		Remark:            strings.TrimSpace(req.Remark),
	}
	// 分配套餐即按当前套餐值快照（2026-09-01 Xboard 式隔离；validateUserRefs 已保证存在）
	if req.PlanID > 0 {
		var plan models.Plan
		if err := d.DB.First(&plan, req.PlanID).Error; err == nil {
			user.ApplyPlanSnapshot(&plan)
		}
	}
	if err := d.DB.Create(&user).Error; err != nil {
		if db.IsUniqueViolation(err, "users.email") {
			util.BadRequest(c, "邮箱已被使用")
		} else {
			util.ServerError(c, "创建失败")
		}
		return
	}

	// 用户变更 → 纯 gRPC 内存热更新在线节点（不重启 Xray 进程，秒级对齐）
	if d.Hub != nil {
		d.Hub.ClearEnforcedThrottle(user.ID)
		d.Hub.SyncUsersToAll()
	}

	util.OK(c, gin.H{
		"id":     user.ID,
		"email":  user.Email,
		"uuid":   user.UUID,
		"role":   user.Role,
		"status": user.Status,
	})
}

// AdminUpdateUser PUT /api/v1/admin/users/:id —— 更新用户信息（角色/权限组/套餐/过期时间/密码/设备限制）。
// 2026-08-14 方向④：余额只走调账（AdminAdjustUserBalance，记流水），禁止直写 balance_cents。
func (d *Deps) AdminUpdateUser(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	var req struct {
		Email             *string    `json:"email" binding:"omitempty,email,max=128"` // 管理员可改邮箱（=登录账号，记审计）
		Role              *string    `json:"role"`                                    // "admin" | "user"
		PlanID            *uint64    `json:"plan_id"`
		PermissionGroupID *uint64    `json:"permission_group_id"` // 0=跟随套餐
		ExpireAt          *time.Time `json:"expire_at"`
		Status            *int       `json:"status"`
		Password          *string    `json:"password"`
		Remark            *string    `json:"remark"` // 管理员备注；空串=清空
		AutoRenewExpire   *bool      `json:"auto_renew_expire"`
		AutoRenewExhaust  *bool      `json:"auto_renew_exhaust"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if req.Remark != nil && len([]rune(strings.TrimSpace(*req.Remark))) > 255 {
		util.BadRequest(c, "备注最多 255 字")
		return
	}
	updates := map[string]any{}
	if req.Email != nil && *req.Email != "" {
		email := strings.ToLower(strings.TrimSpace(*req.Email))
		// 仅实际变更才处理：前端每次保存都携带 email，同值重复提交不应吊销会话
		if email != strings.ToLower(strings.TrimSpace(user.Email)) {
			var cnt int64
			d.DB.Model(&models.User{}).Where("email = ? AND id != ?", email, id).Count(&cnt)
			if cnt > 0 {
				util.BadRequest(c, "邮箱已被使用")
				return
			}
			updates["email"] = email
			// 换登录名即换凭据：吊销该用户全部旧会话（token_version 每请求对 DB 校验，
			// 下一个请求立即踢出），用户需用新邮箱重新登录；与改密同级别安全动作。
			// 留痕走中间件审计 envelope（body 带新邮箱；旧→新对比待二期 diff）
			updates["token_version"] = gorm.Expr("token_version + 1")
		}
	}
	if req.Role != nil {
		role := strings.ToLower(strings.TrimSpace(*req.Role))
		if role != models.RoleAdmin && role != models.RoleUser {
			util.BadRequest(c, "无效的角色（仅支持 admin 或 user）")
			return
		}
		// 防死锁：如果试图将管理员降级为普通用户，必须确保系统中至少保留 1 名激活状态管理员
		if user.Role == models.RoleAdmin && role != models.RoleAdmin {
			var activeAdminCount int64
			d.DB.Model(&models.User{}).Where("role = ? AND status = ?", models.RoleAdmin, models.StatusActive).Count(&activeAdminCount)
			if activeAdminCount <= 1 {
				util.BadRequest(c, "系统必须至少保留一名处于激活状态的管理员，无法降级该账号")
				return
			}
		}
		updates["role"] = role
	}
	// 2026-09-03 快照守卫：仅当 plan_id 真的变更才重写/清空快照——前端编辑表单每次保存都携带
	// plan_id（哪怕没改），若无此守卫，「改套餐权限组未勾同步」之后对用户的任何一次编辑
	// 都会把套餐新值重新快照进该用户（快照隔离语义失效、权限组漂移）。
	oldPlanID := user.PlanID
	oldExpireAt := user.ExpireAt
	var newPlanName string
	if req.PlanID != nil && *req.PlanID != user.PlanID {
		if *req.PlanID > 0 {
			if msg := d.validateUserRefs(*req.PlanID, 0); msg != "" {
				util.BadRequest(c, msg)
				return
			}
			// 变更套餐即按当前套餐值重写快照（分配/换套餐 = 重新快照点）
			var plan models.Plan
			if err := d.DB.First(&plan, *req.PlanID).Error; err == nil {
				newPlanName = plan.Name
				for k, v := range models.PlanSnapshotColumns(&plan) {
					updates[k] = v
				}
			}
		} else {
			// 解绑套餐：清空快照（回退到无套餐语义：仅用户自定义字段生效）
			for k, v := range models.ClearPlanSnapshotColumns() {
				updates[k] = v
			}
		}
		updates["plan_id"] = *req.PlanID
	}
	if req.PermissionGroupID != nil {
		if *req.PermissionGroupID > 0 {
			if msg := d.validateUserRefs(0, *req.PermissionGroupID); msg != "" {
				util.BadRequest(c, msg)
				return
			}
		}
		updates["permission_group_id"] = *req.PermissionGroupID
	}
	if req.Remark != nil {
		updates["remark"] = strings.TrimSpace(*req.Remark)
	}
	if req.AutoRenewExpire != nil {
		updates["auto_renew_expire"] = *req.AutoRenewExpire
	}
	if req.AutoRenewExhaust != nil {
		updates["auto_renew_exhaust"] = *req.AutoRenewExhaust
	}
	if req.ExpireAt != nil {
		updates["expire_at"] = utcPtr(req.ExpireAt)
	}
	if req.Status != nil {
		status := *req.Status
		// 自我守卫：管理员不能封禁自己（与 AdminToggleUser 同口径，不因存在其他管理员而放行）
		if status != models.StatusActive && user.ID == middleware.CurrentUser(c) {
			util.BadRequest(c, "不能封禁自己的账号")
			return
		}
		// 防死锁：如果试图禁用管理员，必须确保系统中至少保留 1 名激活状态管理员
		if user.Role == models.RoleAdmin && status != models.StatusActive {
			var activeAdminCount int64
			d.DB.Model(&models.User{}).Where("role = ? AND status = ?", models.RoleAdmin, models.StatusActive).Count(&activeAdminCount)
			if activeAdminCount <= 1 {
				util.BadRequest(c, "系统必须至少保留一名处于激活状态的管理员，无法禁用该账号")
				return
			}
		}
		updates["status"] = status
		if status != models.StatusActive {
			// 与 AdminToggleUser 同口径（J5）：禁用立即递增 token_version 吊销旧会话与 refresh token
			updates["token_version"] = gorm.Expr("token_version + 1")
		}
	}
	if req.Password != nil && *req.Password != "" {
		// 管理员改密：bump token_version 吊销该用户全部旧会话（J5）
		if err := d.Auth.AdminSetPassword(c.Request.Context(), id, *req.Password); err != nil {
			util.ServerError(c, "密码更新失败")
			return
		}
		delete(updates, "password_hash")
	}
	if len(updates) > 0 {
		if err := d.DB.Model(&user).Updates(updates).Error; err != nil {
			util.ServerError(c, "更新失败")
			return
		}
	}
	// 邮箱变更审计由中间件统一落库（envelope body 带新邮箱；旧→新对比待二期 diff）
	if d.Hub != nil {
		d.Hub.ClearEnforcedThrottle(user.ID)
		d.Hub.SyncUsersToAll()
	}
	d.DB.First(&user, id)

	planChanged := user.PlanID != oldPlanID
	expireChanged := !sameTimePtr(oldExpireAt, user.ExpireAt)
	if planChanged || expireChanged {
		var parts []string
		if planChanged {
			if user.PlanID == 0 {
				parts = append(parts, "套餐已解绑")
			} else if newPlanName != "" {
				parts = append(parts, fmt.Sprintf("当前套餐调整为「%s」", newPlanName))
			} else {
				parts = append(parts, fmt.Sprintf("当前套餐调整为 #%d", user.PlanID))
			}
		}
		if expireChanged {
			if user.ExpireAt == nil {
				parts = append(parts, "到期时间已清除")
			} else {
				parts = append(parts, fmt.Sprintf("到期时间调整为 %s", user.ExpireAt.In(services.BusinessLocation(d.DB)).Format("2006-01-02 15:04")))
			}
		}
		services.EmitUserNotification(d.DB, services.UserNotificationInput{
			UserID:      user.ID,
			Source:      services.UserNotifSourceSystem,
			Severity:    services.UserNotifSeverityMedium,
			Title:       "套餐或有效期已调整",
			Detail:      "管理员已调整您的订阅：" + strings.Join(parts, "，"),
			ActionPath:  "/account",
			ActionLabel: "查看账户",
		})
	}

	util.OK(c, gin.H{"user": user})
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.UTC().Truncate(time.Second).Equal(b.UTC().Truncate(time.Second))
}

// AdminToggleUser POST /api/v1/admin/users/:id/toggle —— 封禁/解封用户。
func (d *Deps) AdminToggleUser(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	newStatus := models.StatusDisabled
	if user.Status == models.StatusDisabled {
		newStatus = models.StatusActive
	} else {
		// 自我守卫：管理员不能封禁自己——封禁即吊销会话，操作者立刻被踹下线，无任何收益；
		// 不因存在其他管理员而放行（2026-09-04 实机反馈：双管理员下 A 封禁自己被放行后遭吊销下线）
		if user.ID == middleware.CurrentUser(c) {
			util.BadRequest(c, "不能封禁自己的账号")
			return
		}
		// 防死锁：如果试图禁用管理员，必须确保系统中至少保留 1 名激活状态管理员
		if user.Role == models.RoleAdmin {
			var activeAdminCount int64
			d.DB.Model(&models.User{}).Where("role = ? AND status = ?", models.RoleAdmin, models.StatusActive).Count(&activeAdminCount)
			if activeAdminCount <= 1 {
				util.BadRequest(c, "系统必须至少保留一名处于激活状态的管理员，无法禁用该账号")
				return
			}
		}
	}
	updates := map[string]any{"status": newStatus}
	if newStatus == models.StatusDisabled {
		// 封禁即吊销会话（J5：bump token_version，旧 refresh/access 立即失效）
		updates["token_version"] = gorm.Expr("token_version + 1")
	}
	if err := d.DB.Model(&user).Updates(updates).Error; err != nil {
		util.ServerError(c, "更新失败")
		return
	}
	if d.Hub != nil {
		if newStatus == models.StatusActive {
			d.Hub.ClearEnforcedThrottle(user.ID)
		}
		d.Hub.SyncUsersToAll()
	}
	util.OK(c, gin.H{"id": id, "status": newStatus})
}

// AdminResetUserTraffic POST /api/v1/admin/users/:id/reset-traffic —— 重置用户流量周期起点（J12）。
//
// 周期起点对齐整点并清零该整点桶已累计的计费字节（见 models/traffic_cycle.go 的不变量）：
// 只改起点会把「整点到重置时刻」的字节带进新周期，表现为重置后已用量不为 0。
// 两条写在同一事务内，不存在「已重置但未清零」的中间态。
func (d *Deps) AdminResetUserTraffic(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	aligned := models.TrafficCycleAlign(time.Now())
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		// 与购买/续费同语义（审计 F3）：递增账期 ID 是「新周期从 0 起算」的唯一依据，
		// 节点据此把重置前的增量留在旧账期；同时清零该整点桶内无账期标记（cycle_id=0）的
		// 计费字节，兜住旧 agent 行按时间轴回退归属的路径。
		if err := tx.Model(&user).Updates(map[string]any{
			"traffic_cycle_start": aligned,
			"traffic_cycle_id":    gorm.Expr("traffic_cycle_id + 1"),
		}).Error; err != nil {
			return err
		}
		return models.ZeroBilledInCycleBucket(tx, user.ID, aligned)
	}); err != nil {
		util.ServerError(c, "重置失败")
		return
	}
	// 立即推送新账期 ID：节点收到后才会从此刻起按新账期打标
	if d.Hub != nil {
		d.Hub.ClearEnforcedThrottle(user.ID)
		d.Hub.SyncUsersToAll()
	}
	util.OK(c, gin.H{"ok": true})
}

// AdminGetUserSubscribeToken GET /api/v1/admin/users/:id/subscribe-token —— 查看用户订阅 token。
// token 属敏感凭据，用户列表/编辑接口一律不下发，仅此端点按需拉取；
// 订阅链接由前端按站点设置（subscribe_url/subscribe_path）拼接，与用户侧订阅页同源。
func (d *Deps) AdminGetUserSubscribeToken(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	util.OK(c, gin.H{"id": user.ID, "subscribe_token": user.SubscribeToken})
}

// AdminResetUserSubscribeToken POST /api/v1/admin/users/:id/subscribe-token/reset —— 轮换用户订阅 token 与连接凭据（UUID）。
// 旧订阅链接与节点连接凭据立即失效；重置后自动触发在线节点热更新。重置记审计（中间件统一落库，注册表补目标用户邮箱）。
func (d *Deps) AdminResetUserSubscribeToken(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	var token, newUUID string
	if d.Auth != nil {
		token, newUUID, err = d.Auth.ResetSubscribeToken(c.Request.Context(), user.ID)
	} else {
		token, err = util.NewSubscribeToken()
		if err == nil {
			newUUID, err = util.NewUUID()
		}
		if err == nil {
			res := d.DB.Model(&user).Updates(map[string]any{"subscribe_token": token, "uuid": newUUID})
			if res.Error != nil {
				err = res.Error
			} else if res.RowsAffected == 0 {
				err = gorm.ErrRecordNotFound
			}
		}
	}
	if err != nil {
		util.ServerError(c, "重置失败")
		return
	}
	d.TriggerUserChange()
	util.OK(c, gin.H{"id": user.ID, "subscribe_token": token, "uuid": newUUID})
}

// AdminDeleteUser DELETE /api/v1/admin/users/:id —— 硬删除用户（清理授权后移除记录）。
func (d *Deps) AdminDeleteUser(c *gin.Context) {
	id, err := parseUint(c.Param("id"))
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var user models.User
	if err := d.DB.First(&user, id).Error; err != nil {
		util.Fail(c, 404, "用户不存在")
		return
	}
	if user.ID == middleware.CurrentUser(c) {
		util.BadRequest(c, "不能删除自己的账号")
		return
	}
	// 防死锁：如果试图删除管理员，必须确保系统中至少保留 1 名激活状态管理员
	if user.Role == models.RoleAdmin {
		var activeAdminCount int64
		d.DB.Model(&models.User{}).Where("role = ? AND status = ?", models.RoleAdmin, models.StatusActive).Count(&activeAdminCount)
		if activeAdminCount <= 1 {
			util.BadRequest(c, "系统必须至少保留一名处于激活状态的管理员，无法删除该账号")
			return
		}
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		return tx.Unscoped().Delete(&user).Error
	}); err != nil {
		util.ServerError(c, "删除失败")
		return
	}
	if d.Hub != nil {
		d.Hub.ClearEnforcedThrottle(user.ID)
		d.Hub.SyncUsersToAll()
	}
	util.OK(c, gin.H{"deleted": id})
}

// TriggerUserChange 用户/权限相关变更统一出口（J17）：
// 热更新在线节点用户列表（SyncUsersToAll，秒级，不重启 Xray 进程）。
// 权限组节点集合/套餐绑定等变更后必须调用，消除「在线用户失效窗口不可控」。
func (d *Deps) TriggerUserChange() {
	if d.Hub != nil {
		d.Hub.SyncUsersToAll()
	}
}

func parseUint(s string) (uint64, error) {
	var n uint64
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return 0, err
	}
	return n, nil
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return def
	}
	return n
}
