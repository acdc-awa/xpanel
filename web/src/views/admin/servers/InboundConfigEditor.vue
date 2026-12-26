<script setup lang="ts">
import { ref, reactive, computed, watch, onMounted, nextTick } from 'vue'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsCheckboxGroup,
  CsContainer,
  CsDatePicker,
  CsFormItem,
  CsIcon,
  CsInput,
  CsInputNumber,
  CsProgressBar,
  CsSegmentedControl,
  CsSelect,
  CsTabs,
  CsToggle,
  toast,
} from '@acdc-awa/cloudscape-vue'
import type { CheckboxGroupOption, SegmentedOption, TabItem } from '@acdc-awa/cloudscape-vue'
import { getXrayKeys } from '@/api/admin'
import { formatBytes } from '@/utils/format'
import CodeEditor from '@/components/CodeEditor.vue'
import TipIcon from '@/components/base/TipIcon.vue'
import { isUdsListen } from '@/components/topology/model'

// 子组件与类型导入
import type {
  InboundProtocol,
  InboundNetwork,
  InboundSecurity,
  TcpConfig,
  XhttpConfig,
  TlsConfig,
  SockoptConfig,
  RealityConfig,
  VlessConfig,
  TunnelConfig,
  HysteriaConfig,
  QuicParamsFields,
} from './inbound/types'
import TcpTransport from './inbound/transports/TcpTransport.vue'
import XhttpTransport from './inbound/transports/XhttpTransport.vue'
import HysteriaFinalMask from './inbound/transports/HysteriaFinalMask.vue'
import SockoptSettings from './inbound/transports/SockoptSettings.vue'
import RealitySecurity from './inbound/securities/RealitySecurity.vue'
import TlsSecurity from './inbound/securities/TlsSecurity.vue'
import VlessSettings from './inbound/protocols/VlessSettings.vue'
import TunnelForward from './inbound/transports/TunnelForward.vue'
import { validateHysteriaFinalMask, validateHysteriaSettings, validateQuicParams, validateXhttp } from './inbound/validate'
import { provideInboundValidation, type FieldIssue, type InboundTabId } from './inbound/validation-context'

export interface InboundEditorChangePayload {
  settingsJson: string
  streamSettings: string
  sniffing: string
  protocol: string
  port: number
  tag: string
  listen: string
  remark?: string
  traffic_reset?: string
  type?: string
  flow: string
  ratio: number
  total_gb: number
  expiry_time: string | null
  targetInboundId?: number
  targetAddress?: string
  targetPort?: number
  /** 表单级校验错误（如 xhttp 区间非法、xmux 互斥冲突、UDS 路径非法）；父组件保存前须拦截。 */
  validationError?: string
}

export interface InboundEditorEmits {
  (e: 'update:modelValue', value: string): void
  (e: 'change', payload: InboundEditorChangePayload): void
}

const props = withDefaults(
  defineProps<{
    modelValue?: string
    protocol?: string
    network?: string
    tlsType?: string
    port?: number
    tag?: string
    listen?: string
    remark?: string
    trafficReset?: string
    inboundType?: string
    inboundId?: number
    targetInboundId?: number
    targetAddress?: string
    targetPort?: number
    certId?: number
    serverId?: number
  }>(),
  {
    modelValue: '{}',
    protocol: 'vless',
    network: 'tcp',
    tlsType: 'reality',
    port: 443,
    tag: '',
    listen: '0.0.0.0',
    remark: '',
    trafficReset: 'never',
    inboundType: 'user',
    inboundId: 0,
    targetInboundId: undefined,
    targetAddress: '',
    targetPort: 0,
    certId: 0,
    serverId: 0,
  },
)

const emit = defineEmits<InboundEditorEmits & {
  (e: 'update:inboundType', value: string): void
  (e: 'update:certId', value: number): void
}>()

// 视图 Tab（默认落在「基础设置」：新建入站的第一件事是填 listen/port/tag/protocol）
const activeTab = ref('settings')

// 基础物理/业务类型
const localInboundType = ref(props.inboundType || 'user')

// 核心三维度：协议层、传输层、安全层
const localProtocol = ref<InboundProtocol>((props.protocol as InboundProtocol) || 'vless')
const localNetwork = ref<InboundNetwork>((props.network as InboundNetwork) || 'tcp')
const localTlsType = ref<InboundSecurity>((props.tlsType as InboundSecurity) || 'reality')

// 基础网络字段
const listenMode = ref<'tcp' | 'uds'>(isUdsListen(props.listen) ? 'uds' : 'tcp')
const localPort = ref(isUdsListen(props.listen) ? 0 : (props.port || 443))
const localTag = ref(props.tag || '')
const localListen = ref(props.listen || '0.0.0.0')
const localRemark = ref(props.remark || '')
const localTrafficReset = ref(props.trafficReset || 'never')
let lastTcpListen = isUdsListen(props.listen) ? '0.0.0.0' : (props.listen || '0.0.0.0')
let lastTcpPort = isUdsListen(props.listen) ? 443 : (props.port || 443)
let lastUdsListen = isUdsListen(props.listen) ? (props.listen || '') : '/dev/shm/xray-xhttp.sock,0666'

const listenModeOptions: SegmentedOption[] = [
  { id: 'tcp', text: 'IP : 端口' },
  { id: 'uds', text: 'Unix Domain Socket' },
]

function onListenModeChange(detail: { selectedId: string | number }) {
  const next = detail?.selectedId === 'uds' ? 'uds' : 'tcp'
  if (next === listenMode.value) return
  if (next === 'uds') {
    if (!isUdsListen(localListen.value)) {
      lastTcpListen = localListen.value || '0.0.0.0'
      lastTcpPort = localPort.value || 443
    }
    listenMode.value = 'uds'
    localListen.value = lastUdsListen || '/dev/shm/xray-xhttp.sock,0666'
    localPort.value = 0
  } else {
    if (isUdsListen(localListen.value)) {
      lastUdsListen = localListen.value
    }
    listenMode.value = 'tcp'
    localListen.value = lastTcpListen || '0.0.0.0'
    localPort.value = lastTcpPort || 443
  }
  syncFormToJson()
}

function validateUdsListenClient(raw: string): string {
  const s = (raw || '').trim()
  if (!s) return '请填写 Unix Domain Socket 监听路径'
  if (/[\s\x00-\x1f\x7f]/.test(s)) return 'Unix Domain Socket 监听路径不能包含空白或控制字符'
  if (s.startsWith('/')) {
    const parts = s.split(',')
    if (parts.length > 2) return 'Unix Domain Socket 路径最多包含一个权限后缀（示例：/dev/shm/xray-xhttp.sock,0666）'
    const sockPath = parts[0]
    if (sockPath === '/' || sockPath.endsWith('/')) return 'Unix Domain Socket 路径必须指向具体的 socket 文件，不能以 / 结尾'
    if (new TextEncoder().encode(sockPath).length > 104) return 'Unix Domain Socket 路径长度不能超过 104 字节'
    if (sockPath.split('/').includes('..')) return 'Unix Domain Socket 路径不能包含相对跳级段 ..'
    if (parts.length === 2) {
      const perm = parts[1]
      if (!/^[0-7]{3,4}$/.test(perm) || parseInt(perm, 8) > 0o777) {
        return 'Unix Domain Socket 权限后缀格式无效（需为 3-4 位八进制数，如 0666 或 0660）'
      }
    }
    return ''
  }
  if (s.startsWith('@')) {
    if (s.length < 2) return '抽象 Unix Domain Socket 名称不能为空（示例：@xray-xhttp）'
    if (new TextEncoder().encode(s).length > 104) return '抽象 Unix Domain Socket 名称长度不能超过 104 字节'
    if (!/^@[A-Za-z0-9._\-/@]+$/.test(s)) return '抽象 Unix Domain Socket 名称仅允许字母、数字及 . _ - / @ 字符'
    return ''
  }
  return 'Unix Domain Socket 路径必须以 /（文件路径）或 @（抽象命名空间）开头'
}

// 计费与配额
const localRatio = ref(1)
const localTotalGB = ref(0)
const localExpiryTime = ref<string | null>(null)
// 本周期已用（只读）：随 _panel 传入，口径与后端限额判定一致（up+down 对配额）。
// 编辑期间不刷新——新配额要保存后才会改变判定，这里只作「现在离限额还有多远」的参照。
const localUsedBytes = ref(0)
const localQuotaPercent = computed(() => {
  const quota = localTotalGB.value * 1024 * 1024 * 1024
  if (quota <= 0) return 0
  return Math.min(100, Math.round((localUsedBytes.value / quota) * 100))
})

// 协议层状态对象（使用 ref 保证双向绑定更新）
const vlessForm = ref<VlessConfig>({
  flow: '',
  fallbacks: [],
  decryption: '',
})

const tunnelForm = ref<TunnelConfig>({
  // 草稿 = 引用入站但未选目标（target_mode 不入库，打开时按目标字段反推）。
  target_mode: props.targetInboundId ? 'inbound' : (props.targetAddress || props.targetPort ? 'manual' : 'inbound'),
  target_inbound_id: props.targetInboundId,
  target_address: props.targetAddress || '',
  target_port: props.targetPort || 0,
  network: 'tcp,udp',
  proxy_protocol: true,
})

const defaultQuicParams = (): QuicParamsFields => ({
  bw_up: '',
  bw_down: '',
  congestion: '',
  bbr_profile: '',
  max_idle_timeout: undefined,
  max_incoming_streams: undefined,
  init_stream_receive_window: undefined,
  max_stream_receive_window: undefined,
  init_connection_receive_window: undefined,
  max_connection_receive_window: undefined,
  disable_path_mtu_discovery: false,
  disable_gso: false,
  disable_stateless_reset: false,
  brutal_disable_loss_compensation: false,
})

const hysteriaForm = ref<HysteriaConfig>({
  udp_idle_timeout: undefined,
  obfs_type: 'none',
  obfs_password: '',
  obfs_min_packet: 512,
  obfs_max_packet: 1200,
  ...defaultQuicParams(),
  port_hop_enabled: false,
  port_hop_mode: 'intervalRemote',
  port_hop_ports: '',
  port_hop_interval: '',
  masquerade: {
    type: '404',
    dir: '',
    url: '',
    rewriteHost: false,
    xForwarded: false,
    insecure: false,
    content: '',
    statusCode: undefined,
  },
})

// XHTTP HTTP/3 模式下的 finalmask.quicParams（与 Hysteria 2 共用同一组 QUIC 字段）
const xhttpQuicForm = ref<QuicParamsFields>(defaultQuicParams())
const xhttpFinalMaskExtra = ref<Record<string, any> | undefined>(undefined)

// 传输层状态对象
const tcpForm = ref<TcpConfig>({
  header_type: 'none',
  request_host: '',
  request_path: '',
  acceptProxyProtocol: false,
})

const xhttpForm = ref<XhttpConfig>({
  mode: 'auto',
  path: '/xhttp-stream',
  host: '',
  xPaddingBytes: '',
  sessionIDPlacement: '',
  sessionIDKey: '',
  sessionIDLength: '',
  sessionIDTable: '',
  paddingObfsMode: false,
  paddingKey: '',
  paddingHeader: '',
  paddingPlacement: '',
  paddingMethod: '',
  noSSEHeader: false,
  scMaxBufferedPosts: undefined,
  scStreamUpServerSecs: '',
  serverMaxHeaderBytes: undefined,
  headers: [],
  noGRPCHeader: false,
  scMaxEachPostBytes: '',
  scMinPostsIntervalMs: '',
  uplinkHTTPMethod: '',
  seqPlacement: '',
  seqKey: '',
  uplinkDataPlacement: '',
  uplinkDataKey: '',
  uplinkChunkSize: '',
  xmuxEnabled: false,
  xmuxMaxConnections: '3',
  xmuxMaxConcurrency: '',
  xmuxMaxRequestTimes: '600-900',
  xmuxMaxReusableSecs: '1800-3000',
  xmuxCMaxReuseTimes: '',
  xmuxHKeepAlivePeriod: '',
})

// 安全层状态对象
const realityForm = ref<RealityConfig>({
  dest: 'www.cloudflare.com:443',
  server_name: 'www.cloudflare.com',
  short_id: '',
  private_key: '',
  public_key: '',
  min_client_ver: '',
  max_client_ver: '',
  max_time_diff: 0,
})
const realityFingerprint = ref('chrome')

const tlsForm = ref<TlsConfig>({
  cert_id: props.certId || 0,
  server_name: '',
  alpn: 'h2,http/1.1',
  // 不再预填路径：未绑定托管证书时会写出节点上不存在的文件，导致 xray 加载失败。
  cert_file: '',
  key_file: '',
  cipher_suites: '',
  min_version: '1.2',
  max_version: '1.3',
  reject_unknown_sni: false,
  client_pin: undefined,
  pinned_peer_cert_sha256: '',
  legacy_verify_certs: [],
  legacy_inline_certs: [],
})

// 底层 Socket 优化状态
const sockoptForm = ref<SockoptConfig>({
  enabled: false,
  tcp_fast_open: false,
  tcp_fast_open_qlen: undefined,
  tcp_congestion: '',
  tcp_mptcp: false,
  tcp_keep_alive_idle: undefined,
  tcp_keep_alive_interval: undefined,
  tcp_user_timeout: undefined,
  mark: undefined,
  tproxy: 'off',
  v6only: false,
  extra: {},
})

