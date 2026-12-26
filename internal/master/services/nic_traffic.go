package services

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel-node/pkg/protocol"
	"github.com/acdc-awa/xpanel/internal/models"
)

// 服务器网卡周期流量与重置规则（2026-12-23 schema v11 重构）。
//
// 核心约定：
//  1. 与 VPS 资产到期日完全解耦：重置规则独立由 (nic_reset_mode, nic_reset_anchor, nic_reset_days) 表达，
//     统一使用面板业务时区并精确到小时和分钟（HH:MM）；
//  2. 账本表 server_nic_traffic 以 UTC unix 秒为桶起点：平时按整点小时落桶（24 行/天/机），
//     跨过服务器配置的重置 HH:MM 时自动按精确分钟切桶；
//  3. 服务器网卡流量与额度统一按 1000 进制 GB 计费（1 GB = 1,000,000,000 B），对齐主流 IDC 账单；
//  4. 差分按单张网卡 + Linux 内核 boot_id 维护基线，彻底杜绝虚拟网卡波动或切换网卡触发「假重启暴涨」。

// SettingNICBucketsBackfilled 网卡分桶账本首次升级回填标记（settings 键，一次性）。
const SettingNICBucketsBackfilled = "nic_traffic_buckets_backfilled"

// NICBytesPerGB 服务器网卡流量的 GB 换算基数（1000 进制，对齐主流 VPS/IDC 账单）。
const NICBytesPerGB int64 = 1_000_000_000

// 服务器网卡流量重置方式枚举（servers.nic_reset_mode）。
const (
	NICResetModeNaturalMonth = "natural_month" // 自然月（每月 1 日 HH:MM）
	NICResetModeMonthly      = "monthly"       // 每月（按锚点日号 + HH:MM，月末夹取）
	NICResetModeQuarterly    = "quarterly"     // 每季（每 3 个月，按锚点日号 + HH:MM）
	NICResetModeSemiAnnual   = "semi_annual"   // 每半年（每 6 个月，按锚点日号 + HH:MM）
	NICResetModeYearly       = "yearly"        // 每年（每 12 个月，按锚点日号 + HH:MM）
	NICResetModeFixedDays    = "fixed_days"    // 每 N 天滚动（按锚点时刻 + N 天）
	NICResetModeNone         = "none"          // 不重置（累计总量）
)

// NICResetModeValues 合法的重置方式白名单。
var NICResetModeValues = []string{
	NICResetModeNaturalMonth,
	NICResetModeMonthly,
	NICResetModeQuarterly,
	NICResetModeSemiAnnual,
	NICResetModeYearly,
	NICResetModeFixedDays,
	NICResetModeNone,
}

// NormalizeNICResetMode 归一化重置方式（空串默认 natural_month）。
func NormalizeNICResetMode(v string) string {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return NICResetModeNaturalMonth
	}
	switch s {
	case "natural", "natural-month", "naturalmonth":
		return NICResetModeNaturalMonth
	case "1m":
		return NICResetModeMonthly
	case "3m":
		return NICResetModeQuarterly
	case "6m":
		return NICResetModeSemiAnnual
	case "12m", "1y":
		return NICResetModeYearly
	}
	return s
}

// NICValidResetMode 校验重置方式是否合法。
func NICValidResetMode(v string) bool {
	n := NormalizeNICResetMode(v)
	for _, x := range NICResetModeValues {
		if x == n {
			return true
		}
	}
	return false
}

// NICCycle 服务器网卡流量的当前统计周期（左闭右开，精确到分钟，业务时区）。
type NICCycle struct {
	Start    time.Time // 本周期起点（none 且无起点时为零值）
	End      time.Time // 下周期起点（不含；none 模式为零值）
	HasEnd   bool      // 是否存在下次重置时刻（none 模式为 false）
	StartKey string    // 周期唯一键（用于匹配本周期校准偏移：YYYY-MM-DD HH:MM 或 "none"）
	Mode     string    // 实际生效的重置模式
	Label    string    // 面向面板的说明
}

