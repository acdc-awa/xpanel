package models

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 审计策略设置键（存于 settings 表，零 schema 变更）。
const (
	SettingAuditDisabledCategories  = "audit_disabled_categories"   // JSON []string：停止记录的分类（billing/auth 锁定不可关）
	SettingAuditSkipRestartXray     = "audit_skip_restart_xray"     // "1"/"0"：是否跳过高频 restart_xray 服务器指令
	SettingAuditRetentionByCategory = "audit_retention_by_category" // JSON map[string]int：按分类自动保留天数（每项必填 1–3650）

	legacySettingRetentionAuditDays = "retention_audit_days"
	defaultAuditCategoryRetention   = 180
)

// AuditCategoryMeta 审计分类元数据（列表顺序、展示名、是否锁定不可关闭）。
type AuditCategoryMeta struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Locked bool   `json:"locked"`
}

var auditCategoryCatalog = []AuditCategoryMeta{
	{Code: AuditCategoryBilling, Label: auditCategoryLabels[AuditCategoryBilling], Locked: true},
	{Code: AuditCategoryAuth, Label: auditCategoryLabels[AuditCategoryAuth], Locked: true},
	{Code: AuditCategoryUsers, Label: auditCategoryLabels[AuditCategoryUsers], Locked: false},
	{Code: AuditCategoryServers, Label: auditCategoryLabels[AuditCategoryServers], Locked: false},
	{Code: AuditCategoryInbounds, Label: auditCategoryLabels[AuditCategoryInbounds], Locked: false},
	{Code: AuditCategorySettings, Label: auditCategoryLabels[AuditCategorySettings], Locked: false},
	{Code: AuditCategoryOther, Label: auditCategoryLabels[AuditCategoryOther], Locked: false},
}

// AllAuditCategories 返回全部审计分类元数据（副本，按核心程度排序）。
func AllAuditCategories() []AuditCategoryMeta {
	out := make([]AuditCategoryMeta, len(auditCategoryCatalog))
	copy(out, auditCategoryCatalog)
	return out
}

// IsValidAuditCategory 判断分类编码是否在白名单内。
func IsValidAuditCategory(code string) bool {
	_, ok := auditCategoryLabels[code]
	return ok
}

// AuditCategoryLocked 财务（billing）与认证（auth）锁定不可关闭记录，避免账务与安全盲区。
func AuditCategoryLocked(code string) bool {
	return code == AuditCategoryBilling || code == AuditCategoryAuth
}

// IsProtectedAuditAction 审计自维护与系统设置修改始终留痕，即使关闭了 settings 分类记录。
func IsProtectedAuditAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "settings", "data.audit-policy", "data.logs.cleanup", "audit.noise_purge":
		return true
	default:
		return false
	}
}

// AuditPolicy 审计策略（写入过滤 + 分类级自动保留天数）。
type AuditPolicy struct {
	DisabledCategories []string       `json:"disabled_categories"`
	SkipRestartXray    bool           `json:"skip_restart_xray"`
	RetentionDays      map[string]int `json:"retention_days"`
}

// IsCategoryDisabled 判断该分类是否已关闭写入（锁定分类永远返回 false）。
func (p AuditPolicy) IsCategoryDisabled(cat string) bool {
	if AuditCategoryLocked(cat) {
		return false
	}
	for _, c := range p.DisabledCategories {
		if c == cat {
			return true
		}
	}
	return false
}

// EffectiveRetentionDays 返回某分类生效的自动保留天数（显式配置优先，否则回退 fallback）。
func (p AuditPolicy) EffectiveRetentionDays(cat string, fallback int) int {
	if p.RetentionDays != nil {
		if d, ok := p.RetentionDays[cat]; ok && d >= 1 && d <= 3650 {
			return d
		}
	}
	return fallback
}

// resolveLegacyAuditRetention 读取旧版全局 retention_audit_days 作为迁移/兜底值（1–3650，默认 180）。
func resolveLegacyAuditRetention(raw string) int {
	n := defaultAuditCategoryRetention
	if raw != "" {
		var parsed int
		if err := json.Unmarshal([]byte(raw), &parsed); err == nil && parsed >= 1 && parsed <= 3650 {
			n = parsed
		}
	}
	return n
}