// 嗅探状态
const sniffingForm = reactive({
  enabled: false,
  destOverride: ['http', 'tls', 'quic'],
  metadataOnly: false,
  routeOnly: false,
})
// sniffing 下表单未覆盖的键（如 domainsExcluded），保存时原样回写。
const sniffingExtra = ref<Record<string, any>>({})

// 表单未覆盖的 streamSettings 顶层键（如 VLESS finalmask、externalProxy 等）。
// 编辑保存时原样回写，避免手改配置被静默丢弃。
const streamExtra = ref<Record<string, any>>({})

// 入站 JSON 顶层未建模的键（如 allocate）。手写进「原始 JSON」后，
// 表单改动触发的重投影不能把它们丢掉。
const topExtra = ref<Record<string, any>>({})

// settings 里未建模的协议键（clients 由后端注入，不参与保留）。
const settingsExtra = ref<Record<string, any>>({})

// JSON 编辑状态
const rawJsonText = ref('')
const jsonError = ref('')
const isInternalUpdating = ref(false)
// 「原始 JSON」是用户正在编辑的真源：解析完由父组件接收的提示，不能让随后的
// 深监听把整份文档按表单重投影（否则粘贴进来的未建模键会当场消失）。
let skipSyncAfterRawInput = false

// -----------------------------------------------------------------------------
// 能力矩阵联动规则 (Capability Matrix)
// -----------------------------------------------------------------------------
const allowedNetworks = computed<InboundNetwork[]>(() => {
  if (localProtocol.value === 'hysteria') return ['hysteria']
  if (localProtocol.value === 'tunnel') return ['tcp']
  return ['tcp', 'xhttp']
})

const allowedSecurities = computed<InboundSecurity[]>(() => {
  if (localProtocol.value === 'hysteria') return ['tls']
  if (localProtocol.value === 'tunnel') return ['none']
  return ['none', 'tls', 'reality']
})

// Tab 顺序严格对应入站 JSON 的结构：
// 顶层字段 + 面板计费字段（基础设置）→ settings 里各协议独有的键（协议专属字段）
// → streamSettings(传输 + finalmask + sockopt) → streamSettings(security)
// → sniffing → 原始 JSON。订阅对外地址与客户端 TLS 统一在「接入点」中配置。
const TAB_LABELS: Record<string, string> = {
  settings: '基础设置',
  protocol: '协议专属字段',
  transport: '传输设置',
  security: '安全',
  sniffing: '嗅探',
  advanced: '原始 JSON',
}

// 直通无安全层、Hysteria 2 的 settings 无管理员可配字段（hysteriaSettings 本就在 streamSettings 下），
// 两者均隐藏「协议专属字段」Tab，相关配置统一归入「传输设置」。
const visibleTabIds = computed<string[]>(() => {
  if (localProtocol.value === 'tunnel') {
    return ['settings', 'transport', 'sniffing', 'advanced']
  }
  if (localProtocol.value === 'hysteria') {
    return ['settings', 'transport', 'security', 'sniffing', 'advanced']
  }
  return ['settings', 'protocol', 'transport', 'security', 'sniffing', 'advanced']
})

// Xray splithttp/hub.go 仅在 TLS 且 ALPN 精确为单个 "h3" 时监听 QUIC/HTTP3 并消费 finalmask.quicParams。
const isXhttpH3 = computed<boolean>(() => {
  if (localProtocol.value !== 'vless' || localNetwork.value !== 'xhttp' || localTlsType.value !== 'tls') {
    return false
  }
  const alpns = (tlsForm.value.alpn || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)
  return alpns.length === 1 && alpns[0] === 'h3'
})

const editorRootRef = ref<HTMLElement | null>(null)
const submitted = ref(false)
const touchedFields = reactive(new Set<string>())

function touchField(field: string) {
  touchedFields.add(field)
}

function isIssueVisible(issue: FieldIssue): boolean {
  if (issue.severity === 'warning') return true
  if (issue.kind === 'format') return true
  return submitted.value || touchedFields.has(issue.field)
}

const visibleTabs = computed<TabItem[]>(() => {
  const counts = new Map<string, number>()
  for (const issue of visibleErrorIssues.value) {
    counts.set(issue.tab, (counts.get(issue.tab) || 0) + 1)
  }
  return visibleTabIds.value.map((id) => {
    const count = counts.get(id) || 0
    return {
      id,
      // 保存门禁的报错要能定位到具体页签，CsTabs 只支持 disabled，这里用数量角标标记。
      label: count > 0 ? `${TAB_LABELS[id]} (${count})` : TAB_LABELS[id],
    }
  })
})

// 统一字段级校验：区分硬错误（红框，拦截保存）与软警告（黄框，允许保存）。
// 填错数值/格式（format）实时显示；必填漏填（required）在字段失焦或点击保存后显示。
const allValidationIssues = computed<FieldIssue[]>(() => {
  const issues: FieldIssue[] = []
  const addError = (field: string, tab: InboundTabId, message: string, kind: 'required' | 'format' = 'format') => {
    if (message) issues.push({ field, tab, severity: 'error', kind, message })
  }
  const addWarning = (field: string, tab: InboundTabId, message: string) => {
    if (message) issues.push({ field, tab, severity: 'warning', kind: 'format', message })
  }

  // ---- 基础设置（settings） ----
  if (!localTag.value.trim()) {
    addError('tag', 'settings', '请填写唯一标识 (tag)', 'required')
  }

  if (listenMode.value === 'uds') {
    if (localProtocol.value !== 'vless') {
      addError('listen', 'settings', 'Unix Domain Socket 监听仅支持 VLESS 入站', 'format')
    } else {
      const udsErr = validateUdsListenClient(localListen.value)
      if (udsErr) {
        addError('listen', 'settings', udsErr, localListen.value.trim() ? 'format' : 'required')
      }
      if (localTlsType.value === 'tls') {
        const alpns = (tlsForm.value.alpn || '')
          .split(',')
          .map((s) => s.trim().toLowerCase())
          .filter(Boolean)
        if (alpns.length > 0 && alpns.every((a) => a === 'h3')) {
          addError(
            'tls.alpn',
            'security',
            'Unix Domain Socket 不支持服务端仅设 h3（QUIC）；请改用明文由前置反代终结 TLS',
            'format',
          )
        }
      }
    }
  } else {
    const portVal = Number(localPort.value)
    if (localPort.value === null || localPort.value === undefined || !portVal) {
      addError('port', 'settings', '请填写监听端口', 'required')
    } else if (!Number.isInteger(portVal) || portVal < 1 || portVal > 65535) {
      addError('port', 'settings', '端口需为 1–65535 之间的整数', 'format')
    }
  }

  if (localRatio.value !== null && localRatio.value !== undefined) {
    if (localRatio.value < 0) {
      addError('traffic_rate', 'settings', '流量倍率不能为负数', 'format')
    } else if (localRatio.value === 0) {
      addWarning('traffic_rate', 'settings', '流量倍率为 0 表示不计费，请确认是否符合预期')
    }
  }

  if (localTotalGB.value !== null && localTotalGB.value !== undefined && localTotalGB.value < 0) {
    addError('traffic_quota', 'settings', '流量配额不能为负数', 'format')
  }

  if (localExpiryTime.value) {
    const expMs = Date.parse(localExpiryTime.value)
    if (!Number.isNaN(expMs) && expMs < Date.now()) {
      addWarning('expires_at', 'settings', '到期时间早于当前时间，保存后入站将处于已到期状态')
    }
  }

  // ---- 安全设置（security） ----
  if (localTlsType.value === 'reality') {
    if (!realityForm.value.dest.trim()) {
      addError('reality.dest', 'security', 'REALITY 必须填写借壳目标 (dest)', 'required')
    }
    if (!realityForm.value.server_name.trim()) {
      addError('reality.server_name', 'security', 'REALITY 必须填写伪装 SNI (serverNames)', 'required')
    }
    if (!realityForm.value.private_key.trim()) {
      addError('reality.private_key', 'security', 'REALITY 必须填写服务端私钥 (privateKey)', 'required')
    }
    if (!realityForm.value.short_id.trim()) {
      addWarning('reality.short_id', 'security', '未填写 Short ID，建议点击右侧按钮随机生成以增强抗探测能力')
    }
  }
  if (localTlsType.value === 'tls' && !tlsForm.value.cert_id) {
    const hasCertFile = Boolean(tlsForm.value.cert_file.trim())
    const hasKeyFile = Boolean(tlsForm.value.key_file.trim())
    const inlineCerts = (tlsForm.value.legacy_inline_certs || []).length > 0
    if (!inlineCerts && !(hasCertFile && hasKeyFile)) {
      if (hasCertFile && !hasKeyFile) {
        addError('tls.key_file', 'security', '已填写证书路径，请同时填写成对的私钥文件路径', 'required')
      } else if (!hasCertFile && hasKeyFile) {
        addError('tls.cert_file', 'security', '已填写私钥路径，请同时填写成对的证书文件路径', 'required')
      } else {
        // Hysteria 2 强制 TLS，没有明文回退；vless+xhttp+none 的反代卸载场景不会走到这里。
        addError('tls.cert_id', 'security', 'TLS 入站必须绑定托管证书，或填写成对的证书/私钥文件路径', 'required')
      }
    }
  }

  // ---- 传输设置（transport） ----
  if (localProtocol.value === 'hysteria') {
    issues.push(...validateHysteriaSettings(hysteriaForm.value))
    issues.push(...validateHysteriaFinalMask(hysteriaForm.value))
  } else if (localProtocol.value === 'vless' && localNetwork.value === 'xhttp') {
    issues.push(...validateXhttp(xhttpForm.value))
    if (isXhttpH3.value) {
      issues.push(...validateQuicParams(xhttpQuicForm.value, 'xhttp-h3'))
    }
  }

  if (localProtocol.value === 'tunnel') {
    const target = tunnelForm.value
    // 引用入站允许留空（草稿），画布连线后自动补全；自定义目标必须填完整。
    if (target.target_mode === 'manual') {
      if (!target.target_address?.trim()) {
        addError('tunnel.target_address', 'transport', '请填写转发目标地址', 'required')
      }
      if (!target.target_port) {
        addError('tunnel.target_port', 'transport', '请填写转发目标端口', 'required')
      } else if (!Number.isInteger(target.target_port) || target.target_port < 1 || target.target_port > 65535) {
        addError('tunnel.target_port', 'transport', '转发目标端口需在 1–65535 之间', 'format')
      }
    }
  }

  // ---- 原始 JSON（advanced） ----
  if (jsonError.value) {
    addError('json', 'advanced', `原始 JSON 语法错误：${jsonError.value}`, 'format')
  }

  return issues
})

const allErrorIssues = computed(() => allValidationIssues.value.filter((i) => i.severity === 'error'))
const visibleErrorIssues = computed(() => allErrorIssues.value.filter(isIssueVisible))

function fieldError(field: string): string | undefined {
  return visibleErrorIssues.value.find((i) => i.field === field)?.message
}

function fieldWarning(field: string): string | undefined {
  if (fieldError(field)) return undefined
  return allValidationIssues.value.find((i) => i.severity === 'warning' && i.field === field)?.message
}

provideInboundValidation({
  fieldError,
  fieldWarning,
  touchField,
})

async function focusFirstInvalidInActiveTab() {
  await nextTick()
  const root = editorRootRef.value
  if (!root) return
  const activePane = Array.from(root.querySelectorAll<HTMLElement>('.tab-pane')).find(
    (el) => el.style.display !== 'none',
  )
  const container = activePane || root
  const target = container.querySelector<HTMLElement>(
    '[aria-invalid="true"], .cs-code-editor.is-invalid, .is-invalid',
  )
  if (target) {
    target.scrollIntoView({ behavior: 'smooth', block: 'center' })
    if (typeof target.focus === 'function' && target.tabIndex >= 0) {
      target.focus({ preventScroll: true })
    }
  }
}

async function jumpToIssue(issue: FieldIssue) {
  if (visibleTabIds.value.includes(issue.tab)) {
    activeTab.value = issue.tab
  }
  await focusFirstInvalidInActiveTab()
}

async function validateForSubmit(): Promise<boolean> {
  submitted.value = true
  const firstErr = allErrorIssues.value[0]
  if (!firstErr) return true
  await jumpToIssue(firstErr)
  return false
}

defineExpose({
  validateForSubmit,
})

const protocolOptions = [
  { label: 'VLESS', value: 'vless' },
  { label: 'Hysteria 2', value: 'hysteria' },
  { label: 'Tunnel (端口转发)', value: 'tunnel' },
]

const trafficResetOptions = [
  { label: '不重置 (never)', value: 'never' },
  { label: '每日重置 (daily)', value: 'daily' },
  { label: '每周重置 (weekly)', value: 'weekly' },
  { label: '每月重置 (monthly)', value: 'monthly' },
]

const sniffingTargetOptions: CheckboxGroupOption[] = [
  { value: 'http', label: 'HTTP 域名' },
  { value: 'tls', label: 'TLS SNI' },
  { value: 'quic', label: 'QUIC' },
]

