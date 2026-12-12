import type { HysteriaConfig, QuicParamsFields, XhttpConfig } from './types'
import type { FieldIssue } from './validation-context'

// xray 的 Int32Range 只接受 "a-b" 字符串或整数；写成 {from,to} 对象会让整份配置
// 反序列化失败（-test 报 Invalid integer range）。这里统一按字符串校验。
export interface IntRange {
  from: number
  to: number
}

/** xray 的 Int32Range 上限；超出后 xray 反序列化会直接失败（中继出站也会用到该配置）。 */
export const XRAY_INT32_MAX = 2147483647

export function parseIntRange(raw: string): IntRange | null {
  const s = (raw || '').trim()
  if (!s) return null
  if (!/^\d+(\s*-\s*\d+)?$/.test(s)) return null
  const parts = s.split('-').map((x) => Number(x.trim()))
  const from = parts[0]
  const to = parts.length > 1 ? parts[1] : parts[0]
  if (!Number.isInteger(from) || !Number.isInteger(to)) return null
  if (from < 0 || to < 0 || to < from || to > XRAY_INT32_MAX) return null
  return { from, to }
}

function rangeError(raw: string, label: string, min: number): string {
  const s = (raw || '').trim()
  if (!s) return ''
  const r = parseIntRange(s)
  if (!r) return `${label}：区间写法应为 "最小-最大" 或单个整数（0–${XRAY_INT32_MAX}）`
  if (r.from < min) return `${label}：最小值不能小于 ${min}`
  if (r.to > 0 && r.to < r.from) return `${label}：最大值不能小于最小值`
  return ''
}

// 端口集合：PortList 支持 "20000-30000" 或 "20000-30000,40000"。
export function parsePortList(raw: string): number[] | null {
  const s = (raw || '').trim()
  if (!s) return null
  const out: number[] = []
  for (const part of s.split(',')) {
    const p = part.trim()
    if (!p) return null
    if (!/^\d+(\s*-\s*\d+)?$/.test(p)) return null
    const [a, b] = p.split('-').map((x) => Number(x.trim()))
    const from = a
    const to = b === undefined ? a : b
    if (!Number.isInteger(from) || !Number.isInteger(to)) return null
    if (from < 1 || to > 65535 || to < from) return null
    out.push(from, to)
  }
  return out.length > 0 ? out : null
}

// xray Bandwidth.Bps()：单位按 1024，最终统一 /8；低于 65536 B/s 会被 xray 拒绝。
const BW_UNITS: Record<string, number> = {
  '': 1,
  b: 1,
  bps: 1,
  k: 1024,
  kb: 1024,
  kbps: 1024,
  m: 1024 ** 2,
  mb: 1024 ** 2,
  mbps: 1024 ** 2,
  g: 1024 ** 3,
  gb: 1024 ** 3,
  gbps: 1024 ** 3,
  t: 1024 ** 4,
  tb: 1024 ** 4,
  tbps: 1024 ** 4,
}

/** 返回 xray 口径的字节/秒；空串返回 0，非法返回 null。 */
export function parseBandwidthBps(raw: string): number | null {
  const s = (raw || '').trim().toLowerCase()
  if (!s) return 0
  const m = s.match(/^(\d+(?:\.\d+)?)\s*([a-z]*)$/)
  if (!m) return null
  const mul = BW_UNITS[m[2]]
  if (mul === undefined) return null
  return (Number(m[1]) * mul) / 8
}

function bandwidthError(raw: string, label: string): string {
  const s = (raw || '').trim()
  if (!s) return ''
  const bps = parseBandwidthBps(s)
  if (bps === null) return `${label}：格式应为数字+单位，如 "100 mbps" / "1 gbps"`
  if (bps > 0 && bps < 65536) return `${label}：不能低于 65536 B/s（约 0.5 mbps）`
  return ''
}

