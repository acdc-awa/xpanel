package services

import (
	"testing"
	"time"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
)

func TestResolveNICCycle_MinutePrecision(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	at := func(y int, m time.Month, d, hh, mm int) time.Time {
		return time.Date(y, m, d, hh, mm, 0, 0, loc)
	}

	// 1. 自然月 08:00（对齐 UTC 00:00）：12-01 07:59 还在上一周期 [11-01 08:00, 12-01 08:00)
	sNat := &models.Server{NICResetMode: NICResetModeNaturalMonth, NICResetAnchor: "08:00"}
	c1 := ResolveNICCycle(sNat, at(2026, 12, 1, 7, 59), loc)
	if !c1.Start.Equal(at(2026, 11, 1, 8, 0)) || !c1.End.Equal(at(2026, 12, 1, 8, 0)) {
		t.Fatalf("自然月 08:00 边界前算错: [%s, %s)", c1.Start, c1.End)
	}
	c2 := ResolveNICCycle(sNat, at(2026, 12, 1, 8, 0), loc)
	if !c2.Start.Equal(at(2026, 12, 1, 8, 0)) || !c2.End.Equal(at(2027, 1, 1, 8, 0)) {
		t.Fatalf("自然月 08:00 边界点算错: [%s, %s)", c2.Start, c2.End)
	}

	// 2. 每月固定日 15 日 14:37（锚点在未来也能向过去滚动）
	sMon := &models.Server{NICResetMode: NICResetModeMonthly, NICResetAnchor: "2027-05-15 14:37"}
	c3 := ResolveNICCycle(sMon, at(2026, 12, 15, 14, 36), loc)
	if !c3.Start.Equal(at(2026, 11, 15, 14, 37)) || !c3.End.Equal(at(2026, 12, 15, 14, 37)) {
		t.Fatalf("每月 15 日 14:37 边界前算错: [%s, %s)", c3.Start, c3.End)
	}
	c4 := ResolveNICCycle(sMon, at(2026, 12, 15, 14, 37), loc)
	if !c4.Start.Equal(at(2026, 12, 15, 14, 37)) || !c4.End.Equal(at(2027, 1, 15, 14, 37)) {
		t.Fatalf("每月 15 日 14:37 边界点算错: [%s, %s)", c4.Start, c4.End)
	}

	// 3. 月末夹取：锚点 1/31 18:15 → 2 月 28 日 18:15
	sClamp := &models.Server{NICResetMode: NICResetModeMonthly, NICResetAnchor: "2026-01-31 18:15"}
	cClamp := ResolveNICCycle(sClamp, at(2026, 3, 10, 12, 0), loc)
	if !cClamp.Start.Equal(at(2026, 2, 28, 18, 15)) || !cClamp.End.Equal(at(2026, 3, 31, 18, 15)) {
		t.Fatalf("月末夹取算错: [%s, %s)", cClamp.Start, cClamp.End)
	}

	// 4. 每 30 天滚动（精确到分）
	sDays := &models.Server{NICResetMode: NICResetModeFixedDays, NICResetAnchor: "2026-10-01 09:20", NICResetDays: 30}
	cDays := ResolveNICCycle(sDays, at(2026, 11, 15, 10, 0), loc)
	if !cDays.Start.Equal(at(2026, 10, 31, 9, 20)) || !cDays.End.Equal(at(2026, 11, 30, 9, 20)) {
		t.Fatalf("每 30 天滚动算错: [%s, %s)", cDays.Start, cDays.End)
	}

	// 5. 不重置
	sNone := &models.Server{NICResetMode: NICResetModeNone, NICResetAnchor: "2026-11-01 10:00"}
	cNone := ResolveNICCycle(sNone, at(2026, 12, 23, 16, 0), loc)
	if cNone.HasEnd || !cNone.Start.Equal(at(2026, 11, 1, 10, 0)) {
		t.Fatalf("不重置模式算错: %+v", cNone)
	}
}

