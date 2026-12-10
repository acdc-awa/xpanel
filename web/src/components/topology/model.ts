import type { TopologyData } from '@/api/admin'

/** 判断监听地址是否为 Unix Domain Socket（/... 或 @abstract）。 */
export function isUdsListen(listen?: string): boolean {
  const s = (listen || '').trim()
  return s.startsWith('/') || s.startsWith('@')
}

/** 剥离文件路径 UDS 末尾的权限后缀（如 /dev/shm/a.sock,0666 → /dev/shm/a.sock）。 */
export function stripUdsPerm(listen?: string): string {
  const s = (listen || '').trim()
  if (s.startsWith('/')) {
    const idx = s.indexOf(',')
    return idx >= 0 ? s.slice(0, idx) : s
  }
  return s
}

/** 画布内一个出站行（DB 行 + 生成期派生/虚拟行统一成这个形状）。 */
export interface BoxOutbound {
  /** DB 出站 id 的字符串形式；草稿直通为 `draft-tunnel-<inboundId>`。 */
  id: string
  tag: string
  protocol: string
  inbound_ref?: number | null
  send_proxy_protocol?: boolean
  virtual?: boolean
  owner_inbound_id?: number
  has_payload?: boolean
  isDraftTunnel?: boolean
  server_id?: number
}

export interface BoxData {
  server: TopologyData['servers'][number]
  inbounds: TopologyData['inbounds']
  outbounds: BoxOutbound[]
  /** 用户拉伸后的盒子宽度（未拉伸 = 默认 440）。 */
  boxWidth?: number
}

/**
 * 画布坐标网格：8pt。卡片位置、宽度、自动排版与空位搜索全部以此为最小单位，
 * 保证卡片边界落在可视网格线上（520 / 280 / 56 / 40 / 32 本来都是 8 的倍数）。
 */
export const GRID = 8
export const DEFAULT_BOX_W = 520
export const MIN_BOX_W = 416
export const MAX_BOX_W = 800
/** 行盒高、行间距与节距（行高 32 + 间距 8）。 */
export const ROW_BOX_H = 32
export const GAP = 8
export const ROW_H = ROW_BOX_H + GAP
export const HEADER_H = 56
/** 卡片底部内边距。 */
export const BOTTOM_PAD = 16
/** 列头盒高（不含列内首个间距）。 */
export const COL_HED = 32
/** 卡片之间的默认留白，同时用于自动排版与空位搜索。 */
export const CARD_GAP_X = 80
export const CARD_GAP_Y = 32
/** 接入点卡宽度（APBoxNode.vue）与无实测高度时的保守估算（含描述行）。 */
export const AP_W = 280
export const AP_EST_H = 144

export function snapToGrid(v: number): number {
  return Math.round(v / GRID) * GRID
}

export function snapPoint(p: { x: number; y: number }): { x: number; y: number } {
  return { x: snapToGrid(p.x), y: snapToGrid(p.y) }
}

export function clampBoxWidth(w: number): number {
  return Math.max(MIN_BOX_W, Math.min(MAX_BOX_W, snapToGrid(w)))
}

/**
 * 直连出口（画布里的 DIRECT 绿色占位行）：系统预留 direct，或用户自建且**已配置载荷**的 freedom。
 *
 * 不能只看 protocol==='freedom'——「引用入站」形态在选定目标前，行协议仍是 freedom 且没有任何载荷，
 * 那是「待连线」草稿，不是直连出口；按 freedom 一刀切会把它画成不可点、不可拖线的绿色 DIRECT 行。
 */
export function isDirectEgress(out: {
  tag?: string
  protocol?: string
  inbound_ref?: number | null
  owner_inbound_id?: number
  has_payload?: boolean
}): boolean {
  if (out.inbound_ref || out.owner_inbound_id) return false
  if (out.tag === 'direct') return true
  return out.protocol === 'freedom' && !!out.has_payload
}