// ParseNICAnchorTime 解析锚点时刻：支持 "YYYY-MM-DD HH:MM" / "YYYY-MM-DDTHH:MM" / "YYYY-MM-DD"（默认 00:00）。
func ParseNICAnchorTime(raw string, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.UTC
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	s = strings.ReplaceAll(s, "T", " ")
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-1-2 15:04", "2006-01-02", "2006-1-2"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc), true
		}
	}
	return time.Time{}, false
}

// ParseNICClockTime 解析纯时分 "HH:MM"（空串返回 0, 0, true）。
func ParseNICClockTime(raw string) (hour, minute int, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, true
	}
	if i := strings.IndexAny(s, "T "); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Hour(), t.Minute(), true
		}
	}
	return 0, 0, false
}

// ValidateAndNormalizeNICReset 校验并规范化重置规则输入。
func ValidateAndNormalizeNICReset(mode, anchor string, days int, loc *time.Location) (normMode, normAnchor string, normDays int, err error) {
	normMode = NormalizeNICResetMode(mode)
	if !NICValidResetMode(normMode) {
		return "", "", 0, fmt.Errorf("流量重置方式取值非法")
	}
	if loc == nil {
		loc = time.UTC
	}
	switch normMode {
	case NICResetModeNaturalMonth:
		h, m, ok := ParseNICClockTime(anchor)
		if !ok {
			return "", "", 0, fmt.Errorf("自然月重置时刻格式错误（需 HH:MM）")
		}
		return normMode, fmt.Sprintf("%02d:%02d", h, m), 0, nil
	case NICResetModeMonthly, NICResetModeQuarterly, NICResetModeSemiAnnual, NICResetModeYearly:
		if strings.TrimSpace(anchor) == "" {
			return "", "", 0, fmt.Errorf("请选择基准重置时刻（YYYY-MM-DD HH:MM）")
		}
		t, ok := ParseNICAnchorTime(anchor, loc)
		if !ok {
			return "", "", 0, fmt.Errorf("基准重置时刻格式错误（需 YYYY-MM-DD HH:MM）")
		}
		return normMode, t.Format("2006-01-02 15:04"), 0, nil
	case NICResetModeFixedDays:
		if days < 1 || days > 3650 {
			return "", "", 0, fmt.Errorf("滚动周期天数需在 1-3650 之间")
		}
		if strings.TrimSpace(anchor) == "" {
			return "", "", 0, fmt.Errorf("固定天数滚动需要填写基准重置时刻（YYYY-MM-DD HH:MM）")
		}
		t, ok := ParseNICAnchorTime(anchor, loc)
		if !ok {
			return "", "", 0, fmt.Errorf("基准重置时刻格式错误（需 YYYY-MM-DD HH:MM）")
		}
		return normMode, t.Format("2006-01-02 15:04"), days, nil
	case NICResetModeNone:
		if strings.TrimSpace(anchor) == "" {
			return normMode, "", 0, nil
		}
		t, ok := ParseNICAnchorTime(anchor, loc)
		if !ok {
			return "", "", 0, fmt.Errorf("统计起点时刻格式错误（需 YYYY-MM-DD HH:MM）")
		}
		return normMode, t.Format("2006-01-02 15:04"), 0, nil
	default:
		return "", "", 0, fmt.Errorf("流量重置方式取值非法")
	}
}

