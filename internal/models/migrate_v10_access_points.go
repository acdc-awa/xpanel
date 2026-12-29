package models

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
)

// v10LegacyInboundColumns v10 退役的 inbounds 订阅/分享列清单。
var v10LegacyInboundColumns = []string{
	"layer_id",
	"share_addr_strategy",
	"share_addr",
	"share_port",
	"share_sni",
	"share_allow_insecure",
}

// migrateV10AccessLayerAndShareToAP v10（2026-12-10）迁移：
//  1. 幂等回填：将存量 access_layers 与 inbounds 上 6 个订阅/分享列的生效结果平滑迁入关联的
//     user_access_points（custom_host / custom_port / client_tls_json），保证升级前后订阅逐项一致；
//  2. 物理清理：删除 access_layers 表、删除 inbounds.layer_id 上的索引、删除 inbounds 6 列。
//
// 必须在 db.AutoMigrate(All()...) 之前调用（模型已移除 AccessLayer 与 6 列，AutoMigrate 不会删表删列）。
// 全程幂等：全新库或已迁移的 v10 库均为零操作。
func migrateV10AccessLayerAndShareToAP(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	m := db.Migrator()
	hasLayersTable := m.HasTable("access_layers")
	hasInboundsTable := m.HasTable("inbounds")

	hasAnyLegacyCol := false
	if hasInboundsTable {
		for _, col := range v10LegacyInboundColumns {
			if m.HasColumn("inbounds", col) {
				hasAnyLegacyCol = true
				break
			}
		}
	}
	if !hasLayersTable && !hasAnyLegacyCol {
		return nil // 全新库或已完成 v10 迁移
	}

	// 步骤 A：先确保 user_access_points.client_tls_json 列存在，再将旧配置回填至关联接入点
	if hasInboundsTable && m.HasTable("user_access_points") {
		if !m.HasColumn("user_access_points", "client_tls_json") {
			if err := db.Exec("ALTER TABLE `user_access_points` ADD COLUMN `client_tls_json` text DEFAULT ''").Error; err != nil {
				return fmt.Errorf("v10 迁移新增 user_access_points.client_tls_json 列失败: %w", err)
			}
		}
		if err := backfillAccessLayerAndShareToAP(db, hasLayersTable); err != nil {
			return err
		}
	}

	// 步骤 B：删除 access_layers 表、layer_id 索引及 inbounds 6 个旧列
	if hasLayersTable {
		if err := m.DropTable("access_layers"); err != nil {
			return fmt.Errorf("v10 迁移删除 access_layers 表失败: %w", err)
		}
	}
	if hasInboundsTable {
		if m.HasColumn("inbounds", "layer_id") {
			if err := dropInboundLayerIDIndexes(db); err != nil {
				return fmt.Errorf("v10 迁移删除 inbounds.layer_id 索引失败: %w", err)
			}
		}
		for _, col := range v10LegacyInboundColumns {
			if !m.HasColumn("inbounds", col) {
				continue
			}
			if err := db.Exec("ALTER TABLE `inbounds` DROP COLUMN `" + col + "`").Error; err != nil {
				return fmt.Errorf("v10 迁移删除 inbounds.%s 列失败: %w", col, err)
			}
		}
	}
	return nil
}

type legacyV10InboundRow struct {
	ID                 uint64
	ServerID           uint64
	Protocol           string
	Type               string
	Port               int
	TargetInboundID    *uint64
	StreamSettings     string
	LayerID            *uint64
	ShareAddrStrategy  string
	ShareAddr          string
	SharePort          int
	ShareSNI           string
	ShareAllowInsecure bool
}

type legacyV10LayerRow struct {
	ID       uint64
	ServerID uint64
	Host     string
	Port     int
	Security string
}

type legacyV10ServerRow struct {
	ID   uint64
	Host string
}

type legacyV10APRow struct {
	ID              uint64
	CustomHost      string
	CustomPort      int
	ClientTLSJSON   string
	TargetInboundID *uint64
}

func isLegacyV10Tunnel(inb legacyV10InboundRow) bool {
	p := ProtocolDisplayName(strings.ToLower(strings.TrimSpace(inb.Protocol)))
	return inb.Type == InboundTypeTunnel || p == ProtocolTunnel
}

