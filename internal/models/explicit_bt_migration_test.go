package models

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMigrateExplicitBTRoutingRules(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Setting{}, &Server{}, &ServerOutbound{}, &ServerRoutingRule{}); err != nil {
		t.Fatal(err)
	}

	srv := Server{Name: "s1", Host: "1.1.1.1", NodeID: "n1", Secret: "sec"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&ServerOutbound{ServerID: srv.ID, Tag: "blocked", Protocol: "blackhole", Enabled: true})
	tunnel := ServerRoutingRule{ServerID: srv.ID, OutboundTag: "out-tun", Priority: TunnelRulePriority, OwnerInboundID: 1, Enabled: true}
	normal := ServerRoutingRule{ServerID: srv.ID, OutboundTag: "direct", Domain: "example.com", Priority: 0, Enabled: true}
	db.Create(&tunnel)
	db.Create(&normal)

	// 首次迁移：应补一条显式 BT 规则，且排在直通规则之后、普通规则之前
	if err := migrateExplicitBTRoutingRules(db); err != nil {
		t.Fatal(err)
	}
	var rules []ServerRoutingRule
	if err := db.Where("server_id = ?", srv.ID).Order("priority ASC, id ASC").Find(&rules).Error; err != nil {
		t.Fatal(err)
	}
	if len(rules) != 3 {
		t.Fatalf("want 3 rules after migration, got %d: %+v", len(rules), rules)
	}
	if rules[0].ID != tunnel.ID || rules[1].Protocol != "bittorrent" || rules[1].OutboundTag != "blocked" || rules[2].ID != normal.ID {
		t.Fatalf("unexpected migrated order: %+v", rules)
	}

	// 管理员删掉 BT 规则后再次运行迁移 → 幂等标记已写入，不得补回
	if err := db.Delete(&rules[1]).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateExplicitBTRoutingRules(db); err != nil {
		t.Fatal(err)
	}
	var cnt int64
	db.Model(&ServerRoutingRule{}).Where("server_id = ? AND protocol = ?", srv.ID, "bittorrent").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("migration re-inserted BT rule after user deleted it")
	}
}