export function validateXhttp(c: XhttpConfig): FieldIssue[] {
  const issues: FieldIssue[] = []
  const err = (field: string, message: string, kind: 'required' | 'format' = 'format') => {
    if (message) issues.push({ field, tab: 'transport', severity: 'error', kind, message })
  }

  err('xhttp.xPaddingBytes', rangeError(c.xPaddingBytes, 'XHTTP 填充区间', 1))
  if (c.paddingObfsMode) {
    if (!c.xPaddingBytes.trim()) {
      err('xhttp.xPaddingBytes', '自定义填充规则已开启：必须填写填充长度区间（如 100-1000）', 'required')
    }
    if (!c.paddingKey.trim()) {
      err('xhttp.paddingKey', '自定义填充规则已开启：必须填写填充键名（如 x_padding）', 'required')
    }
    if (!c.paddingHeader.trim()) {
      err('xhttp.paddingHeader', '自定义填充规则已开启：必须填写填充请求头（如 X-Padding）', 'required')
    }
    if (!c.paddingPlacement) {
      err('xhttp.paddingPlacement', '自定义填充规则已开启：必须选择填充位置', 'required')
    }
    if (!c.paddingMethod) {
      err('xhttp.paddingMethod', '自定义填充规则已开启：必须选择填充生成方式', 'required')
    }
  }
  if (c.sessionIDTable.trim()) {
    err('xhttp.sessionIDLength', rangeError(c.sessionIDLength, '会话 ID 长度', 1))
  }
  const streamUpSecs = (c.scStreamUpServerSecs || '').trim()
  if (streamUpSecs && streamUpSecs !== '-1') {
    err(
      'xhttp.scStreamUpServerSecs',
      rangeError(streamUpSecs, '上行流服务端保持时长', 0)
        ? `上行流服务端保持时长：请填写 -1（关闭）、非负整数或 "最小-最大" 区间（0–${XRAY_INT32_MAX}）`
        : '',
    )
  }
  if (c.serverMaxHeaderBytes !== undefined && c.serverMaxHeaderBytes !== null && c.serverMaxHeaderBytes < 0) {
    err('xhttp.serverMaxHeaderBytes', '服务端最大请求头字节数不能为负数')
  }
  if (c.scMaxBufferedPosts !== undefined && c.scMaxBufferedPosts !== null && c.scMaxBufferedPosts < 0) {
    err('xhttp.scMaxBufferedPosts', '服务端最大缓冲请求数不能为负数')
  }
  // ---- 分模式参数（以下每条都对应 xray Build() 的硬校验，违反=整份配置被拒） ----
  err('xhttp.scMaxEachPostBytes', rangeError(c.scMaxEachPostBytes, '单 POST 最大字节', 1))
  err('xhttp.scMinPostsIntervalMs', rangeError(c.scMinPostsIntervalMs, 'POST 最小间隔', 0))
  err('xhttp.uplinkChunkSize', rangeError(c.uplinkChunkSize, '上行分片大小', 64))

  const headerKeys = c.headers.map((h) => h.key.trim()).filter(Boolean)
  if (headerKeys.some((k) => k.toLowerCase() === 'host')) {
    err('xhttp.headers', '请求头里不能包含 Host（大小写不敏感），Host 请填到独立的 Host 字段')
  }
  const dupHeader = headerKeys.find((k, i) => headerKeys.findIndex((x) => x.toLowerCase() === k.toLowerCase()) !== i)
  if (dupHeader) err('xhttp.headers', `请求头重复：${dupHeader}`)

  const method = (c.uplinkHTTPMethod || '').trim().toUpperCase()
  if (method && !['GET', 'POST', 'PUT', 'PATCH'].includes(method)) {
    err('xhttp.uplinkHTTPMethod', '上行 HTTP 方法只支持 GET / POST / PUT / PATCH')
  }
  if (method === 'GET' && c.mode !== 'packet-up') {
    err('xhttp.uplinkHTTPMethod', '上行方法 GET 只在 packet-up 模式允许（其它模式 xray 会拒绝整份配置）')
  }
  if ((c.uplinkDataPlacement === 'header' || c.uplinkDataPlacement === 'cookie') && c.mode !== 'packet-up') {
    err('xhttp.uplinkDataPlacement', '上行数据放 header / cookie 只在 packet-up 模式允许')
  }

  // 会话 ID 字符表：xray 要求 ID 空间（Σ tableSize^长度）≥ 2^31，且长度起点必须 > 0。
  const tableRaw = c.sessionIDTable.trim()
  if (tableRaw) {
    const table = XHTTP_PREDEFINED_TABLES[tableRaw] ?? tableRaw
    const len = parseIntRange(c.sessionIDLength)
    if (!len || len.from <= 0) {
      err('xhttp.sessionIDLength', '填写会话 ID 字符表时，长度起点必须大于 0（如 8-16）')
    } else if (/^[\x00-\x7F]*$/.test(table) && len.to - len.from <= 512) {
      let space = 0n
      for (let k = len.from; k <= len.to; k++) space += BigInt(table.length) ** BigInt(k)
      if (space < 2147483648n) {
        err('xhttp.sessionIDLength', '会话 ID 字符表 + 长度组合的 ID 空间不足 2^31，xray 会拒绝（加大长度或字符表）')
      }
    }
  }

  if (c.xmuxEnabled) {
    err('xhttp.xmuxMaxConnections', rangeError(c.xmuxMaxConnections, 'xmux maxConnections', 0))
    err('xhttp.xmuxMaxConcurrency', rangeError(c.xmuxMaxConcurrency, 'xmux maxConcurrency', 0))
    err('xhttp.xmuxMaxRequestTimes', rangeError(c.xmuxMaxRequestTimes, 'xmux hMaxRequestTimes', 0))
    err('xhttp.xmuxMaxReusableSecs', rangeError(c.xmuxMaxReusableSecs, 'xmux hMaxReusableSecs', 0))
    err('xhttp.xmuxCMaxReuseTimes', rangeError(c.xmuxCMaxReuseTimes, 'xmux cMaxReuseTimes', 0))
    const conn = parseIntRange(c.xmuxMaxConnections)
    const conc = parseIntRange(c.xmuxMaxConcurrency)
    // xray 硬拒：maxConnections 与 maxConcurrency 不能同时 >0。
    if (conn && conc && conn.to > 0 && conc.to > 0) {
      err('xhttp.xmuxMaxConnections', 'xmux：maxConnections 与 maxConcurrency 只能填一个')
      err('xhttp.xmuxMaxConcurrency', 'xmux：maxConnections 与 maxConcurrency 只能填一个')
    }
    // hKeepAlivePeriod 是唯一允许负数的项（-1 关闭空闲保活），但必须是有界整数。
    const ka = c.xmuxHKeepAlivePeriod.trim()
    if (ka) {
      const kaNum = Number(ka)
      if (!/^-?\d+$/.test(ka) || !Number.isSafeInteger(kaNum) || kaNum < -1 || kaNum > XRAY_INT32_MAX) {
        err('xhttp.xmuxHKeepAlivePeriod', `xmux hKeepAlivePeriod：必须是 -1 或 0–${XRAY_INT32_MAX} 的整数`)
      }
    }
  }
  return issues
}

