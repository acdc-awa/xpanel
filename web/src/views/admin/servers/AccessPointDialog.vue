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
  CsSegmentedControl,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
  toast,
  messageBox,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import {
  createAccessPoint,
  updateAccessPoint,
  deleteAccessPoint,
  getServers,
  getInbounds,
  getPermissionGroups,
  type ServerItem,
  type InboundItem,
  type PermissionGroup,
  type UserAccessPoint,
  type AccessPointClientTLS,
} from '@/api/admin'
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
  target_type: '' as '' | 'inbound',
  target_inbound_id: undefined as number | undefined,
})

const tlsForm = reactive({
  security: '' as '' | 'tls' | 'none',
  sni: '',
  alpnPreset: '' as string,
  alpnCustom: '',
  fingerprint: '',
  allow_insecure: false,
  pinned_peer_cert_sha256: '',
  verify_peer_cert_by_name: '',
  ech_enabled: false,
  ech_config: '',
  ech_query_server_name: '',
})

const ALPN_PRESET_VALUES = new Set(['', 'h3', 'h2', 'http/1.1', 'h2,http/1.1'])
const alpnPresetOptions = [
  { label: '自动 / 继承入站', value: '' },
  { label: 'h3（HTTP/3 QUIC）', value: 'h3' },
  { label: 'h2（HTTP/2）', value: 'h2' },
  { label: 'http/1.1', value: 'http/1.1' },
  { label: 'h2, http/1.1', value: 'h2,http/1.1' },
  { label: '自定义', value: '__custom__' },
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

const securityModeOptions: SegmentedOption[] = [
  { id: '', text: '继承入站' },
  { id: 'tls', text: '启用 TLS' },
  { id: 'none', text: '明文 (none)' },
]

const availableInbounds = computed(() =>
  effectiveInbounds.value.filter(
    (i) => i.server_id === targetServerId.value && i.enabled,
  ),
)

const selectedInbound = computed(() =>
  effectiveInbounds.value.find((i) => i.id === form.target_inbound_id),
)

const isTargetUDS = computed(() =>
  form.target_type === 'inbound' && isUdsListen(selectedInbound.value?.listen),
)

// 沿 tunnel 防环追踪最终落地入站，决定协议能力裁剪与 Caddyfile 参考片段
const landingInbound = computed<InboundItem | undefined>(() => {
  if (form.target_type !== 'inbound' || !selectedInbound.value) return undefined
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
    return { protocol: '', network: '', security: '', xhttpPath: '' }
  }
  const protocol = (inb.protocol || 'vless').toLowerCase()
  let network = ''
  let security = ''
  let xhttpPath = ''
  try {
    const ss = JSON.parse(inb.stream_settings || '{}')
    network = String(ss?.network || ss?.method || '').toLowerCase()
    if (network === 'raw') network = 'tcp'
    security = String(ss?.security || '').toLowerCase()
    if (typeof ss?.xhttpSettings?.path === 'string') {
      xhttpPath = ss.xhttpSettings.path.trim()
    }
  } catch {
    /* 容错：非法 JSON 按空处理 */
  }
  if (protocol === 'hysteria') {
    network = 'hysteria'
    security = 'tls'
  }
  return { protocol, network, security, xhttpPath }
})

const isLandingReality = computed(
  () => landingStreamInfo.value.protocol === 'vless' && landingStreamInfo.value.security === 'reality',
)
const isLandingHysteria = computed(() => landingStreamInfo.value.protocol === 'hysteria')

const effectiveClientSecurity = computed<'tls' | 'reality' | 'none'>(() => {
  if (isLandingHysteria.value) return 'tls'
  if (isLandingReality.value) return 'reality'
  if (tlsForm.security === 'tls' || tlsForm.security === 'none') return tlsForm.security
  if (landingStreamInfo.value.security === 'tls') return 'tls'
  return 'none'
})