// ResolveNICCycle 按服务器独立的重置配置解析当前统计周期（业务时区，精确到分钟）。
func ResolveNICCycle(s *models.Server, now time.Time, loc *time.Location) NICCycle {
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	mode := NICResetModeNaturalMonth
	anchorRaw := ""
	resetDays := 0
	if s != nil {
		mode = NormalizeNICResetMode(s.NICResetMode)
		anchorRaw = s.NICResetAnchor
		resetDays = s.NICResetDays
	}

	naturalMonth := func(h, m int) NICCycle {
		cand := time.Date(now.Year(), now.Month(), 1, h, m, 0, 0, loc)
		if now.Before(cand) {
			cand = time.Date(now.Year(), now.Month()-1, 1, h, m, 0, 0, loc)
		}
		end := time.Date(cand.Year(), cand.Month()+1, 1, h, m, 0, 0, loc)
		return NICCycle{
			Start:    cand,
			End:      end,
			HasEnd:   true,
			StartKey: cand.Format("2006-01-02 15:04"),
			Mode:     NICResetModeNaturalMonth,
			Label:    "自然月",
		}
	}

	switch mode {
	case NICResetModeNaturalMonth:
		h, m, ok := ParseNICClockTime(anchorRaw)
		if !ok {
			h, m = 0, 0
		}
		return naturalMonth(h, m)

	case NICResetModeMonthly, NICResetModeQuarterly, NICResetModeSemiAnnual, NICResetModeYearly:
		anchor, ok := ParseNICAnchorTime(anchorRaw, loc)
		if !ok {
			return naturalMonth(0, 0)
		}
		months := 1
		label := "每月重置"
		switch mode {
		case NICResetModeQuarterly:
			months, label = 3, "每季重置"
		case NICResetModeSemiAnnual:
			months, label = 6, "每半年重置"
		case NICResetModeYearly:
			months, label = 12, "每年重置"
		}
		start, end := cycleByMonthsAtTime(anchor, months, now)
		return NICCycle{
			Start:    start,
			End:      end,
			HasEnd:   true,
			StartKey: start.Format("2006-01-02 15:04"),
			Mode:     mode,
			Label:    label,
		}

	case NICResetModeFixedDays:
		anchor, ok := ParseNICAnchorTime(anchorRaw, loc)
		if !ok || resetDays <= 0 {
			return naturalMonth(0, 0)
		}
		start, end := cycleByDaysAtTime(anchor, resetDays, now)
		return NICCycle{
			Start:    start,
			End:      end,
			HasEnd:   true,
			StartKey: start.Format("2006-01-02 15:04"),
			Mode:     NICResetModeFixedDays,
			Label:    fmt.Sprintf("每 %d 天重置", resetDays),
		}

	case NICResetModeNone:
		if anchor, ok := ParseNICAnchorTime(anchorRaw, loc); ok {
			return NICCycle{
				Start:    anchor,
				HasEnd:   false,
				StartKey: "none:" + anchor.Format("2006-01-02 15:04"),
				Mode:     NICResetModeNone,
				Label:    "累计不重置",
			}
		}
		return NICCycle{
			HasEnd:   false,
			StartKey: "none",
			Mode:     NICResetModeNone,
			Label:    "累计不重置",
		}

	default:
		return naturalMonth(0, 0)
	}
}

// NICBucketStart 计算某帧时刻 now 应写入的桶起点（UTC unix 秒）。
//
// 常规时刻落在业务时区整点小时（每机每天 24 行）；当服务器的周期起点（重置 HH:MM）
// 恰好落在当前小时内（且分钟非 00）时：
//   - now < cycle.Start（尚未到重置分）：归属当前整点小时桶（落入上一周期）；
//   - now >= cycle.Start（已过重置分）：以 cycle.Start 本身作为桶起点（精确落入新周期）。
//
// 由此在保持每天仅 24-25 行极小体积的同时，实现重置点 1 分钟级零串周期切分。
func NICBucketStart(now time.Time, s *models.Server, loc *time.Location) int64 {
	if loc == nil {
		loc = time.UTC
	}
	localNow := now.In(loc)
	hourStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), localNow.Hour(), 0, 0, 0, loc)
	hourEnd := hourStart.Add(time.Hour)

	if s != nil {
		c := ResolveNICCycle(s, localNow, loc)
		if !c.Start.IsZero() && c.Start.After(hourStart) && c.Start.Before(hourEnd) && !localNow.Before(c.Start) {
			return c.Start.UTC().Unix()
		}
	}
	return hourStart.UTC().Unix()
}

