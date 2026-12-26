package models

import (
	"time"

	"gorm.io/gorm"
)

// PlanOccupancy 套餐库存占用快照（实时聚合，不落库）。
// 占用集合 = 当前未过期订阅该套餐的用户 ∪ 存在该套餐未超时待支付订单的用户（同用户去重计 1）。
type PlanOccupancy struct {
	ActiveCount  int64 // 未过期活跃订阅用户数
	PendingCount int64 // 纯待支付订单预占用户数（排除已在该套餐活跃订阅集合内的用户）
	UsedCount    int64 // 实际占用份数 = ActiveCount + PendingCount
}

// Remaining 计算剩余库存；limit <= 0（无限量）时返回 nil。
func (o PlanOccupancy) Remaining(limit int) *int64 {
	if limit <= 0 {
		return nil
	}
	rem := int64(limit) - o.UsedCount
	if rem < 0 {
		rem = 0
	}
	return &rem
}

// SoldOut 判断是否已售罄（无限量恒为 false）。
func (o PlanOccupancy) SoldOut(limit int) bool {
	return limit > 0 && o.UsedCount >= int64(limit)
}

// QueryPlanOccupancy 批量统计套餐的库存占用。
// planIDs 为空时统计全部 plan_id > 0 的套餐；excludeUserID > 0 时排除该用户（用于支付自身待支付单时防自撞）。
// 统一使用 GORM 模型查询，自动过滤已软删除用户。
func QueryPlanOccupancy(db *gorm.DB, planIDs []uint64, now time.Time, excludeUserID uint64) (map[uint64]PlanOccupancy, error) {
	result := make(map[uint64]PlanOccupancy)
	if db == nil {
		return result, nil
	}

	type pairRow struct {
		PlanID uint64
		UserID uint64
	}

	activeQ := db.Model(&User{}).
		Select("plan_id", "id AS user_id").
		Where("plan_id > 0 AND (expire_at IS NULL OR expire_at > ?)", now)
	if len(planIDs) > 0 {
		activeQ = activeQ.Where("plan_id IN ?", planIDs)
	}
	if excludeUserID > 0 {
		activeQ = activeQ.Where("id <> ?", excludeUserID)
	}
	var activeRows []pairRow
	if err := activeQ.Scan(&activeRows).Error; err != nil {
		return nil, err
	}

	pendingQ := db.Model(&Order{}).
		Select("plan_id", "user_id").
		Where("order_type = ? AND status = ? AND plan_id > 0 AND (expires_at IS NULL OR expires_at > ?)",
			OrderTypePlan, OrderPending, now)
	if len(planIDs) > 0 {
		pendingQ = pendingQ.Where("plan_id IN ?", planIDs)
	}
	if excludeUserID > 0 {
		pendingQ = pendingQ.Where("user_id <> ?", excludeUserID)
	}
	var pendingRows []pairRow
	if err := pendingQ.Scan(&pendingRows).Error; err != nil {
		return nil, err
	}

	activeSets := make(map[uint64]map[uint64]struct{}, len(activeRows))
	for _, r := range activeRows {
		s := activeSets[r.PlanID]
		if s == nil {
			s = make(map[uint64]struct{})
			activeSets[r.PlanID] = s
		}
		s[r.UserID] = struct{}{}
	}

	pendingSets := make(map[uint64]map[uint64]struct{}, len(pendingRows))
	for _, r := range pendingRows {
		if _, isActive := activeSets[r.PlanID][r.UserID]; isActive {
			continue
		}
		s := pendingSets[r.PlanID]
		if s == nil {
			s = make(map[uint64]struct{})
			pendingSets[r.PlanID] = s
		}
		s[r.UserID] = struct{}{}
	}

	for pid, s := range activeSets {
		occ := result[pid]
		occ.ActiveCount = int64(len(s))
		occ.UsedCount = occ.ActiveCount + occ.PendingCount
		result[pid] = occ
	}
	for pid, s := range pendingSets {
		occ := result[pid]
		occ.PendingCount = int64(len(s))
		occ.UsedCount = occ.ActiveCount + occ.PendingCount
		result[pid] = occ
	}
	return result, nil
}
