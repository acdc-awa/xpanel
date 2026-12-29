package models

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// TestMigrateV10AccessLayerAndShareToAP 验证 v9 → v10 迁移：
//  1. 挂 AccessLayer 的明文入站回填 custom_host / custom_port / security=tls / sni；
//  2. 已有 custom_host / custom_port 的接入点不被层值覆盖；
//  3. share_sni 优先于 layer.Host，share_allow_insecure 保留；
//  4. 未挂层 + custom 分享地址（含 Hysteria 2 与经 tunnel 直通）平滑回填；
//  5. VLESS + REALITY 不被旧脏字段污染 client_tls_json；
//  6. SQLite 带 idx_inbounds_layer_id 索引时 DROP COLUMN layer_id 无报错；
//  7. access_layers 表与 6 个旧列均已物理删除，重跑 AutoMigrate 幂等；
//  8. checkSchemaCompat(db, 9) 拒绝读取 v10 库（fail-closed）。
func TestMigrateV10AccessLayerAndShareToAP(t *testing.T) {
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	// 按 v10 模型先建标准表，再手动还原成 v9 库结构：
	// 去掉 user_access_points.client_tls_json，补建 access_layers 表与 inbounds 旧 6 列及索引。
	if err := db.AutoMigrate(All()...); err != nil {
		t.Fatalf("seed base tables: %v", err)
	}
	if err := db.Exec("ALTER TABLE `user_access_points` DROP COLUMN `client_tls_json`").Error; err != nil {
		t.Fatalf("drop client_tls_json to simulate v9: %v", err)
	}
	if err := db.Exec(`CREATE TABLE access_layers (
		id integer PRIMARY KEY AUTOINCREMENT,
		server_id integer NOT NULL,
		name varchar(64) NOT NULL,
		host varchar(255) NOT NULL,
		port integer NOT NULL,
		security varchar(16) NOT NULL DEFAULT 'tls',
		remark varchar(255),
		created_at datetime,
		updated_at datetime
	)`).Error; err != nil {
		t.Fatalf("create legacy access_layers: %v", err)
	}
	for _, ddl := range []string{
		"ALTER TABLE `user_access_points` ADD COLUMN `target_type` varchar(32) NOT NULL DEFAULT ''",
		"ALTER TABLE `inbounds` ADD COLUMN `layer_id` integer",
		"ALTER TABLE `inbounds` ADD COLUMN `share_addr_strategy` varchar(16) DEFAULT 'node'",
		"ALTER TABLE `inbounds` ADD COLUMN `share_addr` varchar(255) DEFAULT ''",
		"ALTER TABLE `inbounds` ADD COLUMN `share_port` integer DEFAULT 0",
		"ALTER TABLE `inbounds` ADD COLUMN `share_sni` varchar(255) DEFAULT ''",
		"ALTER TABLE `inbounds` ADD COLUMN `share_allow_insecure` numeric DEFAULT 0",
		"CREATE INDEX `idx_inbounds_layer_id` ON `inbounds`(`layer_id`)",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("seed v9 column/index (%s): %v", ddl, err)
		}
	}

	// 造服务器
	hkSrv := Server{Name: "HK01", Host: "hk.origin.example.com", NodeID: "n-hk", Secret: "s1"}
	relaySrv := Server{Name: "GZ01", Host: "gz.entry.example.com", NodeID: "n-gz", Secret: "s2"}
	if err := db.Create(&hkSrv).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&relaySrv).Error; err != nil {
		t.Fatal(err)
	}

	// 造旧接入层（Caddy 443 TLS）
	if err := db.Exec(
		"INSERT INTO access_layers (id, server_id, name, host, port, security) VALUES (?, ?, ?, ?, ?, ?)",
		10, hkSrv.ID, "HK Caddy 443", "edge.hk.example.com", 443, "tls",
	).Error; err != nil {
		t.Fatal(err)
	}

	// 入站 1：VLESS xhttp 明文 + 挂接入层 10
	inbLayered := Inbound{
		ServerID: hkSrv.ID, Tag: "vless-xhttp-none", Protocol: ProtocolVless, Port: 10086,
		StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"path":"/xhttp"}}`,
		Type:           InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&inbLayered).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE inbounds SET layer_id = 10 WHERE id = ?", inbLayered.ID).Error; err != nil {
		t.Fatal(err)
	}

	// 入站 2：VLESS xhttp 明文 + 挂接入层 10 + 显式 share_sni & share_allow_insecure
	inbLayeredSNI := Inbound{
		ServerID: hkSrv.ID, Tag: "vless-xhttp-sni", Protocol: ProtocolVless, Port: 10087,
		StreamSettings: `{"network":"xhttp","security":"none","xhttpSettings":{"path":"/sni"}}`,
		Type:           InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&inbLayeredSNI).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"UPDATE inbounds SET layer_id = 10, share_sni = 'override.example.com', share_allow_insecure = 1 WHERE id = ?",
		inbLayeredSNI.ID,
	).Error; err != nil {
		t.Fatal(err)
	}

	// 入站 3：Hysteria 2 未挂层 + custom 分享地址 + share_port + share_sni + share_allow_insecure
	inbHy2 := Inbound{
		ServerID: hkSrv.ID, Tag: "hy2-main", Protocol: ProtocolHysteria, Port: 8443,
		StreamSettings: `{"network":"hysteria","security":"tls"}`,
		Type:           InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&inbHy2).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"UPDATE inbounds SET share_addr_strategy = 'custom', share_addr = 'hy2.example.com', share_port = 443, share_sni = 'sni.hy2.example.com', share_allow_insecure = 1 WHERE id = ?",
		inbHy2.ID,
	).Error; err != nil {
		t.Fatal(err)
	}

	// 入站 4：落地 VLESS TLS（未设 serverName/share_sni）+ 首跳 tunnel（设了 custom 分享地址和端口）
	inbTLSOrigin := Inbound{
		ServerID: hkSrv.ID, Tag: "vless-tls-origin", Protocol: ProtocolVless, Port: 20443,
		StreamSettings: `{"network":"tcp","security":"tls","tlsSettings":{}}`,
		Type:           InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&inbTLSOrigin).Error; err != nil {
		t.Fatal(err)
	}
	inbTunnel := Inbound{
		ServerID: relaySrv.ID, Tag: "tun-gz-hk", Protocol: ProtocolTunnel, Port: 30001,
		Type: InboundTypeTunnel, TargetInboundID: &inbTLSOrigin.ID, Enabled: true,
	}
	if err := db.Create(&inbTunnel).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"UPDATE inbounds SET share_addr_strategy = 'custom', share_addr = 'entry.gz.example.com', share_port = 3443 WHERE id = ?",
		inbTunnel.ID,
	).Error; err != nil {
		t.Fatal(err)
	}

	// 入站 5：VLESS REALITY（模拟老库残留 share_sni，不应写入 client_tls_json）
	inbReality := Inbound{
		ServerID: hkSrv.ID, Tag: "vless-reality", Protocol: ProtocolVless, Port: 443,
		StreamSettings: `{"network":"tcp","security":"reality","realitySettings":{"serverNames":["www.example.com"]}}`,
		Type:           InboundTypeUser, Enabled: true,
	}
	if err := db.Create(&inbReality).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE inbounds SET share_sni = 'stale.example.com', share_allow_insecure = 1 WHERE id = ?", inbReality.ID).Error; err != nil {
		t.Fatal(err)
	}

	// 造接入点（用裸 SQL 插入，模拟 v9 表尚无 client_tls_json 列）
	insertAP := func(name, customHost string, customPort int, targetID uint64) uint64 {
		res := db.Exec(
			"INSERT INTO user_access_points (name, custom_host, custom_port, target_type, target_inbound_id, enabled) VALUES (?, ?, ?, 'inbound', ?, 1)",
			name, customHost, customPort, targetID,
		)
		if res.Error != nil {
			t.Fatalf("insert ap %s: %v", name, res.Error)
		}
		var id uint64
		if err := db.Raw("SELECT last_insert_rowid()").Scan(&id).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}

	apLayeredID := insertAP("AP-挂层默认", "", 0, inbLayered.ID)
	apLayeredKeepID := insertAP("AP-挂层已有覆写", "custom.edge.example.com", 8443, inbLayered.ID)
	apLayeredSNIID := insertAP("AP-挂层显式SNI", "", 0, inbLayeredSNI.ID)
	apHy2ID := insertAP("AP-Hy2自定义", "", 0, inbHy2.ID)
	apTunnelID := insertAP("AP-Tunnel直通", "", 0, inbTunnel.ID)
	apRealityID := insertAP("AP-Reality", "", 0, inbReality.ID)

	// 执行迁移（含 DeclareSchemaMinCompatible + AutoMigrate + RecordSchemaVersion）
	if err := DeclareSchemaMinCompatible(db); err != nil {
		t.Fatalf("DeclareSchemaMinCompatible: %v", err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate v9→v10 failed: %v", err)
	}
	if err := RecordSchemaVersion(db, "v0.3.0"); err != nil {
		t.Fatalf("RecordSchemaVersion: %v", err)
	}

	// 断言表与旧列均已物理删除
	if db.Migrator().HasTable("access_layers") {
		t.Fatal("access_layers 表应已删除")
	}
	for _, col := range v10LegacyInboundColumns {
		if db.Migrator().HasColumn("inbounds", col) {
			t.Errorf("inbounds.%s 列应已删除", col)
		}
	}
	if !db.Migrator().HasColumn("user_access_points", "client_tls_json") {
		t.Fatal("user_access_points.client_tls_json 列应已创建")
	}

	loadAP := func(id uint64) UserAccessPoint {
		var ap UserAccessPoint
		if err := db.First(&ap, id).Error; err != nil {
			t.Fatalf("load ap %d: %v", id, err)
		}
		return ap
	}

	// 1. 挂层默认 AP
	ap1 := loadAP(apLayeredID)
	if ap1.CustomHost != "edge.hk.example.com" || ap1.CustomPort != 443 {
		t.Fatalf("ap1 host/port = %q:%d, want edge.hk.example.com:443", ap1.CustomHost, ap1.CustomPort)
	}
	tls1 := ap1.DecodeClientTLS()
	if tls1 == nil || tls1.Security != "tls" || tls1.SNI != "edge.hk.example.com" || tls1.AllowInsecure {
		t.Fatalf("ap1 client_tls = %+v", tls1)
	}

	// 2. 挂层已有覆写 AP：不覆盖 custom_host / custom_port，仍补齐 TLS
	ap2 := loadAP(apLayeredKeepID)
	if ap2.CustomHost != "custom.edge.example.com" || ap2.CustomPort != 8443 {
		t.Fatalf("ap2 已有覆写被篡改: %q:%d", ap2.CustomHost, ap2.CustomPort)
	}
	tls2 := ap2.DecodeClientTLS()
	if tls2 == nil || tls2.Security != "tls" || tls2.SNI != "edge.hk.example.com" {
		t.Fatalf("ap2 client_tls = %+v", tls2)
	}

	// 3. 挂层 + 显式 share_sni + allow_insecure
	ap3 := loadAP(apLayeredSNIID)
	tls3 := ap3.DecodeClientTLS()
	if tls3 == nil || tls3.Security != "tls" || tls3.SNI != "override.example.com" || !tls3.AllowInsecure {
		t.Fatalf("ap3 client_tls = %+v", tls3)
	}

	// 4. Hysteria 2 自定义分享地址
	ap4 := loadAP(apHy2ID)
	if ap4.CustomHost != "hy2.example.com" || ap4.CustomPort != 443 {
		t.Fatalf("ap4 host/port = %q:%d", ap4.CustomHost, ap4.CustomPort)
	}
	tls4 := ap4.DecodeClientTLS()
	if tls4 == nil || tls4.Security != "" || tls4.SNI != "sni.hy2.example.com" || !tls4.AllowInsecure {
		t.Fatalf("ap4 client_tls = %+v", tls4)
	}

	// 5. Tunnel 直通（首跳 custom + 落地 TLS 隐式 SNI）
	ap5 := loadAP(apTunnelID)
	if ap5.CustomHost != "entry.gz.example.com" || ap5.CustomPort != 3443 {
		t.Fatalf("ap5 host/port = %q:%d", ap5.CustomHost, ap5.CustomPort)
	}
	tls5 := ap5.DecodeClientTLS()
	if tls5 == nil || tls5.SNI != "hk.origin.example.com" {
		t.Fatalf("ap5 client_tls = %+v, want sni=hk.origin.example.com", tls5)
	}

	// 6. REALITY 入站不受旧脏 share_* 污染
	ap6 := loadAP(apRealityID)
	if tls6 := ap6.DecodeClientTLS(); tls6 != nil {
		t.Fatalf("ap6 reality client_tls should be nil, got %+v", tls6)
	}

	// 7. 重跑 AutoMigrate 幂等
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("second AutoMigrate should be idempotent: %v", err)
	}
	ap1Again := loadAP(apLayeredID)
	if ap1Again.CustomHost != ap1.CustomHost || ap1Again.ClientTLSJSON != ap1.ClientTLSJSON {
		t.Fatalf("second AutoMigrate altered ap1: before=%+v after=%+v", ap1, ap1Again)
	}

	// 8. Fail-closed：v9 面板必须被拒绝读取迁移后的库，当前版本面板应放行
	if err := checkSchemaCompat(db, 9); err == nil {
		t.Fatal("v9 面板读迁移后的库应被 fail-closed 拒绝")
	} else if !strings.Contains(err.Error(), "备份") {
		t.Fatalf("拒绝文案缺少恢复提示: %v", err)
	}
	if err := checkSchemaCompat(db, DBSchemaVersion); err != nil {
		t.Fatalf("当前版本面板读迁移后的库应放行: %v", err)
	}
}