func TestNICBucketStart_SplitsAtResetMinute(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	s := &models.Server{NICResetMode: NICResetModeMonthly, NICResetAnchor: "2026-12-15 14:37"}

	// 14:36 属于重置前，落 14:00 桶（< 14:37，归旧周期）
	tBefore := time.Date(2026, 12, 15, 14, 36, 55, 0, loc)
	bBefore := NICBucketStart(tBefore, s, loc)
	wantBefore := time.Date(2026, 12, 15, 14, 0, 0, 0, loc).UTC().Unix()
	if bBefore != wantBefore {
		t.Fatalf("重置前桶起点错误: got %d want %d", bBefore, wantBefore)
	}

	// 14:37 属于重置后，切新桶 14:37（>= 14:37，归新周期）
	tAfter := time.Date(2026, 12, 15, 14, 37, 2, 0, loc)
	bAfter := NICBucketStart(tAfter, s, loc)
	wantAfter := time.Date(2026, 12, 15, 14, 37, 0, 0, loc).UTC().Unix()
	if bAfter != wantAfter {
		t.Fatalf("重置后桶起点错误: got %d want %d", bAfter, wantAfter)
	}

	// 15:05 回到普通整点小时桶 15:00
	tNextHour := time.Date(2026, 12, 15, 15, 5, 0, 0, loc)
	bNextHour := NICBucketStart(tNextHour, s, loc)
	wantNextHour := time.Date(2026, 12, 15, 15, 0, 0, 0, loc).UTC().Unix()
	if bNextHour != wantNextHour {
		t.Fatalf("下一小时桶起点错误: got %d want %d", bNextHour, wantNextHour)
	}
}

func TestComputeNICDelta_PerNICAndBootIDAntiSpike(t *testing.T) {
	var base NICBaseline

	// 首帧建立基线，delta=0
	drx, dtx := ComputeNICDelta(&base, "boot-1", []protocol.NICCounter{
		{Name: "eth0", RxBytes: 100_000, TxBytes: 200_000},
	}, 0, 0)
	if drx != 0 || dtx != 0 {
		t.Fatalf("首帧应为 0，得到 %d/%d", drx, dtx)
	}

	// 正常累加
	drx, dtx = ComputeNICDelta(&base, "boot-1", []protocol.NICCounter{
		{Name: "eth0", RxBytes: 150_000, TxBytes: 280_000},
	}, 0, 0)
	if drx != 50_000 || dtx != 80_000 {
		t.Fatalf("正常增量应为 50000/80000，得到 %d/%d", drx, dtx)
	}

	// 同次开机新增第二张网卡 ens4（历史已有 900GB），只对 eth0 计增量，绝不把 ens4 历史算进来
	drx, dtx = ComputeNICDelta(&base, "boot-1", []protocol.NICCounter{
		{Name: "eth0", RxBytes: 160_000, TxBytes: 290_000},
		{Name: "ens4", RxBytes: 900_000_000, TxBytes: 800_000_000},
	}, 0, 0)
	if drx != 10_000 || dtx != 10_000 {
		t.Fatalf("新增网卡不得把历史累计计入，得到 %d/%d", drx, dtx)
	}

	// 同次开机（boot_id 相同）某口数值回退（滞后帧/驱动重置）：必须归 0 防暴涨
	drx, dtx = ComputeNICDelta(&base, "boot-1", []protocol.NICCounter{
		{Name: "eth0", RxBytes: 140_000, TxBytes: 295_000},
		{Name: "ens4", RxBytes: 900_005_000, TxBytes: 800_000_000},
	}, 0, 0)
	if drx != 5_000 || dtx != 5_000 {
		t.Fatalf("同次开机单口回退不得触发暴涨，应仅计正常增长口 5000/5000，得到 %d/%d", drx, dtx)
	}

	// 真实重启（boot_id 变为 boot-2）：counter 从 0 起算，计入重启后新增值
	drx, dtx = ComputeNICDelta(&base, "boot-2", []protocol.NICCounter{
		{Name: "eth0", RxBytes: 3_000, TxBytes: 4_000},
		{Name: "ens4", RxBytes: 1_000, TxBytes: 2_000},
	}, 0, 0)
	if drx != 4_000 || dtx != 6_000 {
		t.Fatalf("真实重启应按新值起算 4000/6000，得到 %d/%d", drx, dtx)
	}
}