// cycleByDaysAtTime 按日历天数滚动，保持锚点的本地 HH:MM。
func cycleByDaysAtTime(anchor time.Time, days int, now time.Time) (time.Time, time.Time) {
	if days <= 0 {
		days = 1
	}
	diffDays := int(dayOrdinal(now) - dayOrdinal(anchor))
	k := floorDiv(diffDays, days)
	for !anchor.AddDate(0, 0, (k+1)*days).After(now) {
		k++
	}
	for anchor.AddDate(0, 0, k*days).After(now) {
		k--
	}
	return anchor.AddDate(0, 0, k*days), anchor.AddDate(0, 0, (k+1)*days)
}

// cycleByMonthsAtTime 按日历月数滚动，保持锚点的本地 HH:MM（日号超出目标月天数时夹到月末）。
func cycleByMonthsAtTime(anchor time.Time, months int, now time.Time) (time.Time, time.Time) {
	if months <= 0 {
		months = 1
	}
	k := monthsBetween(anchor, now) / months
	for !cycleShiftAtTime(anchor, (k+1)*months).After(now) {
		k++
	}
	for cycleShiftAtTime(anchor, k*months).After(now) {
		k--
	}
	return cycleShiftAtTime(anchor, k*months), cycleShiftAtTime(anchor, (k+1)*months)
}

func cycleShiftAtTime(anchor time.Time, months int) time.Time {
	y, m, d := anchor.Date()
	first := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, anchor.Location())
	lastDay := first.AddDate(0, 1, -1).Day()
	if d > lastDay {
		d = lastDay
	}
	return time.Date(first.Year(), first.Month(), d, anchor.Hour(), anchor.Minute(), 0, 0, anchor.Location())
}

func monthsBetween(a, b time.Time) int {
	return (b.Year()-a.Year())*12 + int(b.Month()-a.Month())
}