// 传输层与安全层的分段控件选项：只列出当前协议允许的取值。
const networkOptions = computed<SegmentedOption[]>(() =>
  allowedNetworks.value.map((network) => ({
    id: network,
    text: network === 'tcp' ? 'TCP (RAW 推荐)' : 'xhttp (SplitHTTP)',
  }))
)

const securityOptions = computed<SegmentedOption[]>(() =>
  allowedSecurities.value.map((security) => ({
    id: security,
    text:
      security === 'none'
        ? '无加密 (none)'
        : security === 'tls'
          ? '标准 TLS'
          : 'REALITY 伪装',
  }))
)

// XTLS 只在 TCP+TLS/REALITY 下能直接对拷加密后的数据；VLESS Encryption 下只能「穿透
// Encryption」，所以 vlessenc 不参与 vision 门控（后端同样不给 vlessenc 产出 flow）。
const allowVisionFlow = computed(() => {
  return localProtocol.value === 'vless' &&
    localNetwork.value === 'tcp' &&
    (localTlsType.value === 'reality' || localTlsType.value === 'tls')
})

// 只暴露 xray 真正需要的两态：无流控 / xtls-rprx-vision。
// 空 = 无 flow（2026-11-04 起不再按 TCP+REALITY 自动补 vision）；存量本来在跑 vision 的
// 入站已由启动迁移固化为显式值，编辑器里会直接显示 xtls-rprx-vision。
const flowOptions = [
  { label: '无', value: '' },
  { label: 'xtls-rprx-vision', value: 'xtls-rprx-vision' },
]

// xhttp 不支持 Vision：切走时暂存用户的选择并清空，切回 TCP 时原样还原。
let flowStashed: string | null = null

function enforceCapabilityMatrix() {
  if (!allowedNetworks.value.includes(localNetwork.value)) {
    localNetwork.value = allowedNetworks.value[0]
  }
  if (!allowedSecurities.value.includes(localTlsType.value)) {
    localTlsType.value = allowedSecurities.value[0]
  }
  if (localProtocol.value === 'vless') {
    if (localNetwork.value !== 'tcp') {
      if (vlessForm.value.flow !== '') {
        flowStashed = vlessForm.value.flow
        vlessForm.value.flow = ''
      }
    } else if (flowStashed !== null) {
      vlessForm.value.flow = flowStashed
      flowStashed = null
    }
  }
  if (!allowVisionFlow.value && vlessForm.value.flow === 'xtls-rprx-vision') {
    vlessForm.value.flow = ''
  }
  // 保证当前激活的 Tab 必须在可见列表中
  if (!visibleTabs.value.some((t) => t.id === activeTab.value)) {
    activeTab.value = 'settings'
  }
}

// -----------------------------------------------------------------------------
// 协议 / 模式切换响应
// -----------------------------------------------------------------------------

function onProtocolChange(proto: any) {
  const p = String(proto) as InboundProtocol
  if (p === localProtocol.value) return
  // 切协议后旧协议的流层 / settings 附加键不再适用
  // （例如 vless 的 finalmask 不属于 hy2 表单，带过去会被写进节点配置）。
  streamExtra.value = {}
  settingsExtra.value = {}
  localProtocol.value = p
  if (p === 'hysteria') {
    localNetwork.value = 'hysteria'
    localTlsType.value = 'tls'
    if (localInboundType.value === 'tunnel' || localInboundType.value === 'forward') {
      localInboundType.value = 'user'
    }
  } else if (p === 'tunnel') {
    localInboundType.value = 'tunnel'
  } else if (p === 'vless' && (localInboundType.value === 'tunnel' || localInboundType.value === 'forward')) {
    localInboundType.value = 'user'
  }
  if (p !== 'vless' && listenMode.value === 'uds') {
    // 非 VLESS 不支持 UDS：切协议时自动回退为 IP:端口监听
    listenMode.value = 'tcp'
    localListen.value = lastTcpListen || '0.0.0.0'
    localPort.value = lastTcpPort || 443
  }
  enforceCapabilityMatrix()
  syncFormToJson()
}

function onNetworkChange(detail: { selectedId: string | number }) {
  localNetwork.value = String(detail?.selectedId || 'tcp') as InboundNetwork
  enforceCapabilityMatrix()
  syncFormToJson()
}

function generateShortId(): string {
  const bytes = new Uint8Array(8)
  crypto.getRandomValues(bytes)
  return Array.from(bytes)
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
}

function onSecurityChange(detail: { selectedId: string | number }) {
  localTlsType.value = String(detail?.selectedId || 'none') as InboundSecurity
  if (localTlsType.value === 'reality') {
    if (!realityForm.value.private_key) {
      autoGenRealityKey()
    }
    if (!realityForm.value.short_id.trim()) {
      realityForm.value.short_id = generateShortId()
    }
  }
  enforceCapabilityMatrix()
  syncFormToJson()
}

async function autoGenRealityKey() {
  try {
    const { data } = await getXrayKeys()
    if (data.code === 0 && data.data) {
      realityForm.value.private_key = data.data.private_key
      realityForm.value.public_key = data.data.public_key
    }
  } catch {
    /* ignore */
  }
}

// -----------------------------------------------------------------------------
// 序列化与反序列化
// -----------------------------------------------------------------------------
function buildSettingsJSON(): string {
  // 手改 JSON 里表单不认识的协议级键原样回写；clients 由后端按接入点注入，永不保留。
  const extra: Record<string, any> = { ...(settingsExtra.value || {}) }
  delete extra.clients

  if (localProtocol.value === 'tunnel') {
    // 目标由派生 freedom 出站的 redirect 承担（字段声明明确禁止 settings.address/port），
    // 入站 settings 只保留转发网络与 followRedirect。
    return JSON.stringify({
      ...extra,
      network: tunnelForm.value.network || 'tcp,udp',
      followRedirect: false,
    })
  }

  if (localProtocol.value === 'hysteria') {
    return JSON.stringify({
      ...extra,
      version: 2,
    })
  }

  // vless
  const s: Record<string, any> = {
    ...extra,
    decryption: vlessForm.value.decryption && vlessForm.value.decryption !== 'none' ? vlessForm.value.decryption : 'none',
  }
  if (vlessForm.value.fallbacks.length > 0) {
    s.fallbacks = vlessForm.value.fallbacks.map((f) => ({
      name: f.name || undefined,
      alpn: f.alpn || undefined,
      dest: f.dest,
      path: f.path || undefined,
      xver: f.xver || 0,
    }))
  }
  return JSON.stringify(s)
}

function buildTlsSettingsObject(defaultAlpn?: string[]): Record<string, any> {
  const alpnArr = tlsForm.value.alpn
    ? tlsForm.value.alpn.split(',').map((x: string) => x.trim()).filter(Boolean)
    : (defaultAlpn || [])

  const t: Record<string, any> = {
    serverName: tlsForm.value.server_name || undefined,
  }

  const certsList: any[] = []
  if (tlsForm.value.cert_file || tlsForm.value.key_file) {
    certsList.push({
      certificateFile: tlsForm.value.cert_file || undefined,
      keyFile: tlsForm.value.key_file || undefined,
      usage: 'encipherment',
    })
  }
  // 存量 usage=verify 项原样回写（客户端语义，服务端生成时由后端剥离）。
  certsList.push(...(tlsForm.value.legacy_verify_certs || []))
  // 内联 PEM 证书表单不编辑，原样回写（否则保存即丢失）。
  certsList.push(...(tlsForm.value.legacy_inline_certs || []))
  if (certsList.length > 0) {
    t.certificates = certsList
  }

  if (alpnArr.length > 0) t.alpn = alpnArr
  if (tlsForm.value.min_version) t.minVersion = tlsForm.value.min_version
  if (tlsForm.value.max_version) t.maxVersion = tlsForm.value.max_version
  // xray 的 cipherSuites 是「: 分隔的字符串」；提交数组会让整份配置反序列化失败。
  if (tlsForm.value.cipher_suites) {
    const suites = tlsForm.value.cipher_suites.split(',').map((x: string) => x.trim()).filter(Boolean)
    if (suites.length > 0) t.cipherSuites = suites.join(':')
  }
  if (tlsForm.value.reject_unknown_sni) t.rejectUnknownSni = true
  if (typeof tlsForm.value.client_pin === 'boolean') {
    t.clientPin = tlsForm.value.client_pin
  }
  if (!tlsForm.value.cert_id && tlsForm.value.client_pin && tlsForm.value.pinned_peer_cert_sha256.trim()) {
    t.pinnedPeerCertSha256 = tlsForm.value.pinned_peer_cert_sha256.trim()
  }

  return t
}

// sockopt 里有表单入口的键：回显时从 original 里剔除，剩下的进 extra 原样回写。
// acceptProxyProtocol 有意列入「已知」——它统一写在 tcpSettings（xray 运行时对两者取 OR，
// 双开关会出现「关不掉」的假象），保存时由传输层那条路径负责，不在 sockopt 里复活。
const SOCKOPT_FORM_KEYS = new Set([
  'tcpFastOpen',
  'tcpCongestion',
  'tcpcongestion',
  'tcpMptcp',
  'tcpKeepAliveIdle',
  'tcpKeepAliveInterval',
  'tcpUserTimeout',
  'mark',
  'tproxy',
  'v6only',
  'acceptProxyProtocol',
])

function buildSockoptObject(): Record<string, any> | undefined {
  // Hysteria 走 UDP/QUIC：sockopt 没有有效消费方（TCP 项全部无意义），
  // 表单已隐藏，生成侧也不写，避免把上一次 VLESS 的 TCP 调优带进配置。
  if (localProtocol.value === 'hysteria') return undefined
  if (!sockoptForm.value.enabled) return undefined
  // 未知子键先铺底，表单字段覆盖其上——手改过的 tcpMaxSeg / interface 等不再保存即丢。
  const so: Record<string, any> = { ...(sockoptForm.value.extra || {}) }
  if (sockoptForm.value.tcp_fast_open) {
    so.tcpFastOpen = sockoptForm.value.tcp_fast_open_qlen ? Number(sockoptForm.value.tcp_fast_open_qlen) : true
  }
  if (sockoptForm.value.tcp_congestion) {
    so.tcpCongestion = sockoptForm.value.tcp_congestion
  }
  if (sockoptForm.value.tcp_mptcp) {
    so.tcpMptcp = true
  }
  if (sockoptForm.value.tcp_keep_alive_idle !== undefined && sockoptForm.value.tcp_keep_alive_idle !== null) {
    so.tcpKeepAliveIdle = Number(sockoptForm.value.tcp_keep_alive_idle)
  }
  if (sockoptForm.value.tcp_keep_alive_interval !== undefined && sockoptForm.value.tcp_keep_alive_interval !== null) {
    so.tcpKeepAliveInterval = Number(sockoptForm.value.tcp_keep_alive_interval)
  }
  if (sockoptForm.value.tcp_user_timeout !== undefined && sockoptForm.value.tcp_user_timeout !== null) {
    so.tcpUserTimeout = Number(sockoptForm.value.tcp_user_timeout)
  }
  if (sockoptForm.value.mark !== undefined && sockoptForm.value.mark !== null) {
    so.mark = Number(sockoptForm.value.mark)
  }
  if (sockoptForm.value.tproxy && sockoptForm.value.tproxy !== 'off') {
    so.tproxy = sockoptForm.value.tproxy
  }
  if (sockoptForm.value.v6only) {
    so.v6only = true
  }
  return Object.keys(so).length > 0 ? so : undefined
}

// buildHysteriaMasquerade 生成 hysteriaSettings.masquerade。
// 404 是内核默认值，不写以保持配置干净；其余类型原样写入。
function buildHysteriaMasquerade(): Record<string, any> | undefined {
  const m = hysteriaForm.value.masquerade
  if (!m || m.type === '404') return undefined
  const out: Record<string, any> = { ...(m.extra || {}), type: m.type }
  switch (m.type) {
    case 'file':
      out.dir = m.dir.trim()
      break
    case 'proxy':
      out.url = m.url.trim()
      if (m.rewriteHost) out.rewriteHost = true
      if (m.xForwarded) out.xForwarded = true
      if (m.insecure) out.insecure = true
      break
    case 'string':
      out.content = m.content
      if (m.statusCode) out.statusCode = m.statusCode
      break
  }
  return out
}

const QUIC_PARAM_KEYS = [
  'brutalUp', 'brutalDown', 'congestion', 'bbrProfile',
  'maxIdleTimeout', 'maxIncomingStreams',
  'initStreamReceiveWindow', 'maxStreamReceiveWindow',
  'initConnectionReceiveWindow', 'maxConnectionReceiveWindow',
  'disablePathMTUDiscovery', 'disableGSO', 'disableStatelessReset',
  'brutalDisableLossCompensation',
]

