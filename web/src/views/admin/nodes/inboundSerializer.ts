import type { InboundPayload } from '@/api/admin'
import type { InboundItem } from '@/api/types'
import type { InboundEditorChangePayload } from '@/views/admin/servers/InboundConfigEditor.vue'

/** 将后端入站记录序列化为 InboundConfigEditor 识别的 JSON 字符串。 */
export function serializeInboundForEditor(inb: InboundItem | null | undefined): string {
  if (!inb) return '{}'
  let settingsObj: Record<string, unknown> = {}
  let streamObj: Record<string, unknown> = {}
  let sniffObj: Record<string, unknown> | undefined
  try {
    settingsObj = JSON.parse(inb.settings_json || '{}')
    streamObj = JSON.parse(inb.stream_settings || '{}')
    sniffObj = inb.sniffing ? JSON.parse(inb.sniffing) : undefined
  } catch {
    /* 存量行 JSON 非法时按空对象渲染，由编辑器校验兜底 */
  }
  return JSON.stringify({
    tag: inb.tag,
    port: inb.port,
    listen: inb.listen,
    protocol: inb.protocol || 'vless',
    settings: settingsObj,
    streamSettings: streamObj,
    ...(sniffObj ? { sniffing: sniffObj } : {}),
    _panel: {
      remark: inb.remark || '',
      traffic_reset: inb.traffic_reset || 'never',
      flow: inb.flow || '',
      ratio: inb.ratio,
      total_gb: inb.total_gb ?? 0,
      up: inb.up ?? 0,
      down: inb.down ?? 0,
      expiry_time: inb.expiry_time ?? null,
      type: inb.type || 'user',
      target_inbound_id: inb.target_inbound_id,
      target_address: inb.target_address,
      target_port: inb.target_port,
      cert_id: inb.cert_id || 0,
      share_addr_strategy: inb.share_addr_strategy,
      share_addr: inb.share_addr,
      share_port: inb.share_port,
      share_sni: inb.share_sni,
      share_allow_insecure: inb.share_allow_insecure,
      layer_id: inb.layer_id || 0,
    },
  })
}

/** 将编辑器 change 事件组装为提交后端的完整 InboundPayload（保留 0 / 空串终态）。 */
export function buildInboundPayload(
  serverId: number,
  c: InboundEditorChangePayload,
  fallbackType: string,
  certId: number,
): InboundPayload {
  return {
    server_id: serverId,
    tag: c.tag,
    remark: c.remark ?? '',
    traffic_reset: c.traffic_reset || 'never',
    protocol: c.protocol,
    port: c.port,
    listen: c.listen,
    settings_json: c.settingsJson,
    stream_settings: c.streamSettings,
    sniffing: c.sniffing,
    ratio: c.ratio,
    total_gb: c.total_gb,
    expiry_time: c.expiry_time && c.expiry_time.trim() ? c.expiry_time : null,
    type: c.type || fallbackType,
    target_inbound_id: c.targetInboundId ?? 0,
    target_address: c.targetAddress ?? '',
    target_port: c.targetPort ?? 0,
    cert_id: certId,
    flow: c.flow,
    share_addr_strategy: c.shareAddrStrategy || 'node',
    share_addr: c.shareAddr ?? '',
    share_port: c.sharePort ?? 0,
    share_sni: c.shareSni ?? '',
    share_allow_insecure: c.shareAllowInsecure,
    layer_id: c.layerId ?? 0,
  }
}
