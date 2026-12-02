package models

import (
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// 审计目标类型（AuditLog.TargetType）单源映射。
//
// 目标类型来自路由的第一段（管理端 action 由路径推导，形如 servers.:id.outbounds），
// 业务手打点的场景由调用方显式传（见 services.AuditService.LogEvent）。
// 未登记的模块返回空串 = 该操作没有明确目标对象（settings / data / topology-layout 等）。
var auditTargetTypeBySegment = map[string]string{
	"users":             "user",
	"servers":           "server",
	"inbounds":          "inbound",
	"plans":             "plan",
	"orders":            "order",
	"certs":             "cert",
	"ca-certs":          "ca_cert",
	"access-points":     "access_point",
	"permission-groups": "permission_group",
	"sub-templates":     "sub_template",
	"notices":           "notice",
	"gift-cards":        "gift_card",
	"invitations":       "invitation",
	"backup":            "backup",
	"media":             "media",
}

// AuditTargetType 由 action（路由推导或手打点前缀）判定目标类型；空串表示无目标对象。
func AuditTargetType(action string) string {
	a := strings.ToLower(strings.TrimSpace(action))
	if a == "" {
		return ""
	}
	if i := strings.IndexAny(a, ".:"); i >= 0 {
		a = a[:i]
	}
	return auditTargetTypeBySegment[a]
}

// AuditTargetTypeFromPath 由请求路径判定目标类型（/api/v1/admin/servers/12 → server）。
func AuditTargetTypeFromPath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	// 跳过 api v1 admin 前缀；只认第一段业务模块。
	start := 0
	for i, s := range segs {
		if s == "admin" {
			start = i + 1
			break
		}
	}
	if start >= len(segs) {
		return ""
	}
	return auditTargetTypeBySegment[strings.ToLower(segs[start])]
}

// auditBackfillDoneKey 目标快照回填的完成标记（settings 键）。
const auditBackfillDoneKey = "audit_target_backfill_version"

var (
	reBillingUserID = regexp.MustCompile(`用户 #(\d+)`)
	reXrayServerRef = regexp.MustCompile(`服务器「([^」]+)」\(#(\d+)\)`)
)

