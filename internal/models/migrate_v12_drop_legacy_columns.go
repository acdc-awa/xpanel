package models

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// v12LegacyColumnSpec v12 一次性移除的 6 个历史/冗余列清单（均无索引，可直接 DROP COLUMN）。
type v12LegacyColumnSpec struct {
	table string
	cols  []string
}

var v12LegacyColumns = []v12LegacyColumnSpec{
	{table: "users", cols: []string{"device_limit", "plan_device_limit"}},
	{table: "plans", cols: []string{"device_limit"}},
	{table: "inbounds", cols: []string{"internal_uuid"}},
	{table: "servers", cols: []string{"server_type"}},
	{table: "user_access_points", cols: []string{"target_type"}},
}

// migrateV12DropLegacyColumns v12（2026-12-27）迁移：
//  1. 删列前兜底：
//     - 若老库仍存在 inbounds.internal_uuid，先把非空凭据回填给缺少 internal_uuid 的引用出站
//       （server_outbounds.internal_uuid 为现役字段），防止老库跨版本跳升丢凭据；
//     - 若老库仍存在 user_access_points.target_type，先把 target_type != 'inbound' 却残留
//       target_inbound_id 的行归零为 NULL，防止删列后孤儿引用意外变为已绑定状态。
//  2. 物理删除 5 张表上共 6 个历史/恒定列（均无索引，使用原生 ALTER TABLE DROP COLUMN
//     以规避 glebarez/sqlite Migrator().DropColumn 对裸列名静默失效的问题）。
//
// 必须在 db.AutoMigrate(All()...) 之前执行（模型已移除这 6 列，AutoMigrate 不会删列），全程幂等。
func migrateV12DropLegacyColumns(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	m := db.Migrator()

	// 步骤 A：删 inbounds.internal_uuid 前，将老库残留凭据回填到 server_outbounds.internal_uuid
	if m.HasTable("inbounds") && m.HasColumn("inbounds", "internal_uuid") &&
		m.HasTable("server_outbounds") && m.HasColumn("server_outbounds", "internal_uuid") &&
		m.HasColumn("server_outbounds", "inbound_ref") {
		if err := backfillOutboundInternalUUIDFromLegacyInbound(db); err != nil {
			return err
		}
	}

	// 步骤 B：删 user_access_points.target_type 前，清理非 inbound 形态却残留的 target_inbound_id
	if m.HasTable("user_access_points") &&
		m.HasColumn("user_access_points", "target_type") &&
		m.HasColumn("user_access_points", "target_inbound_id") {
		if err := db.Exec(
			"UPDATE `user_access_points` SET `target_inbound_id` = NULL WHERE (`target_type` IS NULL OR `target_type` != 'inbound') AND `target_inbound_id` IS NOT NULL",
		).Error; err != nil {
			return fmt.Errorf("v12 迁移清理未绑定接入点残留目标失败: %w", err)
		}
	}

	// 步骤 C：原生 ALTER TABLE DROP COLUMN 逐一删除 6 个旧列（幂等）
	for _, spec := range v12LegacyColumns {
		if !m.HasTable(spec.table) {
			continue
		}
		for _, col := range spec.cols {
			if !m.HasColumn(spec.table, col) {
				continue
			}
			if err := db.Exec("ALTER TABLE `" + spec.table + "` DROP COLUMN `" + col + "`").Error; err != nil {
				return fmt.Errorf("v12 迁移删除 %s.%s 列失败: %w", spec.table, col, err)
			}
		}
	}
	return nil
}

func backfillOutboundInternalUUIDFromLegacyInbound(db *gorm.DB) error {
	type legacyObRow struct {
		ID         uint64
		InboundRef *uint64
	}
	var obs []legacyObRow
	if err := db.Raw(
		"SELECT `id`, `inbound_ref` FROM `server_outbounds` WHERE `inbound_ref` IS NOT NULL AND (`internal_uuid` IS NULL OR `internal_uuid` = '')",
	).Scan(&obs).Error; err != nil {
		return fmt.Errorf("v12 迁移读取缺凭据出站失败: %w", err)
	}
	for _, ob := range obs {
		if ob.InboundRef == nil || *ob.InboundRef == 0 {
			continue
		}
		var legacyUUID string
		if err := db.Raw("SELECT `internal_uuid` FROM `inbounds` WHERE `id` = ?", *ob.InboundRef).Scan(&legacyUUID).Error; err != nil {
			return fmt.Errorf("v12 迁移读取入站 %d 历史 internal_uuid 失败: %w", *ob.InboundRef, err)
		}
		legacyUUID = strings.TrimSpace(legacyUUID)
		if legacyUUID == "" {
			continue
		}
		if err := db.Exec("UPDATE `server_outbounds` SET `internal_uuid` = ? WHERE `id` = ?", legacyUUID, ob.ID).Error; err != nil {
			return fmt.Errorf("v12 迁移回填出站 %d internal_uuid 失败: %w", ob.ID, err)
		}
	}
	return nil
}