function applyQuicParamsToMap(
  base: Record<string, any> | undefined,
  q: QuicParamsFields,
  includeDown: boolean,
): Record<string, any> | undefined {
  const qp: Record<string, any> = { ...(base || {}) }
  const setQpString = (key: string, raw: string) => {
    const v = (raw || '').trim()
    if (v) qp[key] = v
    else delete qp[key]
  }
  const setQpNumber = (key: string, v: number | undefined) => {
    if (typeof v === 'number' && Number.isFinite(v)) qp[key] = v
    else delete qp[key]
  }
  const setQpBool = (key: string, on: boolean) => {
    if (on) qp[key] = true
    else delete qp[key]
  }

  setQpString('brutalUp', q.bw_up)
  if (includeDown) setQpString('brutalDown', q.bw_down)
  else delete qp.brutalDown
  setQpString('congestion', q.congestion)
  setQpString('bbrProfile', q.bbr_profile)
  setQpNumber('maxIdleTimeout', q.max_idle_timeout)
  setQpNumber('maxIncomingStreams', q.max_incoming_streams)
  setQpNumber('initStreamReceiveWindow', q.init_stream_receive_window)
  setQpNumber('maxStreamReceiveWindow', q.max_stream_receive_window)
  setQpNumber('initConnectionReceiveWindow', q.init_connection_receive_window)
  setQpNumber('maxConnectionReceiveWindow', q.max_connection_receive_window)
  setQpBool('disablePathMTUDiscovery', q.disable_path_mtu_discovery)
  setQpBool('disableGSO', q.disable_gso)
  setQpBool('disableStatelessReset', q.disable_stateless_reset)
  setQpBool('brutalDisableLossCompensation', q.brutal_disable_loss_compensation)
  return Object.keys(qp).length > 0 ? qp : undefined
}

function parseQuicParamsFromMap(raw: any): QuicParamsFields {
  const qp = raw && typeof raw === 'object' ? raw : {}
  const rawCongestion = String(qp.congestion ?? '').toLowerCase()
  const congestion = (['bbr', 'reno', 'brutal', 'force-brutal'].includes(rawCongestion)
    ? rawCongestion
    : '') as QuicParamsFields['congestion']
  const rawBbrProfile = String(qp.bbrProfile ?? '').toLowerCase()
  const bbr_profile = (['conservative', 'standard', 'aggressive'].includes(rawBbrProfile)
    ? rawBbrProfile
    : '') as QuicParamsFields['bbr_profile']
  const numOf = (v: any) => (typeof v === 'number' ? v : undefined)
  return {
    bw_up: String(qp.brutalUp ?? ''),
    bw_down: String(qp.brutalDown ?? ''),
    congestion,
    bbr_profile,
    max_idle_timeout: numOf(qp.maxIdleTimeout),
    max_incoming_streams: numOf(qp.maxIncomingStreams),
    init_stream_receive_window: numOf(qp.initStreamReceiveWindow),
    max_stream_receive_window: numOf(qp.maxStreamReceiveWindow),
    init_connection_receive_window: numOf(qp.initConnectionReceiveWindow),
    max_connection_receive_window: numOf(qp.maxConnectionReceiveWindow),
    disable_path_mtu_discovery: qp.disablePathMTUDiscovery === true,
    disable_gso: qp.disableGSO === true,
    disable_stateless_reset: qp.disableStatelessReset === true,
    brutal_disable_loss_compensation: qp.brutalDisableLossCompensation === true,
  }
}

function buildXhttpFinalMask(): Record<string, any> | undefined {
  const fm: Record<string, any> = { ...(xhttpFinalMaskExtra.value || {}) }
  if (isXhttpH3.value) {
    const qp = applyQuicParamsToMap(fm.quicParams as Record<string, any> | undefined, xhttpQuicForm.value, false)
    if (qp) fm.quicParams = qp
    else delete fm.quicParams
  }
  return Object.keys(fm).length > 0 ? fm : undefined
}

// buildHysteriaFinalMask 由表单生成 streamSettings.finalmask。
// udphop 是纯客户端能力（xray 服务端 WrapPacketConnServer 直接报 "udphop: client only"），
// 这里仍写入 DB 作为订阅/机间出站的单源，生成服务端配置时由 sanitize 剥离。
function buildHysteriaFinalMask(): Record<string, any> | undefined {
  const fm: Record<string, any> = { ...(hysteriaForm.value.finalmaskExtra || {}) }
  const udp: any[] = []

  // 保留手改 JSON 里表单不认识的 udp 条目（rand/filter/自定义 mask 等）。
  const extraUdp = fm.udp
  if (Array.isArray(extraUdp)) {
    for (const item of extraUdp) {
      const type = String(item?.type || '').toLowerCase()
      if (type !== 'salamander' && type !== 'udphop') udp.push(item)
    }
  }
  delete fm.udp

  const obfs = hysteriaForm.value.obfs_type
  if (obfs !== 'none' && hysteriaForm.value.obfs_password) {
    const settings: Record<string, any> = { password: hysteriaForm.value.obfs_password }
    if (obfs === 'gecko') {
      // Int32Range 只接受 "min-max" 字符串或整数；对象会被 xray 拒绝加载。
      settings.packetSize = `${hysteriaForm.value.obfs_min_packet}-${hysteriaForm.value.obfs_max_packet}`
    }
    udp.push({ type: 'salamander', settings })
  }

  const ports = hysteriaForm.value.port_hop_ports.trim()
  if (hysteriaForm.value.port_hop_enabled && ports) {
    const hop: Record<string, any> = {
      mode: hysteriaForm.value.port_hop_mode || 'intervalRemote',
      remotePorts: ports,
    }
    const interval = hysteriaForm.value.port_hop_interval.trim()
    if (hysteriaForm.value.port_hop_mode === 'intervalRemote' && interval) hop.interval = interval
    udp.push({ type: 'udphop', settings: hop })
  }

  if (udp.length > 0) fm.udp = udp

  // quicParams 一次性重建：先保留手改 JSON 里的未知键，再覆盖表单认识的字段。
  // 留空/auto 的字段必须显式删除，否则切换回默认值后旧值会残留。
  const qp = applyQuicParamsToMap(fm.quicParams as Record<string, any> | undefined, hysteriaForm.value, true)
  if (qp) fm.quicParams = qp
  else delete fm.quicParams

  return Object.keys(fm).length > 0 ? fm : undefined
}

// XHTTP 的 xmux 里表单没覆盖的子键（未来 xray 新增项），保存时原样带回。
const xhttpXmuxExtra = ref<Record<string, any>>({})
const XHTTP_XMUX_KEYS = [
  'maxConnections',
  'maxConcurrency',
  'cMaxReuseTimes',
  'hMaxRequestTimes',
  'hMaxReusableSecs',
  'hKeepAlivePeriod',
]

// buildXhttpSettings 由表单生成 xhttpSettings。表单没覆盖的键（extra/downloadSettings/h2Params
// 等）从 rawExtra 原样回写，避免编辑保存后静默丢失手改配置。
// 分模式参数按当前模式裁剪：xray 对 GET 上行 / header|cookie 上行数据在非 packet-up 下整份拒绝。
function buildXhttpSettings(): Record<string, any> {
  const x: Record<string, any> = { ...(xhttpForm.value.rawExtra || {}) }
  const f = xhttpForm.value
  x.mode = f.mode || 'auto'
  x.path = f.path || '/'
  if (f.host) x.host = f.host
  else delete x.host

  const setOrDelete = (key: string, val: string | number | boolean | undefined) => {
    if (val === undefined || val === '' || val === false) delete x[key]
    else x[key] = val
  }

  if (f.paddingObfsMode) {
    // 自定义填充规则开启：整组显式写入，避免客户端缺省值与服务端错位断联。
    x.xPaddingObfsMode = true
    x.xPaddingBytes = f.xPaddingBytes.trim() || '100-1000'
    x.xPaddingKey = f.paddingKey.trim() || 'x_padding'
    x.xPaddingHeader = f.paddingHeader.trim() || 'X-Padding'
    x.xPaddingPlacement = f.paddingPlacement || 'queryInHeader'
    x.xPaddingMethod = f.paddingMethod || 'repeat-x'
  } else {
    setOrDelete('xPaddingBytes', f.xPaddingBytes.trim())
    delete x.xPaddingObfsMode
    delete x.xPaddingKey
    delete x.xPaddingHeader
    delete x.xPaddingPlacement
    delete x.xPaddingMethod
  }

  // 会话 ID：仅非 path 时写入 sessionIDKey（留空按位置补默认）；仅填字符表时写入 sessionIDLength。
  setOrDelete('sessionIDPlacement', f.sessionIDPlacement)
  if (f.sessionIDPlacement && f.sessionIDPlacement !== 'path') {
    const sk = f.sessionIDKey.trim() || (f.sessionIDPlacement === 'header' ? 'X-Session' : 'x_session')
    x.sessionIDKey = sk
  } else {
    delete x.sessionIDKey
  }
  const tableTrim = f.sessionIDTable.trim()
  setOrDelete('sessionIDTable', tableTrim)
  if (tableTrim) setOrDelete('sessionIDLength', f.sessionIDLength.trim())
  else delete x.sessionIDLength

  setOrDelete('noSSEHeader', f.noSSEHeader)
  setOrDelete('serverMaxHeaderBytes', f.serverMaxHeaderBytes)

  const headers: Record<string, string> = {}
  for (const h of f.headers || []) {
    const k = h.key.trim()
    if (k) headers[k] = h.value
  }
  if (Object.keys(headers).length > 0) x.headers = headers
  else delete x.headers

  // packet-up 专属（auto 也写：服务端 auto 全收，客户端按自己的模式忽略）
  const packetUp = f.mode === 'packet-up' || f.mode === 'auto'
  if (packetUp) {
    setOrDelete('scMaxEachPostBytes', f.scMaxEachPostBytes.trim())
    setOrDelete('scMinPostsIntervalMs', f.scMinPostsIntervalMs.trim())
    setOrDelete('scMaxBufferedPosts', f.scMaxBufferedPosts)
    setOrDelete('uplinkHTTPMethod', f.uplinkHTTPMethod)
    setOrDelete('seqPlacement', f.seqPlacement)
    if (f.seqPlacement && f.seqPlacement !== 'path') {
      x.seqKey = f.seqKey.trim() || (f.seqPlacement === 'header' ? 'X-Seq' : 'x_seq')
    } else {
      delete x.seqKey
    }
    setOrDelete('uplinkDataPlacement', f.uplinkDataPlacement)
    setOrDelete('uplinkDataKey', f.uplinkDataKey.trim())
    setOrDelete('uplinkChunkSize', f.uplinkChunkSize.trim())
  } else {
    for (const k of [
      'scMaxEachPostBytes',
      'scMinPostsIntervalMs',
      'scMaxBufferedPosts',
      'uplinkHTTPMethod',
      'seqPlacement',
      'seqKey',
      'uplinkDataPlacement',
      'uplinkDataKey',
      'uplinkChunkSize',
    ]) {
      delete x[k]
    }
  }

  // stream-up / stream-one 专属
  const streamUp = f.mode === 'stream-up' || f.mode === 'stream-one' || f.mode === 'auto'
  if (streamUp) {
    setOrDelete('noGRPCHeader', f.noGRPCHeader)
    setOrDelete('scStreamUpServerSecs', f.scStreamUpServerSecs.trim())
  } else {
    delete x.noGRPCHeader
    delete x.scStreamUpServerSecs
  }

  if (f.xmuxEnabled) {
    const xmux: Record<string, any> = { ...xhttpXmuxExtra.value }
    const put = (key: string, raw: string) => {
      const v = raw.trim()
      if (v) xmux[key] = v
    }
    put('maxConnections', f.xmuxMaxConnections)
    put('maxConcurrency', f.xmuxMaxConcurrency)
    put('cMaxReuseTimes', f.xmuxCMaxReuseTimes)
    put('hMaxRequestTimes', f.xmuxMaxRequestTimes)
    put('hMaxReusableSecs', f.xmuxMaxReusableSecs)
    // hKeepAlivePeriod 是 int64：写成字符串或 null 都会让 xray 反序列化失败。
    const ka = f.xmuxHKeepAlivePeriod.trim()
    const kaNum = Number(ka)
    if (ka && Number.isInteger(kaNum)) xmux.hKeepAlivePeriod = kaNum
    else delete xmux.hKeepAlivePeriod
    // 空对象等价于缺省（xray 会套默认组），但存成 {} 会让再次打开时开关显示为关闭。
    // 统一按“未启用”落库，保持 UI 状态与配置语义一致。
    if (Object.keys(xmux).length > 0) x.xmux = xmux
    else delete x.xmux
  } else {
    delete x.xmux
  }
  return x
}

