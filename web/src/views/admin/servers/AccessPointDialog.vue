<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import {
  CsAlert,
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDrawer,
  CsExpandableSection,
  CsForm,
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsMultiselect,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
  toast,
  messageBox,
} from '@acdc-awa/cloudscape-vue'
import {
  createAccessPoint,
  updateAccessPoint,
  deleteAccessPoint,
  getServers,
  getInbounds,
  getPermissionGroups,
  getCerts,
  type ServerItem,
  type InboundItem,
  type PermissionGroup,
  type CertItem,
  type UserAccessPoint,
  type AccessPointClientTLS,
} from '@/api/admin'
import type { AccessPointIPVersion, CertVerifyMode } from '@/api/types'
import { errMsg } from '@/api/http'
import TipIcon from '@/components/base/TipIcon.vue'
import { isUdsListen, stripUdsPerm } from '@/components/topology/model'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    accessPoint?: UserAccessPoint | null
    servers?: ServerItem[]
    inbounds?: InboundItem[]
    permissionGroups?: PermissionGroup[]
    fullscreen?: boolean
  }>(),
  {
    accessPoint: null,
    servers: () => [],
    inbounds: () => [],
    permissionGroups: () => [],
    fullscreen: false,
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'saved'): void
  (e: 'deleted'): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const isEditing = computed(() => !!props.accessPoint)

const localServers = ref<ServerItem[]>([])
const localInbounds = ref<InboundItem[]>([])
const localGroups = ref<PermissionGroup[]>([])
const localCerts = ref<CertItem[]>([])

const effectiveServers = computed(() =>
  props.servers && props.servers.length ? props.servers : localServers.value,
)
const effectiveInbounds = computed(() =>
  props.inbounds && props.inbounds.length ? props.inbounds : localInbounds.value,
)
const effectiveGroups = computed(() =>
  props.permissionGroups && props.permissionGroups.length ? props.permissionGroups : localGroups.value,
)

const saving = ref(false)
const targetServerId = ref(0)

const form = reactive({
  name: '',
  enabled: true,
  permission_group_ids: [] as number[],
  remark: '',
  custom_host: '',
  custom_port: 0,
  ip_version: '' as AccessPointIPVersion,
  target_inbound_id: 0,
})

const ipVersionOptions = [
  { label: '默认（不输出，遵循客户端默认）', value: '' },
  { label: 'dual（双栈）', value: 'dual' },
  { label: 'ipv4（仅 IPv4）', value: 'ipv4' },
  { label: 'ipv6（仅 IPv6）', value: 'ipv6' },
  { label: 'ipv4-prefer（优先 IPv4）', value: 'ipv4-prefer' },
  { label: 'ipv6-prefer（优先 IPv6）', value: 'ipv6-prefer' },
]

function detectIPLiteral(host: string): 'ipv4' | 'ipv6' | '' {
  const h = host.trim().replace(/^\[|\]$/g, '')
  if (!h) return ''
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(h)) {
    const ok = h.split('.').every((seg) => {
      const n = Number(seg)
      return n >= 0 && n <= 255
    })
    return ok ? 'ipv4' : ''
  }
  if (h.includes(':') && /^[0-9a-fA-F:.]+$/.test(h)) {
    return 'ipv6'
  }
  return ''
}

const effectiveHostForCheck = computed(() => {
  const custom = form.custom_host.trim()
  if (custom) return custom
  const srv = effectiveServers.value.find((s) => s.id === targetServerId.value)
  return srv?.host?.trim() || ''
})

const ipVersionConstraintText = computed(() => {
  const ver = form.ip_version
  if (!ver) return '仅影响 Clash / mihomo 订阅输出（留空不输出该字段）。'
  const lit = detectIPLiteral(effectiveHostForCheck.value)
  if (lit === 'ipv4' && (ver === 'ipv6' || ver === 'ipv6-prefer')) {
    return `提示：当前生效地址 (${effectiveHostForCheck.value}) 为 IPv4 字面量，与 ${ver} 冲突；该选项仅在域名解析时生效。`
  }
  if (lit === 'ipv6' && (ver === 'ipv4' || ver === 'ipv4-prefer')) {
    return `提示：当前生效地址 (${effectiveHostForCheck.value}) 为 IPv6 字面量，与 ${ver} 冲突；该选项仅在域名解析时生效。`
  }
  if (lit) {
    return `提示：当前生效地址为纯 IP，mihomo 的 ip-version 通常仅在域名解析时生效。`
  }
  return '仅影响 Clash / mihomo 订阅输出；显式选择 dual 也会输出 ip-version: dual。'
})

