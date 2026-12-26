package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/master/middleware"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

type planView struct {
	ID                uint64     `json:"id"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	PriceCents        int64      `json:"price_cents"`
	TrafficGB         int64      `json:"traffic_gb"`
	DurationDays      int        `json:"duration_days"`
	CapacityLimit     int        `json:"capacity_limit"`      // 0=不限
	ActiveCount       int64      `json:"active_count"`        // 当前未过期活跃订阅人数
	PendingCount      int64      `json:"pending_count"`       // 纯待支付预占人数（不含已订阅者）
	UsedCount         int64      `json:"used_count"`          // 实际占用 = active + pending
	Remaining         *int64     `json:"remaining"`           // 剩余库存（无限量为 null）
	SoldOut           bool       `json:"sold_out"`            // 是否已售罄
	PermissionGroupID uint64     `json:"permission_group_id"` // 0=未绑定；购买后按权限组动态授权入站
	SortOrder         int        `json:"sort_order"`          // 商城展示排序（越小越靠前）
	IsFeatured        bool       `json:"is_featured"`         // 商城「热门推荐」标记
	Purchasable       bool       `json:"purchasable"`         // 可新购（商店展示并允许非持有者购买）
	Renewable         bool       `json:"renewable"`           // 可续费（持有者余额直付顺延）
	Archived          bool       `json:"archived"`            // 已归档（默认列表不返回，需 include_archived）
	ArchivedAt        *time.Time `json:"archived_at"`         // 归档时刻（未归档为 null）
	CreatedAt         time.Time  `json:"created_at"`
}

func toPlanView(p *models.Plan, occ ...models.PlanOccupancy) planView {
	var o models.PlanOccupancy
	if len(occ) > 0 {
		o = occ[0]
	}
	var archivedAt *time.Time
	if p.DeletedAt.Valid {
		t := p.DeletedAt.Time
		archivedAt = &t
	}
	return planView{
		ID: p.ID, Name: p.Name, Description: p.Description, PriceCents: p.PriceCents, TrafficGB: p.TrafficGB,
		DurationDays:      p.DurationDays,
		CapacityLimit:     p.CapacityLimit,
		ActiveCount:       o.ActiveCount,
		PendingCount:      o.PendingCount,
		UsedCount:         o.UsedCount,
		Remaining:         o.Remaining(p.CapacityLimit),
		SoldOut:           o.SoldOut(p.CapacityLimit),
		PermissionGroupID: p.PermissionGroupID,
		SortOrder:         p.SortOrder, IsFeatured: p.IsFeatured,
		Purchasable: p.Purchasable, Renewable: p.Renewable,
		Archived: p.DeletedAt.Valid, ArchivedAt: archivedAt, CreatedAt: p.CreatedAt,
	}
}

// publicPlanView 公开套餐视图：隐藏 permission_group_id（内部权限组 ID 不下发，防枚举/探测）。
type publicPlanView struct {
	ID            uint64    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	PriceCents    int64     `json:"price_cents"`
	TrafficGB     int64     `json:"traffic_gb"`
	DurationDays  int       `json:"duration_days"`
	CapacityLimit int       `json:"capacity_limit"` // 0=不限
	Remaining     *int64    `json:"remaining"`      // 剩余库存（无限量为 null）
	SoldOut       bool      `json:"sold_out"`       // 是否已售罄
	IsFeatured    bool      `json:"is_featured"`    // 商城「热门推荐」标记（前端据此挂徽标）
	Purchasable   bool      `json:"purchasable"`
	Renewable     bool      `json:"renewable"`
	CreatedAt     time.Time `json:"created_at"`
}

func toPublicPlanView(p *models.Plan, occ models.PlanOccupancy) publicPlanView {
	return publicPlanView{
		ID: p.ID, Name: p.Name, Description: p.Description, PriceCents: p.PriceCents, TrafficGB: p.TrafficGB,
		DurationDays:  p.DurationDays,
		CapacityLimit: p.CapacityLimit,
		Remaining:     occ.Remaining(p.CapacityLimit),
		SoldOut:       occ.SoldOut(p.CapacityLimit),
		IsFeatured:    p.IsFeatured,
		Purchasable:   p.Purchasable, Renewable: p.Renewable, CreatedAt: p.CreatedAt,
	}
}

// AdminPlans GET /api/v1/admin/plans
// 默认只返回未归档套餐；?include_archived=1 时连同已归档一起返回（管理端「显示已归档」）。
func (d *Deps) AdminPlans(c *gin.Context) {
	q := d.DB
	includeArchived := c.Query("include_archived") == "1" || c.Query("include_archived") == "true"
	if includeArchived {
		q = q.Unscoped()
	}
	var list []models.Plan
	// 与商城同序（sort_order 优先）；包含已归档时将已归档统一排到末尾，避免夹在可用套餐中间
	orderSQL := "sort_order ASC, id ASC"
	if includeArchived {
		orderSQL = "CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END ASC, sort_order ASC, id ASC"
	}
	if err := q.Order(orderSQL).Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	ids := make([]uint64, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	occMap, _ := models.QueryPlanOccupancy(d.DB, ids, time.Now(), 0)
	items := make([]planView, 0, len(list))
	for i := range list {
		items = append(items, toPlanView(&list[i], occMap[list[i].ID]))
	}
	util.OK(c, gin.H{"items": items})
}

// AdminCreatePlan POST /api/v1/admin/plans
func (d *Deps) AdminCreatePlan(c *gin.Context) {
	var req struct {
		Name              string `json:"name" binding:"required,max=64"`
		Description       string `json:"description"`
		PriceCents        *int64 `json:"price_cents" binding:"required,min=0"`
		TrafficGB         int64  `json:"traffic_gb" binding:"required,min=1"`
		DurationDays      int    `json:"duration_days" binding:"required,min=1"`
		CapacityLimit     *int   `json:"capacity_limit"`      // 0/缺省=不限
		PermissionGroupID uint64 `json:"permission_group_id"` // 0=不绑定
		SortOrder         *int   `json:"sort_order"`          // 展示排序；缺省追加到末尾（由列表拖拽维护）
		IsFeatured        bool   `json:"is_featured"`         // 「热门推荐」标记
		// 销售两属性：缺省 true（新套餐默认全开）；GORM default:false 下 true 非零值必显式写入，
		// false 落 DB 默认——布尔零值陷阱两向均安全
		Purchasable *bool `json:"purchasable"`
		Renewable   *bool `json:"renewable"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if req.PermissionGroupID != 0 {
		var cnt int64
		d.DB.Model(&models.PermissionGroup{}).Where("id = ?", req.PermissionGroupID).Count(&cnt)
		if cnt == 0 {
			util.BadRequest(c, "权限组不存在")
			return
		}
	}
	purchasable, renewable := true, true
	if req.Purchasable != nil {
		purchasable = *req.Purchasable
	}
	if req.Renewable != nil {
		renewable = *req.Renewable
	}
	if req.CapacityLimit != nil && *req.CapacityLimit < 0 {
		util.BadRequest(c, "库存上限不能为负数")
		return
	}
	capacityLimit := 0
	if req.CapacityLimit != nil {
		capacityLimit = *req.CapacityLimit
	}
	// 排序由列表拖拽维护；未显式指定时追加到末尾。
	sortOrder := nextSortOrder(d.DB, &models.Plan{}, nil)
	if req.SortOrder != nil {
		sortOrder = *req.SortOrder
	}
	plan := models.Plan{
		Name: req.Name, Description: req.Description, PriceCents: *req.PriceCents, TrafficGB: req.TrafficGB,
		DurationDays:      req.DurationDays,
		CapacityLimit:     capacityLimit,
		PermissionGroupID: req.PermissionGroupID, SortOrder: sortOrder, IsFeatured: req.IsFeatured,
		Purchasable: purchasable, Renewable: renewable,
	}
	if err := d.DB.Create(&plan).Error; err != nil {
		util.ServerError(c, "创建失败")
		return
	}
	// 新套餐无订阅者，无需触发节点同步（快照化后套餐变更不再自动联动存量用户）
	util.OK(c, gin.H{"plan": toPlanView(&plan)})
}

