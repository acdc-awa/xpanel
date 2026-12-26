package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMigrateV11ServerNICAndDropBillingCycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	// 构造 v10 老库表结构与样例数据
	stmts := []string{
		`CREATE TABLE settings (id integer PRIMARY KEY AUTOINCREMENT, key varchar(64) UNIQUE, value text, updated_at datetime)`,
		`CREATE TABLE servers (
			id integer PRIMARY KEY AUTOINCREMENT,
			server_type varchar(32) DEFAULT 'xray',
			name varchar(64) NOT NULL,
			host varchar(255) NOT NULL,
			node_id varchar(32) NOT NULL UNIQUE,
			secret varchar(64) NOT NULL,
			location varchar(64),
			remark varchar(255),
			expire_at varchar(10),
			billing_cycle varchar(32),
			price varchar(64),
			idc_address varchar(255),
			nic_reset_period varchar(16) DEFAULT '',
			nic_cycle_start varchar(10),
			nic_cycle_days integer DEFAULT 0,
			nic_quota_gb integer DEFAULT 0,
			nic_quota_direction varchar(8) DEFAULT 'total',
			status integer DEFAULT 0,
			sort_order integer DEFAULT 0,
			deleted_at datetime,
			created_at datetime,
			updated_at datetime
		)`,
		`CREATE TABLE server_nic_traffic_daily (
			id integer PRIMARY KEY AUTOINCREMENT,
			server_id integer NOT NULL,
			date varchar(10) NOT NULL,
			rx_bytes integer NOT NULL,
			tx_bytes integer NOT NULL,
			last_raw_rx integer NOT NULL,
			last_raw_tx integer NOT NULL,
			created_at datetime,
			updated_at datetime
		)`,
		`INSERT INTO settings(key, value) VALUES ('business_timezone', 'Asia/Shanghai')`,
		`INSERT INTO servers(id, name, host, node_id, secret, expire_at, billing_cycle, price, nic_reset_period, nic_cycle_start, nic_cycle_days) VALUES
			(1, 's-annual-monthly', '1.1.1.1', 'n1', 'sec', '2027-05-20', '年付', '$29.9', '1m', '', 0),
			(2, 's-monthly', '1.1.1.2', 'n2', 'sec', '2026-12-25', '月付', '月付 ¥35', '', '', 0),
			(3, 's-custom-days', '1.1.1.3', 'n3', 'sec', '', '', '', '', '2026-10-01', 30),
			(4, 's-natural', '1.1.1.4', 'n4', 'sec', '2027-01-01', '年付', '', 'natural_month', '', 0)`,
		`INSERT INTO server_nic_traffic_daily(server_id, date, rx_bytes, tx_bytes, last_raw_rx, last_raw_tx) VALUES
			(1, '2026-12-20', 1000, 2000, 5000, 6000)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}

	if err := migrateV11ServerNICAndDropBillingCycle(db); err != nil {
		t.Fatalf("migrate v11 failed: %v", err)
	}
	// 幂等重跑
	if err := migrateV11ServerNICAndDropBillingCycle(db); err != nil {
		t.Fatalf("migrate v11 second run failed: %v", err)
	}

	m := db.Migrator()
	if m.HasTable("server_nic_traffic_daily") {
		t.Fatal("旧表 server_nic_traffic_daily 应已删除")
	}
	for _, col := range v11LegacyServerColumns {
		if m.HasColumn("servers", col) {
			t.Fatalf("旧列 servers.%s 应已删除", col)
		}
	}

	var srvs []Server
	if err := db.Order("id ASC").Find(&srvs).Error; err != nil {
		t.Fatalf("query servers: %v", err)
	}
	if len(srvs) != 4 {
		t.Fatalf("want 4 servers, got %d", len(srvs))
	}

	// s1: 年付 + $29.9 → price "年付 $29.9", mode monthly, anchor 2027-05-20 00:00
	if srvs[0].Price != "年付 $29.9" || srvs[0].NICResetMode != "monthly" || srvs[0].NICResetAnchor != "2027-05-20 00:00" {
		t.Fatalf("s1 迁移结果不符: %+v", srvs[0])
	}
	// s2: price 已含 "月付" 不重复拼，mode monthly, anchor 2026-12-25 00:00
	if srvs[1].Price != "月付 ¥35" || srvs[1].NICResetMode != "monthly" || srvs[1].NICResetAnchor != "2026-12-25 00:00" {
		t.Fatalf("s2 迁移结果不符: %+v", srvs[1])
	}
	// s3: fixed_days 30, anchor 2026-10-01 00:00
	if srvs[2].NICResetMode != "fixed_days" || srvs[2].NICResetAnchor != "2026-10-01 00:00" || srvs[2].NICResetDays != 30 {
		t.Fatalf("s3 迁移结果不符: %+v", srvs[2])
	}
	// s4: price "年付", mode natural_month, anchor 00:00
	if srvs[3].Price != "年付" || srvs[3].NICResetMode != "natural_month" || srvs[3].NICResetAnchor != "00:00" {
		t.Fatalf("s4 迁移结果不符: %+v", srvs[3])
	}

	var buckets []ServerNICTraffic
	if err := db.Find(&buckets).Error; err != nil {
		t.Fatalf("query buckets: %v", err)
	}
	if len(buckets) != 1 || buckets[0].RxBytes != 1000 || buckets[0].TxBytes != 2000 || buckets[0].BaselineJSON == "" {
		t.Fatalf("旧日表迁移不符: %+v", buckets)
	}

	// 验证 v11 fail-closed 护栏：声明 MinCompatible 后，v10 面板必须被拒、v11 面板放行
	if err := DeclareSchemaMinCompatible(db); err != nil {
		t.Fatalf("declare min compat: %v", err)
	}
	if err := checkSchemaCompat(db, 10); err == nil {
		t.Fatal("v10 面板读 v11 库应被 fail-closed 拒绝")
	}
	if err := checkSchemaCompat(db, DBSchemaVersion); err != nil {
		t.Fatalf("v11 面板读 v11 库应放行: %v", err)
	}
}

// 回归测试：若迁移曾中断导致 servers 旧列已删、仅剩 server_nic_traffic_daily 表，
// 重跑迁移不得用空旧列把已迁移的重置规则覆写成 natural_month / 00:00 / 0。
func TestMigrateV11RetryWithOnlyDailyTablePreservesServerRules(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Server{}, &Setting{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Create(&Setting{Key: "business_timezone", Value: "Asia/Shanghai"}).Error; err != nil {
		t.Fatal(err)
	}
	srv := Server{
		Name: "preserved", Host: "2.2.2.2", NodeID: "n-keep", Secret: "sec",
		NICResetMode: "fixed_days", NICResetAnchor: "2026-11-10 08:30", NICResetDays: 30,
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE server_nic_traffic_daily (
		id integer PRIMARY KEY AUTOINCREMENT,
		server_id integer NOT NULL,
		date varchar(10) NOT NULL,
		rx_bytes integer NOT NULL,
		tx_bytes integer NOT NULL,
		last_raw_rx integer NOT NULL,
		last_raw_tx integer NOT NULL,
		created_at datetime,
		updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO server_nic_traffic_daily(server_id, date, rx_bytes, tx_bytes, last_raw_rx, last_raw_tx)
		VALUES (?, '2026-12-20', 300, 400, 1000, 2000)`, srv.ID).Error; err != nil {
		t.Fatal(err)
	}

	if err := migrateV11ServerNICAndDropBillingCycle(db); err != nil {
		t.Fatalf("retry migrate v11 failed: %v", err)
	}

	var got Server
	if err := db.First(&got, srv.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.NICResetMode != "fixed_days" || got.NICResetAnchor != "2026-11-10 08:30" || got.NICResetDays != 30 {
		t.Fatalf("重跑迁移覆写了已迁移的重置规则: %+v", got)
	}
	if db.Migrator().HasTable("server_nic_traffic_daily") {
		t.Fatal("旧日表应已删除")
	}
	var buckets []ServerNICTraffic
	if err := db.Where("server_id = ?", srv.ID).Find(&buckets).Error; err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 1 || buckets[0].RxBytes != 300 || buckets[0].TxBytes != 400 {
		t.Fatalf("旧日表数据应迁移入分桶表: %+v", buckets)
	}
}