const tlsForm = reactive({
  override: false,
  sni: '',
  alpnList: [] as string[],
  fingerprint: '',
  cert_verify_mode: '' as CertVerifyMode,
  pinned_peer_cert_sha256: '',
  verify_peer_cert_by_name: '',
  ech_enabled: false,
  ech_config: '',
  ech_query_server_name: '',
})

const alpnOptions = [
  { label: 'h3', value: 'h3', labelTag: 'HTTP/3 QUIC' },
  { label: 'h2', value: 'h2', labelTag: 'HTTP/2' },
  { label: 'h1.1', value: 'http/1.1', labelTag: 'HTTP/1.1' },
]

const fingerprintOptions = [
  { label: '继承入站（默认 chrome）', value: '' },
  { label: 'chrome', value: 'chrome' },
  { label: 'firefox', value: 'firefox' },
  { label: 'safari', value: 'safari' },
  { label: 'ios', value: 'ios' },
  { label: 'android', value: 'android' },
  { label: 'edge', value: 'edge' },
  { label: 'randomized', value: 'randomized' },
]

const isBound = computed(() => form.target_inbound_id > 0)

const availableInbounds = computed(() => {
  if (!targetServerId.value) return []
  return effectiveInbounds.value.filter(
    (i) => i.server_id === targetServerId.value && i.enabled,
  )
})

const selectedInbound = computed(() =>
  isBound.value
    ? effectiveInbounds.value.find((i) => i.id === form.target_inbound_id)
    : undefined,
)

const isTargetUDS = computed(() =>
  isBound.value && isUdsListen(selectedInbound.value?.listen),
)

// 沿 tunnel 防环追踪最终落地入站，决定协议能力裁剪与 Caddyfile 参考片段
const landingInbound = computed<InboundItem | undefined>(() => {
  if (!isBound.value || !selectedInbound.value) return undefined
  let cur: InboundItem | undefined = selectedInbound.value
  const visited = new Set<number>()
  while (cur && (cur.type === 'tunnel' || cur.protocol === 'tunnel')) {
    visited.add(cur.id)
    if (!cur.target_inbound_id) return undefined
    const next = effectiveInbounds.value.find((i) => i.id === cur!.target_inbound_id)
    if (!next || visited.has(next.id)) return undefined
    cur = next
  }
  return cur
})

const landingStreamInfo = computed(() => {
  const inb = landingInbound.value
  if (!inb) {
    return { protocol: '', network: '', security: '', xhttpPath: '', clientPin: undefined as boolean | undefined, manualPin: '' }
  }
  const protocol = (inb.protocol || 'vless').toLowerCase()
  let network = ''
  let security = ''
  let xhttpPath = ''
  let clientPin: boolean | undefined
  let manualPin = ''
  try {
    const ss = JSON.parse(inb.stream_settings || '{}')
    network = String(ss?.network || ss?.method || '').toLowerCase()
    if (network === 'raw') network = 'tcp'
    security = String(ss?.security || '').toLowerCase()
    if (typeof ss?.xhttpSettings?.path === 'string') {
      xhttpPath = ss.xhttpSettings.path.trim()
    }
    if (typeof ss?.tlsSettings?.clientPin === 'boolean') {
      clientPin = ss.tlsSettings.clientPin
    }
    if (typeof ss?.tlsSettings?.pinnedPeerCertSha256 === 'string') {
      manualPin = ss.tlsSettings.pinnedPeerCertSha256.trim()
    }
  } catch {
    /* 容错：非法 JSON 按空处理 */
  }
  if (protocol === 'hysteria') {
    network = 'hysteria'
    security = 'tls'
  }
  return { protocol, network, security, xhttpPath, clientPin, manualPin }
})

const isLandingReality = computed(
  () => landingStreamInfo.value.protocol === 'vless' && landingStreamInfo.value.security === 'reality',
)
const isLandingHysteria = computed(() => landingStreamInfo.value.protocol === 'hysteria')

const landingCert = computed<CertItem | null>(() => {
  const cid = landingInbound.value?.cert_id
  if (!cid) return null
  return localCerts.value.find((c) => c.id === cid) || null
})

const landingHasTLS = computed(() => {
  if (isLandingHysteria.value) return true
  return landingStreamInfo.value.security === 'tls'
})

// 仅当落地入站为明文 VLESS + xhttp 且接入点开启覆写 TLS 时，提供 Caddyfile 反向代理参考
const showCaddySnippet = computed(
  () =>
    isBound.value &&
    tlsForm.override &&
    landingStreamInfo.value.protocol === 'vless' &&
    landingStreamInfo.value.network === 'xhttp' &&
    landingStreamInfo.value.security !== 'tls' &&
    landingStreamInfo.value.security !== 'reality',
)