// LoadAuditPolicy 从 settings 表读取审计策略（防御性解析：非法项忽略、锁定分类强制保持开启；
// 缺失的分类保留天数用旧版 retention_audit_days 补齐为具体整数，保证调用方始终拿到完整映射）。
func LoadAuditPolicy(db *gorm.DB) AuditPolicy {
	policy := AuditPolicy{
		DisabledCategories: []string{},
		RetentionDays:      make(map[string]int, len(auditCategoryCatalog)),
	}
	if db == nil {
		for _, meta := range auditCategoryCatalog {
			policy.RetentionDays[meta.Code] = defaultAuditCategoryRetention
		}
		return policy
	}

	var rows []Setting
	err := db.Session(&gorm.Session{Logger: logger.Discard}).
		Select("key", "value").
		Where("key IN ?", []string{
			SettingAuditDisabledCategories,
			SettingAuditSkipRestartXray,
			SettingAuditRetentionByCategory,
			legacySettingRetentionAuditDays,
		}).
		Find(&rows).Error
	if err != nil {
		for _, meta := range auditCategoryCatalog {
			policy.RetentionDays[meta.Code] = defaultAuditCategoryRetention
		}
		return policy
	}
	vals := make(map[string]string, len(rows))
	for _, r := range rows {
		vals[r.Key] = strings.TrimSpace(r.Value)
	}

	if raw := vals[SettingAuditDisabledCategories]; raw != "" {
		var list []string
		if err := json.Unmarshal([]byte(raw), &list); err == nil {
			policy.DisabledCategories = normalizeDisabledCategories(list)
		}
	}

	policy.SkipRestartXray = vals[SettingAuditSkipRestartXray] == "1"

	baseDays := resolveLegacyAuditRetention(vals[legacySettingRetentionAuditDays])
	parsed := map[string]int{}
	if raw := vals[SettingAuditRetentionByCategory]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &parsed)
	}
	for _, meta := range auditCategoryCatalog {
		if d, ok := parsed[meta.Code]; ok && d >= 1 && d <= 3650 {
			policy.RetentionDays[meta.Code] = d
		} else {
			policy.RetentionDays[meta.Code] = baseDays
		}
	}
	return policy
}

// BackfillAuditPolicyRetention 迁移/启动时为缺失的审计分类显式回填当前全局 retention_audit_days（幂等，不升 schema 版本）。
func BackfillAuditPolicyRetention(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&Setting{}) {
		return nil
	}
	baseDays := resolveLegacyAuditRetention(readSettingValue(db, legacySettingRetentionAuditDays))
	existing := map[string]int{}
	raw := readSettingValue(db, SettingAuditRetentionByCategory)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &existing)
	}
	changed := raw == ""
	normalized := make(map[string]int, len(auditCategoryCatalog))
	for _, meta := range auditCategoryCatalog {
		if d, ok := existing[meta.Code]; ok && d >= 1 && d <= 3650 {
			normalized[meta.Code] = d
		} else {
			normalized[meta.Code] = baseDays
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	return upsertSetting(db, SettingAuditRetentionByCategory, string(data))
}

// SaveAuditPolicy 校验并持久化审计策略（拒绝未知分类、拒绝关闭锁定分类、强制所有分类填写 1–3650 整数）。
func SaveAuditPolicy(db *gorm.DB, p AuditPolicy) error {
	if db == nil {
		return errors.New("数据库未初始化")
	}

	// 1. 校验关闭记录的分类
	seenDisabled := map[string]bool{}
	disabled := make([]string, 0, len(p.DisabledCategories))
	for _, raw := range p.DisabledCategories {
		code := strings.TrimSpace(raw)
		if !IsValidAuditCategory(code) {
			return errors.New("无效的审计分类: " + code)
		}
		if AuditCategoryLocked(code) {
			return errors.New("核心分类「" + AuditCategoryLabel(code) + "」锁定不可关闭")
		}
		if !seenDisabled[code] {
			seenDisabled[code] = true
			disabled = append(disabled, code)
		}
	}
	sort.Strings(disabled)

	// 2. 校验按分类保留天数（每项必填，1–3650 整数）
	for rawKey := range p.RetentionDays {
		code := strings.TrimSpace(rawKey)
		if !IsValidAuditCategory(code) {
			return errors.New("无效的审计分类: " + code)
		}
	}
	retention := make(map[string]int, len(auditCategoryCatalog))
	for _, meta := range auditCategoryCatalog {
		days, ok := p.RetentionDays[meta.Code]
		if !ok || days < 1 || days > 3650 {
			return errors.New("保留天数需为 1–3650 的整数（分类: " + meta.Label + "）")
		}
		retention[meta.Code] = days
	}

	disabledJSON, err := json.Marshal(disabled)
	if err != nil {
		return err
	}
	retentionJSON, err := json.Marshal(retention)
	if err != nil {
		return err
	}
	skipVal := "0"
	if p.SkipRestartXray {
		skipVal = "1"
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := upsertSetting(tx, SettingAuditDisabledCategories, string(disabledJSON)); err != nil {
			return err
		}
		if err := upsertSetting(tx, SettingAuditSkipRestartXray, skipVal); err != nil {
			return err
		}
		if err := upsertSetting(tx, SettingAuditRetentionByCategory, string(retentionJSON)); err != nil {
			return err
		}
		return nil
	})
}

func normalizeDisabledCategories(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		code := strings.TrimSpace(raw)
		if !IsValidAuditCategory(code) || AuditCategoryLocked(code) || seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}
