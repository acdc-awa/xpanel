import type { NicQuotaDirection, ServerItem, ServerNicTraffic } from '@/api/admin'
import { formatDecimalBytes } from './format'
import { formatDateOnly } from './timezone'

// 服务器网卡周期流量的展示口径（单一来源，卡片与概览共用）。
//
// 数据源是节点上报的选定物理网卡累计 Rx/Tx（整机口径，含 SSH/系统更新等全部流量），
// 不是 xray 用户流量；单位统一采用 1000 进制 GB（对齐主流 VPS/IDC 账单）。

/** 取服务器附带的网卡周期数据（列表接口未附带时为 undefined）。 */
export function nicTrafficOf(server: ServerItem): ServerNicTraffic | undefined {
  return server.nic_traffic
}

/** 是否有可用数据（tracked_since 非空，或本周期已手动校准）。 */
export function hasNicTrafficData(t: ServerNicTraffic | undefined | null): boolean {
  return Boolean(t?.tracked_since || t?.calibrated)
}

/** 额度口径的展示名。 */
export function quotaDirectionLabel(dir: NicQuotaDirection | undefined): string {
  switch (dir) {
    case 'rx':
      return '仅下行'
    case 'tx':
      return '仅上行'
    case 'max':
      return '取较大方向'
    default:
      return '双向合计'
  }
}

function compactMinuteLabel(ts: string): string {
  if (!ts) return ''
  return ts.endsWith(' 00:00') ? ts.slice(0, 10) : ts
}

/** 周期区间展示文本（精确到分钟；整点 00:00 可简写为日期）。 */
export function nicCycleRangeText(t: ServerNicTraffic): string {
  if (!t.cycle_end) {
    return t.cycle_start ? `自 ${compactMinuteLabel(t.cycle_start)} 起累计` : '自首次记录起累计'
  }
  return `${compactMinuteLabel(t.cycle_start)} 至 ${compactMinuteLabel(t.cycle_end)}`
}

/**
 * 卡片/表格上的重置提示（精确到小时和分钟）：
 *   - 不重置：`不重置`
 *   - ≥ 24 小时：`3 天后重置 ｜ 11-19 14:30`（00:00 简写为 `11-19`，跨年带年份）
 *   - 1-24 小时：`4 小时后重置（14:30）`
 *   - < 1 小时：`25 分钟后重置（14:30）`
 */
export function nicResetText(t: ServerNicTraffic): string {
  if (!t.cycle_end || !t.cycle_end_unix) {
    return t.cycle_mode === 'none' ? '不重置' : ''
  }
  const diffSec = t.cycle_end_unix - Math.floor(Date.now() / 1000)
  const [datePart, timePart] = t.cycle_end.split(' ')
  const clock = timePart || '00:00'
  if (diffSec <= 0) {
    return '即将重置'
  }
  if (diffSec < 3600) {
    const mins = Math.max(1, Math.ceil(diffSec / 60))
    return `${mins} 分钟后重置（${clock}）`
  }
  if (diffSec < 86400) {
    const hours = Math.floor(diffSec / 3600)
    const mins = Math.floor((diffSec % 3600) / 60)
    const dur = mins > 0 ? `${hours} 小时 ${mins} 分` : `${hours} 小时`
    return `${dur}后重置（${clock}）`
  }
  const days = Math.floor(diffSec / 86400)
  const [y, m, d] = datePart.split('-')
  const curYear = formatDateOnly(new Date()).slice(0, 4)
  const shortDate = y === curYear ? `${m}-${d}` : datePart
  const suffix = clock === '00:00' ? shortDate : `${shortDate} ${clock}`
  return `${days} 天后重置 ｜ ${suffix}`
}

/**
 * 本周期用量拆分（按 1000 进制 GB，无额度时额度为 ∞）。
 */
export function nicUsageParts(t: ServerNicTraffic): { used: string; quota: string } {
  if (t.quota_bytes > 0) {
    return { used: formatDecimalBytes(t.quota_used_bytes), quota: formatDecimalBytes(t.quota_bytes) }
  }
  return { used: formatDecimalBytes(t.total_bytes), quota: '∞' }
}

/** 本周期用量单行文本（纯文本场景）。 */
export function nicUsageHeadline(t: ServerNicTraffic): string {
  const p = nicUsageParts(t)
  return `${p.used} / ${p.quota}`
}

/** 用量百分比文本（整数不带小数，非整数保留 1 位）。 */
export function nicQuotaPercentText(t: ServerNicTraffic): string {
  const p = Number(t.quota_percent) || 0
  const text = Number.isInteger(p) ? String(p) : p.toFixed(1)
  return `${text}%`
}

/** 进度条/数值的状态色（ok 用默认主色，warning 橙色，exceeded 红色）。 */
export function nicQuotaColor(t: ServerNicTraffic | undefined): string | undefined {
  if (!t || t.quota_bytes <= 0) return undefined
  if (t.quota_state === 'exceeded') return 'var(--color-text-status-error-ri38gt, #db0000)'
  if (t.quota_state === 'warning') return 'var(--color-text-status-warning-fabq6h, #8d6605)'
  return undefined
}

/** 额度状态文案（不超额时为空）。 */
export function nicQuotaStateText(t: ServerNicTraffic | undefined): string {
  if (!t || t.quota_bytes <= 0) return ''
  if (t.quota_state === 'exceeded') return '已超额'
  if (t.quota_state === 'warning') return '接近额度'
  return ''
}

/** 数据不完整时的说明（partial=false 返回空串）。 */
export function nicPartialText(t: ServerNicTraffic | undefined): string {
  if (!t?.partial || !t.tracked_since) return ''
  return `本周期数据自 ${compactMinuteLabel(t.tracked_since)} 起`
}

export function formatSignedDecimalBytes(bytes: number): string {
  if (bytes < 0) return `-${formatDecimalBytes(-bytes)}`
  return formatDecimalBytes(bytes)
}

/** 本周期校准偏移总量（有效总量 - 实测原始总量；未校准为 0）。 */
export function nicCalibratedTotalBytes(t: ServerNicTraffic | undefined): number {
  if (!t?.calibrated) return 0
  return (t.rx_bytes - (t.raw_rx_bytes ?? 0)) + (t.tx_bytes - (t.raw_tx_bytes ?? 0))
}

/** 卡片/概览的悬停说明：精简展示周期、实测上行/下行流量及校准总量（不拆分双向偏移）。 */
export function nicTrafficTooltip(t: ServerNicTraffic | undefined): string {
  if (!t) return '该服务器尚未上报网卡流量'
  if (!hasNicTrafficData(t)) return '服务器尚未上报可用的网卡计数（需要 Agent 升级或服务器在线）'
  const tx = t.calibrated ? (t.raw_tx_bytes ?? 0) : t.tx_bytes
  const rx = t.calibrated ? (t.raw_rx_bytes ?? 0) : t.rx_bytes
  const parts = [
    `${nicCycleRangeText(t)}内`,
    `上行流量 ${formatDecimalBytes(tx)}`,
    `下行流量 ${formatDecimalBytes(rx)}`,
  ]
  if (t.calibrated) {
    parts.push(`校准流量 ${formatSignedDecimalBytes(nicCalibratedTotalBytes(t))}`)
  }
  return parts.join('，')
}