function buildStreamSettingsJSON(): string {
  if (localProtocol.value === 'tunnel') {
    const s: Record<string, any> = {
      ...(streamExtra.value || {}),
      security: 'none',
      // 面板私有键（xray 不识别）：直通派生 freedom 出站是否向目标发送 PPv2，
      // 由后端 TunnelSendProxyProtocol 消费；接收侧见 tcpSettings.acceptProxyProtocol。
      proxy_protocol: tunnelForm.value.proxy_protocol !== false,
    }
    if (tcpForm.value.acceptProxyProtocol) {
      s.tcpSettings = { ...(s.tcpSettings as Record<string, any> || {}), acceptProxyProtocol: true }
    }
    const so = buildSockoptObject()
    if (so) s.sockopt = so
    return JSON.stringify(s)
  }

  if (localProtocol.value === 'hysteria') {
    const t = buildTlsSettingsObject(['h3'])
    // Hysteria 2 走 QUIC：服务端 ALPN 必须是 h3（留空内核才补 h3）。
    // 表单里的 ALPN 在 hy2 下被禁用，这里强制覆盖，顺带修复历史上写成 h2,http/1.1 的配置。
    t.alpn = ['h3']
    // QUIC 只跑 TLS 1.3：版本范围与加密套件对握手不生效；
    // maxVersion 写成 1.2 还会直接握手失败，所以生成侧一律不写这两个键。
    delete t.minVersion
    delete t.maxVersion
    delete t.cipherSuites
    const hySettings: Record<string, any> = {
      ...(hysteriaForm.value.hysteriaSettingsExtra || {}),
      version: 2,
    }
    if (typeof hysteriaForm.value.udp_idle_timeout === 'number' && Number.isFinite(hysteriaForm.value.udp_idle_timeout)) {
      hySettings.udpIdleTimeout = hysteriaForm.value.udp_idle_timeout
    } else {
      delete hySettings.udpIdleTimeout
    }
    const masq = buildHysteriaMasquerade()
    if (masq) hySettings.masquerade = masq
    const s: Record<string, any> = {
      ...(streamExtra.value || {}),
      network: 'hysteria',
      security: 'tls',
      tlsSettings: t,
      hysteriaSettings: hySettings,
    }
    const fm = buildHysteriaFinalMask()
    if (fm) s.finalmask = fm
    const so = buildSockoptObject()
    if (so) s.sockopt = so
    return JSON.stringify(s)
  }

  const s: Record<string, any> = {
    ...(streamExtra.value || {}),
    network: localNetwork.value,
    security: localTlsType.value,
  }

  // PROXY Protocol 只在传输层维护一个开关：tcp 入站写 tcpSettings.acceptProxyProtocol
  // （xray 运行时会与 sockopt.acceptProxyProtocol 取 OR，所以不再往 sockopt 重复写）。
  if (localNetwork.value === 'xhttp') {
    s.xhttpSettings = buildXhttpSettings()
    const fm = buildXhttpFinalMask()
    if (fm) s.finalmask = fm
    else delete s.finalmask
  } else if (localNetwork.value === 'tcp') {
    const tcpSettings: Record<string, any> = {}
    if (tcpForm.value.header_type !== 'none') {
      const hdr: Record<string, any> = { type: tcpForm.value.header_type }
      if (tcpForm.value.header_type === 'http') {
        hdr.request = {}
        if (tcpForm.value.request_host) hdr.request.headers = { Host: tcpForm.value.request_host.split(',').map((x: string) => x.trim()) }
        if (tcpForm.value.request_path) hdr.request.path = tcpForm.value.request_path.split(',').map((x: string) => x.trim())
      }
      tcpSettings.header = hdr
    }
    if (tcpForm.value.acceptProxyProtocol) {
      tcpSettings.acceptProxyProtocol = true
    }
    if (Object.keys(tcpSettings).length > 0) {
      s.tcpSettings = tcpSettings
    }
  }

  if (localTlsType.value === 'reality') {
    s.fingerprint = realityFingerprint.value || 'chrome'
    s.realitySettings = {
      show: false,
      dest: realityForm.value.dest,
      serverNames: realityForm.value.server_name ? realityForm.value.server_name.split(',').map((x: string) => x.trim()).filter(Boolean) : [],
      privateKey: realityForm.value.private_key,
      shortIds: realityForm.value.short_id ? realityForm.value.short_id.split(',').map((x: string) => x.trim()).filter(Boolean) : [],
    }
    if (realityForm.value.public_key) s.realitySettings.publicKey = realityForm.value.public_key
    if (realityForm.value.min_client_ver) s.realitySettings.minClientVer = realityForm.value.min_client_ver
    if (realityForm.value.max_client_ver) s.realitySettings.maxClientVer = realityForm.value.max_client_ver
    if (realityForm.value.max_time_diff > 0) s.realitySettings.maxTimeDiff = realityForm.value.max_time_diff
  } else if (localTlsType.value === 'tls') {
    s.tlsSettings = buildTlsSettingsObject()
  }

  const so = buildSockoptObject()
  if (so) s.sockopt = so

  return JSON.stringify(s)
}

function buildSniffingJSON(): string {
  if (!sniffingForm.enabled) return ''
  const known = new Set(['enabled', 'destOverride', 'metadataOnly', 'routeOnly'])
  const out: Record<string, any> = {}
  for (const [k, v] of Object.entries(sniffingExtra.value || {})) {
    if (!known.has(k)) out[k] = v
  }
  out.enabled = true
  out.destOverride = sniffingForm.destOverride
  out.metadataOnly = sniffingForm.metadataOnly
  out.routeOnly = sniffingForm.routeOnly
  return JSON.stringify(out)
}

function syncFormToJson() {
  if (isInternalUpdating.value) return
  isInternalUpdating.value = true

  const settingsJson = buildSettingsJSON()
  const streamJson = buildStreamSettingsJSON()
  const sniffJson = buildSniffingJSON()

  const isUds = listenMode.value === 'uds' && localProtocol.value === 'vless'
  const effectiveListen = isUds ? localListen.value.trim() : (localListen.value || '0.0.0.0')
  const effectivePort = isUds ? 0 : localPort.value

  rawJsonText.value = JSON.stringify({
    ...(topExtra.value || {}),
    tag: localTag.value,
    ...(isUds ? {} : { port: effectivePort }),
    listen: effectiveListen,
    protocol: localProtocol.value,
    settings: JSON.parse(settingsJson),
    streamSettings: JSON.parse(streamJson),
    ...(sniffJson ? { sniffing: JSON.parse(sniffJson) } : {}),
  }, null, 2)
  jsonError.value = ''

  emit('update:modelValue', rawJsonText.value)
  emitChange(settingsJson, streamJson, sniffJson)
  isInternalUpdating.value = false
}

function formValidationError(): string {
  return allErrorIssues.value.map((issue) => issue.message).join('；')
}

function emitChange(settingsJson?: string, streamJson?: string, sniffJson?: string) {
  const isUds = listenMode.value === 'uds' && localProtocol.value === 'vless'
  emit('change', {
    settingsJson: typeof settingsJson === 'string' ? settingsJson : buildSettingsJSON(),
    streamSettings: typeof streamJson === 'string' ? streamJson : buildStreamSettingsJSON(),
    sniffing: typeof sniffJson === 'string' ? sniffJson : buildSniffingJSON(),
    protocol: localProtocol.value,
    port: isUds ? 0 : localPort.value,
    tag: localTag.value,
    listen: isUds ? localListen.value.trim() : (localListen.value || '0.0.0.0'),
    remark: localRemark.value,
    traffic_reset: localTrafficReset.value,
    type: localInboundType.value,
    // Vision 只属于 VLESS；切到 Hysteria/直通后不能把上一次选的值带进库。
    flow: localProtocol.value === 'vless' ? vlessForm.value.flow : '',
    ratio: localRatio.value,
    total_gb: localTotalGB.value,
    expiry_time: localExpiryTime.value,
    targetInboundId: tunnelForm.value.target_inbound_id,
    targetAddress: tunnelForm.value.target_address,
    targetPort: tunnelForm.value.target_port,
    validationError: formValidationError(),
  })
}

// jsonRangeToString 把 xray 的 Int32Range 各种存量形态（数字/字符串/{from,to}）统一成
// 表单使用的 "a-b" 字符串；无法识别时返回空串。
function jsonRangeToString(v: any): string {
  if (typeof v === 'number') return String(v)
  if (typeof v === 'string') return v
  if (v && typeof v === 'object') {
    const from = v.from ?? v.From
    const to = v.to ?? v.To
    if (typeof from === 'number' && typeof to === 'number') {
      return from === to ? String(from) : `${from}-${to}`
    }
  }
  return ''
}

function packetSizeOf(v: any): { min: number; max: number } | null {
  if (v && typeof v === 'object') {
    const min = Number(v.from ?? v.From ?? 0)
    const max = Number(v.to ?? v.To ?? 0)
    if (min > 0 && max > 0) return { min, max }
    return null
  }
  const s = String(v ?? '').trim()
  if (!s) return null
  const parts = s.split('-').map((x) => Number(x.trim()))
  if (!Number.isFinite(parts[0])) return null
  const min = parts[0]
  const max = parts.length > 1 ? parts[1] : parts[0]
  return min > 0 && max > 0 ? { min, max } : null
}