// AdminUpdatePlan PUT /api/v1/admin/plans/:id
func (d *Deps) AdminUpdatePlan(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var plan models.Plan
	if err := d.DB.First(&plan, id).Error; err != nil {
		util.Fail(c, 404, "套餐不存在")
		return
	}
	var req struct {
		Name              *string `json:"name"`
		Description       *string `json:"description"`
		PriceCents        *int64  `json:"price_cents"`
		TrafficGB         *int64  `json:"traffic_gb"`
		DurationDays      *int    `json:"duration_days"`
		CapacityLimit     *int    `json:"capacity_limit"`      // 0=不限
		PermissionGroupID *uint64 `json:"permission_group_id"` // 显式 0 解绑
		SortOrder         *int    `json:"sort_order"`
		IsFeatured        *bool   `json:"is_featured"`
		Purchasable       *bool   `json:"purchasable"` // 可新购（商店展示并允许非持有者购买）
		Renewable         *bool   `json:"renewable"`   // 可续费（持有者余额直付顺延）
		// SyncUsers「同步存量用户」（2026-09-01 快照化）：默认 false——套餐编辑只影响新购/续费
		// （存量用户按快照用到自己到期为止）；勾选后把新的额度/权限组快照批量覆盖到
		// 该套餐全部用户，并触发热更同步（立即踢除超量用户）。
		SyncUsers *bool `json:"sync_users"`
	}
	if !util.BindJSON(c, &req) {
		return
	}
	if req.PermissionGroupID != nil && *req.PermissionGroupID != 0 {
		var cnt int64
		d.DB.Model(&models.PermissionGroup{}).Where("id = ?", *req.PermissionGroupID).Count(&cnt)
		if cnt == 0 {
			util.BadRequest(c, "权限组不存在")
			return
		}
	}
	// ISSUE-13：更新接口语义校验（创建接口由 binding 兜底，更新指针字段无 binding）。
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 64 {
			util.BadRequest(c, "套餐名称需为 1-64 字符")
			return
		}
	}
	if req.PriceCents != nil && *req.PriceCents < 0 {
		util.BadRequest(c, "价格不能为负数")
		return
	}
	if req.TrafficGB != nil && *req.TrafficGB < 1 {
		util.BadRequest(c, "套餐流量至少为 1GB")
		return
	}
	if req.DurationDays != nil && *req.DurationDays < 1 {
		util.BadRequest(c, "套餐时长至少为 1 天")
		return
	}
	if req.CapacityLimit != nil && *req.CapacityLimit < 0 {
		util.BadRequest(c, "库存上限不能为负数")
		return
	}
	if req.SortOrder != nil && *req.SortOrder < 0 {
		util.BadRequest(c, "排序值不能为负数")
		return
	}
	updates := map[string]any{}
	if req.Name != nil {
		updates["name"] = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if req.PriceCents != nil {
		updates["price_cents"] = *req.PriceCents
	}
	if req.TrafficGB != nil {
		updates["traffic_gb"] = *req.TrafficGB
	}
	if req.DurationDays != nil {
		updates["duration_days"] = *req.DurationDays
	}
	if req.CapacityLimit != nil {
		updates["capacity_limit"] = *req.CapacityLimit
	}
	if req.PermissionGroupID != nil {
		updates["permission_group_id"] = *req.PermissionGroupID
	}
	if req.SortOrder != nil {
		updates["sort_order"] = *req.SortOrder
	}
	if req.IsFeatured != nil {
		updates["is_featured"] = *req.IsFeatured
	}
	if req.Purchasable != nil {
		updates["purchasable"] = *req.Purchasable
	}
	if req.Renewable != nil {
		updates["renewable"] = *req.Renewable
	}
	if len(updates) > 0 {
		if err := d.DB.Model(&plan).Updates(updates).Error; err != nil {
			util.ServerError(c, "更新失败")
			return
		}
		// 快照化后套餐编辑默认零影响存量用户（判定链只读用户行快照）；
		// 显式勾选 sync_users 才批量重快照并触发同步（立即对存量用户生效/踢除超量）。
		if req.SyncUsers != nil && *req.SyncUsers {
			snapUpdates := models.PlanSnapshotColumns(&plan)
			if err := d.DB.Model(&models.User{}).Where("plan_id = ?", plan.ID).Updates(snapUpdates).Error; err != nil {
				util.ServerError(c, "同步存量用户套餐数据失败")
				return
			}
			if d.Hub != nil {
				var uids []uint64
				if err := d.DB.Model(&models.User{}).Where("plan_id = ?", plan.ID).Pluck("id", &uids).Error; err == nil && len(uids) > 0 {
					d.Hub.ClearEnforcedThrottle(uids...)
				}
			}
			d.TriggerUserChange()
		}
	}
	d.DB.First(&plan, id)
	occMap, _ := models.QueryPlanOccupancy(d.DB, []uint64{id}, time.Now(), 0)
	util.OK(c, gin.H{"plan": toPlanView(&plan, occMap[id])})
}