const landingUdsMissingPerm = computed(() => {
  const listen = (landingInbound.value?.listen || '').trim()
  return listen.startsWith('/') && !listen.includes(',')
})

const caddySnippet = computed(() => {
  if (!showCaddySnippet.value || !landingInbound.value) return ''
  const targetSrv = effectiveServers.value.find((s) => s.id === landingInbound.value!.server_id)
  const domain = form.custom_host.trim() || targetSrv?.host || 'node.example.com'
  const portSuffix = form.custom_port > 0 && form.custom_port !== 443 ? `:${form.custom_port}` : ''
  const rawPath = landingStreamInfo.value.xhttpPath || '/xhttp-stream'
  const matchPath = rawPath.endsWith('*') ? rawPath : `${rawPath}*`

  const listen = (landingInbound.value.listen || '').trim()
  let upstream = ''
  if (isUdsListen(listen)) {
    upstream = `unix/${stripUdsPerm(listen)}`
  } else {
    const host = listen && listen !== '0.0.0.0' && listen !== '::' ? listen : '127.0.0.1'
    upstream = `${host}:${landingInbound.value.port || 10086}`
  }

  return [
    `${domain}${portSuffix} {`,
    `    # Caddy 自动签发证书并原生支持 HTTP/2 与 HTTP/3（客户端设 alpn=h3 即可走 QUIC）`,
    `    reverse_proxy ${matchPath} ${upstream} {`,
    `        transport http {`,
    `            versions h2c 2`,
    `        }`,
    `        flush_interval -1`,
    `    }`,
    `}`,
  ].join('\n')
})

function copyCaddySnippet() {
  if (!caddySnippet.value) return
  navigator.clipboard.writeText(caddySnippet.value)
  toast.success('已复制 Caddyfile 参考片段')
}

const groupOptions = computed(() => effectiveGroups.value.map((g) => ({ label: g.name, value: g.id })))
const serverOptions = computed(() => [
  { label: '未绑定（待连线）', value: 0 },
  ...effectiveServers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id })),
])
const inboundOptions = computed(() => [
  { label: '未绑定（待连线）', value: 0 },
  ...availableInbounds.value.map((i) => ({ label: inboundOptionLabel(i), value: i.id })),
])

function inboundOptionLabel(inb: InboundItem): string {
  if (inb.type === 'tunnel' || inb.type === 'forward' || inb.type === 'channel' || inb.protocol === 'tunnel') {
    return `[Tunnel] ${inb.tag} (:${inb.port})`
  }
  if (inb.protocol === 'hysteria') {
    return `[Hysteria 2] ${inb.tag} (:${inb.port})`
  }
  const proto = (inb.protocol || 'vless').toUpperCase()
  if (isUdsListen(inb.listen)) {
    return `[${proto}] ${inb.tag} (UDS)`
  }
  return `[${proto}] ${inb.tag} (:${inb.port})`
}

const landingResolvedPin = computed(() => {
  if (landingCert.value?.pin_sha256) return landingCert.value.pin_sha256
  return landingStreamInfo.value.manualPin || ''
})

const landingAutoPin = computed(() => {
  if (!landingHasTLS.value) return false
  if (typeof landingStreamInfo.value.clientPin === 'boolean') {
    return landingStreamInfo.value.clientPin
  }
  if (landingCert.value?.pin_sha256) {
    return Boolean(landingCert.value.self_signed || landingCert.value.ca_id)
  }
  return Boolean(landingStreamInfo.value.manualPin)
})

const inheritSummaryText = computed(() => {
  if (!landingHasTLS.value) {
    return '当前继承入站明文配置；如需搭配前置反代 / CDN 终结 TLS，可开启「覆写 TLS 配置」。'
  }
  const cert = landingCert.value
  const pin = landingResolvedPin.value
  const prefix = isLandingHysteria.value ? '当前继承入站 TLS（Hysteria 2 + h3）' : '当前继承入站 TLS 配置'
  if (landingAutoPin.value && pin) {
    const src = cert
      ? cert.self_signed
        ? `面板自签证书 ${cert.domain}`
        : cert.ca_id
          ? `托管 CA 证书 ${cert.domain}`
          : `外部证书 ${cert.domain}`
      : '本地路径证书'
    return `${prefix}，订阅下发${src}指纹 ${pin.slice(0, 12)}...。`
  }
  if (cert) {
    return `${prefix}（${cert.domain}），订阅使用系统 CA 校验。`
  }
  return `${prefix}，订阅使用系统 CA 校验。`
})

