package nodegate

import (
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
)

func openNICTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Setting{}, &models.Server{}, &models.NodeReport{}, &models.ServerNICTraffic{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestHubNICAccumulateAndFlush_MinuteSplitAndBootID(t *testing.T) {
	db := openNICTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	_ = db.Create(&models.Setting{Key: "business_timezone", Value: "Asia/Shanghai"}).Error
	srv := models.Server{
		ID: 1, Name: "s1", Host: "1.1.1.1", NodeID: "n1", Secret: "sec",
		NICResetMode: services.NICResetModeMonthly, NICResetAnchor: "2026-12-15 14:37",
	}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatalf("create server: %v", err)
	}

	h := &Hub{
		DB:         db,
		nicAcc:     make(map[uint64]*nicAccumulator),
		nicConfigs: make(map[uint64]*models.Server),
	}
	h.loadNICBaselines()

	t1 := time.Date(2026, 12, 15, 14, 35, 0, 0, loc)
	t2 := time.Date(2026, 12, 15, 14, 36, 50, 0, loc)
	t3 := time.Date(2026, 12, 15, 14, 37, 10, 0, loc)

	// 首帧建立基线
	h.accumulateNIC(1, t1, "boot-a", []protocol.NICCounter{{Name: "eth0", RxBytes: 1000, TxBytes: 500}}, 0, 0)
	// 重置前增量 +500/+200 → 14:00 桶
	h.accumulateNIC(1, t2, "boot-a", []protocol.NICCounter{{Name: "eth0", RxBytes: 1500, TxBytes: 700}}, 0, 0)
	// 重置后增量 +300/+100 → 14:37 桶
	h.accumulateNIC(1, t3, "boot-a", []protocol.NICCounter{{Name: "eth0", RxBytes: 1800, TxBytes: 800}}, 0, 0)
	h.flushNIC(t3)

	var rows []models.ServerNICTraffic
	if err := db.Where("server_id = 1").Order("bucket_start ASC").Find(&rows).Error; err != nil {
		t.Fatalf("query buckets: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("跨重置分钟应拆成 2 个桶，实际 %d: %+v", len(rows), rows)
	}
	if rows[0].BucketStart != time.Date(2026, 12, 15, 14, 0, 0, 0, loc).UTC().Unix() || rows[0].RxBytes != 500 || rows[0].TxBytes != 200 {
		t.Fatalf("旧周期桶不符: %+v", rows[0])
	}
	if rows[1].BucketStart != time.Date(2026, 12, 15, 14, 37, 0, 0, loc).UTC().Unix() || rows[1].RxBytes != 300 || rows[1].TxBytes != 100 {
		t.Fatalf("新周期桶不符: %+v", rows[1])
	}

	// 模拟主控重启：新 Hub 从 DB 恢复基线，不因同次开机数值回退暴涨，真实重启才从 0 起算
	h2 := &Hub{
		DB:         db,
		nicAcc:     make(map[uint64]*nicAccumulator),
		nicConfigs: make(map[uint64]*models.Server),
	}
	h2.loadNICBaselines()
	t4 := time.Date(2026, 12, 15, 14, 40, 0, 0, loc)
	h2.accumulateNIC(1, t4, "boot-a", []protocol.NICCounter{{Name: "eth0", RxBytes: 1700, TxBytes: 750}}, 0, 0) // 同开机回退 → 0
	h2.accumulateNIC(1, t4, "boot-b", []protocol.NICCounter{{Name: "eth0", RxBytes: 200, TxBytes: 50}}, 0, 0)   // 真重启 → +200/+50
	h2.flushNIC(t4)

	var rowAfter models.ServerNICTraffic
	if err := db.Where("server_id = 1 AND bucket_start = ?", rows[1].BucketStart).First(&rowAfter).Error; err != nil {
		t.Fatalf("query updated bucket: %v", err)
	}
	if rowAfter.RxBytes != 500 || rowAfter.TxBytes != 150 {
		t.Fatalf("重启续算期望 500/150，实际 %d/%d", rowAfter.RxBytes, rowAfter.TxBytes)
	}
}

func TestHubNICRejectsSupersededConnFrames(t *testing.T) {
	db := openNICTestDB(t)
	h := &Hub{
		DB:         db,
		conns:      make(map[uint64]*Conn),
		nicAcc:     make(map[uint64]*nicAccumulator),
		nicConfigs: make(map[uint64]*models.Server),
	}
	oldConn := &Conn{ServerID: 1}
	newConn := &Conn{ServerID: 1}
	h.conns[1] = newConn

	if h.isCurrentConn(oldConn) {
		t.Fatal("已被替换的旧连接应返回 isCurrentConn=false")
	}
	if !h.isCurrentConn(newConn) {
		t.Fatal("当前连接应返回 isCurrentConn=true")
	}
}
