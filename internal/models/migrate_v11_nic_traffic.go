package models

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// v11LegacyServerColumns v11 退役的 servers 周期/计费列。
var v11LegacyServerColumns = []string{
	"billing_cycle",
	"nic_reset_period",
	"nic_cycle_start",
	"nic_cycle_days",
}

// migrateV11ServerNICAndDropBillingCycle v11（2026-12-23）迁移：
//  1. 为 servers 补齐新重置与校准列，建 server_nic_traffic 分桶表；
//  2. 把存量 servers.billing_cycle 合并进 price（不丢资产备注），并把旧周期配置平滑映射到
//     (nic_reset_mode, nic_reset_anchor, nic_reset_days)；
//  3. 把 server_nic_traffic_daily 历史日行转入 server_nic_traffic（按业务时区当天 00:00 的 UTC 时间戳，
//     保留 last_raw 基线供旧 agent 无缝续算）；
//  4. 物理删除 server_nic_traffic_daily 表与 servers 上 4 个旧列。
//
// 必须在 db.AutoMigrate(All()...) 之前执行（模型已无旧表/旧列），全程幂等。
func migrateV11ServerNICAndDropBillingCycle(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	m := db.Migrator()
	hasServers := m.HasTable("servers")
	hasDailyTable := m.HasTable("server_nic_traffic_daily")
	hasAnyLegacyCol := false
	if hasServers {
		for _, col := range v11LegacyServerColumns {
			if m.HasColumn("servers", col) {
				hasAnyLegacyCol = true
				break
			}
		}
	}
	if !hasDailyTable && !hasAnyLegacyCol {
		return nil // 全新库或已完成 v11 迁移
	}

	// 步骤 A：确保新表与新列就位
	if err := db.AutoMigrate(&ServerNICTraffic{}); err != nil {
		return fmt.Errorf("v11 迁移创建 server_nic_traffic 表失败: %w", err)
	}
	if hasServers {
		addCols := []struct {
			name string
			ddl  string
		}{
			{"nic_reset_mode", "varchar(20) DEFAULT 'natural_month'"},
			{"nic_reset_anchor", "varchar(16) DEFAULT ''"},
			{"nic_reset_days", "integer DEFAULT 0"},
			{"nic_interfaces", "varchar(255) DEFAULT ''"},
			{"nic_cal_cycle_start", "varchar(32) DEFAULT ''"},
			{"nic_cal_rx_offset", "integer DEFAULT 0"},
			{"nic_cal_tx_offset", "integer DEFAULT 0"},
		}
		for _, c := range addCols {
			if !m.HasColumn("servers", c.name) {
				if err := db.Exec("ALTER TABLE `servers` ADD COLUMN `" + c.name + "` " + c.ddl).Error; err != nil {
					return fmt.Errorf("v11 迁移新增 servers.%s 列失败: %w", c.name, err)
				}
			}
		}

		// 步骤 B：仅当旧列仍存在时才迁移 servers 行（避免旧列已删、仅剩旧日表中断重跑时覆写已迁配置）
		if hasAnyLegacyCol {
			if err := migrateV11ServerRows(db); err != nil {
				return err
			}
		}
	}

	// 步骤 C：迁移 server_nic_traffic_daily → server_nic_traffic
	if hasDailyTable {
		if err := migrateV11DailyToBuckets(db); err != nil {
			return err
		}
		if err := m.DropTable("server_nic_traffic_daily"); err != nil {
			return fmt.Errorf("v11 迁移删除 server_nic_traffic_daily 表失败: %w", err)
		}
	}

	// 步骤 D：删除 servers 上 4 个废弃列
	if hasServers {
		for _, col := range v11LegacyServerColumns {
			if !m.HasColumn("servers", col) {
				continue
			}
			if err := db.Exec("ALTER TABLE `servers` DROP COLUMN `" + col + "`").Error; err != nil {
				return fmt.Errorf("v11 迁移删除 servers.%s 列失败: %w", col, err)
			}
		}
	}
	return nil
}

