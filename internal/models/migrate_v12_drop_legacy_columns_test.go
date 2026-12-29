package models

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openTestV12DB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	return db
}

// TestMigrateV12DropLegacyColumns_FromV11 模拟 v11 库升级到 v12：
//  1. 6 个历史列均被物理删除；
//  2. 老库 inbounds.internal_uuid 在删列前被回填到引用它的 server_outbounds.internal_uuid；
//  3. user_access_points 中 target_type != 'inbound' 却残留的 target_inbound_id 被清空为 NULL，
//     正常 target_type='inbound' 的绑定原样保留；
//  4. 现役列 server_outbounds.internal_uuid 与 audit_logs.target_type 完好无损；
//  5. 重复执行 AutoMigrate 幂等，且旧版 v11 面板被 CheckSchemaCompat 拒绝。
func TestMigrateV12DropLegacyColumns_FromV11(t *testing.T) {
	db := openTestV12DB(t)

	// 先建出当前 v12 基础表，再手工补回 v11 仍存在的 6 个老列（模拟生产 v11 库形态）
	if err := db.AutoMigrate(All()...); err != nil {
		t.Fatalf("初始化基础表失败: %v", err)
	}
	addLegacy := []string{
		"ALTER TABLE `users` ADD COLUMN `device_limit` integer DEFAULT 0",
		"ALTER TABLE `users` ADD COLUMN `plan_device_limit` integer DEFAULT 0",
		"ALTER TABLE `plans` ADD COLUMN `device_limit` integer DEFAULT 0",
		"ALTER TABLE `inbounds` ADD COLUMN `internal_uuid` text DEFAULT ''",
		"ALTER TABLE `servers` ADD COLUMN `server_type` text DEFAULT 'xray'",
		"ALTER TABLE `user_access_points` ADD COLUMN `target_type` varchar(32) NOT NULL DEFAULT ''",
	}
	for _, stmt := range addLegacy {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("构造 v11 老列失败 (%s): %v", stmt, err)
		}
	}

	// 插入测试数据：
	// - 一条旧 relay 入站带 internal_uuid，被一条空 internal_uuid 的出站引用
	// - 两条接入点：1 号正常绑定（target_type='inbound'），2 号未绑定（target_type=''）但残留了 target_inbound_id
	if err := db.Exec(
		"INSERT INTO `servers` (`id`, `server_type`, `name`, `host`, `node_id`, `secret`) VALUES (1, 'xray', 'HK', '1.2.3.4', 'n1', 'sec')",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO `inbounds` (`id`, `server_id`, `tag`, `protocol`, `port`, `type`, `internal_uuid`) VALUES (10, 1, 'relay-in', 'vless', 443, 'relay', 'legacy-relay-uuid-v11')",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO `server_outbounds` (`id`, `server_id`, `tag`, `protocol`, `inbound_ref`, `internal_uuid`) VALUES (20, 1, 'to-hk', 'vless', 10, '')",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO `user_access_points` (`id`, `name`, `target_type`, `target_inbound_id`, `enabled`) VALUES (1, '有效接入点', 'inbound', 10, 1), (2, '脏未绑定接入点', '', 10, 1)",
	).Error; err != nil {
		t.Fatal(err)
	}

	if err := DeclareSchemaMinCompatible(db); err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("v12 迁移失败: %v", err)
	}
	if err := RecordSchemaVersion(db, "test-v12"); err != nil {
		t.Fatal(err)
	}

	// 1. 断言 6 列全部物理删除
	m := db.Migrator()
	for _, spec := range v12LegacyColumns {
		for _, col := range spec.cols {
			if m.HasColumn(spec.table, col) {
				t.Errorf("期望 %s.%s 已被 v12 迁移删除，实际仍存在", spec.table, col)
			}
		}
	}

	// 2. 断言现役同名列完好保留
	if !m.HasColumn("server_outbounds", "internal_uuid") {
		t.Fatal("现役列 server_outbounds.internal_uuid 不得被删除")
	}
	if !m.HasColumn("audit_logs", "target_type") {
		t.Fatal("现役列 audit_logs.target_type 不得被删除")
	}

	// 3. 断言出站 internal_uuid 继承自旧 inbounds.internal_uuid，且入站已归正为 user
	var ob ServerOutbound
	if err := db.First(&ob, 20).Error; err != nil {
		t.Fatal(err)
	}
	if ob.InternalUUID != "legacy-relay-uuid-v11" {
		t.Fatalf("出站 internal_uuid 回填失败：期望 legacy-relay-uuid-v11，实际 %q", ob.InternalUUID)
	}
	var inb Inbound
	if err := db.First(&inb, 10).Error; err != nil {
		t.Fatal(err)
	}
	if inb.Type != InboundTypeUser {
		t.Fatalf("旧 relay 入站应归正为 user，实际 %q", inb.Type)
	}

	// 4. 断言接入点 1 保留绑定，接入点 2 的脏 target_inbound_id 被清空为 nil
	var ap1, ap2 UserAccessPoint
	if err := db.First(&ap1, 1).Error; err != nil {
		t.Fatal(err)
	}
	if ap1.TargetInboundID == nil || *ap1.TargetInboundID != 10 {
		t.Fatalf("有效接入点应保留 target_inbound_id=10，实际 %v", ap1.TargetInboundID)
	}
	if err := db.First(&ap2, 2).Error; err != nil {
		t.Fatal(err)
	}
	if ap2.TargetInboundID != nil {
		t.Fatalf("未绑定接入点残留的 target_inbound_id 应被清空为 nil，实际 %d", *ap2.TargetInboundID)
	}

	// 5. 再次运行 AutoMigrate 应完全幂等
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("重复运行 AutoMigrate 不幂等: %v", err)
	}

	// 6. 旧版 v11 面板必须被 fail-closed 拦截
	if err := checkSchemaCompat(db, 11); err == nil {
		t.Fatal("v11 面板不应被允许读取 v12 数据库")
	}
	if err := checkSchemaCompat(db, 12); err != nil {
		t.Fatalf("v12 面板应放行 v12 数据库: %v", err)
	}
}