const certVerifyModeOptions = computed(() => {
  const canFollowInbound = landingHasTLS.value && Boolean(landingResolvedPin.value)
  return [
    { label: '继承入站（推荐）', value: '' },
    { label: '系统 CA 校验（反代 / CDN / 公信证书）', value: 'system' },
    {
      label: canFollowInbound
        ? '固定入站证书指纹（随入站同步）'
        : '固定入站证书指纹（入站无可用指纹）',
      value: 'inbound_pin',
      disabled: !canFollowInbound,
    },
    { label: '自定义指纹固定 (SHA-256 Pin)', value: 'custom_pin' },
    { label: '跳过证书校验（不推荐）', value: 'insecure' },
  ]
})

const certVerifyConstraintText = computed(() => {
  switch (tlsForm.cert_verify_mode) {
    case '': {
      if (!landingHasTLS.value) {
        return '当前入站非 TLS（前置反代终结 TLS），将使用系统 CA 校验。'
      }
      const pin = landingResolvedPin.value
      if (landingAutoPin.value && pin) {
        return `按入站配置下发指纹 ${pin.slice(0, 12)}...。`
      }
      return '按入站配置走系统 CA 校验。'
    }
    case 'system':
      return '强制走系统 CA 校验，适合套 CDN / Nginx 反代场景。'
    case 'inbound_pin': {
      const pin = landingResolvedPin.value
      if (pin) {
        return `动态下发入站指纹 ${pin.slice(0, 12)}...，换证自动同步。`
      }
      return '当前入站未绑定托管证书且未填写本地指纹。'
    }
    case 'custom_pin':
      return 'Clash 输出为 fingerprint，vless:// 为 pcs，hysteria2:// 为 pinSHA256。'
    case 'insecure':
      return '跳过 TLS 证书校验（skip-cert-verify / allowInsecure），存在中间人风险。'
    default:
      return ''
  }
})

type SelectValue = string | number | (string | number)[] | ''

function onPermissionGroupsChange(values: (string | number)[]) {
  form.permission_group_ids = values.map((v) => Number(v))
}

function onAlpnChange(values: (string | number)[]) {
  tlsForm.alpnList = values.map((v) => String(v))
}

function onTargetServerChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  const id = Number(raw)
  targetServerId.value = Number.isFinite(id) && id > 0 ? id : 0
  form.target_inbound_id = 0
}

function onTargetInboundChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  const id = Number(raw)
  form.target_inbound_id = Number.isFinite(id) && id > 0 ? id : 0
}

function onIPVersionChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  form.ip_version = (typeof raw === 'string' ? raw : '') as AccessPointIPVersion
}

function onFingerprintChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  tlsForm.fingerprint = String(raw ?? '')
}

function onCertVerifyModeChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  tlsForm.cert_verify_mode = (typeof raw === 'string' ? raw : '') as CertVerifyMode
}

function applyCertVerifyPayload(cfg: AccessPointClientTLS) {
  const mode = tlsForm.cert_verify_mode
  if (mode) cfg.cert_verify_mode = mode
  if (mode === 'insecure') {
    cfg.allow_insecure = true
    return
  }
  if (mode === 'custom_pin' && tlsForm.pinned_peer_cert_sha256.trim()) {
    cfg.pinned_peer_cert_sha256 = tlsForm.pinned_peer_cert_sha256.trim()
  }
  if (tlsForm.verify_peer_cert_by_name.trim()) {
    cfg.verify_peer_cert_by_name = tlsForm.verify_peer_cert_by_name.trim()
  }
}

function buildClientTLSPayload(): AccessPointClientTLS | null {
  if (!isBound.value || isLandingReality.value || !tlsForm.override) return null
  if (isLandingHysteria.value) {
    const cfg: AccessPointClientTLS = {}
    if (tlsForm.sni.trim()) cfg.sni = tlsForm.sni.trim()
    applyCertVerifyPayload(cfg)
    return Object.keys(cfg).length > 0 ? cfg : null
  }
  const cfg: AccessPointClientTLS = {}
  // 落地入站为明文时，开启「覆写 TLS 配置」即启用客户端 TLS（去除无意义的 none 模式）
  if (!landingHasTLS.value) {
    cfg.security = 'tls'
  }
  if (tlsForm.sni.trim()) cfg.sni = tlsForm.sni.trim()
  if (tlsForm.alpnList.length > 0) cfg.alpn = [...tlsForm.alpnList]
  if (tlsForm.fingerprint.trim()) cfg.fingerprint = tlsForm.fingerprint.trim()
  applyCertVerifyPayload(cfg)
  if (tlsForm.ech_enabled) {
    cfg.ech_enabled = true
    if (tlsForm.ech_config.trim()) cfg.ech_config = tlsForm.ech_config.trim()
    if (tlsForm.ech_query_server_name.trim()) {
      cfg.ech_query_server_name = tlsForm.ech_query_server_name.trim()
    }
  }
  return Object.keys(cfg).length > 0 ? cfg : null
}

