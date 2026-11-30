/**
 * xray 协议名 → 面板展示名。
 *
 * 面板自本版起统一使用 `tunnel`；这里保留 `dokodemo-door` 的映射，
 * 兼容尚未跑完启动迁移的存量行。其余协议原样返回，大小写由调用方决定。
 */
export function protocolDisplayName(protocol?: string): string {
  const p = (protocol || '').toLowerCase()
  return p === 'dokodemo-door' ? 'tunnel' : p
}

export interface InboundNetworkLike {
  protocol?: string
  type?: string
  settings_json?: string
  stream_settings?: string
}

export function normalizeTunnelNetwork(raw?: string): 'tcp' | 'udp' | 'tcp,udp' {
  const parts = (raw || '')
    .toLowerCase()
    .split(',')
    .map((s) => s.trim())
  const tcp = parts.includes('tcp')
  const udp = parts.includes('udp')
  if (tcp && udp) return 'tcp,udp'
  if (tcp) return 'tcp'
  if (udp) return 'udp'
  return 'tcp,udp'
}

export function parseTunnelNetwork(settingsJSON?: string, streamSettings?: string): 'tcp' | 'udp' | 'tcp,udp' {
  if (settingsJSON) {
    try {
      const s = JSON.parse(settingsJSON)
      if (typeof s?.network === 'string' && s.network.trim()) {
        return normalizeTunnelNetwork(s.network)
      }
    } catch { /* ignore */ }
  }
  if (streamSettings) {
    try {
      const ss = JSON.parse(streamSettings)
      if (typeof ss?.network === 'string' && ss.network.trim()) {
        return normalizeTunnelNetwork(ss.network)
      }
    } catch { /* ignore */ }
  }
  return 'tcp,udp'
}

export function inboundNetworks(inb: InboundNetworkLike): { tcp: boolean; udp: boolean } {
  const proto = (inb.protocol || '').toLowerCase().trim()
  if (inb.type === 'tunnel' || proto === 'tunnel' || proto === 'dokodemo-door') {
    const net = parseTunnelNetwork(inb.settings_json, inb.stream_settings)
    return { tcp: net.includes('tcp'), udp: net.includes('udp') }
  }
  if (proto === 'hysteria' || proto === 'hysteria2') {
    return { tcp: false, udp: true }
  }
  return { tcp: true, udp: false }
}

/**
 * 与后端 xray.InboundSupportsAcceptPP 保持同源：
 * 仅 VLESS(tcp/raw) 与含 TCP 的 Tunnel 支持接收 PROXY Protocol v2。
 */
export function inboundSupportsAcceptPP(inb: InboundNetworkLike): boolean {
  const proto = (inb.protocol || '').toLowerCase().trim()
  if (inb.type === 'tunnel' || proto === 'tunnel' || proto === 'dokodemo-door') {
    return inboundNetworks(inb).tcp
  }
  if (proto !== 'vless') return false
  if (inb.stream_settings) {
    try {
      const ss = JSON.parse(inb.stream_settings)
      const n = typeof ss?.network === 'string' ? ss.network.toLowerCase().trim() : ''
      if (n && n !== 'tcp' && n !== 'raw') return false
    } catch { /* ignore */ }
  }
  return true
}

export function networksOverlap(
  a: { tcp: boolean; udp: boolean },
  b: { tcp: boolean; udp: boolean },
): boolean {
  return (a.tcp && b.tcp) || (a.udp && b.udp)
}