// 与 xray splithttp.PredefinedTable 同源（config.go），前端据此估算 ID 空间。
const XHTTP_PREDEFINED_TABLES: Record<string, string> = {
  ALPHABET: 'ABCDEFGHIJKLMNOPQRSTUVWXYZ',
  Alphabet: 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz',
  BASE36: '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ',
  Base62: '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz',
  HEX: '0123456789ABCDEF',
  alphabet: 'abcdefghijklmnopqrstuvwxyz',
  base36: '0123456789abcdefghijklmnopqrstuvwxyz',
  hex: '0123456789abcdef',
  number: '0123456789',
}

// 公共 QUIC 调优参数校验（同时服务于 Hysteria 2 与 XHTTP HTTP/3）。
// 取值范围来自 xray 的 QuicParamsConfig.Build()。
export function validateQuicParams(q: QuicParamsFields, mode: 'hysteria' | 'xhttp-h3'): FieldIssue[] {
  const issues: FieldIssue[] = []
  const err = (field: string, message: string, kind: 'required' | 'format' = 'format') => {
    if (message) issues.push({ field, tab: 'transport', severity: 'error', kind, message })
  }
  const warn = (field: string, message: string) => {
    if (message) issues.push({ field, tab: 'transport', severity: 'warning', kind: 'format', message })
  }

  const up = (q.bw_up || '').trim()
  const down = (q.bw_down || '').trim()
  err('quic.bw_up', bandwidthError(up, '服务端上行带宽'))
  if (mode === 'hysteria') {
    err('quic.bw_down', bandwidthError(down, '服务端下行带宽'))
    if (q.congestion !== 'force-brutal') {
      if (up && !down) {
        warn('quic.bw_down', '未填写服务端下行带宽：Hysteria 2 仅单侧带宽时会退回 BBR')
      } else if (!up && down) {
        warn('quic.bw_up', '未填写服务端上行带宽：Hysteria 2 仅单侧带宽时会退回 BBR')
      }
    }
  }
  if (q.congestion === 'force-brutal' && !up) {
    err('quic.bw_up', 'QUIC 拥塞控制为 force-brutal 时必须填写服务端上行带宽', 'required')
  }

  const pushRange = (field: string, v: number | undefined, min: number, max: number | undefined, label: string) => {
    if (v === undefined || v === null) return
    if (!Number.isInteger(v) || v < min || (max !== undefined && v > max)) {
      err(
        field,
        max === undefined ? `${label}：必须是不小于 ${min} 的整数` : `${label}：必须是 ${min}–${max} 之间的整数`,
      )
    }
  }
  pushRange('quic.max_idle_timeout', q.max_idle_timeout, 4, 120, 'QUIC 最大空闲超时')
  pushRange('quic.max_incoming_streams', q.max_incoming_streams, 8, undefined, 'QUIC 入流上限')
  pushRange('quic.init_stream_receive_window', q.init_stream_receive_window, 16384, undefined, 'QUIC 初始流接收窗口')
  pushRange('quic.max_stream_receive_window', q.max_stream_receive_window, 16384, undefined, 'QUIC 最大流接收窗口')
  pushRange(
    'quic.init_connection_receive_window',
    q.init_connection_receive_window,
    16384,
    undefined,
    'QUIC 初始连接接收窗口',
  )
  pushRange(
    'quic.max_connection_receive_window',
    q.max_connection_receive_window,
    16384,
    undefined,
    'QUIC 最大连接接收窗口',
  )
  return issues
}