// extractLegacyStreamSecurity 从入站 stream_settings JSON 提取 security 与 tlsSettings.serverName。
func extractLegacyStreamSecurity(raw string) (security string, tlsServerName string) {
	if strings.TrimSpace(raw) == "" {
		return "", ""
	}
	var doc struct {
		Security    string `json:"security"`
		TLSSettings *struct {
			ServerName string `json:"serverName"`
		} `json:"tlsSettings"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", ""
	}
	security = strings.ToLower(strings.TrimSpace(doc.Security))
	if doc.TLSSettings != nil {
		tlsServerName = strings.TrimSpace(doc.TLSSettings.ServerName)
	}
	return security, tlsServerName
}

// backfillAccessLayerAndShareToAP 按旧版 ResolveAPSubscription 决议逻辑，把 access_layers 与
// inbounds.share_* 的有效值回填至关联接入点，已有接入点覆写不被覆盖。
func backfillAccessLayerAndShareToAP(db *gorm.DB, hasLayersTable bool) error {
	m := db.Migrator()
	selectCol := func(col, fallback string) string {
		if m.HasColumn("inbounds", col) {
			return "`" + col + "`"
		}
		return fallback + " AS `" + col + "`"
	}

	inbSQL := fmt.Sprintf(
		"SELECT `id`, `server_id`, `protocol`, `type`, `port`, `target_inbound_id`, `stream_settings`, %s, %s, %s, %s, %s, %s FROM `inbounds`",
		selectCol("layer_id", "NULL"),
		selectCol("share_addr_strategy", "''"),
		selectCol("share_addr", "''"),
		selectCol("share_port", "0"),
		selectCol("share_sni", "''"),
		selectCol("share_allow_insecure", "0"),
	)
	var inbRows []legacyV10InboundRow
	if err := db.Raw(inbSQL).Scan(&inbRows).Error; err != nil {
		return fmt.Errorf("v10 迁移读取 inbounds 失败: %w", err)
	}
	inbMap := make(map[uint64]legacyV10InboundRow, len(inbRows))
	for _, r := range inbRows {
		inbMap[r.ID] = r
	}

	srvMap := make(map[uint64]legacyV10ServerRow)
	if m.HasTable("servers") {
		var srvRows []legacyV10ServerRow
		if err := db.Raw("SELECT `id`, `host` FROM `servers`").Scan(&srvRows).Error; err != nil {
			return fmt.Errorf("v10 迁移读取 servers 失败: %w", err)
		}
		for _, s := range srvRows {
			srvMap[s.ID] = s
		}
	}

	layerMap := make(map[uint64]legacyV10LayerRow)
	if hasLayersTable {
		var layerRows []legacyV10LayerRow
		if err := db.Raw("SELECT `id`, `server_id`, `host`, `port`, `security` FROM `access_layers`").Scan(&layerRows).Error; err != nil {
			return fmt.Errorf("v10 迁移读取 access_layers 失败: %w", err)
		}
		for _, l := range layerRows {
			layerMap[l.ID] = l
		}
	}

	var apRows []legacyV10APRow
	apWhere := "`target_inbound_id` IS NOT NULL"
	if m.HasColumn("user_access_points", "target_type") {
		apWhere = "`target_type` = 'inbound' AND " + apWhere
	}
	if err := db.Raw(
		"SELECT `id`, `custom_host`, `custom_port`, `client_tls_json`, `target_inbound_id` FROM `user_access_points` WHERE " + apWhere,
	).Scan(&apRows).Error; err != nil {
		return fmt.Errorf("v10 迁移读取 user_access_points 失败: %w", err)
	}

	migrated := 0
	for _, ap := range apRows {
		if ap.TargetInboundID == nil {
			continue
		}
		firstHop, ok := inbMap[*ap.TargetInboundID]
		if !ok {
			continue
		}
		target := firstHop
		visited := map[uint64]bool{}
		resolved := true
		for isLegacyV10Tunnel(target) {
			visited[target.ID] = true
			if target.TargetInboundID == nil || *target.TargetInboundID == 0 {
				resolved = false
				break
			}
			next, exists := inbMap[*target.TargetInboundID]
			if !exists || visited[next.ID] {
				resolved = false
				break
			}
			target = next
		}
		if !resolved {
			continue
		}

		viaTunnel := isLegacyV10Tunnel(firstHop)
		var layer *legacyV10LayerRow
		if target.LayerID != nil {
			if l, ok := layerMap[*target.LayerID]; ok {
				layer = &l
			}
		}

		newHost := strings.TrimSpace(ap.CustomHost)
		newPort := ap.CustomPort

		// 1. 回填对外连接 Host / Port（保留接入点已有覆写）
		if viaTunnel {
			if newHost == "" && strings.EqualFold(strings.TrimSpace(firstHop.ShareAddrStrategy), "custom") {
				if addr := strings.TrimSpace(firstHop.ShareAddr); addr != "" {
					newHost = addr
				}
			}
			if newPort == 0 && firstHop.SharePort > 0 {
				newPort = firstHop.SharePort
			}
		} else if layer != nil {
			if newHost == "" {
				if lh := strings.TrimSpace(layer.Host); lh != "" {
					newHost = lh
				}
			}
			if newPort == 0 && layer.Port > 0 {
				newPort = layer.Port
			}
		} else {
			if newHost == "" && strings.EqualFold(strings.TrimSpace(target.ShareAddrStrategy), "custom") {
				if addr := strings.TrimSpace(target.ShareAddr); addr != "" {
					newHost = addr
				}
			}
			if newPort == 0 && target.SharePort > 0 {
				newPort = target.SharePort
			}
		}

		// 2. 回填客户端 TLS 配置（保留已有 client_tls_json 中的非零字段）
		var tlsCfg AccessPointClientTLS
		if strings.TrimSpace(ap.ClientTLSJSON) != "" {
			_ = json.Unmarshal([]byte(ap.ClientTLSJSON), &tlsCfg)
			tlsCfg.Normalize()
		}

		targetProto := strings.ToLower(strings.TrimSpace(target.Protocol))
		targetSec, targetTLSServerName := extractLegacyStreamSecurity(target.StreamSettings)
		isReality := targetProto == ProtocolVless && targetSec == "reality"
		isHysteria := targetProto == ProtocolHysteria

		if !isReality {
			if layer != nil {
				lSec := strings.ToLower(strings.TrimSpace(layer.Security))
				if !isHysteria && tlsCfg.Security == "" && (lSec == "tls" || lSec == "none") {
					tlsCfg.Security = lSec
				}
			}
			effectiveSec := targetSec
			if isHysteria {
				effectiveSec = "tls"
			} else if tlsCfg.Security == "tls" || tlsCfg.Security == "none" {
				effectiveSec = tlsCfg.Security
			}

			if effectiveSec == "tls" {
				if tlsCfg.SNI == "" {
					if sni := strings.TrimSpace(target.ShareSNI); sni != "" {
						tlsCfg.SNI = sni
					} else if layer != nil {
						if lh := strings.TrimSpace(layer.Host); lh != "" {
							tlsCfg.SNI = lh
						}
					} else if viaTunnel && targetTLSServerName == "" {
						// 旧版经 tunnel 时，若落地 TLS 未写 serverName/share_sni，SNI 隐式回落到落地服务器 Host
						// （而非首跳 Host）。补进 SNI 可确保升级后与旧版逐字节等价。
						tSrv := srvMap[target.ServerID]
						fSrv := srvMap[firstHop.ServerID]
						if th := strings.TrimSpace(tSrv.Host); th != "" && th != strings.TrimSpace(fSrv.Host) {
							tlsCfg.SNI = th
						}
					}
				}
				if target.ShareAllowInsecure {
					tlsCfg.AllowInsecure = true
				}
			}
		}

		newTLSJSON := EncodeClientTLS(&tlsCfg)

		updates := map[string]any{}
		if newHost != ap.CustomHost {
			updates["custom_host"] = newHost
		}
		if newPort != ap.CustomPort {
			updates["custom_port"] = newPort
		}
		if newTLSJSON != ap.ClientTLSJSON {
			updates["client_tls_json"] = newTLSJSON
		}
		if len(updates) == 0 {
			continue
		}
		if err := db.Table("user_access_points").Where("id = ?", ap.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("v10 迁移回填接入点 %d 失败: %w", ap.ID, err)
		}
		migrated++
	}
	if migrated > 0 {
		log.Printf("[models] v10 迁移已将旧接入层/分享配置平滑回填至 %d 个接入点", migrated)
	}
	return nil
}

// dropInboundLayerIDIndexes 删除 inbounds 表上所有引用 layer_id 列的索引。
// SQLite 的 ALTER TABLE DROP COLUMN 若遇到被索引引用的列会直接报错
// （"error in index idx_inbounds_layer_id after drop column"），必须先删索引再删列。
func dropInboundLayerIDIndexes(db *gorm.DB) error {
	switch db.Dialector.Name() {
	case "sqlite":
		var idxs []struct {
			Seq     int    `gorm:"column:seq"`
			Name    string `gorm:"column:name"`
			Unique  int    `gorm:"column:unique"`
			Origin  string `gorm:"column:origin"`
			Partial int    `gorm:"column:partial"`
		}
		if err := db.Raw("PRAGMA index_list('inbounds')").Scan(&idxs).Error; err != nil {
			return err
		}
		for _, idx := range idxs {
			if idx.Name == "" || idx.Origin == "pk" {
				continue
			}
			safeName := strings.ReplaceAll(idx.Name, "'", "''")
			var cols []struct {
				Seqno int    `gorm:"column:seqno"`
				Cid   int    `gorm:"column:cid"`
				Name  string `gorm:"column:name"`
			}
			if err := db.Raw("PRAGMA index_info('" + safeName + "')").Scan(&cols).Error; err != nil {
				return err
			}
			refsLayerID := false
			for _, c := range cols {
				if c.Name == "layer_id" {
					refsLayerID = true
					break
				}
			}
			if !refsLayerID {
				continue
			}
			quoted := strings.ReplaceAll(idx.Name, "`", "``")
			if err := db.Exec("DROP INDEX IF EXISTS `" + quoted + "`").Error; err != nil {
				return err
			}
		}
		return nil
	default:
		// MySQL / 其它方言
		var names []string
		err := db.Raw(
			"SELECT DISTINCT INDEX_NAME FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'inbounds' AND COLUMN_NAME = 'layer_id' AND INDEX_NAME != 'PRIMARY'",
		).Scan(&names).Error
		if err == nil && len(names) > 0 {
			for _, name := range names {
				quoted := strings.ReplaceAll(name, "`", "``")
				if err := db.Exec("ALTER TABLE `inbounds` DROP INDEX `" + quoted + "`").Error; err != nil {
					return err
				}
			}
			return nil
		}
		if db.Migrator().HasIndex("inbounds", "idx_inbounds_layer_id") {
			return db.Migrator().DropIndex("inbounds", "idx_inbounds_layer_id")
		}
		return nil
	}
}