function parseJsonToForm(str: string) {
  if (!str || !str.trim()) return
  try {
    const parsed = JSON.parse(str)
    jsonError.value = ''

    // 平台模型兼容两种形态：
    //   - 新形态（与 xray 一致）：settings / streamSettings / sniffing；
    //   - 旧形态（面板 DB 字段名）：settings_json / stream_settings。
    // 面板业务字段统一从 _panel 读取，兼容旧形态直接平铺在顶层。
    const panel: any = parsed._panel && typeof parsed._panel === 'object' ? parsed._panel : parsed

    let s: any = parsed
    const settingsRaw: any = parsed.settings ?? parsed.settings_json
    if (typeof settingsRaw === 'string') {
      try {
        s = JSON.parse(settingsRaw)
      } catch { /* ignore */ }
    } else if (settingsRaw && typeof settingsRaw === 'object') {
      s = settingsRaw
    }

    let streamObj: Record<string, any> = {}
    const ssRaw: any = parsed.streamSettings ?? parsed.stream_settings
    if (typeof ssRaw === 'string') {
      try {
        streamObj = JSON.parse(ssRaw)
      } catch {
        streamObj = {}
      }
    } else if (ssRaw && typeof ssRaw === 'object') {
      streamObj = ssRaw
    }
    const realitySettings: any = streamObj.realitySettings
    const tlsSettings: any = streamObj.tlsSettings
    const xhttpSettings: any = streamObj.xhttpSettings
    const tcpSettings: any = streamObj.tcpSettings

    if (parsed.protocol && typeof parsed.protocol === 'string') {
      localProtocol.value = parsed.protocol as InboundProtocol
    } else if (props.protocol) {
      localProtocol.value = props.protocol as InboundProtocol
    }
    const panelNetwork = panel.network ?? parsed.network ?? streamObj.network
    if (typeof panelNetwork === 'string' && panelNetwork) {
      localNetwork.value = panelNetwork as InboundNetwork
    }
    const panelTlsType = panel.tls_type ?? parsed.tls_type
    if (typeof panelTlsType === 'string' && panelTlsType) {
      localTlsType.value = panelTlsType as InboundSecurity
    } else if (streamObj.security) {
      localTlsType.value = streamObj.security as InboundSecurity
    }

    // vlessenc 回显判断（迁移至协议层 decryption）
    const decRaw = (s && typeof s === 'object' ? s.decryption : '') as string
    const parsedDec = (typeof decRaw === 'string' && decRaw !== 'none') ? decRaw : ''
    vlessForm.value.decryption = parsedDec
    if ((localTlsType.value as string) === 'vlessenc') {
      localTlsType.value = 'none'
    }

    if (parsed.tag && typeof parsed.tag === 'string') localTag.value = parsed.tag
    if (typeof parsed.listen === 'string') {
      localListen.value = parsed.listen
      if (isUdsListen(parsed.listen)) {
        listenMode.value = 'uds'
        lastUdsListen = parsed.listen
        localPort.value = 0
      } else {
        listenMode.value = 'tcp'
        lastTcpListen = parsed.listen || '0.0.0.0'
        if (typeof parsed.port === 'number' && parsed.port > 0) {
          localPort.value = parsed.port
          lastTcpPort = parsed.port
        }
      }
    } else if (typeof parsed.port === 'number') {
      localPort.value = parsed.port
      if (parsed.port > 0) lastTcpPort = parsed.port
    }
    if (typeof panel.remark === 'string') localRemark.value = panel.remark
    if (typeof panel.traffic_reset === 'string') localTrafficReset.value = panel.traffic_reset

    if (typeof panel.flow === 'string') vlessForm.value.flow = panel.flow
    if (typeof panel.ratio === 'number') localRatio.value = panel.ratio
    if (typeof panel.total_gb === 'number') localTotalGB.value = panel.total_gb
    localUsedBytes.value =
      (typeof panel.up === 'number' ? panel.up : 0) + (typeof panel.down === 'number' ? panel.down : 0)
    if (typeof panel.expiry_time === 'string' && panel.expiry_time) localExpiryTime.value = panel.expiry_time

    if (parsed.protocol === 'hysteria' || localProtocol.value === 'hysteria') {
      localProtocol.value = 'hysteria'
      localInboundType.value = 'user'
    } else if (panel.type === 'tunnel' || parsed.protocol === 'tunnel' || localProtocol.value === 'tunnel') {
      localInboundType.value = 'tunnel'
      localProtocol.value = 'tunnel'
    } else {
      localInboundType.value = 'user'
      localProtocol.value = 'vless'
    }

    // streamSettings 里表单未覆盖的顶层键原样保留：
    // vless/tunnel 的 finalmask、externalProxy 等目前没有表单，但手改后保存不能丢。
    const streamKnown = new Set([
      'network', 'security', 'sockopt', 'tlsSettings', 'realitySettings',
    ])
    if (localProtocol.value === 'vless') {
      for (const k of ['tcpSettings', 'xhttpSettings', 'fingerprint', 'acceptProxyProtocol']) streamKnown.add(k)
      if (localNetwork.value === 'xhttp') streamKnown.add('finalmask')
    } else if (localProtocol.value === 'tunnel') {
      for (const k of ['tcpSettings', 'acceptProxyProtocol', 'proxy_protocol', 'proxyProtocol']) streamKnown.add(k)
    } else {
      for (const k of ['hysteriaSettings', 'finalmask']) streamKnown.add(k)
    }
    const streamExtraObj: Record<string, any> = {}
    for (const [k, v] of Object.entries(streamObj)) {
      if (!streamKnown.has(k)) streamExtraObj[k] = v
    }
    streamExtra.value = streamExtraObj

    // 协议层回显
    if (localProtocol.value === 'hysteria') {
      const hySettings = streamObj.hysteriaSettings
      const fm = streamObj.finalmask && typeof streamObj.finalmask === 'object' ? streamObj.finalmask : null
      const fmExtra: Record<string, any> = {}
      let obfsType: HysteriaConfig['obfs_type'] = 'none'
      let obfsPassword = ''
      let minPacket = 512
      let maxPacket = 1200
      let hopPorts = ''
      let hopInterval = ''
      let hopMode: HysteriaConfig['port_hop_mode'] = 'intervalRemote'
      if (fm) {
        for (const [k, v] of Object.entries(fm)) {
          if (k !== 'udp' && k !== 'quicParams') fmExtra[k] = v
        }
        const udp = Array.isArray(fm.udp) ? fm.udp : []
        const unknownUdp: any[] = []
        for (const item of udp) {
          const type = String(item?.type || '').toLowerCase()
          const settings = (item?.settings && typeof item.settings === 'object') ? item.settings : {}
          if (type === 'salamander') {
            obfsPassword = String(settings.password ?? '')
            const ps = packetSizeOf(settings.packetSize)
            if (ps) {
              obfsType = 'gecko'
              minPacket = ps.min
              maxPacket = ps.max
            } else {
              obfsType = 'salamander'
            }
          } else if (type === 'udphop') {
            const mode = String(settings.mode ?? '').toLowerCase()
            // 只有目标端口跳跃能下发订阅；intervalLocal 只跳源端口，保留在 extra 里不映射。
            if (mode.includes('intervalremote') || mode.includes('perconnremote')) {
              hopPorts = String(settings.remotePorts ?? '')
              hopInterval = jsonRangeToString(settings.interval)
              hopMode = mode.includes('perconnremote') ? 'perConnRemote' : 'intervalRemote'
            } else {
              unknownUdp.push(item)
            }
          } else {
            unknownUdp.push(item)
          }
        }
        if (unknownUdp.length > 0) fmExtra.udp = unknownUdp
        // 表单认识的 quicParams 键单独回显，其余（自定义调参）原样保留。
        const qp = fm.quicParams && typeof fm.quicParams === 'object' ? { ...fm.quicParams } : null
        if (qp) {
          for (const k of QUIC_PARAM_KEYS) {
            delete qp[k]
          }
          if (Object.keys(qp).length > 0) fmExtra.quicParams = qp
        }
      }
      const qpFields = parseQuicParamsFromMap(fm?.quicParams)

      // hysteriaSettings 下表单不认识的键（含旧配置）原样回写，避免保存丢配置。
      const hyExtra: Record<string, any> = {}
      const hyKnown = new Set(['version', 'udpIdleTimeout', 'auth', 'masquerade'])
      if (hySettings && typeof hySettings === 'object') {
        for (const [k, v] of Object.entries(hySettings)) {
          if (!hyKnown.has(k)) hyExtra[k] = v
        }
      }

      // 伪装站点回显
      const mq = hySettings?.masquerade && typeof hySettings.masquerade === 'object'
        ? hySettings.masquerade
        : null
      const mqKnown = new Set(['type', 'dir', 'url', 'rewriteHost', 'xForwarded', 'insecure', 'content', 'statusCode'])
      const mqExtra: Record<string, any> = {}
      if (mq) {
        for (const [k, v] of Object.entries(mq)) {
          if (!mqKnown.has(k)) mqExtra[k] = v
        }
      }
      const mqType = String(mq?.type ?? '404').toLowerCase()
      const masquerade: HysteriaConfig['masquerade'] = {
        type: (mqType === 'file' || mqType === 'proxy' || mqType === 'string' ? mqType : '404'),
        dir: String(mq?.dir ?? ''),
        url: String(mq?.url ?? ''),
        rewriteHost: !!mq?.rewriteHost,
        xForwarded: !!mq?.xForwarded,
        insecure: !!mq?.insecure,
        content: String(mq?.content ?? ''),
        statusCode: typeof mq?.statusCode === 'number' ? mq.statusCode : undefined,
        extra: Object.keys(mqExtra).length > 0 ? mqExtra : undefined,
      }

      hysteriaForm.value = {
        udp_idle_timeout: typeof hySettings?.udpIdleTimeout === 'number' ? hySettings.udpIdleTimeout : undefined,
        obfs_type: obfsType,
        obfs_password: obfsPassword,
        obfs_min_packet: minPacket,
        obfs_max_packet: maxPacket,
        ...qpFields,
        port_hop_enabled: Boolean(hopPorts),
        port_hop_mode: hopMode,
        port_hop_ports: hopPorts,
        port_hop_interval: hopInterval,
        finalmaskExtra: Object.keys(fmExtra).length > 0 ? fmExtra : undefined,
        masquerade,
        hysteriaSettingsExtra: Object.keys(hyExtra).length > 0 ? hyExtra : undefined,
      }
    } else if (localProtocol.value === 'tunnel') {
      const hasTargetPanel = typeof panel.target_inbound_id === 'number' ||
        typeof panel.target_address === 'string' ||
        typeof panel.target_port === 'number'
      const targetInboundId = hasTargetPanel ? panel.target_inbound_id : tunnelForm.value.target_inbound_id
      const targetAddress = hasTargetPanel ? (panel.target_address || '') : tunnelForm.value.target_address
      const targetPort = hasTargetPanel ? (panel.target_port || 0) : tunnelForm.value.target_port
      tunnelForm.value = {
        target_mode: hasTargetPanel
          ? (targetInboundId ? 'inbound' : (s?.address || targetAddress || s?.port || targetPort ? 'manual' : 'inbound'))
          : tunnelForm.value.target_mode,
        target_inbound_id: targetInboundId,
        target_address: s?.address || targetAddress,
        target_port: s?.port || targetPort,
        network: s?.network || 'tcp,udp',
        proxy_protocol: streamObj.proxy_protocol !== false && streamObj.proxyProtocol !== false,
      }
    } else {
      vlessForm.value = {
        flow: typeof panel.flow === 'string' ? panel.flow : vlessForm.value.flow,
        decryption: parsedDec,
        fallbacks: Array.isArray(s?.fallbacks)
          ? s.fallbacks.map((f: any) => ({
              name: f.name || '',
              alpn: f.alpn || '',
              path: f.path || '',
              dest: String(f.dest || '80'),
              xver: f.xver || 0,
            }))
          : [],
      }
    }

    if (localProtocol.value === 'vless' && localNetwork.value === 'xhttp') {
      const fm = streamObj.finalmask && typeof streamObj.finalmask === 'object' ? streamObj.finalmask : null
      const fmExtra: Record<string, any> = {}
      if (fm) {
        for (const [k, v] of Object.entries(fm)) {
          if (k !== 'quicParams') fmExtra[k] = v
        }
        const qp = fm.quicParams && typeof fm.quicParams === 'object' ? { ...fm.quicParams } : null
        if (qp) {
          for (const k of QUIC_PARAM_KEYS) delete qp[k]
          if (Object.keys(qp).length > 0) fmExtra.quicParams = qp
        }
      }
      xhttpQuicForm.value = parseQuicParamsFromMap(fm?.quicParams)
      xhttpFinalMaskExtra.value = Object.keys(fmExtra).length > 0 ? fmExtra : undefined
    } else {
      xhttpQuicForm.value = defaultQuicParams()
      xhttpFinalMaskExtra.value = undefined
    }

    // 传输层回显（xhttpSettings.acceptProxyProtocol 是历史误存字段，xray 不识别，不再回显）
    // sockopt.acceptProxyProtocol 是旧版的第二个入口，仅作为回显来源兼容，保存时统一写 tcpSettings。
    const ap = !!streamObj.acceptProxyProtocol || !!tcpSettings?.acceptProxyProtocol ||
      !!streamObj.sockopt?.acceptProxyProtocol
    if (tcpSettings && typeof tcpSettings === 'object') {
      const req = tcpSettings.header?.request
      tcpForm.value = {
        header_type: tcpSettings.header?.type || 'none',
        request_host: Array.isArray(req?.headers?.Host) ? req.headers.Host.join(',') : '',
        request_path: Array.isArray(req?.path) ? req.path.join(',') : '/',
        acceptProxyProtocol: ap,
      }
    } else {
      tcpForm.value.acceptProxyProtocol = ap
    }
    if (xhttpSettings && typeof xhttpSettings === 'object') {
      const known = new Set([
        'mode', 'path', 'host',
        'xPaddingBytes', 'sessionIDPlacement', 'sessionIDKey', 'sessionIDLength', 'sessionIDTable',
        'xPaddingObfsMode', 'xPaddingKey', 'xPaddingHeader', 'xPaddingPlacement', 'xPaddingMethod',
        'noSSEHeader', 'scMaxBufferedPosts', 'scStreamUpServerSecs', 'serverMaxHeaderBytes', 'xmux',
        'headers', 'noGRPCHeader', 'scMaxEachPostBytes', 'scMinPostsIntervalMs', 'uplinkHTTPMethod',
        'seqPlacement', 'seqKey', 'uplinkDataPlacement', 'uplinkDataKey', 'uplinkChunkSize',
        // 旧键名由 sanitize 提升到新键，不要留在 rawExtra 里重复写回。
        'sessionPlacement', 'sessionKey',
      ])
      const rawExtra: Record<string, any> = {}
      for (const [k, v] of Object.entries(xhttpSettings)) {
        if (!known.has(k)) rawExtra[k] = v
      }
      const xmux = xhttpSettings.xmux && typeof xhttpSettings.xmux === 'object' ? xhttpSettings.xmux : null
      const xmuxEnabled = !!xmux && Object.keys(xmux).length > 0
      // 表单不认识的 xmux 子键（含未来 xray 新增项）原样保留，保存时再合并回去。
      xhttpXmuxExtra.value = {}
      for (const [k, v] of Object.entries(xmux || {})) {
        if (!XHTTP_XMUX_KEYS.includes(k)) xhttpXmuxExtra.value[k] = v
      }
      const formHeaders: Array<{ key: string; value: string }> = []
      if (xhttpSettings.headers && typeof xhttpSettings.headers === 'object') {
        for (const [k, v] of Object.entries(xhttpSettings.headers)) {
          formHeaders.push({ key: k, value: String(v ?? '') })
        }
      }
      const paddingObfsMode = !!xhttpSettings.xPaddingObfsMode
      xhttpForm.value = {
        mode: xhttpSettings.mode || 'auto',
        path: xhttpSettings.path || '/',
        host: xhttpSettings.host || '',
        xPaddingBytes: jsonRangeToString(xhttpSettings.xPaddingBytes) || (paddingObfsMode ? '100-1000' : ''),
        // 旧键名 sessionPlacement / sessionKey（xray-core #6258 前）也要能回显。
        sessionIDPlacement: (xhttpSettings.sessionIDPlacement || xhttpSettings.sessionPlacement || '') as XhttpConfig['sessionIDPlacement'],
        sessionIDKey: xhttpSettings.sessionIDKey || xhttpSettings.sessionKey || '',
        sessionIDLength: jsonRangeToString(xhttpSettings.sessionIDLength),
        sessionIDTable: String(xhttpSettings.sessionIDTable ?? ''),
        paddingObfsMode,
        // 存量配置若只写了 xPaddingObfsMode:true 而缺部分键，打开编辑时自动按 Xray 默认值补齐回显。
        paddingKey: String(xhttpSettings.xPaddingKey ?? '') || (paddingObfsMode ? 'x_padding' : ''),
        paddingHeader: String(xhttpSettings.xPaddingHeader ?? '') || (paddingObfsMode ? 'X-Padding' : ''),
        paddingPlacement: ((xhttpSettings.xPaddingPlacement || '') || (paddingObfsMode ? 'queryInHeader' : '')) as XhttpConfig['paddingPlacement'],
        paddingMethod: ((xhttpSettings.xPaddingMethod || '') || (paddingObfsMode ? 'repeat-x' : '')) as XhttpConfig['paddingMethod'],
        noSSEHeader: !!xhttpSettings.noSSEHeader,
        scMaxBufferedPosts: typeof xhttpSettings.scMaxBufferedPosts === 'number' ? xhttpSettings.scMaxBufferedPosts : undefined,
        scStreamUpServerSecs: jsonRangeToString(xhttpSettings.scStreamUpServerSecs),
        serverMaxHeaderBytes: typeof xhttpSettings.serverMaxHeaderBytes === 'number' ? xhttpSettings.serverMaxHeaderBytes : undefined,
        headers: formHeaders,
        noGRPCHeader: !!xhttpSettings.noGRPCHeader,
        scMaxEachPostBytes: jsonRangeToString(xhttpSettings.scMaxEachPostBytes),
        scMinPostsIntervalMs: jsonRangeToString(xhttpSettings.scMinPostsIntervalMs),
        uplinkHTTPMethod: String(xhttpSettings.uplinkHTTPMethod ?? ''),
        seqPlacement: (xhttpSettings.seqPlacement || '') as XhttpConfig['seqPlacement'],
        seqKey: String(xhttpSettings.seqKey ?? ''),
        uplinkDataPlacement: (xhttpSettings.uplinkDataPlacement || '') as XhttpConfig['uplinkDataPlacement'],
        uplinkDataKey: String(xhttpSettings.uplinkDataKey ?? ''),
        uplinkChunkSize: jsonRangeToString(xhttpSettings.uplinkChunkSize),
        xmuxEnabled,
        // 已存在 xmux 时必须原样回显：缺键就是 0/不限，不能拿内核默认值补齐，
        // 否则部分配置（如只写 maxConcurrency）保存后会多出 maxConnections=3 并触发互斥。
        // 未启用时保留默认种子值，供用户打开开关时直接使用。
        xmuxMaxConnections: xmuxEnabled ? jsonRangeToString(xmux.maxConnections) : '3',
        xmuxMaxConcurrency: xmuxEnabled ? jsonRangeToString(xmux.maxConcurrency) : '',
        xmuxMaxRequestTimes: xmuxEnabled ? jsonRangeToString(xmux.hMaxRequestTimes) : '600-900',
        xmuxMaxReusableSecs: xmuxEnabled ? jsonRangeToString(xmux.hMaxReusableSecs) : '1800-3000',
        xmuxCMaxReuseTimes: xmuxEnabled ? jsonRangeToString(xmux.cMaxReuseTimes) : '',
        xmuxHKeepAlivePeriod: xmuxEnabled && xmux.hKeepAlivePeriod !== undefined ? String(xmux.hKeepAlivePeriod) : '',
        rawExtra: Object.keys(rawExtra).length > 0 ? rawExtra : undefined,
      }
    }

    // 安全层回显
    if (realitySettings && typeof realitySettings === 'object') {
      realityForm.value = {
        dest: realitySettings.dest || '',
        server_name: Array.isArray(realitySettings.serverNames) ? realitySettings.serverNames[0] || '' : realitySettings.serverName || '',
        private_key: realitySettings.privateKey || '',
        public_key: realitySettings.publicKey || '',
        short_id: Array.isArray(realitySettings.shortIds) ? realitySettings.shortIds[0] || '' : realitySettings.shortId || '',
        min_client_ver: realitySettings.minClientVer || '',
        max_client_ver: realitySettings.maxClientVer || '',
        max_time_diff: realitySettings.maxTimeDiff || 0,
      }
      realityFingerprint.value = streamObj.fingerprint || 'chrome'
    }

    if (tlsSettings && typeof tlsSettings === 'object') {
      let certFile = ''
      let keyFile = ''
      const legacyVerifyCerts: any[] = []
      const legacyInlineCerts: any[] = []
      if (Array.isArray(tlsSettings.certificates)) {
        for (const c of tlsSettings.certificates) {
          if (c && typeof c === 'object') {
            if (c.usage === 'verify') {
              // 服务端不消费，仅原样保留，避免存量配置丢字段。
              legacyVerifyCerts.push(c)
            } else if (c.certificateFile || c.keyFile) {
              if (c.certificateFile) certFile = c.certificateFile
              if (c.keyFile) keyFile = c.keyFile
            } else if (Array.isArray(c.certificate) || Array.isArray(c.key)) {
              // 内联 PEM（手写配置）：表单无控件，原样回写。
              legacyInlineCerts.push(c)
            }
          }
        }
      }
      tlsForm.value = {
        cert_id: typeof panel.cert_id === 'number' ? panel.cert_id : tlsForm.value.cert_id,
        server_name: tlsSettings.serverName || '',
        alpn: Array.isArray(tlsSettings.alpn) ? tlsSettings.alpn.join(',') : '',
        cert_file: certFile,
        key_file: keyFile,
        // 兼容历史脏数据：数组（旧前端）与字符串（xray 正确形态）两种存法。
        cipher_suites: Array.isArray(tlsSettings.cipherSuites)
          ? tlsSettings.cipherSuites.join(',')
          : (typeof tlsSettings.cipherSuites === 'string' ? tlsSettings.cipherSuites.split(':').join(',') : ''),
        min_version: tlsSettings.minVersion || '1.2',
        max_version: tlsSettings.maxVersion || '1.3',
        reject_unknown_sni: !!tlsSettings.rejectUnknownSni,
        client_pin: typeof tlsSettings.clientPin === 'boolean' ? tlsSettings.clientPin : undefined,
        pinned_peer_cert_sha256: typeof tlsSettings.pinnedPeerCertSha256 === 'string' ? tlsSettings.pinnedPeerCertSha256 : '',
        legacy_verify_certs: legacyVerifyCerts,
        legacy_inline_certs: legacyInlineCerts,
      }
    }

    // Sockopt 回显
    const sockoptSettings: any = streamObj.sockopt
    if (sockoptSettings && typeof sockoptSettings === 'object') {
      const isTfoNumber = typeof sockoptSettings.tcpFastOpen === 'number'
      const sockoptExtra: Record<string, any> = {}
      for (const [k, v] of Object.entries(sockoptSettings)) {
        if (!SOCKOPT_FORM_KEYS.has(k)) sockoptExtra[k] = v
      }
      sockoptForm.value = {
        enabled: true,
        tcp_fast_open: !!sockoptSettings.tcpFastOpen,
        tcp_fast_open_qlen: isTfoNumber ? sockoptSettings.tcpFastOpen : undefined,
        tcp_congestion: sockoptSettings.tcpCongestion || sockoptSettings.tcpcongestion || '',
        tcp_mptcp: !!sockoptSettings.tcpMptcp,
        tcp_keep_alive_idle: typeof sockoptSettings.tcpKeepAliveIdle === 'number' ? sockoptSettings.tcpKeepAliveIdle : undefined,
        tcp_keep_alive_interval: typeof sockoptSettings.tcpKeepAliveInterval === 'number' ? sockoptSettings.tcpKeepAliveInterval : undefined,
        tcp_user_timeout: typeof sockoptSettings.tcpUserTimeout === 'number' ? sockoptSettings.tcpUserTimeout : undefined,
        mark: typeof sockoptSettings.mark === 'number' ? sockoptSettings.mark : undefined,
        tproxy: sockoptSettings.tproxy || 'off',
        v6only: sockoptSettings.v6only === true,
        extra: sockoptExtra,
      }
    } else {
      sockoptForm.value = {
        enabled: false,
        tcp_fast_open: false,
        tcp_fast_open_qlen: undefined,
        tcp_congestion: '',
        tcp_mptcp: false,
        tcp_keep_alive_idle: undefined,
        tcp_keep_alive_interval: undefined,
        tcp_user_timeout: undefined,
        mark: undefined,
        tproxy: 'off',
        v6only: false,
        extra: {},
      }
    }


    // 嗅探回显
    const sniffRaw: any = parsed.sniffing ?? (s && typeof s === 'object' ? s.sniffing : undefined)
    let sniffObj: any = null
    if (typeof sniffRaw === 'string') {
      try { sniffObj = JSON.parse(sniffRaw) } catch { sniffObj = null }
    } else if (sniffRaw && typeof sniffRaw === 'object') {
      sniffObj = sniffRaw
    }
    if (sniffObj) {
      sniffingForm.enabled = !!sniffObj.enabled
      sniffingForm.destOverride = Array.isArray(sniffObj.destOverride) ? sniffObj.destOverride : ['http', 'tls', 'quic']
      sniffingForm.metadataOnly = !!sniffObj.metadataOnly
      sniffingForm.routeOnly = !!sniffObj.routeOnly
      const sniffKnown = new Set(['enabled', 'destOverride', 'metadataOnly', 'routeOnly'])
      const sniffExtra: Record<string, any> = {}
      for (const [k, v] of Object.entries(sniffObj)) {
        if (!sniffKnown.has(k)) sniffExtra[k] = v
      }
      sniffingExtra.value = sniffExtra
    } else {
      sniffingExtra.value = {}
    }

    // 顶层与 settings 的未建模键原样保留：表单改动触发的重投影不能把它们丢掉。
    const panelKeys = new Set([
      '_panel', 'tag', 'port', 'listen', 'protocol',
      'settings', 'settings_json', 'streamSettings', 'stream_settings', 'sniffing',
      // 旧形态平铺在顶层的面板字段，不参与回写
      // （share_* 与 layer_id 已随后端 schema v7/v10 删列下线）
      'network', 'tls_type', 'remark', 'traffic_reset', 'flow', 'ratio', 'total_gb',
      'expiry_time', 'share_addr_strategy', 'share_addr', 'share_port',
      'share_sni', 'share_allow_insecure', 'layer_id', 'cert_id',
      'type', 'target_inbound_id', 'target_address', 'target_port',
    ])
    const topExtraObj: Record<string, any> = {}
    for (const [k, v] of Object.entries(parsed)) {
      if (!panelKeys.has(k)) topExtraObj[k] = v
    }
    topExtra.value = topExtraObj

    const settingsKnown = localProtocol.value === 'vless'
      ? new Set(['decryption', 'fallbacks'])
      : localProtocol.value === 'hysteria'
        ? new Set(['version'])
        : new Set(['network', 'followRedirect'])
    const settingsExtraObj: Record<string, any> = {}
    let settingsObj: any = null
    if (typeof settingsRaw === 'string') {
      try { settingsObj = JSON.parse(settingsRaw) } catch { settingsObj = null }
    } else if (settingsRaw && typeof settingsRaw === 'object') {
      settingsObj = settingsRaw
    }
    if (settingsObj && typeof settingsObj === 'object') {
      for (const [k, v] of Object.entries(settingsObj)) {
        // clients 由后端按接入点注入，保留它只会把旧快照写回库。
        if (!settingsKnown.has(k) && k !== 'clients') settingsExtraObj[k] = v
      }
    }
    settingsExtra.value = settingsExtraObj

    enforceCapabilityMatrix()
  } catch (e: any) {
    jsonError.value = e?.message || 'JSON 语法错误'
  }
}