// finalmask 部分（obfs / 带宽 / QUIC 参数 / 端口跳跃）——对应 streamSettings.finalmask。
export function validateHysteriaFinalMask(c: HysteriaConfig): FieldIssue[] {
  const issues: FieldIssue[] = []
  const err = (field: string, message: string, kind: 'required' | 'format' = 'format') => {
    if (message) issues.push({ field, tab: 'transport', severity: 'error', kind, message })
  }

  if (c.obfs_type !== 'none') {
    if (!c.obfs_password.trim()) {
      err('hysteria.obfs_password', '启用混淆后必须填写混淆密码', 'required')
    }
    if (c.obfs_type === 'gecko') {
      const min = Number(c.obfs_min_packet)
      const max = Number(c.obfs_max_packet)
      if (!Number.isInteger(min) || !Number.isInteger(max) || min <= 0) {
        err('hysteria.obfs_packet', '分片区间必须是正整数')
      } else if (min > max) {
        err('hysteria.obfs_packet', '最小分片不能大于最大分片')
      } else if (max > 2048) {
        err('hysteria.obfs_packet', '最大分片不能超过 2048（xray gecko 缓冲上限）')
      }
    }
  }
  issues.push(...validateQuicParams(c, 'hysteria'))

  if (c.port_hop_enabled) {
    const ports = (c.port_hop_ports || '').trim()
    if (!ports) {
      err('hysteria.port_hop_ports', '启用端口跳跃后必须填写目标端口集合（如 20000-30000）', 'required')
    } else if (!parsePortList(ports)) {
      err('hysteria.port_hop_ports', '端口集合写法应为 "20000-30000" 或 "20000-30000,40000"')
    }
    const interval = (c.port_hop_interval || '').trim()
    if (c.port_hop_mode !== 'perConnRemote' && interval) {
      const r = parseIntRange(interval)
      if (!r) {
        err('hysteria.port_hop_interval', '跳跃间隔应为整数秒或 "最小-最大" 区间')
      } else if (r.from < 5) {
        err('hysteria.port_hop_interval', '跳跃间隔不能小于 5 秒')
      }
    }
  }
  return issues
}

// hysteriaSettings 部分（伪装站点 masquerade）。
export function validateHysteriaSettings(c: HysteriaConfig): FieldIssue[] {
  const issues: FieldIssue[] = []
  const err = (field: string, message: string, kind: 'required' | 'format' = 'format') => {
    if (message) issues.push({ field, tab: 'transport', severity: 'error', kind, message })
  }

  const m = c.masquerade
  if (m) {
    if (m.type === 'file' && !m.dir.trim()) {
      err('hysteria.masquerade.dir', 'file 类型必须填写静态目录', 'required')
    }
    if (m.type === 'proxy') {
      const u = m.url.trim()
      if (!u) {
        err('hysteria.masquerade.url', 'proxy 类型必须填写目标 URL', 'required')
      } else if (!/^(https?:\/\/|unix:)/i.test(u)) {
        err('hysteria.masquerade.url', 'URL 需以 http://、https:// 或 unix: 开头')
      }
    }
    if (m.type === 'string' && m.statusCode != null && (m.statusCode < 100 || m.statusCode > 599)) {
      err('hysteria.masquerade.statusCode', '状态码需在 100–599 之间')
    }
  }
  return issues
}