// BackfillAuditTargets 回填存量审计行的目标与操作人快照（v5=v1，v2 补回系统任务与用户自助操作）。
//
// 数据来源全是既有 detail 字段或行内 operator_id，只补空值、不覆盖已有快照：
//   - v1：v2 信封（path / params / target / status）+ operator_name
//   - v2：subscription_expired / auto_renew（从 detail 提取用户 #ID）、
//     servers.xray_start_failed / servers.xray_recovered（从 detail 提取服务器名与 ID）、
//     用户自助操作（operator_type=user 且无 target 时指向自身）、backup/media 文件名目标。
//
// 按 settings 版本标记只跑一次，失败不阻断启动——检索降级不影响数据正确性。
func BackfillAuditTargets(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&AuditLog{}) || !db.Migrator().HasTable(&Setting{}) {
		return nil
	}
	if readSettingValue(db, auditBackfillDoneKey) == "2" {
		return nil
	}
	const batch = 1000
	var cursor uint64
	var filled int
	for {
		var rows []AuditLog
		if err := db.Select("id", "operator_type", "operator_id", "action", "detail", "operator_name", "target_type", "target_id", "target_name", "status").
			Where("id > ?", cursor).Order("id ASC").Limit(batch).Find(&rows).Error; err != nil {
			return fmt.Errorf("读取审计日志失败: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		names, err := userEmailsByID(db, rows)
		if err != nil {
			return err
		}
		for _, row := range rows {
			cursor = row.ID
			updates := auditBackfillUpdates(row, names)
			if len(updates) == 0 {
				continue
			}
			if err := db.Model(&AuditLog{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
				return fmt.Errorf("回填审计日志 %d 失败: %w", row.ID, err)
			}
			filled++
		}
	}
	if err := upsertSetting(db, auditBackfillDoneKey, "2"); err != nil {
		return err
	}
	if filled > 0 {
		log.Printf("audit: 已回填 %d 条审计日志的目标/操作人快照", filled)
	}
	return nil
}

// extractBillingUserID 从计费系统任务 detail（「用户 #123」）中提取用户 ID。
func extractBillingUserID(action, detail string) uint64 {
	if action != "subscription_expired" && action != "auto_renew" {
		return 0
	}
	m := reBillingUserID.FindStringSubmatch(detail)
	if len(m) != 2 {
		return 0
	}
	id, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// auditBackfillUpdates 计算单行的回填列（只补空值，不覆盖已有快照）。
func auditBackfillUpdates(row AuditLog, emails map[uint64]string) map[string]any {
	updates := map[string]any{}
	opName := row.OperatorName
	if opName == "" && row.OperatorID > 0 {
		if email := emails[row.OperatorID]; email != "" {
			updates["operator_name"] = email
			opName = email
		}
	}

	targetType := row.TargetType
	targetID := row.TargetID
	targetName := row.TargetName
	status := row.Status

	var env struct {
		Path   string            `json:"path"`
		Params map[string]string `json:"params"`
		Target string            `json:"target"`
		Status int               `json:"status"`
	}
	if strings.TrimSpace(row.Detail) != "" && json.Unmarshal([]byte(row.Detail), &env) == nil {
		if targetType == "" {
			if tt := AuditTargetTypeFromPath(env.Path); tt != "" {
				updates["target_type"] = tt
				targetType = tt
			}
		}
		if targetID == 0 && env.Params != nil {
			if id, err := strconv.ParseUint(strings.TrimSpace(env.Params["id"]), 10, 64); err == nil && id > 0 {
				updates["target_id"] = id
				targetID = id
			}
		}
		if targetName == "" {
			if t := strings.TrimSpace(env.Target); t != "" {
				updates["target_name"] = t
				targetName = t
			} else if env.Params != nil {
				if fn := strings.TrimSpace(env.Params["filename"]); fn != "" {
					updates["target_name"] = fn
					targetName = fn
				} else if f := strings.TrimSpace(env.Params["file"]); f != "" {
					updates["target_name"] = f
					targetName = f
				}
			}
		}
		if status == 0 && env.Status > 0 {
			updates["status"] = env.Status
			status = env.Status
		}
	}

	// 计费系统任务：套餐到期退订 / 自动续费（旧版纯文本 detail）
	if uid := extractBillingUserID(row.Action, row.Detail); uid > 0 {
		if targetType == "" {
			updates["target_type"] = "user"
			targetType = "user"
		}
		if targetID == 0 {
			updates["target_id"] = uid
			targetID = uid
		}
		if targetName == "" {
			if email := emails[uid]; email != "" {
				updates["target_name"] = email
				targetName = email
			}
		}
		if status == 0 {
			updates["status"] = 200
			status = 200
		}
	}

	// 节点 Xray 故障/恢复告警
	if row.Action == "servers.xray_start_failed" || row.Action == "servers.xray_recovered" {
		if m := reXrayServerRef.FindStringSubmatch(row.Detail); len(m) == 3 {
			if targetType == "" {
				updates["target_type"] = "server"
				targetType = "server"
			}
			if targetName == "" {
				updates["target_name"] = strings.TrimSpace(m[1])
				targetName = strings.TrimSpace(m[1])
			}
			if targetID == 0 {
				if sid, err := strconv.ParseUint(m[2], 10, 64); err == nil && sid > 0 {
					updates["target_id"] = sid
					targetID = sid
				}
			}
		}
		if status == 0 {
			if row.Action == "servers.xray_start_failed" {
				updates["status"] = 500
			} else {
				updates["status"] = 200
			}
		}
	}

	// 用户自助操作（如修改密码、开关 2FA / 自动续费、重置订阅）：无 target 时指向自身
	if row.OperatorType == "user" && row.OperatorID > 0 && targetType == "" {
		updates["target_type"] = "user"
		if targetID == 0 {
			updates["target_id"] = row.OperatorID
		}
		if targetName == "" && opName != "" {
			updates["target_name"] = opName
		}
	}

	return updates
}

// userEmailsByID 批量取操作人及计费目标用户邮箱（含软删行；硬删的用户查不到，留空）。
func userEmailsByID(db *gorm.DB, rows []AuditLog) (map[uint64]string, error) {
	ids := make([]uint64, 0, len(rows))
	seen := make(map[uint64]bool, len(rows))
	addID := func(id uint64) {
		if id == 0 || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, r := range rows {
		addID(r.OperatorID)
		if uid := extractBillingUserID(r.Action, r.Detail); uid > 0 {
			addID(uid)
		}
	}
	out := make(map[uint64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var users []User
	if err := db.Unscoped().Select("id", "email").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("读取操作人邮箱失败: %w", err)
	}
	for _, u := range users {
		out[u.ID] = u.Email
	}
	return out, nil
}
