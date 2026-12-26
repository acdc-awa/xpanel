package api

import (
	"log"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/master/services"
	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

// 服务器网卡周期流量的读侧组装与本周期校准（2026-12-23 schema v11）。
//
// 口径与数据源：
//   - 数据来自 agent 上报的选定物理网卡累计字节（按单口 + boot_id 差分），
//     以小时桶 + 重置分钟切桶落库到 server_nic_traffic（UTC 时间戳）；
//   - 周期由 services.ResolveNICCycle 解析（业务时区，精确到小时和分钟）；
//   - 额度按 1000 进制 GB（1 GB = 1,000,000,000 B）与 NICQuotaDirection 判定；
//   - 本周期手动校准仅在 cycle.StartKey 匹配时生效，跨周期自动归零。

// nicTrafficView 一台服务器的网卡周期流量 + 额度进度。
type nicTrafficView struct {
	RxBytes    int64 `json:"rx_bytes"`    // 生效下行字节（含本周期校准）
	TxBytes    int64 `json:"tx_bytes"`    // 生效上行字节（含本周期校准）
	TotalBytes int64 `json:"total_bytes"` // Rx+Tx

	RawRxBytes  int64 `json:"raw_rx_bytes"`            // 实测原始下行字节
	RawTxBytes  int64 `json:"raw_tx_bytes"`            // 实测原始上行字节
	Calibrated  bool  `json:"calibrated"`              // 本周期是否存在有效手动校准
	CalRxOffset int64 `json:"cal_rx_offset,omitempty"` // 本周期下行校准偏移（字节）
	CalTxOffset int64 `json:"cal_tx_offset,omitempty"` // 本周期上行校准偏移（字节）

	CycleStart     string `json:"cycle_start"`               // 业务时区 YYYY-MM-DD HH:MM（none 且无起点时为空）
	CycleEnd       string `json:"cycle_end,omitempty"`       // 业务时区 YYYY-MM-DD HH:MM（不含；none 模式为空）
	CycleStartUnix int64  `json:"cycle_start_unix,omitempty"`
	CycleEndUnix   int64  `json:"cycle_end_unix,omitempty"`
	CycleMode      string `json:"cycle_mode"`
	CycleLabel     string `json:"cycle_label"`

	// TrackedSince 账本里这台服务器最早一桶的业务时区时刻（YYYY-MM-DD HH:MM）；空 = 还没有任何数据。
	// Partial = 最早数据晚于本周期起点：本周期数字只覆盖从 TrackedSince 起的一段。
	TrackedSince string `json:"tracked_since,omitempty"`
	Partial      bool   `json:"partial"`

	// 额度（0 = 不限；单位 1000 进制 GB）。
	QuotaGB        int64   `json:"quota_gb"`
	QuotaBytes     int64   `json:"quota_bytes"`
	QuotaDirection string  `json:"quota_direction"`
	QuotaUsedBytes int64   `json:"quota_used_bytes"`
	QuotaPercent   float64 `json:"quota_percent"`
	QuotaState     string  `json:"quota_state,omitempty"`
}

func (d *Deps) buildNICTrafficView(s *models.Server, now time.Time, loc *time.Location) *nicTrafficView {
	v, err := d.queryNICTrafficView(s, now, loc)
	if err != nil {
		log.Printf("nic_traffic: 查询服务器 %d 网卡流量汇总失败: %v", s.ID, err)
	}
	return v
}

func (d *Deps) queryNICTrafficView(s *models.Server, now time.Time, loc *time.Location) (*nicTrafficView, error) {
	cycle := services.ResolveNICCycle(s, now, loc)

	var row struct {
		RxBytes     int64 `gorm:"column:rx_bytes"`
		TxBytes     int64 `gorm:"column:tx_bytes"`
		FirstBucket int64 `gorm:"column:first_bucket"`
	}
	var qErr error
	if cycle.HasEnd {
		startUnix := cycle.Start.UTC().Unix()
		endUnix := cycle.End.UTC().Unix()
		qErr = d.DB.Model(&models.ServerNICTraffic{}).
			Select(`COALESCE(SUM(CASE WHEN bucket_start >= ? AND bucket_start < ? THEN rx_bytes ELSE 0 END), 0) AS rx_bytes,
				COALESCE(SUM(CASE WHEN bucket_start >= ? AND bucket_start < ? THEN tx_bytes ELSE 0 END), 0) AS tx_bytes,
				COALESCE(MIN(bucket_start), 0) AS first_bucket`, startUnix, endUnix, startUnix, endUnix).
			Where("server_id = ?", s.ID).
			Scan(&row).Error
	} else if !cycle.Start.IsZero() {
		startUnix := cycle.Start.UTC().Unix()
		qErr = d.DB.Model(&models.ServerNICTraffic{}).
			Select(`COALESCE(SUM(CASE WHEN bucket_start >= ? THEN rx_bytes ELSE 0 END), 0) AS rx_bytes,
				COALESCE(SUM(CASE WHEN bucket_start >= ? THEN tx_bytes ELSE 0 END), 0) AS tx_bytes,
				COALESCE(MIN(bucket_start), 0) AS first_bucket`, startUnix, startUnix).
			Where("server_id = ?", s.ID).
			Scan(&row).Error
	} else {
		qErr = d.DB.Model(&models.ServerNICTraffic{}).
			Select(`COALESCE(SUM(rx_bytes), 0) AS rx_bytes,
				COALESCE(SUM(tx_bytes), 0) AS tx_bytes,
				COALESCE(MIN(bucket_start), 0) AS first_bucket`).
			Where("server_id = ?", s.ID).
			Scan(&row).Error
	}

	effRx, effTx, calibrated, rxOff, txOff := services.ApplyNICCalibration(s, cycle, row.RxBytes, row.TxBytes)

	v := &nicTrafficView{
		RxBytes:        effRx,
		TxBytes:        effTx,
		TotalBytes:     effRx + effTx,
		RawRxBytes:     row.RxBytes,
		RawTxBytes:     row.TxBytes,
		Calibrated:     calibrated,
		CalRxOffset:    rxOff,
		CalTxOffset:    txOff,
		CycleMode:      cycle.Mode,
		CycleLabel:     cycle.Label,
		QuotaGB:        s.NICQuotaGB,
		QuotaDirection: services.NICQuotaDirection(s.NICQuotaDirection),
	}
	if !cycle.Start.IsZero() {
		v.CycleStart = cycle.Start.In(loc).Format("2006-01-02 15:04")
		v.CycleStartUnix = cycle.Start.UTC().Unix()
	}
	if cycle.HasEnd && !cycle.End.IsZero() {
		v.CycleEnd = cycle.End.In(loc).Format("2006-01-02 15:04")
		v.CycleEndUnix = cycle.End.UTC().Unix()
	}
	if row.FirstBucket > 0 {
		firstAt := time.Unix(row.FirstBucket, 0).In(loc)
		v.TrackedSince = firstAt.Format("2006-01-02 15:04")
		if !cycle.Start.IsZero() && row.FirstBucket > cycle.Start.UTC().Unix() {
			v.Partial = true
		}
	}
	if v.QuotaGB > 0 {
		v.QuotaBytes = services.NICGBToBytes(v.QuotaGB)
		v.QuotaUsedBytes = services.NICQuotaUsed(v.QuotaDirection, v.RxBytes, v.TxBytes)
		v.QuotaPercent = services.NICQuotaPercent(v.QuotaBytes, v.QuotaUsedBytes)
		v.QuotaState = services.NICQuotaState(v.QuotaBytes, v.QuotaUsedBytes)
	}
	return v, qErr
}

// fillNICTraffic 给服务器列表批量补齐网卡周期流量与额度。
func (d *Deps) fillNICTraffic(views []serverView, servers []models.Server) {
	if d.DB == nil || len(views) == 0 {
		return
	}
	loc := services.BusinessLocation(d.DB)
	now := time.Now()
	for i := range views {
		if i >= len(servers) {
			break
		}
		views[i].NICTraffic = d.buildNICTrafficView(&servers[i], now, loc)
	}
}

// AdminCalibrateServerNIC PUT /api/v1/admin/servers/:id/nic-calibration —— 本周期网卡流量手动校准。
//
// 仅在当前周期（cycle.StartKey）生效，跨周期后自动失效归零，不改写原始分桶账本。
func (d *Deps) AdminCalibrateServerNIC(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		util.BadRequest(c, "无效的服务器 ID")
		return
	}
	var srv models.Server
	if err := d.DB.First(&srv, id).Error; err != nil {
		util.Fail(c, 404, "服务器不存在")
		return
	}
	var req struct {
		Clear  bool    `json:"clear"`
		Mode   string  `json:"mode"`    // "total"（默认，按额度方向校准单个已用 GB）或 "split"（分别填下行/上行 GB）
		UsedGB float64 `json:"used_gb"` // 1000 进制 GB
		RxGB   float64 `json:"rx_gb"`   // 1000 进制 GB
		TxGB   float64 `json:"tx_gb"`   // 1000 进制 GB
	}
	if !util.BindJSON(c, &req) {
		return
	}

	loc := services.BusinessLocation(d.DB)
	now := time.Now()
	if req.Clear {
		updates := map[string]any{
			"nic_cal_cycle_start": "",
			"nic_cal_rx_offset":   int64(0),
			"nic_cal_tx_offset":   int64(0),
		}
		if err := d.DB.Model(&srv).Updates(updates).Error; err != nil {
			util.ServerError(c, "清除校准失败")
			return
		}
		srv.NICCalCycleStart, srv.NICCalRxOffset, srv.NICCalTxOffset = "", 0, 0
		util.OK(c, gin.H{"nic_traffic": d.buildNICTrafficView(&srv, now, loc)})
		return
	}

	curView, qErr := d.queryNICTrafficView(&srv, now, loc)
	if qErr != nil {
		util.ServerError(c, "读取当前周期流量失败")
		return
	}
	cycle := services.ResolveNICCycle(&srv, now, loc)
	rxOff, txOff, err := services.ComputeNICCalibrationOffsets(
		srv.NICQuotaDirection, req.Mode, req.UsedGB, req.RxGB, req.TxGB, curView.RawRxBytes, curView.RawTxBytes,
	)
	if err != nil {
		util.BadRequest(c, err.Error())
		return
	}
	updates := map[string]any{
		"nic_cal_cycle_start": cycle.StartKey,
		"nic_cal_rx_offset":   rxOff,
		"nic_cal_tx_offset":   txOff,
	}
	if err := d.DB.Model(&srv).Updates(updates).Error; err != nil {
		util.ServerError(c, "保存校准失败")
		return
	}
	srv.NICCalCycleStart = cycle.StartKey
	srv.NICCalRxOffset = rxOff
	srv.NICCalTxOffset = txOff
	util.OK(c, gin.H{"nic_traffic": d.buildNICTrafficView(&srv, now, loc)})
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