// AdminDeletePlan DELETE /api/v1/admin/plans/:id —— 归档套餐（2026-10-25 删除语义改造）。
//
// 与旧行为的区别：
//   - 仍拒绝「有用户持有」：那是活着的计费关系，必须先把用户迁走；
//   - 不再因「存在订单」拒绝：订单自带套餐名与配置快照，套餐归档不会让旧账变空白；
//   - 物理行保留（软删除），默认列表/商城不可见，?include_archived=1 可查看并经
//     POST /plans/:id/restore 恢复。
//
// 归档前先把 purchasable/renewable 置 false：即便旧面板（不识别 deleted_at）接管数据库，
// 也不会把这个套餐重新上架。
func (d *Deps) AdminDeletePlan(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var plan models.Plan
	if err := d.DB.First(&plan, id).Error; err != nil {
		util.BadRequest(c, "套餐不存在或已归档")
		return
	}
	var userCnt int64
	d.DB.Model(&models.User{}).Where("plan_id = ?", id).Count(&userCnt)
	if userCnt > 0 {
		util.BadRequest(c, "该套餐有 "+strconv.FormatInt(userCnt, 10)+" 个用户持有，无法归档（请先为用户更换套餐）")
		return
	}
	if err := d.DB.Transaction(func(tx *gorm.DB) error {
		// 归档同时停售、停续并自动解除权限组绑定，避免已退役套餐阻塞权限组删除。
		if err := tx.Model(&plan).Updates(map[string]any{
			"purchasable":         false,
			"renewable":           false,
			"permission_group_id": 0,
		}).Error; err != nil {
			return err
		}
		return tx.Delete(&plan).Error
	}); err != nil {
		util.ServerError(c, "归档失败")
		return
	}
	util.OK(c, gin.H{"deleted": id, "archived": true})
}