function onRawJsonInput(val: string) {
  rawJsonText.value = val
  try {
    JSON.parse(val)
    jsonError.value = ''
    // 深监听在当前微任务末尾的 flush 里跑；复位必须排在 flush 之后，
    // 否则标记会先被清掉、watcher 又把整份文档按表单重投影。
    skipSyncAfterRawInput = true
    isInternalUpdating.value = true
    parseJsonToForm(val)
    isInternalUpdating.value = false
    nextTick(() => { skipSyncAfterRawInput = false })
    emit('update:modelValue', val)
    emitChange()
  } catch (e: any) {
    jsonError.value = e?.message || 'JSON 语法错误'
  }
}

function formatRawJson() {
  try {
    const obj = JSON.parse(rawJsonText.value)
    rawJsonText.value = JSON.stringify(obj, null, 2)
    jsonError.value = ''
    toast.success('已格式化 JSON')
  } catch (e: any) {
    jsonError.value = e?.message || 'JSON 语法错误'
  }
}

// -----------------------------------------------------------------------------
// 深度监听所有表单变动并同步
// -----------------------------------------------------------------------------
watch(
  [
    localProtocol,
    localNetwork,
    localTlsType,
    listenMode,
    localPort,
    localTag,
    localListen,
    localRemark,
    localTrafficReset,
    localInboundType,
    localRatio,
    localTotalGB,
    localExpiryTime,
    vlessForm,
    tunnelForm,
    hysteriaForm,
    tcpForm,
    xhttpForm,
    xhttpQuicForm,
    realityForm,
    realityFingerprint,
    tlsForm,
    sniffingForm,
    sockoptForm,
  ],
  () => {
    if (skipSyncAfterRawInput) {
      skipSyncAfterRawInput = false
      return
    }
    syncFormToJson()
  },
  { deep: true },
)

onMounted(() => {
  if (props.modelValue && props.modelValue !== '{}') {
    parseJsonToForm(props.modelValue)
  }
  // 新建 REALITY 入站时先补一对密钥与默认 Short ID，避免「打开就报错/告警、还要手动点生成」。
  if (localTlsType.value === 'reality') {
    if (!realityForm.value.private_key) {
      autoGenRealityKey()
    }
    if (!props.inboundId && !realityForm.value.short_id.trim()) {
      realityForm.value.short_id = generateShortId()
    }
  }
  syncFormToJson()
})

watch(
  () => props.modelValue,
  (newVal) => {
    if (newVal && newVal !== '{}' && newVal !== rawJsonText.value && !isInternalUpdating.value) {
      parseJsonToForm(newVal)
      syncFormToJson()
    }
  },
)

watch(
  () => props.protocol,
  (proto) => {
    if (proto && proto !== localProtocol.value) {
      onProtocolChange(proto)
    }
  },
)
</script>