/**
 * 草稿判定：没有任何引用目标、不是派生/虚拟行、也没有载荷的出站（协议仍是 freedom 的引用草稿也算）。
 * 引用目标、派生行、direct 虚拟行、已配置载荷（基础 settings / 自定义 JSON）都不算草稿。
 */
export function isOutboundDraft(out: {
  isDraftTunnel?: boolean
  inbound_ref?: number | null
  owner_inbound_id?: number
  virtual?: boolean
  has_payload?: boolean
  protocol?: string
}): boolean {
  if (out.isDraftTunnel) return true
  if (out.inbound_ref || out.owner_inbound_id || out.virtual || out.has_payload) return false
  if (out.protocol === 'blackhole') return false
  return true
}

export function typeInfo(t?: string): { cls: string; text: string } {
  if (t === 'tunnel') return { cls: 'tunnel', text: '直通' }
  if (t === 'forward') return { cls: 'forward', text: '代理' }
  if (t === 'channel') return { cls: 'channel', text: '通道' }
  return { cls: '', text: '' }
}

/** 入站协议摘要标签（VLESS / HY2 / TUNNEL / 其它协议名）。 */
export function inboundSummary(
  inb: TopologyData['inbounds'][number]
): { port: number; proto: string; cls: string } {
  let proto = 'VLESS'
  let cls = 'vless'
  const p = (inb.protocol || '').toLowerCase()
  if (p === 'hysteria') {
    proto = 'HY2'
    cls = 'hy2'
  } else if (p === 'tunnel' || inb.type === 'tunnel') {
    proto = 'TUNNEL'
    cls = 'tunnel'
  } else if (p === 'vless') {
    proto = 'VLESS'
    cls = 'vless'
  } else if (p) {
    proto = p.toUpperCase()
    cls = 'other'
  }
  return { port: inb.port, proto, cls }
}

/**
 * 入站的 xhttp 路径。这是唯一来源：xray 服务端按 HasPrefix(URL.Path, path) 校验，
 * 所以反代匹配路径与订阅下发的 path 必须与它完全一致（不再有客户端 path 覆写）。
 */
export function xhttpPathOf(inb: TopologyData['inbounds'][number]): string {
  try {
    const ss = JSON.parse(inb.stream_settings || '{}')
    if (ss?.network !== 'xhttp') return ''
    const p = ss?.xhttpSettings?.path
    return typeof p === 'string' ? p : ''
  } catch {
    return ''
  }
}

/** 盒内路由线：S 形贝塞尔。 */
export function boxRulePath(sx: number, sy: number, tx: number, ty: number): string {
  const mx = (sx + tx) / 2
  return `M ${sx} ${sy} C ${mx} ${sy}, ${mx} ${ty}, ${tx} ${ty}`
}

/**
 * 跨盒引用线：水平引出后平滑过渡。
 * 有意不做阻挡检测——多盒同列堆叠时允许直穿中间盒子（视觉取舍）。
 */
export function refEdgePath(sx: number, sy: number, tx: number, ty: number): string {
  const dx = tx - sx
  const dy = ty - sy
  if (dx >= 40) {
    const seg = Math.min(24, dx * 0.15)
    const ax = sx + seg
    const bx = tx - seg
    // arc 钳制在半距内，防止横向轻微错位（dx≈40~130）时控制点交叉打出小回环
    const arc = Math.min(Math.max(40, (bx - ax) * 0.35), (bx - ax) / 2)
    return `M ${sx} ${sy} L ${ax} ${sy} C ${ax + arc} ${sy}, ${bx - arc} ${ty}, ${bx} ${ty} L ${tx} ${ty}`
  }
  // 反向/同列特殊走线：右侧引出 -> 绕背 S 弧度 -> 左侧接入
  const offset = Math.max(60, Math.abs(dy) * 0.4, Math.abs(dx) * 0.3)
  return `M ${sx} ${sy} C ${sx + offset} ${sy}, ${tx - offset} ${ty}, ${tx} ${ty}`
}