function hasAnyClientTLS(cfg?: AccessPointClientTLS | null): boolean {
  if (!cfg) return false
  return Boolean(
    cfg.security === 'tls' ||
      cfg.sni?.trim() ||
      (cfg.alpn && cfg.alpn.length > 0) ||
      cfg.fingerprint?.trim() ||
      cfg.cert_verify_mode ||
      cfg.allow_insecure ||
      cfg.pinned_peer_cert_sha256?.trim() ||
      cfg.verify_peer_cert_by_name?.trim() ||
      cfg.ech_enabled,
  )
}

function initTlsForm(cfg?: AccessPointClientTLS | null) {
  tlsForm.override = hasAnyClientTLS(cfg)
  tlsForm.sni = cfg?.sni || ''
  tlsForm.alpnList = (cfg?.alpn || []).map((s) => s.trim()).filter(Boolean)
  tlsForm.fingerprint = cfg?.fingerprint || ''
  let mode: CertVerifyMode = (cfg?.cert_verify_mode as CertVerifyMode) || ''
  if (!mode) {
    if (cfg?.pinned_peer_cert_sha256?.trim()) mode = 'custom_pin'
    else if (cfg?.allow_insecure) mode = 'insecure'
  }
  tlsForm.cert_verify_mode = mode
  tlsForm.pinned_peer_cert_sha256 = cfg?.pinned_peer_cert_sha256 || ''
  tlsForm.verify_peer_cert_by_name = cfg?.verify_peer_cert_by_name || ''
  tlsForm.ech_enabled = Boolean(cfg?.ech_enabled)
  tlsForm.ech_config = cfg?.ech_config || ''
  tlsForm.ech_query_server_name = cfg?.ech_query_server_name || ''
}

async function loadAuxDataIfNeeded() {
  const tasks: Promise<any>[] = []
  if (!props.servers?.length && !localServers.value.length) {
    tasks.push(
      getServers().then((res) => {
        if (res.data.code === 0) localServers.value = res.data.data.items
      }),
    )
  }
  if (!props.inbounds?.length && !localInbounds.value.length) {
    tasks.push(
      getInbounds(undefined).then((res) => {
        if (res.data.code === 0) localInbounds.value = res.data.data.items
      }),
    )
  }
  if (!props.permissionGroups?.length && !localGroups.value.length) {
    tasks.push(
      getPermissionGroups().then((res) => {
        if (res.data.code === 0) localGroups.value = res.data.data.items
      }),
    )
  }
  if (!localCerts.value.length) {
    tasks.push(
      getCerts().then((res) => {
        if (res.data.code === 0) localCerts.value = res.data.data.items
      }),
    )
  }
  if (tasks.length) {
    try {
      await Promise.all(tasks)
    } catch {
      /* 辅助信息拉取失败时允许用户继续操作 */
    }
  }
}

function initForm() {
  if (props.accessPoint) {
    const ap = props.accessPoint
    form.name = ap.name
    form.enabled = ap.enabled
    form.permission_group_ids = [...(ap.permission_group_ids || [])]
    form.remark = ap.remark || ''
    form.custom_host = ap.custom_host || ''
    form.custom_port = ap.custom_port || 0
    form.ip_version = (ap.ip_version as AccessPointIPVersion) || ''
    if (ap.target_type === 'inbound' && ap.target_inbound_id) {
      form.target_inbound_id = ap.target_inbound_id
      const inb = effectiveInbounds.value.find((i) => i.id === ap.target_inbound_id)
      targetServerId.value = inb?.server_id || 0
    } else {
      form.target_inbound_id = 0
      targetServerId.value = 0
    }
    initTlsForm(ap.client_tls)
  } else {
    form.name = ''
    form.enabled = true
    form.permission_group_ids = []
    form.remark = ''
    form.custom_host = ''
    form.custom_port = 0
    form.ip_version = ''
    form.target_inbound_id = 0
    targetServerId.value = 0
    initTlsForm(null)
  }
}

watch(
  [() => props.modelValue, () => props.accessPoint],
  async ([val]) => {
    if (val) {
      await loadAuxDataIfNeeded()
      initForm()
    }
  },
  { immediate: true },
)