func TestComputeNICDelta_LegacyAntiSpike(t *testing.T) {
	var base NICBaseline
	ComputeNICDelta(&base, "", nil, 100_000_000, 100_000_000)

	// 旧 agent 某个虚拟网卡下线导致总和从 100M 降到 90M（> prev/2）：必须判定为非重启，delta=0
	drx, dtx := ComputeNICDelta(&base, "", nil, 90_000_000, 95_000_000)
	if drx != 0 || dtx != 0 {
		t.Fatalf("旧 agent 轻微回退不应暴涨，得到 %d/%d", drx, dtx)
	}

	// 真重启（从 90M 跌到 500K <= prev/2）：按新值起算
	drx, dtx = ComputeNICDelta(&base, "", nil, 500_000, 600_000)
	if drx != 500_000 || dtx != 600_000 {
		t.Fatalf("旧 agent 真重启应记 500000/600000，得到 %d/%d", drx, dtx)
	}
}

func TestCalibrationAndDecimalGB(t *testing.T) {
	if got := NICGBToBytes(100); got != 100_000_000_000 {
		t.Fatalf("100 GB 应为 100,000,000,000 字节（1000 进制），得到 %d", got)
	}

	// 实测 rx=10GB, tx=30GB（共 40GB），校准为总计 100GB
	rxOff, txOff, err := ComputeNICCalibrationOffsets("total", "total", 100, 0, 0, 10*NICBytesPerGB, 30*NICBytesPerGB)
	if err != nil {
		t.Fatalf("compute calibration: %v", err)
	}
	s := &models.Server{NICCalCycleStart: "2026-12-01 00:00", NICCalRxOffset: rxOff, NICCalTxOffset: txOff}
	cur := NICCycle{StartKey: "2026-12-01 00:00"}
	effRx, effTx, cal, _, _ := ApplyNICCalibration(s, cur, 10*NICBytesPerGB, 30*NICBytesPerGB)
	if !cal || effRx+effTx != 100*NICBytesPerGB {
		t.Fatalf("本周期校准合计应为 100GB，得到 cal=%v total=%d", cal, effRx+effTx)
	}

	// 跨周期后校准自动失效
	next := NICCycle{StartKey: "2027-01-01 00:00"}
	effRx2, effTx2, cal2, _, _ := ApplyNICCalibration(s, next, 5*NICBytesPerGB, 5*NICBytesPerGB)
	if cal2 || effRx2 != 5*NICBytesPerGB || effTx2 != 5*NICBytesPerGB {
		t.Fatalf("跨周期后校准应自动失效，得到 cal=%v rx=%d tx=%d", cal2, effRx2, effTx2)
	}
}

func TestNICNoneModeAnchorStartKeyFitsColumn(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	s := &models.Server{
		NICResetMode:   NICResetModeNone,
		NICResetAnchor: "2026-12-01 08:30",
	}
	c := ResolveNICCycle(s, time.Date(2026, 12, 23, 12, 0, 0, 0, loc), loc)
	if c.StartKey != "none:2026-12-01 08:30" {
		t.Fatalf("unexpected StartKey: %q", c.StartKey)
	}
	if len(c.StartKey) > 32 {
		t.Fatalf("StartKey 长度 %d 超过 servers.nic_cal_cycle_start 列宽 32", len(c.StartKey))
	}
	s.NICCalCycleStart = c.StartKey
	s.NICCalRxOffset = 100
	_, _, cal, _, _ := ApplyNICCalibration(s, c, 0, 0)
	if !cal {
		t.Fatal("none 模式带锚点校准应匹配生效")
	}
}