type legacyV11ServerRow struct {
	ID             uint64
	ExpireAt       string
	BillingCycle   string
	Price          string
	NICResetPeriod string
	NICCycleStart  string
	NICCycleDays   int
}

func migrateV11ServerRows(db *gorm.DB) error {
	m := db.Migrator()
	sel := func(col, fallback string) string {
		if m.HasColumn("servers", col) {
			return "`" + col + "`"
		}
		return fallback + " AS `" + col + "`"
	}
	q := fmt.Sprintf(
		"SELECT `id`, `expire_at`, `price`, %s, %s, %s, %s FROM `servers`",
		sel("billing_cycle", "''"),
		sel("nic_reset_period", "''"),
		sel("nic_cycle_start", "''"),
		sel("nic_cycle_days", "0"),
	)
	var rows []legacyV11ServerRow
	if err := db.Raw(q).Scan(&rows).Error; err != nil {
		return fmt.Errorf("v11 迁移读取 servers 失败: %w", err)
	}

	migrated := 0
	for _, r := range rows {
		newPrice := mergeBillingCycleIntoPrice(r.BillingCycle, r.Price)
		mode, anchor, days := mapLegacyNICCycle(r.BillingCycle, r.ExpireAt, r.NICResetPeriod, r.NICCycleStart, r.NICCycleDays)
		updates := map[string]any{
			"price":            newPrice,
			"nic_reset_mode":   mode,
			"nic_reset_anchor": anchor,
			"nic_reset_days":   days,
		}
		if err := db.Table("servers").Where("id = ?", r.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("v11 迁移更新服务器 %d 失败: %w", r.ID, err)
		}
		migrated++
	}
	if migrated > 0 {
		log.Printf("[models] v11 迁移已完成 %d 台服务器的资产与流量周期解耦转换", migrated)
	}
	return nil
}

func mergeBillingCycleIntoPrice(cycle, price string) string {
	c := strings.TrimSpace(cycle)
	p := strings.TrimSpace(price)
	if c == "" {
		return p
	}
	if p == "" {
		return c
	}
	if strings.Contains(strings.ToLower(p), strings.ToLower(c)) {
		return p
	}
	return c + " " + p
}

func mapLegacyNICCycle(billingCycle, expireAt, resetPeriod, cycleStart string, cycleDays int) (mode, anchor string, days int) {
	rp := strings.ToLower(strings.TrimSpace(resetPeriod))
	exp := normalizeV11Date(expireAt)
	start := normalizeV11Date(cycleStart)

	switch rp {
	case "natural", "naturalmonth", "natural-month", "natural_month":
		return "natural_month", "00:00", 0
	case "1m":
		if exp != "" {
			return "monthly", exp + " 00:00", 0
		}
		return "natural_month", "00:00", 0
	case "3m":
		if exp != "" {
			return "quarterly", exp + " 00:00", 0
		}
		return "natural_month", "00:00", 0
	case "6m":
		if exp != "" {
			return "semi_annual", exp + " 00:00", 0
		}
		return "natural_month", "00:00", 0
	}

	if start != "" {
		if cycleDays > 0 {
			return "fixed_days", start + " 00:00", cycleDays
		}
		if m, ok := legacyBillingMonths(billingCycle); ok {
			return monthsToResetMode(m), start + " 00:00", 0
		}
		return "monthly", start + " 00:00", 0
	}

	if exp != "" {
		if m, ok := legacyBillingMonths(billingCycle); ok {
			return monthsToResetMode(m), exp + " 00:00", 0
		}
	}

	return "natural_month", "00:00", 0
}