func dayOrdinal(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// ParseNICInterfaces 解析逗号分隔的网卡名覆盖列表（去重、去空）。
func ParseNICInterfaces(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		n := strings.TrimSpace(p)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

// FormatNICInterfaces 把网卡名列表规范化为逗号分隔字符串（去重、去空）。
func FormatNICInterfaces(list []string) string {
	cleaned := make([]string, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for _, p := range list {
		n := strings.TrimSpace(p)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		cleaned = append(cleaned, n)
	}
	sort.Strings(cleaned)
	return strings.Join(cleaned, ",")
}

// NICRawCounter 单张网卡的原始累计字节。
type NICRawCounter struct {
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

// NICBaseline 持久化进 server_nic_traffic.baseline_json 的差分基线快照。
type NICBaseline struct {
	BootID   string                   `json:"boot_id,omitempty"`
	NICs     map[string]NICRawCounter `json:"nics,omitempty"`
	LegacyRx uint64                   `json:"legacy_rx,omitempty"`
	LegacyTx uint64                   `json:"legacy_tx,omitempty"`
	HasLeg   bool                     `json:"has_leg,omitempty"`
}

// Clone 深拷贝基线（flush 快照与并发帧隔离）。
func (b NICBaseline) Clone() NICBaseline {
	cp := NICBaseline{
		BootID:   b.BootID,
		LegacyRx: b.LegacyRx,
		LegacyTx: b.LegacyTx,
		HasLeg:   b.HasLeg,
	}
	if len(b.NICs) > 0 {
		cp.NICs = make(map[string]NICRawCounter, len(b.NICs))
		for k, v := range b.NICs {
			cp.NICs[k] = v
		}
	}
	return cp
}

// EncodeNICBaseline 序列化基线。
func EncodeNICBaseline(b NICBaseline) string {
	data, err := json.Marshal(b)
	if err != nil {
		return ""
	}
	return string(data)
}

// DecodeNICBaseline 反序列化基线。
func DecodeNICBaseline(raw string) (NICBaseline, bool) {
	if strings.TrimSpace(raw) == "" {
		return NICBaseline{}, false
	}
	var b NICBaseline
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return NICBaseline{}, false
	}
	return b, len(b.NICs) > 0 || b.HasLeg
}

// ComputeNICDelta 按单口基线与内核 boot_id 计算本帧增量，并就地推进 baseline。
//
// 防误判重启暴涨规则：
//  1. 新 Agent（携带 nic_counters）：
//     - 首次收到（或从旧 Agent 刚升级上来）：仅建基线，delta=0（不把自开机累计算成新增）；
//     - 新增统计网卡：仅对该新口建基线，delta=0；
//     - 单口 cur < prev：仅当 boot_id 明确变化（确认 OS 真重启）时按 cur 从 0 起算；
//       同一次开机内数值变小（驱动重置/滞后帧等）一律重设基线、delta=0。
//  2. 旧 Agent（无 nic_counters，仅带汇总 rx/tx）：
//     - 0/0 跳过不建基线；
//     - 首次建基线 delta=0；
//     - cur < prev：若 cur > prev/2 判定为虚拟/临时网卡下线导致的非重启回退，重设基线 delta=0；
//       仅当 cur <= prev/2 才视为真重启从 0 起算。
func ComputeNICDelta(base *NICBaseline, bootID string, counters []protocol.NICCounter, legacyRx, legacyTx uint64) (drx, dtx int64) {
	if base == nil {
		return 0, 0
	}
	bootID = strings.TrimSpace(bootID)

	if len(counters) > 0 {
		nextNICs := make(map[string]NICRawCounter, len(counters))
		for _, c := range counters {
			nextNICs[c.Name] = NICRawCounter{Rx: c.RxBytes, Tx: c.TxBytes}
		}
		if len(base.NICs) == 0 {
			// 首帧或从旧 Agent 切换至单口模式：只建基线，绝不暴涨
			base.NICs = nextNICs
			base.BootID = bootID
			base.HasLeg = false
			base.LegacyRx, base.LegacyTx = 0, 0
			return 0, 0
		}
		rebooted := bootID != "" && base.BootID != "" && bootID != base.BootID
		for _, c := range counters {
			prev, existed := base.NICs[c.Name]
			if !existed {
				// 新加入的统计网卡：只建基线，不把历史累计一次性计入
				continue
			}
			drx += singleCounterDelta(c.RxBytes, prev.Rx, rebooted)
			dtx += singleCounterDelta(c.TxBytes, prev.Tx, rebooted)
		}
		base.NICs = nextNICs
		if bootID != "" {
			base.BootID = bootID
		}
		base.HasLeg = false
		return drx, dtx
	}

	// 旧 Agent 兼容路径
	if legacyRx == 0 && legacyTx == 0 {
		return 0, 0
	}
	if !base.HasLeg {
		base.LegacyRx, base.LegacyTx = legacyRx, legacyTx
		base.HasLeg = true
		return 0, 0
	}
	drx = legacyCounterDelta(legacyRx, base.LegacyRx)
	dtx = legacyCounterDelta(legacyTx, base.LegacyTx)
	base.LegacyRx, base.LegacyTx = legacyRx, legacyTx
	return drx, dtx
}

func singleCounterDelta(cur, prev uint64, rebooted bool) int64 {
	if cur >= prev {
		return int64(cur - prev)
	}
	if rebooted {
		return int64(cur)
	}
	return 0
}

func legacyCounterDelta(cur, prev uint64) int64 {
	if cur >= prev {
		return int64(cur - prev)
	}
	// 旧 Agent 多口汇总中某虚拟口下线时，cur 通常仍远大于 prev/2；
	// 真正的机器重启从 0 起算，单帧内 cur 会远小于 prev/2。
	if cur > prev/2 {
		return 0
	}
	return int64(cur)
}

// ApplyNICCalibration 应用本周期手动校准偏移（仅当校准周期键与当前周期匹配时生效，跨周期自动失效）。
func ApplyNICCalibration(s *models.Server, cycle NICCycle, rawRx, rawTx int64) (effRx, effTx int64, calibrated bool, rxOff, txOff int64) {
	if s == nil || s.NICCalCycleStart == "" || s.NICCalCycleStart != cycle.StartKey {
		return rawRx, rawTx, false, 0, 0
	}
	if s.NICCalRxOffset == 0 && s.NICCalTxOffset == 0 {
		return rawRx, rawTx, false, 0, 0
	}
	effRx = rawRx + s.NICCalRxOffset
	effTx = rawTx + s.NICCalTxOffset
	if effRx < 0 {
		effRx = 0
	}
	if effTx < 0 {
		effTx = 0
	}
	return effRx, effTx, true, s.NICCalRxOffset, s.NICCalTxOffset
}

// ComputeNICCalibrationOffsets 根据用户目标值与当前原始实测值，算出需落库的 (rxOffset, txOffset)。
//
// mode:
//   - "split"：分别以 targetRxGB / targetTxGB 校准下行和上行；
//   - "total"：以单个 targetUsedGB 按服务器当前额度方向校准（保证展示用量严格等于目标值且 Total = Rx + Tx）。
func ComputeNICCalibrationOffsets(direction, mode string, targetUsedGB, targetRxGB, targetTxGB float64, rawRx, rawTx int64) (rxOff, txOff int64, err error) {
	gbToBytes := func(gb float64) (int64, error) {
		if math.IsNaN(gb) || math.IsInf(gb, 0) || gb < 0 || gb > 1e8 {
			return 0, fmt.Errorf("校准流量数值无效")
		}
		return int64(math.Round(gb * float64(NICBytesPerGB))), nil
	}

	m := strings.ToLower(strings.TrimSpace(mode))
	switch m {
	case "", "total":
		// 继续走下方 total 分支
	case "split":
		tRx, err := gbToBytes(targetRxGB)
		if err != nil {
			return 0, 0, err
		}
		tTx, err := gbToBytes(targetTxGB)
		if err != nil {
			return 0, 0, err
		}
		return tRx - rawRx, tTx - rawTx, nil
	default:
		return 0, 0, fmt.Errorf("校准模式取值非法（仅支持 total 或 split）")
	}

	target, err := gbToBytes(targetUsedGB)
	if err != nil {
		return 0, 0, err
	}
	switch NICQuotaDirection(direction) {
	case "rx":
		return target - rawRx, 0, nil
	case "tx":
		return 0, target - rawTx, nil
	case "max":
		if rawTx > rawRx {
			txOff = target - rawTx
			if rawRx > target {
				rxOff = target - rawRx
			}
			return rxOff, txOff, nil
		}
		rxOff = target - rawRx
		if rawTx > target {
			txOff = target - rawTx
		}
		return rxOff, txOff, nil
	default: // total: 保证 (rawRx+rxOff)+(rawTx+txOff) == target 且两边均 >= 0
		rawTotal := rawRx + rawTx
		if target == 0 {
			return -rawRx, -rawTx, nil
		}
		if rawTotal <= 0 {
			half := target / 2
			return half, target - half, nil
		}
		tRx := int64(math.Round(float64(target) * float64(rawRx) / float64(rawTotal)))
		if tRx < 0 {
			tRx = 0
		}
		if tRx > target {
			tRx = target
		}
		tTx := target - tRx
		return tRx - rawRx, tTx - rawTx, nil
	}
}

// BackfillNICBuckets 首次升级（表为空）时把 node_reports 保留期内的累计字节反推成小时桶。
// 已由 v11 迁移从旧日表转入数据的库 existing > 0，仅补写标记不覆盖。
func BackfillNICBuckets(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if strings.TrimSpace(GetSetting(db, SettingNICBucketsBackfilled)) != "" {
		return nil
	}
	if !db.Migrator().HasTable(&models.ServerNICTraffic{}) {
		return nil
	}
	var existing int64
	if err := db.Model(&models.ServerNICTraffic{}).Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return SetSetting(db, SettingNICBucketsBackfilled, "1")
	}

	loc := BusinessLocation(db)
	var servers []models.Server
	if err := db.Unscoped().Order("id ASC").Find(&servers).Error; err != nil {
		return err
	}
	rows := make([]models.ServerNICTraffic, 0, len(servers)*64)
	for i := range servers {
		var reports []models.NodeReport
		if err := db.Select("reported_at", "rx_bytes", "tx_bytes").
			Where("server_id = ?", servers[i].ID).
			Order("reported_at ASC").
			Find(&reports).Error; err != nil {
			return err
		}
		for _, row := range aggregateNICReportsHourly(&servers[i], reports, loc) {
			row.ServerID = servers[i].ID
			rows = append(rows, row)
		}
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if len(rows) > 0 {
			if err := tx.CreateInBatches(rows, 500).Error; err != nil {
				return err
			}
		}
		return SetSetting(tx, SettingNICBucketsBackfilled, "1")
	})
}

func aggregateNICReportsHourly(s *models.Server, reports []models.NodeReport, loc *time.Location) []models.ServerNICTraffic {
	type bucketAcc struct {
		rx, tx int64
		base   NICBaseline
	}
	buckets := make(map[int64]*bucketAcc, 64)
	order := make([]int64, 0, 64)

	var base NICBaseline
	for _, r := range reports {
		if r.RxBytes == 0 && r.TxBytes == 0 {
			continue
		}
		drx, dtx := ComputeNICDelta(&base, "", nil, r.RxBytes, r.TxBytes)
		bStart := NICBucketStart(r.ReportedAt, s, loc)
		a := buckets[bStart]
		if a == nil {
			a = &bucketAcc{}
			buckets[bStart] = a
			order = append(order, bStart)
		}
		a.rx += drx
		a.tx += dtx
		a.base = base.Clone()
	}

	rows := make([]models.ServerNICTraffic, 0, len(order))
	for _, bStart := range order {
		a := buckets[bStart]
		rows = append(rows, models.ServerNICTraffic{
			BucketStart:  bStart,
			RxBytes:      a.rx,
			TxBytes:      a.tx,
			BaselineJSON: EncodeNICBaseline(a.base),
		})
	}
	return rows
}

// NICQuotaDirection 归一额度口径：total（双向合计）/ rx（仅下行）/ tx（仅上行）/ max（双向取较大）。
func NICQuotaDirection(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "rx":
		return "rx"
	case "tx":
		return "tx"
	case "max":
		return "max"
	default:
		return "total"
	}
}