// 仅当落地入站为明文 VLESS + xhttp 且接入点启用客户端 TLS 时，提供 Caddyfile 反向代理参考
const showCaddySnippet = computed(
  () =>
    form.target_type === 'inbound' &&
    landingStreamInfo.value.protocol === 'vless' &&
    landingStreamInfo.value.network === 'xhttp' &&
    (landingStreamInfo.value.security === 'none' || landingStreamInfo.value.security === '') &&
    effectiveClientSecurity.value === 'tls',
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
const serverOptions = computed(() =>
  effectiveServers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id })),
)
const inboundOptions = computed(() =>
  availableInbounds.value.map((i) => ({ label: inboundOptionLabel(i), value: i.id })),
)
const targetTypeOptions: SegmentedOption[] = [
  { id: '', text: '未绑定（待连线）' },
  { id: 'inbound', text: '直连落地入站' },
]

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

// CsSelect / CsSegmentedControl 的 v-model 类型是 string | number，这里显式收窄回表单类型。
type SelectValue = string | number | (string | number)[] | ''

function onPermissionGroupsChange(value: SelectValue) {
  const list = Array.isArray(value) ? value : value === '' ? [] : [value]
  form.permission_group_ids = list.map((v) => Number(v))
}

function onTargetServerChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  const id = Number(raw)
  targetServerId.value = Number.isFinite(id) ? id : 0
  form.target_inbound_id = undefined
}

function onTargetInboundChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  const id = Number(raw)
  form.target_inbound_id = Number.isFinite(id) && id > 0 ? id : undefined
}

function onTargetTypeChange(detail: { selectedId: string | number }) {
  form.target_type = detail.selectedId === 'inbound' ? 'inbound' : ''
}

function onSecurityModeChange(detail: { selectedId: string | number }) {
  const v = String(detail.selectedId || '')
  tlsForm.security = v === 'tls' || v === 'none' ? v : ''
}

function onAlpnPresetChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  tlsForm.alpnPreset = String(raw ?? '')
}

function onFingerprintChange(value: SelectValue) {
  const raw = Array.isArray(value) ? value[0] : value
  tlsForm.fingerprint = String(raw ?? '')
}

function resolvedAlpnList(): string[] {
  const raw = tlsForm.alpnPreset === '__custom__' ? tlsForm.alpnCustom : tlsForm.alpnPreset
  const seen = new Set<string>()
  const out: string[] = []
  for (const seg of raw.split(',')) {
    const v = seg.trim()
    if (!v || seen.has(v)) continue
    seen.add(v)
    out.push(v)
  }
  return out
}

function buildClientTLSPayload(): AccessPointClientTLS | null {
  if (isLandingReality.value) return null
  if (isLandingHysteria.value) {
    const cfg: AccessPointClientTLS = {}
    if (tlsForm.sni.trim()) cfg.sni = tlsForm.sni.trim()
    if (tlsForm.allow_insecure) cfg.allow_insecure = true
    return Object.keys(cfg).length > 0 ? cfg : null
  }
  if (tlsForm.security === 'none') {
    return { security: 'none' }
  }
  const cfg: AccessPointClientTLS = {}
  if (tlsForm.security === 'tls') cfg.security = 'tls'
  if (effectiveClientSecurity.value === 'tls') {
    if (tlsForm.sni.trim()) cfg.sni = tlsForm.sni.trim()
    const alpn = resolvedAlpnList()
    if (alpn.length > 0) cfg.alpn = alpn
    if (tlsForm.fingerprint.trim()) cfg.fingerprint = tlsForm.fingerprint.trim()
    if (tlsForm.allow_insecure) cfg.allow_insecure = true
    if (tlsForm.pinned_peer_cert_sha256.trim()) {
      cfg.pinned_peer_cert_sha256 = tlsForm.pinned_peer_cert_sha256.trim()
    }
    if (tlsForm.verify_peer_cert_by_name.trim()) {
      cfg.verify_peer_cert_by_name = tlsForm.verify_peer_cert_by_name.trim()
    }
    if (tlsForm.ech_enabled) {
      cfg.ech_enabled = true
      if (tlsForm.ech_config.trim()) cfg.ech_config = tlsForm.ech_config.trim()
      if (tlsForm.ech_query_server_name.trim()) {
        cfg.ech_query_server_name = tlsForm.ech_query_server_name.trim()
      }
    }
  }
  return Object.keys(cfg).length > 0 ? cfg : null
}