<template>
  <div ref="editorRootRef" class="inbound-editor">
    <CsTabs v-model="activeTab" :tabs="visibleTabs" aria-label="入站配置分类">
      <div class="form-body">
        <!-- 保存门禁：仅在存在可见错误（实时格式错，或失焦/保存后暴露的漏填项）时汇总展示，点击可跳转对应页签 -->
        <CsAlert v-if="visibleErrorIssues.length" type="error" class="validation-summary">
          <div class="validation-title">保存前需修正（共 {{ visibleErrorIssues.length }} 项）</div>
          <button
            v-for="(issue, idx) in visibleErrorIssues"
            :key="`${issue.field}-${idx}`"
            type="button"
            class="validation-jump-item"
            @click="jumpToIssue(issue)"
          >
            {{ TAB_LABELS[issue.tab] }}：{{ issue.message }}
          </button>
        </CsAlert>
        <!-- ==================== 1. 基础设置：入站 JSON 顶层四字段 + 面板计费字段 ==================== -->
        <div v-show="activeTab === 'settings'" class="tab-pane">
          <CsContainer header="入站顶层字段">
            <div class="form-grid-2">
              <CsFormItem
                v-if="localProtocol === 'vless'"
                label="监听方式"
                style="grid-column: 1 / -1"
              >
                <CsSegmentedControl
                  :model-value="listenMode"
                  :options="listenModeOptions"
                  label="监听方式"
                  @change="onListenModeChange"
                />
              </CsFormItem>

              <template v-if="localProtocol === 'vless' && listenMode === 'uds'">
                <CsFormItem
                  label="Socket 路径 (listen)"
                  required
                  :error="fieldError('listen')"
                  style="grid-column: 1 / -1"
                  constraint-text="支持文件路径（/ 开头，末尾可加 ,0666 放开权限供非 root 的 Caddy 访问）或 Linux 抽象命名空间（@ 开头，如 @xray-xhttp）；无需填写端口。"
                >
                  <CsInput
                    v-model="localListen"
                    placeholder="/dev/shm/xray-xhttp.sock,0666 或 @xray-xhttp"
                    class="mono"
                    @blur="touchField('listen')"
                  />
                </CsFormItem>
              </template>
              <template v-else>
                <CsFormItem label="监听地址 (listen)" :error="fieldError('listen')">
                  <CsInput v-model="localListen" placeholder="默认 0.0.0.0" class="mono" />
                </CsFormItem>

                <CsFormItem label="端口 (port)" required :error="fieldError('port')">
                  <CsInputNumber
                    v-model="localPort"
                    :min="1"
                    :max="65535"
                    style="width: 100%"
                    class="mono"
                    @blur="touchField('port')"
                  />
                </CsFormItem>
              </template>

              <CsFormItem label="唯一标识 (tag)" required :error="fieldError('tag')">
                <CsInput
                  v-model="localTag"
                  placeholder="入站标识，如 Tokyo-VLESS"
                  @blur="touchField('tag')"
                />
              </CsFormItem>

              <CsFormItem label="协议 (protocol)">
                <CsSelect
                  :model-value="localProtocol"
                  :options="protocolOptions"
                  style="width: 100%"
                  @change="onProtocolChange"
                />
              </CsFormItem>
            </div>
          </CsContainer>

          <CsContainer header="备注与计费策略">
            <div class="form-grid-2">
              <CsFormItem label="备注 (Remark)" style="grid-column: 1 / -1">
                <CsInput v-model="localRemark" placeholder="备注（选填）" />
              </CsFormItem>

              <CsFormItem
                label="流量倍率"
                :error="fieldError('traffic_rate')"
                :warning="fieldWarning('traffic_rate')"
              >
                <CsInputNumber v-model="localRatio" :min="0" :step="0.1" :precision="2" style="width: 100%" class="mono" />
              </CsFormItem>

              <CsFormItem label="流量配额 (GiB)" :error="fieldError('traffic_quota')">
                <CsInputNumber v-model="localTotalGB" :min="0" :step="10" :precision="0" style="width: 100%" class="mono" />
              </CsFormItem>

              <CsFormItem label="流量重置周期">
                <CsSelect v-model="localTrafficReset" :options="trafficResetOptions" style="width: 100%" />
              </CsFormItem>

              <CsFormItem label="到期时间" :warning="fieldWarning('expires_at')">
                <CsDatePicker
                  v-model="localExpiryTime"
                  type="datetime"
                  placeholder="留空永不过期"
                  style="width: 100%"
                  value-format="YYYY-MM-DDTHH:mm:ssZ"
                />
              </CsFormItem>

              <!-- 本周期已用（只读，仅编辑存量入站时出现）：配额跑满或到期时后端 cron
                   会自动停用该入站，这里给出与判定同口径的用量对照 -->
              <CsFormItem v-if="inboundId" label="本周期已用" style="grid-column: 1 / -1">
                <div class="usage-line">
                  <span class="usage-text">
                    <strong>{{ formatBytes(localUsedBytes) }}</strong> /
                    {{ localTotalGB > 0 ? formatBytes(localTotalGB * 1024 * 1024 * 1024) : '不限' }}
                    <span v-if="localTotalGB > 0" class="usage-percent">({{ localQuotaPercent }}%)</span>
                  </span>
                  <CsProgressBar
                    v-if="localTotalGB > 0"
                    :value="localQuotaPercent"
                    :bar-height="5"
                    hide-text
                    :color="localQuotaPercent >= 100 ? 'var(--color-text-status-error-ri38gt)' : undefined"
                    :aria-label="`本周期已用 ${localQuotaPercent}%`"
                  />
                </div>
              </CsFormItem>
            </div>
          </CsContainer>
        </div>

        <!-- ==================== 2. 协议专属字段：settings 里各协议独有的键 ==================== -->
        <div v-show="activeTab === 'protocol'" class="tab-pane">
          <VlessSettings v-if="localProtocol === 'vless'" v-model="vlessForm" />
          <div class="card-note">
            认证用户由绑定的接入点注入（settings.users），本页只维护协议级参数。
          </div>
        </div>

        <!-- ==================== 3. 传输层 Tab：streamSettings 非 security 部分 ==================== -->
        <div v-show="activeTab === 'transport'" class="tab-pane">
          <template v-if="localProtocol !== 'tunnel'">
            <CsContainer v-if="localProtocol === 'vless'" header="传输方式 (streamSettings.network)">
              <template #info>
                <TipIcon content="层级顺序（由内向外）：协议 settings → 传输 network → 安全 security → finalmask → sockopt。" />
              </template>
              <CsFormItem label="传输协议类型">
                <CsSegmentedControl
                  v-model="localNetwork"
                  :options="networkOptions"
                  @change="onNetworkChange"
                />
              </CsFormItem>
            </CsContainer>

            <TcpTransport v-if="localProtocol === 'vless' && localNetwork === 'tcp'" v-model="tcpForm" />
            <XhttpTransport
              v-else-if="localProtocol === 'vless' && localNetwork === 'xhttp'"
              v-model="xhttpForm"
              v-model:quic-params="xhttpQuicForm"
              :is-h3="isXhttpH3"
            />
            <HysteriaFinalMask v-else-if="localProtocol === 'hysteria'" v-model="hysteriaForm" />

            <CsContainer
              v-if="localProtocol === 'vless' && localNetwork === 'tcp'"
              header="流控 (settings.flow)"
            >
              <template #info>
                <TipIcon
                  content="Vision 属于协议 settings，不属于传输层：它让 TCP 在 TLS 解密后零拷贝转发。留空时只有 TCP + REALITY 会由后端自动补 vision；TCP + TLS 需要手动选择。VLESS Encryption 与 XTLS 不搭配（没有可直拷的底层 TLS，只能穿透 Encryption），因此不提供该选项。"
                />
              </template>
              <CsFormItem
                label="流控算法 (Flow)"
                :constraint-text="allowVisionFlow ? '' : '当前安全层不支持 Vision：仅 TCP + TLS / REALITY 可用（VLESS Encryption 下只能穿透 Encryption）。'"
              >
                <CsSelect
                  v-model="vlessForm.flow"
                  :options="flowOptions"
                  :disabled="!allowVisionFlow"
                  style="width: 100%"
                />
              </CsFormItem>
            </CsContainer>
          </template>

          <!-- 直通：目标 / 转发网络 / Proxy Protocol 都属于「这条管道的传输语义」，
               与 sockopt 同页；streamSettings.network 恒为 raw，不再单独展示。 -->
          <TunnelForward
            v-if="localProtocol === 'tunnel'"
            v-model="tunnelForm"
            :current-inbound-id="props.inboundId"
          />

          <!-- Hysteria 走 UDP/QUIC，sockopt 的 TCP 项全部无效、UDP 项也无实际收益，整页隐藏。 -->
          <SockoptSettings v-if="localProtocol !== 'hysteria'" v-model="sockoptForm" />
        </div>

        <!-- ==================== 4. 安全层 Tab：streamSettings.security ==================== -->
        <div v-show="activeTab === 'security'" class="tab-pane">
          <CsContainer header="安全加密协议 (streamSettings.security)">
            <CsFormItem
              label="安全协议类型"
              :constraint-text="
                localProtocol === 'hysteria'
                  ? 'Hysteria 2 强制启用 TLS/QUIC，不支持明文传输。'
                  : localTlsType === 'none'
                    ? '未启用传输层加密 (none)，仅适用于前置反代或受信任局域网。'
                    : ''
              "
            >
              <CsSegmentedControl
                v-model="localTlsType"
                :options="securityOptions"
                @change="onSecurityChange"
              />
            </CsFormItem>
          </CsContainer>

          <TlsSecurity
            v-if="localTlsType === 'tls'"
            v-model="tlsForm"
            :alpn-fixed="localProtocol === 'hysteria' ? 'h3' : ''"
            :quic="localProtocol === 'hysteria'"
            @update:cert-id="(id) => emit('update:certId', id)"
          />
          <RealitySecurity
            v-else-if="localTlsType === 'reality'"
            v-model="realityForm"
            v-model:fingerprint="realityFingerprint"
          />
        </div>

        <!-- ==================== 5. 嗅探 Tab：inbound.sniffing ==================== -->
        <div v-show="activeTab === 'sniffing'" class="tab-pane">
          <CsContainer header="流量嗅探 (sniffing)">
            <template #actions>
              <CsToggle v-model="sniffingForm.enabled" label="启用流量嗅探" />
            </template>
            <div v-if="sniffingForm.enabled" class="form-grid-2">
              <CsFormItem label="嗅探目标协议" style="grid-column: 1 / -1" class="sniff-targets">
                <CsCheckboxGroup
                  v-model="sniffingForm.destOverride"
                  :options="sniffingTargetOptions"
                />
              </CsFormItem>

              <CsFormItem label="仅提取元数据 (metadataOnly)">
                <div class="control-cell">
                  <CsToggle v-model="sniffingForm.metadataOnly" label="仅提取不覆盖连接" />
                </div>
              </CsFormItem>

              <CsFormItem label="仅用于路由 (routeOnly)">
                <div class="control-cell">
                  <CsToggle v-model="sniffingForm.routeOnly" label="仅供出站路由分流决策" />
                </div>
              </CsFormItem>
            </div>
          </CsContainer>
        </div>

        <!-- ==================== 6. 原始 JSON Tab ==================== -->
        <div v-show="activeTab === 'advanced'" class="tab-pane">
          <CsContainer header="入站底层配置 (Config JSON)">
            <template #info>
              <TipIcon
                content="这是面板存储的投影源（服务端与订阅共用）。生成服务端配置时会剥离 fingerprint、realitySettings.publicKey、tlsSettings.allowInsecure、xhttpSettings.xmux / downloadSettings / noGRPCHeader 等客户端字段；订阅侧仍使用它们。直通的 streamSettings.proxy_protocol 是面板私有键（供派生 freedom 出站发送 PPv2），不会写进节点配置。"
              />
            </template>
            <template #actions>
              <div class="json-status">
                <CsBadge v-if="!jsonError" color="green">
                  <CsIcon name="check" /> 语法正确
                </CsBadge>
                <CsBadge v-else color="red">
                  <CsIcon name="status-warning" /> {{ jsonError }}
                </CsBadge>
                <CsButton icon-name="gen-ai" @click="formatRawJson">格式化</CsButton>
              </div>
            </template>
            <div class="json-editor-wrap">
              <CodeEditor
                :model-value="rawJsonText"
                language="json"
                height="480px"
                :invalid="Boolean(jsonError)"
                @update:model-value="onRawJsonInput"
              />
            </div>
          </CsContainer>
        </div>
      </div>
    </CsTabs>
  </div>
</template>

<style scoped lang="scss">
.inbound-editor {
  display: flex;
  flex-direction: column;
}

.form-body {
  display: flex;
  flex-direction: column;
}

.tab-pane {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

/* 等宽数字：只改字形，不缩字号（cs-text-mono 会把字号降到 12px） */
.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}

.validation-summary {
  margin-bottom: 12px;
}

/* 卡片级说明：与字段级 constraint-text 同一字号/颜色，但不带图标也不占色块 */
.card-note {
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-form-secondary-wt0md2, #656871);
}

/* 本周期已用：数值行 + 进度条（与入站卡片、用户卡片同一读法） */
.usage-line {
  display: flex;
  flex-direction: column;
  gap: 6px;
  inline-size: 100%;
}

.usage-text {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
  font-size: var(--font-size-body-s, 12px);
  line-height: 16px;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.usage-percent {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  margin-inline-start: 2px;
}

/* 嗅探目标是三个短选项：横向铺满整行，避免左侧堆成一列、右半边全空 */
.sniff-targets :deep([role='group']) {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 24px;
}

.validation-title {
  font-weight: 600;
  margin-bottom: 4px;
}

.validation-jump-item {
  display: block;
  width: 100%;
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
}

.validation-jump-item:hover {
  text-decoration: underline;
}

.json-status {
  display: flex;
  align-items: center;
  gap: 8px;
}

.json-editor-wrap {
  margin-top: 12px;
}
</style>