// AdminRestorePlan POST /api/v1/admin/plans/:id/restore —— 取消归档。
// 恢复后仍是停售/停续状态，需由管理员按需重新开启销售属性（避免恢复即上架）。
func (d *Deps) AdminRestorePlan(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的 ID")
		return
	}
	res := d.DB.Unscoped().Model(&models.Plan{}).
		Where("id = ? AND deleted_at IS NOT NULL", id).
		Update("deleted_at", nil)
	if res.Error != nil {
		util.ServerError(c, "恢复失败")
		return
	}
	if res.RowsAffected == 0 {
		util.BadRequest(c, "套餐不存在或未归档")
		return
	}
	// 恢复即追加到列表末尾：归档期间旧下标可能已被拖拽重排占用，沿用旧值会插进别人中间。
	if err := d.DB.Model(&models.Plan{}).Where("id = ?", id).
		UpdateColumn("sort_order", nextSortOrder(d.DB, &models.Plan{}, nil)).Error; err != nil {
		util.ServerError(c, "恢复失败")
		return
	}
	var plan models.Plan
	if err := d.DB.First(&plan, id).Error; err != nil {
		util.ServerError(c, "恢复失败")
		return
	}
	util.OK(c, gin.H{"plan": toPlanView(&plan)})
}

// AdminReorderPlans PUT /api/v1/admin/plans/order
// body: {"ids":[...]} —— 全量顺序（数组下标即新 sort_order = 商城展示顺序）。
// 只收未归档套餐：已归档不出现在商城与管理端默认列表，混排语义不清（前端在「显示已归档」时禁用拖拽）。
func (d *Deps) AdminReorderPlans(c *gin.Context) {
	reorderAll(c, d.DB, &models.Plan{}, nil, "排序列表已过期（套餐数量已变化），请刷新后重试")
}

// PublicPlans GET /api/v1/plans —— 商店套餐列表（身份感知过滤，2026-09-03 销售两属性）：
// 非持有者/匿名只看到 purchasable 的套餐；持有者额外看到自己当前套餐（renewable 才可见，
// 余额直付同套餐即续费顺延）。不满足门控的套餐直接不下发（「隐藏」语义），
// 支付接口按同一矩阵兜底。仍隐藏内部 permission_group_id。
func (d *Deps) PublicPlans(c *gin.Context) {
	// AuthOptional 已通过校验的登录身份（匿名时为 0）
	var callerPlanID uint64
	if uid := middleware.CurrentUser(c); uid > 0 {
		var u models.User
		if err := d.DB.Select("id, plan_id").First(&u, uid).Error; err == nil {
			callerPlanID = u.PlanID
		}
	}

	var list []models.Plan
	// 展示顺序：sort_order 优先（管理端可控），同序值回退价格升序、再按 id 稳定
	if err := d.DB.Order("sort_order ASC, price_cents ASC, id ASC").Find(&list).Error; err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	ids := make([]uint64, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	occMap, _ := models.QueryPlanOccupancy(d.DB, ids, time.Now(), 0)
	items := make([]publicPlanView, 0, len(list))
	for i := range list {
		p := &list[i]
		if callerPlanID > 0 && p.ID == callerPlanID {
			if !p.Renewable {
				continue // 自己当前套餐但已停止续费 → 隐藏
			}
		} else if !p.Purchasable {
			continue // 非持有者只可见可新购套餐
		}
		items = append(items, toPublicPlanView(p, occMap[p.ID]))
	}
	util.OK(c, gin.H{"items": items})
}