async function handleSave() {
  const name = form.name.trim()
  if (!name) {
    toast.warning('请输入接入点名称')
    return
  }
  if (isTargetUDS.value && (!form.custom_port || form.custom_port <= 0)) {
    toast.warning('目标入站为 Unix Domain Socket 监听，请填写对外连接端口')
    return
  }
  if (
    isBound.value &&
    !isLandingReality.value &&
    tlsForm.override &&
    tlsForm.cert_verify_mode === 'custom_pin' &&
    !tlsForm.pinned_peer_cert_sha256.trim()
  ) {
    toast.warning('自定义指纹固定模式下请填写证书 SHA-256 指纹')
    return
  }
  saving.value = true
  try {
    const bound = isBound.value
    const payload: Partial<UserAccessPoint> = {
      name,
      enabled: form.enabled,
      permission_group_ids: form.permission_group_ids,
      remark: form.remark,
      custom_host: bound ? form.custom_host.trim() : '',
      custom_port: bound ? form.custom_port || 0 : 0,
      ip_version: bound ? form.ip_version : '',
      client_tls: bound ? buildClientTLSPayload() : null,
      target_type: bound ? 'inbound' : '',
      target_inbound_id: bound ? form.target_inbound_id : undefined,
    }
    const { data } = props.accessPoint
      ? await updateAccessPoint(props.accessPoint.id, payload)
      : await createAccessPoint(payload)
    if (data.code === 0) {
      toast.success(props.accessPoint ? '接入点已更新' : '接入点已创建')
      visible.value = false
      emit('saved')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存接入点失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete() {
  if (!props.accessPoint) return
  try {
    await messageBox.confirm(
      `确认删除接入点「${props.accessPoint.name}」？订阅将立即移除该入口。`,
      '删除接入点',
      { type: 'error', confirmButtonText: '确定删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    const { data } = await deleteAccessPoint(props.accessPoint.id)
    if (data.code === 0) {
      toast.success('接入点已删除')
      visible.value = false
      emit('deleted')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  }
}
</script>

<template>
  <CsDrawer
    v-model:visible="visible"
    :header="isEditing ? `编辑接入点：${accessPoint?.name || form.name}` : '新建接入点'"
    :size="620"
    :mode="fullscreen ? 'overlay' : 'docked'"
  >
    <CsForm label-position="top">
      <CsSpaceBetween size="m">
        <!-- 卡片 1：基本信息 -->
        <CsContainer header="基本信息">
          <CsSpaceBetween size="s">
            <CsColumnLayout :columns="2">
              <CsFormItem required>
                <template #label>
                  接入点名称
                  <TipIcon content="订阅中展示给用户的节点名称。" />
                </template>
                <CsInput v-model="form.name" placeholder="如 香港直连 H3" />
              </CsFormItem>
              <CsFormItem label="启用状态">
                <div class="control-cell">
                  <CsToggle v-model="form.enabled">{{ form.enabled ? '启用' : '禁用' }}</CsToggle>
                </div>
              </CsFormItem>
            </CsColumnLayout>

            <CsFormItem label="开放权限组（显式白名单）">
              <CsMultiselect
                :model-value="form.permission_group_ids"
                :options="groupOptions"
                inline-tokens
                placeholder="选择可见权限组"
                aria-label="开放权限组"
                @update:model-value="onPermissionGroupsChange"
              />
            </CsFormItem>

            <CsFormItem label="备注说明">
              <CsInput v-model="form.remark" placeholder="备注（选填）" />
            </CsFormItem>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 卡片 2：绑定目标与连接地址 -->
        <CsContainer>
          <template #header>
            <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
              <span>{{ isBound ? '绑定目标与连接地址' : '绑定目标' }}</span>
              <TipIcon content="不选择目标入站即为未绑定状态（亦可在拓扑画布上拖拽连线）；绑定后可按需覆写对外连接 Host 与端口。" />
            </CsSpaceBetween>
          </template>

          <CsSpaceBetween size="s">
            <CsColumnLayout :columns="2">
              <CsFormItem label="目标服务器">
                <CsSelect
                  :model-value="targetServerId"
                  :options="serverOptions"
                  placeholder="未绑定（待连线）"
                  aria-label="目标服务器"
                  @change="onTargetServerChange"
                />
              </CsFormItem>
              <CsFormItem label="目标入站">
                <CsSelect
                  :model-value="form.target_inbound_id"
                  :options="inboundOptions"
                  :disabled="!targetServerId"
                  :placeholder="targetServerId ? '未绑定（待连线）' : '请先选择服务器'"
                  aria-label="目标入站"
                  @change="onTargetInboundChange"
                />
              </CsFormItem>
            </CsColumnLayout>

            <CsAlert v-if="isBound && selectedInbound?.type === 'tunnel'" type="warning">
              当前指向 Tunnel 转发入站：连接地址默认取本前置机，客户端安全层将按穿透后的落地入站协议决议。
            </CsAlert>

            <template v-if="isBound">
              <div class="section-divider" />
              <CsColumnLayout :columns="2">
                <CsFormItem label="自定义连接 Host">
                  <CsInput v-model="form.custom_host" placeholder="留空自动继承" class="mono" />
                </CsFormItem>
                <CsFormItem
                  label="自定义连接 Port"
                  :required="isTargetUDS"
                  :constraint-text="isTargetUDS ? 'UDS 入站必须填写反代对外端口（如 443）。' : ''"
                >
                  <CsInputNumber
                    v-model="form.custom_port"
                    :min="0"
                    :max="65535"
                    :placeholder="isTargetUDS ? '必填，如 443' : '0 自动继承'"
                    class="mono"
                  />
                </CsFormItem>
              </CsColumnLayout>
              <CsFormItem
                label="IP 版本（ip-version）"
                :constraint-text="ipVersionConstraintText"
              >
                <CsSelect
                  :model-value="form.ip_version"
                  :options="ipVersionOptions"
                  aria-label="IP 版本"
                  @change="onIPVersionChange"
                />
              </CsFormItem>
            </template>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 卡片 3：客户端安全层（仅已绑定目标入站时显示） -->
        <CsContainer v-if="isBound && isLandingReality" header="客户端安全层">
          <div class="card-note">
            目标落地入站使用 REALITY 安全层，订阅固定继承入站 REALITY 参数（SNI / 公钥 / ShortId / uTLS），无需在此覆写。
          </div>
        </CsContainer>

        <CsContainer v-else-if="isBound">
          <template #header>
            <div class="tls-card-header">
              <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
                <span>{{ isLandingHysteria ? '客户端安全层（Hysteria 2）' : '客户端安全层 (TLS)' }}</span>
                <TipIcon content="关闭时完全继承入站安全层；开启后仅影响用户订阅输出，不改动服务端 Xray 入站配置。" />
              </CsSpaceBetween>
              <CsToggle v-model="tlsForm.override">覆写 TLS 配置</CsToggle>
            </div>
          </template>

          <div v-if="!tlsForm.override" class="card-note">
            {{ inheritSummaryText }}
          </div>

          <!-- Hysteria 2 覆写表单 -->
          <CsSpaceBetween v-else-if="isLandingHysteria" size="s">
            <CsColumnLayout :columns="2">
              <CsFormItem label="SNI (servername)">
                <CsInput v-model="tlsForm.sni" placeholder="留空自动跟随连接域名" class="mono" />
              </CsFormItem>
              <CsFormItem
                label="证书校验方式"
                :constraint-text="certVerifyConstraintText"
              >
                <CsSelect
                  :model-value="tlsForm.cert_verify_mode"
                  :options="certVerifyModeOptions"
                  aria-label="证书校验方式"
                  @change="onCertVerifyModeChange"
                />
              </CsFormItem>
            </CsColumnLayout>

            <CsFormItem
              v-if="tlsForm.cert_verify_mode === 'custom_pin'"
              label="自定义证书指纹 (SHA-256 Pin)"
              required
            >
              <CsInput v-model="tlsForm.pinned_peer_cert_sha256" placeholder="十六进制 SHA-256，如 9f86d081..." class="mono" />
            </CsFormItem>

            <CsFormItem
              v-if="tlsForm.cert_verify_mode !== 'insecure'"
              label="按名验签 (name-cert-verify)"
            >
              <CsInput v-model="tlsForm.verify_peer_cert_by_name" placeholder="选填，覆盖证书主体校验域名" class="mono" />
            </CsFormItem>
          </CsSpaceBetween>

          <!-- VLESS TLS 覆写表单 -->
          <CsSpaceBetween v-else size="s">
            <CsColumnLayout :columns="2">
              <CsFormItem label="SNI (servername)">
                <CsInput v-model="tlsForm.sni" placeholder="留空自动跟随连接域名" class="mono" />
              </CsFormItem>
              <CsFormItem label="uTLS 指纹">
                <CsSelect
                  :model-value="tlsForm.fingerprint"
                  :options="fingerprintOptions"
                  aria-label="uTLS 指纹"
                  @change="onFingerprintChange"
                />
              </CsFormItem>
            </CsColumnLayout>

            <!-- ALPN 多选（按勾选顺序保序） -->
            <CsFormItem
              label="ALPN（按添加顺序优先协商）"
              :constraint-text="landingStreamInfo.network === 'xhttp' ? '单选 h3 走 HTTP/3（QUIC）；留空默认 h2。' : '留空继承入站 ALPN。'"
            >
              <CsMultiselect
                :model-value="tlsForm.alpnList"
                :options="alpnOptions"
                inline-tokens
                inline-token-dismissible
                placeholder="点击选择 ALPN 协议（留空继承入站）"
                aria-label="ALPN"
                @update:model-value="onAlpnChange"
              />
            </CsFormItem>

            <CsFormItem
              label="证书校验方式"
              :constraint-text="certVerifyConstraintText"
            >
              <CsSelect
                :model-value="tlsForm.cert_verify_mode"
                :options="certVerifyModeOptions"
                aria-label="证书校验方式"
                @change="onCertVerifyModeChange"
              />
            </CsFormItem>

            <CsFormItem
              v-if="tlsForm.cert_verify_mode === 'custom_pin'"
              label="自定义证书指纹 (SHA-256 Pin)"
              required
            >
              <CsInput v-model="tlsForm.pinned_peer_cert_sha256" placeholder="十六进制 SHA-256，如 9f86d081..." class="mono" />
            </CsFormItem>

            <div class="section-divider" />

            <CsExpandableSection header="进阶选项（按名验签 / ECH）" variant="default">
              <CsSpaceBetween size="s">
                <CsFormItem
                  v-if="tlsForm.cert_verify_mode !== 'insecure'"
                  label="按名验签 (verifyPeerCertByName)"
                >
                  <CsInput v-model="tlsForm.verify_peer_cert_by_name" placeholder="选填，覆盖证书主体校验域名" class="mono" />
                </CsFormItem>

                <CsFormItem label="启用 ECH">
                  <div class="control-cell">
                    <CsToggle v-model="tlsForm.ech_enabled">Encrypted Client Hello</CsToggle>
                  </div>
                </CsFormItem>

                <template v-if="tlsForm.ech_enabled">
                  <CsFormItem
                    label="ECH Config（选填）"
                    constraint-text="纯 base64 直接下发；Xray 的 domain+dns 形态在 Clash 自动转为 DNS 查询模式。"
                  >
                    <CsInput
                      v-model="tlsForm.ech_config"
                      placeholder="纯 base64 ECHConfigList 或 cloudflare-ech.com+https://1.1.1.1/dns-query"
                      class="mono"
                    />
                  </CsFormItem>

                  <CsFormItem
                    label="ECH 查询域名（Clash DNS 模式选填）"
                    constraint-text="仅非纯 base64 形态下供 Clash 查询 HTTPS 记录；留空自动推导。"
                  >
                    <CsInput
                      v-model="tlsForm.ech_query_server_name"
                      placeholder="留空自动推导，如 cloudflare-ech.com"
                      class="mono"
                    />
                  </CsFormItem>
                </template>
              </CsSpaceBetween>
            </CsExpandableSection>

            <CsExpandableSection v-if="showCaddySnippet" header="Caddyfile 反向代理参考" variant="default">
              <div class="caddy-head">
                <span class="card-note">由 Caddy 终结 TLS（原生支持 H2/H3）并反代至本明文入站。</span>
                <CsButton variant="link" icon-name="copy" @click="copyCaddySnippet">复制片段</CsButton>
              </div>
              <pre class="caddy-code"><code>{{ caddySnippet }}</code></pre>
              <div v-if="landingUdsMissingPerm" class="card-note caddy-perm-note">
                若 Caddy 以非 root 用户运行，建议在入站监听路径末尾追加权限后缀 ,0666（或改用 @抽象名）。
              </div>
            </CsExpandableSection>
          </CsSpaceBetween>
        </CsContainer>
      </CsSpaceBetween>
    </CsForm>

    <template #footer>
      <div class="dialog-foot">
        <div>
          <CsButton
            v-if="isEditing"
            variant="danger-outline"
            icon-name="remove"
            :disabled="saving"
            @click="handleDelete"
          >
            删除接入点
          </CsButton>
        </div>
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton :disabled="saving" @click="visible = false">取消</CsButton>
          <CsButton variant="primary" :loading="saving" @click="handleSave">
            {{ isEditing ? '保存接入点' : '创建接入点' }}
          </CsButton>
        </CsSpaceBetween>
      </div>
    </template>
  </CsDrawer>
</template>

<style scoped lang="scss">
.dialog-foot {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  width: 100%;
}

.tls-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

.section-divider {
  border-top: 1px solid var(--color-border-divider-default-diwd4w);
  margin: 4px 0;
}

.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}

.caddy-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

.caddy-code {
  background: var(--color-background-input-default-1u0v1p);
  color: var(--color-text-body-default-b2us04);
  border: 1px solid var(--color-border-input-default-jtkw9d);
  border-radius: 8px;
  padding: 12px 14px;
  font-family: var(--x-font-mono);
  font-size: 12px;
  line-height: 1.5;
  overflow-x: auto;
  margin: 0;
}

.caddy-perm-note {
  margin-top: 8px;
}
</style>
