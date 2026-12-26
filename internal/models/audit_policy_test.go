package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openAuditPolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Setting{}, &AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func fullRetentionMap(def int) map[string]int {
	m := make(map[string]int, len(AllAuditCategories()))
	for _, c := range AllAuditCategories() {
		m[c.Code] = def
	}
	return m
}

func TestAuditPolicySaveLoadAndGuards(t *testing.T) {
	db := openAuditPolicyTestDB(t)

	// 拒绝关闭锁定分类
	if err := SaveAuditPolicy(db, AuditPolicy{
		DisabledCategories: []string{AuditCategoryBilling},
		RetentionDays:      fullRetentionMap(180),
	}); err == nil {
		t.Fatal("expected error when disabling billing")
	}
	if err := SaveAuditPolicy(db, AuditPolicy{
		DisabledCategories: []string{AuditCategoryAuth},
		RetentionDays:      fullRetentionMap(180),
	}); err == nil {
		t.Fatal("expected error when disabling auth")
	}
	// 拒绝无效分类与非法/缺失天数
	if err := SaveAuditPolicy(db, AuditPolicy{
		DisabledCategories: []string{"nonexistent"},
		RetentionDays:      fullRetentionMap(180),
	}); err == nil {
		t.Fatal("expected error for unknown category")
	}
	badRet := fullRetentionMap(180)
	badRet[AuditCategoryInbounds] = 4000
	if err := SaveAuditPolicy(db, AuditPolicy{RetentionDays: badRet}); err == nil {
		t.Fatal("expected error for out-of-range retention days")
	}
	missingRet := fullRetentionMap(180)
	delete(missingRet, AuditCategoryUsers)
	if err := SaveAuditPolicy(db, AuditPolicy{RetentionDays: missingRet}); err == nil {
		t.Fatal("expected error when category retention is missing")
	}
	zeroRet := fullRetentionMap(180)
	zeroRet[AuditCategoryUsers] = 0
	if err := SaveAuditPolicy(db, AuditPolicy{RetentionDays: zeroRet}); err == nil {
		t.Fatal("expected error when category retention is 0")
	}

	// 正常保存与回读
	ret := fullRetentionMap(120)
	ret[AuditCategoryInbounds] = 14
	ret[AuditCategoryBilling] = 365
	in := AuditPolicy{
		DisabledCategories: []string{AuditCategoryInbounds, AuditCategoryServers, AuditCategoryInbounds},
		SkipRestartXray:    true,
		RetentionDays:      ret,
	}
	if err := SaveAuditPolicy(db, in); err != nil {
		t.Fatalf("save valid policy: %v", err)
	}
	got := LoadAuditPolicy(db)
	if !got.SkipRestartXray {
		t.Fatal("expected skip_restart_xray=true")
	}
	if !got.IsCategoryDisabled(AuditCategoryInbounds) || !got.IsCategoryDisabled(AuditCategoryServers) {
		t.Fatalf("expected inbounds/servers disabled, got %+v", got.DisabledCategories)
	}
	if got.IsCategoryDisabled(AuditCategoryBilling) || got.IsCategoryDisabled(AuditCategoryAuth) {
		t.Fatal("locked categories must never be disabled")
	}
	if got.EffectiveRetentionDays(AuditCategoryInbounds, 180) != 14 {
		t.Fatalf("unexpected inbounds retention: %d", got.EffectiveRetentionDays(AuditCategoryInbounds, 180))
	}
	if got.EffectiveRetentionDays(AuditCategoryUsers, 180) != 120 {
		t.Fatalf("expected 120 for users, got %d", got.EffectiveRetentionDays(AuditCategoryUsers, 180))
	}

	// 即使库里被手工写入锁定分类，LoadAuditPolicy 也会防御性过滤
	if err := upsertSetting(db, SettingAuditDisabledCategories, `["billing","auth","other","bad"]`); err != nil {
		t.Fatalf("seed corrupted setting: %v", err)
	}
	corrupted := LoadAuditPolicy(db)
	if len(corrupted.DisabledCategories) != 1 || corrupted.DisabledCategories[0] != AuditCategoryOther {
		t.Fatalf("expected only [other], got %+v", corrupted.DisabledCategories)
	}
}

func TestBackfillAuditPolicyRetention(t *testing.T) {
	db := openAuditPolicyTestDB(t)
	if err := upsertSetting(db, legacySettingRetentionAuditDays, "240"); err != nil {
		t.Fatalf("seed legacy setting: %v", err)
	}
	if err := BackfillAuditPolicyRetention(db); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	got := LoadAuditPolicy(db)
	for _, meta := range AllAuditCategories() {
		if got.RetentionDays[meta.Code] != 240 {
			t.Fatalf("category %s expected 240, got %d", meta.Code, got.RetentionDays[meta.Code])
		}
	}
	// 修改单项后再次执行 backfill，不应覆盖已定制值
	got.RetentionDays[AuditCategoryInbounds] = 15
	if err := SaveAuditPolicy(db, got); err != nil {
		t.Fatalf("save updated policy: %v", err)
	}
	if err := BackfillAuditPolicyRetention(db); err != nil {
		t.Fatalf("second backfill: %v", err)
	}
	after := LoadAuditPolicy(db)
	if after.RetentionDays[AuditCategoryInbounds] != 15 || after.RetentionDays[AuditCategoryBilling] != 240 {
		t.Fatalf("unexpected retention after idempotent backfill: %+v", after.RetentionDays)
	}
}