// TestFreshDBHasNoV12LegacyColumns 验证从零建库不会生成任何 v12 已移除的 6 个历史列。
func TestFreshDBHasNoV12LegacyColumns(t *testing.T) {
	db := openTestV12DB(t)
	if err := DeclareSchemaMinCompatible(db); err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	m := db.Migrator()
	for _, spec := range v12LegacyColumns {
		for _, col := range spec.cols {
			if m.HasColumn(spec.table, col) {
				t.Errorf("全新库不应包含已移除历史列 %s.%s", spec.table, col)
			}
		}
	}
}

// TestAutoMigrateCleansNonTLSStaleCertRefs 验证启动迁移幂等清空非 TLS 入站上残留的 cert_id 与孤儿 pending_certs，
// 同时完整保留 TLS / Hysteria 入站的有效证书绑定。
func TestAutoMigrateCleansNonTLSStaleCertRefs(t *testing.T) {
	db := openTestV12DB(t)
	if err := DeclareSchemaMinCompatible(db); err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}

	certStale := uint64(101)
	certKeep := uint64(102)
	staleReality := Inbound{
		ServerID: 1, Tag: "reality-dirty", Protocol: ProtocolVless, Port: 4431,
		Type: InboundTypeUser, CertID: &certStale,
		StreamSettings: `{"network":"tcp","security":"reality"}`,
	}
	validTLS := Inbound{
		ServerID: 1, Tag: "tls-valid", Protocol: ProtocolVless, Port: 4432,
		Type: InboundTypeUser, CertID: &certKeep,
		StreamSettings: `{"network":"tcp","security":"tls"}`,
	}
	validHy2 := Inbound{
		ServerID: 1, Tag: "hy2-valid", Protocol: ProtocolHysteria, Port: 8443,
		Type: InboundTypeUser, CertID: &certKeep,
	}
	if err := db.Create(&staleReality).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&validTLS).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&validHy2).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&PendingCert{ServerID: 1, CertID: certStale, Status: "pending"})
	db.Create(&PendingCert{ServerID: 1, CertID: certKeep, Status: "pending"})

	if err := AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate 二次执行失败: %v", err)
	}

	var gotReality, gotTLS, gotHy2 Inbound
	db.First(&gotReality, staleReality.ID)
	db.First(&gotTLS, validTLS.ID)
	db.First(&gotHy2, validHy2.ID)
	if gotReality.CertID != nil {
		t.Fatalf("非 TLS 入站残留 cert_id 应被启动迁移清空，实际 %v", *gotReality.CertID)
	}
	if gotTLS.CertID == nil || *gotTLS.CertID != certKeep {
		t.Fatalf("TLS 入站 cert_id 应保留 %d，实际 %v", certKeep, gotTLS.CertID)
	}
	if gotHy2.CertID == nil || *gotHy2.CertID != certKeep {
		t.Fatalf("Hysteria 入站 cert_id 应保留 %d，实际 %v", certKeep, gotHy2.CertID)
	}

	var stalePC, keepPC int64
	db.Model(&PendingCert{}).Where("server_id = 1 AND cert_id = ?", certStale).Count(&stalePC)
	db.Model(&PendingCert{}).Where("server_id = 1 AND cert_id = ?", certKeep).Count(&keepPC)
	if stalePC != 0 {
		t.Fatalf("已无 TLS 入站引用的 pending_certs 应被清理，实际 %d", stalePC)
	}
	if keepPC != 1 {
		t.Fatalf("仍在引用的 pending_certs 应保留 1 条，实际 %d", keepPC)
	}
}