function initTlsForm(cfg?: AccessPointClientTLS | null) {
  tlsForm.security = cfg?.security === 'tls' || cfg?.security === 'none' ? cfg.security : ''
  tlsForm.sni = cfg?.sni || ''
  const alpnJoined = (cfg?.alpn || []).map((s) => s.trim()).filter(Boolean).join(',')
  if (ALPN_PRESET_VALUES.has(alpnJoined)) {
    tlsForm.alpnPreset = alpnJoined
    tlsForm.alpnCustom = ''
  } else {
    tlsForm.alpnPreset = '__custom__'
    tlsForm.alpnCustom = alpnJoined
  }
  tlsForm.fingerprint = cfg?.fingerprint || ''
  tlsForm.allow_insecure = Boolean(cfg?.allow_insecure)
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
    form.target_type = (ap.target_type || '') as '' | 'inbound'
    form.target_inbound_id = ap.target_inbound_id
    initTlsForm(ap.client_tls)

    if (ap.target_type === 'inbound' && ap.target_inbound_id) {
      const inb = effectiveInbounds.value.find((i) => i.id === ap.target_inbound_id)
      targetServerId.value = inb?.server_id || effectiveServers.value[0]?.id || 0
    } else {
      targetServerId.value = effectiveServers.value[0]?.id || 0
    }
  } else {
    form.name = ''
    form.enabled = true
    form.permission_group_ids = []
    form.remark = ''
    form.custom_host = ''
    form.custom_port = 0
    form.target_type = ''
    form.target_inbound_id = undefined
    initTlsForm(null)
    targetServerId.value = effectiveServers.value[0]?.id || 0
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

watch(
  () => effectiveServers.value,
  (srvs) => {
    if (!targetServerId.value && srvs.length > 0) {
      targetServerId.value = srvs[0].id
    }
  },
)

async function handleSave() {
  const name = form.name.trim()
  if (!name) {
    toast.warning('请输入接入点名称')
    return
  }
  if (form.target_type === 'inbound' && !form.target_inbound_id) {
    toast.warning('请选择直连落地入站')
    return
  }
  if (isTargetUDS.value && (!form.custom_port || form.custom_port <= 0)) {
    toast.warning('目标入站为 Unix Domain Socket 监听，请填写对外连接端口')
    return
  }
  saving.value = true
  try {
    const payload: Partial<UserAccessPoint> = {
      name,
      enabled: form.enabled,
      permission_group_ids: form.permission_group_ids,
      remark: form.remark,
      custom_host: form.custom_host.trim(),
      custom_port: form.custom_port || 0,
      client_tls: buildClientTLSPayload(),
      target_type: form.target_type,
      target_inbound_id: form.target_type === 'inbound' ? form.target_inbound_id : undefined,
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
    :size="600"
    :mode="fullscreen ? 'overlay' : 'docked'"
  >
    <CsForm label-position="top">
      <CsSpaceBetween size="m">
        <CsColumnLayout :columns="2">
          <CsFormItem required>
            <template #label>
              接入点名称
              <TipIcon content="订阅中展示给用户的节点名称；下方可覆写连接地址与客户端安全层。" />
            </template>
            <CsInput v-model="form.name" placeholder="如 香港直连 H3" />
          </CsFormItem>
          <CsFormItem label="启用状态">
            <div class="control-cell">
              <CsToggle v-model="form.enabled">{{ form.enabled ? '启用' : '禁用' }}</CsToggle>
            </div>
          </CsFormItem>
        </CsColumnLayout>

        <CsFormItem label="开放权限组（显式白名单，勾选可见的权限组）">
          <CsSelect
            :model-value="form.permission_group_ids"
            :options="groupOptions"
            multiple
            collapse-tags
            placeholder="选择可见权限组"
            aria-label="开放权限组"
            @change="onPermissionGroupsChange"
          />
        </CsFormItem>

        <CsFormItem label="目标绑定方式（亦可在拓扑画布上拖拽连线）">
          <CsSegmentedControl
            :model-value="form.target_type"
            :options="targetTypeOptions"
            label="目标绑定方式"
            full-width
            @change="onTargetTypeChange"
          />
        </CsFormItem>

        <CsContainer v-if="form.target_type === 'inbound'">
          <CsSpaceBetween size="m">
            <CsColumnLayout :columns="2">
              <CsFormItem label="目标服务器">
                <CsSelect
                  :model-value="targetServerId"
                  :options="serverOptions"
                  placeholder="选择服务器"
                  aria-label="目标服务器"
                  @change="onTargetServerChange"
                />
              </CsFormItem>
              <CsFormItem label="目标入站">
                <CsSelect
                  :model-value="form.target_inbound_id ?? null"
                  :options="inboundOptions"
                  placeholder="选择目标入站"
                  aria-label="目标入站"
                  @change="onTargetInboundChange"
                />
              </CsFormItem>
            </CsColumnLayout>

            <CsAlert v-if="selectedInbound?.type === 'tunnel'" type="warning">
              当前指向 Tunnel 转发入站：连接地址默认取本前置机，客户端安全层将按穿透后的落地入站协议决议。
            </CsAlert>
          </CsSpaceBetween>
        </CsContainer>

        <CsContainer>
          <template #header>
            <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
              <span>连接地址</span>
              <TipIcon content="留空自动继承目标服务器 Host 与入站端口；使用反代 / CDN 或目标入站为 UDS 监听时在此填写客户端实际连接的域名与端口。" />
            </CsSpaceBetween>
          </template>

          <CsColumnLayout :columns="2">
            <CsFormItem label="自定义连接 Host">
              <CsInput v-model="form.custom_host" placeholder="留空自动继承" class="mono" />
            </CsFormItem>
            <CsFormItem
              label="自定义连接 Port"
              :required="isTargetUDS"
              :constraint-text="isTargetUDS ? '目标入站为 UDS 监听，必须填写反代对外端口（如 443）。' : ''"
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
        </CsContainer>

        <!-- 客户端安全层（按落地入站协议智能裁剪） -->
        <CsContainer v-if="isLandingReality" header="客户端安全层">
          <div class="card-note">
            目标落地入站使用 REALITY 安全层，订阅固定继承入站 REALITY 参数（SNI / 公钥 / ShortId / uTLS），无需在此覆写。
          </div>
        </CsContainer>

        <CsContainer v-else-if="isLandingHysteria" header="客户端 TLS（Hysteria 2 固定 TLS + h3）">
          <div class="form-grid-2">
            <CsFormItem label="SNI (servername)">
              <CsInput v-model="tlsForm.sni" placeholder="留空自动跟随连接域名" class="mono" />
            </CsFormItem>
            <CsFormItem label="跳过证书校验">
              <div class="control-cell">
                <CsToggle v-model="tlsForm.allow_insecure">skip-cert-verify / insecure</CsToggle>
              </div>
            </CsFormItem>
          </div>
        </CsContainer>

        <template v-else>
          <CsContainer>
            <template #header>
              <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
                <span>客户端安全层 (TLS)</span>
                <TipIcon content="仅下发至用户订阅，不改动服务端 Xray 入站配置。例如服务端跑明文 VLESS + xhttp，此处选「启用 TLS + h3」即可搭配 Caddy 终结 TLS。" />
              </CsSpaceBetween>
            </template>

            <CsSpaceBetween size="m">
              <CsFormItem label="安全层模式">
                <CsSegmentedControl
                  :model-value="tlsForm.security"
                  :options="securityModeOptions"
                  label="安全层模式"
                  full-width
                  @change="onSecurityModeChange"
                />
              </CsFormItem>

              <div v-if="effectiveClientSecurity === 'tls'" class="form-grid-2">
                <CsFormItem label="SNI (servername)">
                  <CsInput v-model="tlsForm.sni" placeholder="留空自动跟随连接域名" class="mono" />
                </CsFormItem>

                <CsFormItem
                  label="ALPN"
                  :constraint-text="landingStreamInfo.network === 'xhttp' ? '单选 h3 在 Xray 与 Clash 客户端均走 HTTP/3（QUIC）；留空默认 h2。' : ''"
                >
                  <CsSelect
                    :model-value="tlsForm.alpnPreset"
                    :options="alpnPresetOptions"
                    aria-label="ALPN"
                    @change="onAlpnPresetChange"
                  />
                </CsFormItem>

                <CsFormItem
                  v-if="tlsForm.alpnPreset === '__custom__'"
                  label="自定义 ALPN（逗号分隔）"
                  class="span-two"
                >
                  <CsInput v-model="tlsForm.alpnCustom" placeholder="如 h3,h2 或 http/1.1" class="mono" />
                </CsFormItem>

                <CsFormItem label="uTLS 指纹">
                  <CsSelect
                    :model-value="tlsForm.fingerprint"
                    :options="fingerprintOptions"
                    aria-label="uTLS 指纹"
                    @change="onFingerprintChange"
                  />
                </CsFormItem>

                <CsFormItem label="跳过证书校验">
                  <div class="control-cell">
                    <CsToggle v-model="tlsForm.allow_insecure">skip-cert-verify / allowInsecure</CsToggle>
                  </div>
                </CsFormItem>
              </div>
            </CsSpaceBetween>
          </CsContainer>

          <CsContainer v-if="effectiveClientSecurity === 'tls'" :disable-content-paddings="true">
            <CsExpandableSection header="进阶 TLS（证书校验 / ECH）" variant="container">
              <div class="form-grid-2">
                <CsFormItem
                  label="证书指纹固定 (SHA-256 Pin)"
                  class="span-two"
                  constraint-text="十六进制 SHA-256，多个以逗号分隔。Clash 输出为 fingerprint，vless:// 输出为 pcs。"
                >
                  <CsInput v-model="tlsForm.pinned_peer_cert_sha256" placeholder="选填，如 9f86d081..." class="mono" />
                </CsFormItem>

                <CsFormItem label="按名验签 (verifyPeerCertByName)" class="span-two">
                  <CsInput v-model="tlsForm.verify_peer_cert_by_name" placeholder="选填，覆盖证书主体校验域名" class="mono" />
                </CsFormItem>

                <CsFormItem label="启用 ECH" class="span-two">
                  <div class="control-cell">
                    <CsToggle v-model="tlsForm.ech_enabled">Encrypted Client Hello</CsToggle>
                  </div>
                </CsFormItem>

                <template v-if="tlsForm.ech_enabled">
                  <CsFormItem
                    label="ECH Config（选填）"
                    class="span-two"
                    constraint-text="纯 base64 在 Clash 与 vless:// 均直接下发；Xray 的 domain+dns 形态在 Clash 自动转为 DNS 查询模式，不会触发解码失败。"
                  >
                    <CsInput
                      v-model="tlsForm.ech_config"
                      placeholder="纯 base64 ECHConfigList 或 cloudflare-ech.com+https://1.1.1.1/dns-query"
                      class="mono"
                    />
                  </CsFormItem>

                  <CsFormItem
                    label="ECH 查询域名（Clash DNS 模式选填）"
                    class="span-two"
                    constraint-text="仅非纯 base64 形态下供 Clash 查询 HTTPS 记录；留空时自动取 domain+dns 前缀或按 SNI 查询。"
                  >
                    <CsInput
                      v-model="tlsForm.ech_query_server_name"
                      placeholder="留空自动推导，如 cloudflare-ech.com"
                      class="mono"
                    />
                  </CsFormItem>
                </template>
              </div>
            </CsExpandableSection>
          </CsContainer>
        </template>

        <!-- Caddyfile 反向代理参考片段（仅落地为明文 VLESS + xhttp 且接入点启用 TLS 时显示） -->
        <CsContainer v-if="showCaddySnippet" :disable-content-paddings="true">
          <CsExpandableSection header="Caddyfile 反向代理参考" variant="container">
            <div class="caddy-head">
              <span class="card-note">在节点服务器 Caddyfile 中添加以下配置，即可由 Caddy 终结 TLS（原生支持 H2/H3）并反代至本明文入站。</span>
              <CsButton variant="link" icon-name="copy" @click="copyCaddySnippet">复制片段</CsButton>
            </div>
            <pre class="caddy-code"><code>{{ caddySnippet }}</code></pre>
            <div v-if="landingUdsMissingPerm" class="card-note caddy-perm-note">
              若 Caddy 以非 root 用户运行，建议在入站监听路径末尾追加权限后缀 ,0666（或改用 @抽象名）。
            </div>
          </CsExpandableSection>
        </CsContainer>

        <CsFormItem label="备注说明">
          <CsInput v-model="form.remark" placeholder="备注（选填）" />
        </CsFormItem>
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

.span-two {
  grid-column: 1 / -1;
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
  background: var(--color-background-input-default-1u0v1p, #ffffff);
  color: var(--color-text-body-default-b2us04, #0f141a);
  border: 1px solid var(--color-border-input-default-jtkw9d, #8c8c94);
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