// NICQuotaUsed 按额度口径取「计费用量」。
func NICQuotaUsed(direction string, rx, tx int64) int64 {
	switch NICQuotaDirection(direction) {
	case "rx":
		return rx
	case "tx":
		return tx
	case "max":
		if tx > rx {
			return tx
		}
		return rx
	default:
		return rx + tx
	}
}

// NICQuotaState 额度状态：quota<=0 表示不限；<80% ok，>=80% warning，>=100% exceeded。
func NICQuotaState(quotaBytes, usedBytes int64) string {
	if quotaBytes <= 0 {
		return ""
	}
	switch {
	case usedBytes >= quotaBytes:
		return "exceeded"
	case float64(usedBytes) >= float64(quotaBytes)*0.8:
		return "warning"
	default:
		return "ok"
	}
}

// NICQuotaPercent 已用百分比（保留 1 位小数；超额度可以 >100）。
func NICQuotaPercent(quotaBytes, usedBytes int64) float64 {
	if quotaBytes <= 0 {
		return 0
	}
	p := float64(usedBytes) * 100 / float64(quotaBytes)
	return float64(int64(p*10+0.5)) / 10
}

// NICGBToBytes 把 GB 额度换算为字节（1000 进制，1 GB = 1,000,000,000 B）。
func NICGBToBytes(gb int64) int64 {
	if gb <= 0 {
		return 0
	}
	return gb * NICBytesPerGB
}