func normalizeV11Date(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "T "); i > 0 {
		s = s[:i]
	}
	for _, layout := range []string{"2006-01-02", "2006-1-2"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

func legacyBillingMonths(label string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(label))
	if s == "" {
		return 0, false
	}
	s = strings.NewReplacer(" ", "", "　", "", "-", "", "_", "", "个", "").Replace(s)
	switch {
	case strings.Contains(s, "一次"), strings.Contains(s, "永久"), strings.Contains(s, "终身"),
		strings.Contains(s, "买断"), strings.Contains(s, "lifetime"), strings.Contains(s, "onetime"):
		return 0, false
	case strings.Contains(s, "两年"), strings.Contains(s, "2年"), strings.Contains(s, "24月"),
		strings.Contains(s, "biennial"), strings.Contains(s, "2year"):
		return 12, true
	case strings.Contains(s, "三年"), strings.Contains(s, "3年"), strings.Contains(s, "36月"),
		strings.Contains(s, "triennial"), strings.Contains(s, "3year"):
		return 12, true
	case strings.Contains(s, "半年"), strings.Contains(s, "6月"), strings.Contains(s, "semiannual"),
		strings.Contains(s, "halfyear"):
		return 6, true
	case strings.Contains(s, "季"), strings.Contains(s, "3月"), strings.Contains(s, "quarter"):
		return 3, true
	case strings.Contains(s, "年"), strings.Contains(s, "12月"), strings.Contains(s, "annual"),
		strings.Contains(s, "yearly"), strings.Contains(s, "year"):
		return 12, true
	case strings.Contains(s, "月"), strings.Contains(s, "month"):
		return 1, true
	}
	return 0, false
}

func monthsToResetMode(months int) string {
	switch months {
	case 3:
		return "quarterly"
	case 6:
		return "semi_annual"
	case 12:
		return "yearly"
	default:
		return "monthly"
	}
}

func loadV11BusinessLocation(db *gorm.DB) *time.Location {
	tz := "Asia/Shanghai"
	if db.Migrator().HasTable("settings") {
		var row struct{ Value string }
		if err := db.Raw("SELECT `value` FROM `settings` WHERE `key` = ? LIMIT 1", "business_timezone").Scan(&row).Error; err == nil && strings.TrimSpace(row.Value) != "" {
			tz = strings.TrimSpace(row.Value)
		}
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Shanghai", 8*3600)
}

func migrateV11DailyToBuckets(db *gorm.DB) error {
	type dailyRow struct {
		ServerID  uint64
		Date      string
		RxBytes   int64
		TxBytes   int64
		LastRawRx uint64
		LastRawTx uint64
	}
	var rows []dailyRow
	if err := db.Raw(
		"SELECT `server_id`, `date`, `rx_bytes`, `tx_bytes`, `last_raw_rx`, `last_raw_tx` FROM `server_nic_traffic_daily` ORDER BY `server_id` ASC, `date` ASC",
	).Scan(&rows).Error; err != nil {
		return fmt.Errorf("v11 迁移读取 server_nic_traffic_daily 失败: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}

	loc := loadV11BusinessLocation(db)
	buckets := make([]ServerNICTraffic, 0, len(rows))
	for _, r := range rows {
		t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(r.Date), loc)
		if err != nil {
			continue
		}
		var baseJSON string
		if r.LastRawRx > 0 || r.LastRawTx > 0 {
			b, _ := json.Marshal(struct {
				LegacyRx uint64 `json:"legacy_rx"`
				LegacyTx uint64 `json:"legacy_tx"`
				HasLeg   bool   `json:"has_leg"`
			}{LegacyRx: r.LastRawRx, LegacyTx: r.LastRawTx, HasLeg: true})
			baseJSON = string(b)
		}
		buckets = append(buckets, ServerNICTraffic{
			ServerID:     r.ServerID,
			BucketStart:  t.UTC().Unix(),
			RxBytes:      r.RxBytes,
			TxBytes:      r.TxBytes,
			BaselineJSON: baseJSON,
		})
	}
	if len(buckets) == 0 {
		return nil
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(buckets, 500).Error; err != nil {
		return fmt.Errorf("v11 迁移写入 server_nic_traffic 失败: %w", err)
	}
	log.Printf("[models] v11 迁移已将 %d 条旧日表记录转入 server_nic_traffic", len(buckets))
	return nil
}
