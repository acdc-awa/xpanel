<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  CsAlert,
  CsButton,
  CsContainer,
  CsForm,
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsModal,
  CsSegmentedControl,
  CsSelect,
  CsToggle,
  toast,
  messageBox,
} from '@acdc-awa/cloudscape-vue'
import CodeEditor from '@/components/CodeEditor.vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  createServerOutbound,
  deleteServerOutbound,
  getInbounds,
  getServerOutbounds,
  getServers,
  updateServerOutbound,
  type ServerItem,
  type ServerOutbound,
} from '@/api/admin'
import type { InboundItem } from '@/api/types'
import { errMsg } from '@/api/http'
import { isReservedOutboundTag } from '@/utils/outbound'

const props = defineProps<{
  serverId: number
  outbound?: ServerOutbound | null
}>()

const emit = defineEmits<{
  (e: 'saved'): void
  (e: 'deleted'): void
  (e: 'close'): void
}>()

// 出站三种形态：基础出口 / 引用入站 / 自定义 JSON。
// 引用入站只存 inbound_ref（vnext/传输/安全/凭据由生成器按目标入站拼装）；
// 自定义 JSON 只存 outbound_json（原样透传）。旧版「外部代理节点」表单已下线。
type OutboundMode = 'basic' | 'inbound_ref' | 'custom'

const visible = ref(false)
const saving = ref(false)
const deleting = ref(false)
const mode = ref<OutboundMode>('basic')
const legacyPayload = ref(false)

const isSystemReserved = computed(() => isReservedOutboundTag(props.outbound?.tag))

const modeOptions = computed(() => [
  { id: 'basic', text: '基础出口' },
  { id: 'inbound_ref', text: '引用入站', disabled: isSystemReserved.value },
  { id: 'custom', text: '自定义 JSON', disabled: isSystemReserved.value },
])

const BASIC_PROTOCOL_OPTIONS = [
  { label: 'freedom（自主直连出口）', value: 'freedom' },
  { label: 'blackhole（黑洞阻断出口）', value: 'blackhole' },
]
const DOMAIN_STRATEGY_OPTIONS = [
  { label: 'AsIs（系统默认，不干预）', value: 'AsIs' },
  { label: 'ForceIPv4（仅 IPv4，无记录则断开）', value: 'ForceIPv4' },
  { label: 'ForceIPv4v6（优先 IPv4，无记录回退 IPv6）', value: 'ForceIPv4v6' },
  { label: 'ForceIPv6（仅 IPv6，无记录则断开）', value: 'ForceIPv6' },
  { label: 'ForceIPv6v4（优先 IPv6，无记录回退 IPv4）', value: 'ForceIPv6v4' },
  { label: 'ForceIP（双栈解析，无记录则断开）', value: 'ForceIP' },
  { label: 'UseIP（双栈解析，失败回退 AsIs）', value: 'UseIP' },
  { label: 'UseIPv4（优先仅查 IPv4，失败回退 AsIs）', value: 'UseIPv4' },
  { label: 'UseIPv4v6（先查 IPv4 再 IPv6，失败回退 AsIs）', value: 'UseIPv4v6' },
  { label: 'UseIPv6（优先仅查 IPv6，失败回退 AsIs）', value: 'UseIPv6' },
  { label: 'UseIPv6v4（先查 IPv6 再 IPv4，失败回退 AsIs）', value: 'UseIPv6v4' },
]
const RESPONSE_TYPE_OPTIONS = [
  { label: 'none（静默丢弃）', value: 'none' },
  { label: 'http（返回 HTTP 403）', value: 'http' },
]

// 只有注册了客户端投影的协议能作为引用目标（当前为 VLESS / Hysteria 2）。
const REF_TARGET_PROTOCOLS = ['vless', 'hysteria']

const servers = ref<ServerItem[]>([])
const allInbounds = ref<InboundItem[]>([])
const refServerId = ref(0)
const refInboundId = ref(0)

const refServerOptions = computed(() => [
  { label: '（稍后在拓扑画布中连线）', value: 0 },
  ...servers.value
    .filter((s) => s.id !== props.serverId)
    .map((s) => ({ label: s.name, value: s.id })),
])

const refInboundOptions = computed(() => {
  if (!refServerId.value) return [{ label: '（请先选择目标服务器）', value: 0 }]
  return [
    { label: '（稍后在拓扑画布中连线）', value: 0 },
    ...allInbounds.value
      .filter(
        (i) =>
          i.server_id === refServerId.value &&
          i.enabled &&
          REF_TARGET_PROTOCOLS.includes(i.protocol) &&
          i.type !== 'tunnel',
      )
      .map((i) => ({ label: inboundLabel(i), value: i.id })),
  ]
})

const refTarget = computed(() => allInbounds.value.find((i) => i.id === refInboundId.value) || null)
const refTargetMissing = computed(() => refInboundId.value > 0 && !refTarget.value)
// PROXY Protocol 只对 VLESS（TCP）落地成立：Hysteria 2 走 QUIC/UDP，XHTTP 落地不解析 PP 头。
const ppApplicable = computed(() => {
  const t = refTarget.value
  if (!t || t.protocol !== 'vless') return false
  try {
    const s = JSON.parse(t.stream_settings || '{}')
    return !s.network || s.network === 'tcp'
  } catch {
    // 存量坏 JSON 交给后端校验拦截，这里放行避免误禁用
    return true
  }
})

function inboundLabel(i: InboundItem) {
  let net = 'tcp/none'
  try {
    const s = JSON.parse(i.stream_settings || '{}')
    net = `${s.network || 'tcp'}/${s.security || 'none'}`
  } catch {
    /* 解析失败按默认展示 */
  }
  return `${i.tag} :${i.port}（${i.protocol} + ${net}）`
}

const form = reactive({
  tag: '',
  protocol: 'freedom',
  enabled: true,
  priority: 0 as number | null,
  remark: '',
  send_through: '',
  // 基础出口
  domain_strategy: 'AsIs',
  redirect: '',
  block_private: true,
  block_cn: false,
  response_type: 'none',
  // 自定义 JSON
  outbound_json: '',
  // 引用入站：向落地发送 PROXY Protocol v2
  send_proxy_protocol: false,
})

const OUTBOUND_JSON_PLACEHOLDER = `{
  "protocol": "vless",
  "settings": {
    "vnext": [{
      "address": "203.0.113.10",
      "port": 443,
      "users": [{
        "id": "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx",
        "encryption": "none",
        "flow": "xtls-rprx-vision"
      }]
    }]
  },
  "streamSettings": {
    "network": "tcp",
    "security": "reality",
    "realitySettings": {
      "serverName": "www.example.com",
      "publicKey": "REALITY_PUBLIC_KEY",
      "shortId": "0123abcd",
      "fingerprint": "chrome"
    }
  }
}`

async function loadRefTargets() {
  try {
    const [s, i] = await Promise.all([getServers(), getInbounds()])
    if (s.data.code === 0) servers.value = s.data.data.items
    if (i.data.code === 0) allInbounds.value = i.data.data.items
  } catch {
    /* 目标列表加载失败不阻塞弹窗；保存时后端仍会校验引用 */
  }
}

/**
 * 画布（/admin/topology）只给出站行下发轻量字段，不含 settings_json / outbound_json。
 * 直接拿它回填会让基础出口按默认值展示、自定义 JSON 退化成引用形态，保存即覆盖真实配置；
 * 所以行里没有载荷列时按 id 回查一次完整出站。出站列表页传的已是完整行，不会多一次请求。
 */
const loadedOutbound = ref<ServerOutbound | null>(null)

// 删除只对「已存在、非系统预留、非直通派生」的出站开放。
// 派生出口（owner_inbound_id）的生命周期归四层直通，删除入口在通道/入站侧。
const targetOutbound = computed(() => loadedOutbound.value ?? props.outbound ?? null)
const canDelete = computed(() => {
  const ob = targetOutbound.value
  return !!ob?.id && !isSystemReserved.value && !ob.owner_inbound_id
})

async function loadFullOutbound() {
  const ob = props.outbound
  if (!ob?.id) return
  // 类型上 settings_json 是必填，这里按运行时值判断「调用方是否真的传了载荷列」
  const raw = ob as unknown as Record<string, unknown>
  if (raw.settings_json !== undefined || raw.outbound_json !== undefined) return
  try {
    const { data } = await getServerOutbounds(props.serverId)
    if (data.code === 0) {
      // 画布把行 id 字符串化后再传进来（拓扑节点按 string 建 key），接口回的是数字，
      // 必须按字符串比对，否则回查永远落空、弹窗又退回轻量行。
      const want = String(ob.id)
      loadedOutbound.value = data.data.items.find((o) => String(o.id) === want) ?? null
    }
  } catch {
    /* 回查失败退回轻量行：载荷列缺失时保存会被后端形状校验拦下，不会静默覆盖 */
  }
}

function parseExisting() {
  const ob = loadedOutbound.value ?? props.outbound
  if (!ob) return

  form.tag = ob.tag
  form.protocol = ob.protocol
  form.enabled = ob.enabled
  form.priority = ob.priority ?? 0
  form.remark = ob.remark || ''
  form.send_through = ob.send_through || ''
  form.send_proxy_protocol = !!ob.send_proxy_protocol

  // 1. 自定义 JSON
  if (ob.outbound_json) {
    mode.value = 'custom'
    form.outbound_json = ob.outbound_json
    return
  }

  // 2. 引用入站
  if (ob.inbound_ref) {
    mode.value = 'inbound_ref'
    refInboundId.value = ob.inbound_ref
    const target = allInbounds.value.find((i) => i.id === ob.inbound_ref)
    if (target) {
      refServerId.value = target.server_id
      form.protocol = target.protocol
    }
    return
  }

  // 3. 待连线草稿（无引用目标 + 无载荷）：协议可能还残留 freedom（以「引用入站」形态保存但没选目标），
  // 必须按引用形态打开，否则会误进「基础出口」模式，一保存就被改写成真的 freedom 直连出口。
  if (!ob.settings_json && !ob.stream_settings_json && !ob.outbound_json && !ob.inbound_ref) {
    mode.value = 'inbound_ref'
    return
  }

  // 4. 基础出口
  if (ob.protocol === 'freedom' || ob.protocol === 'blackhole') {
    mode.value = 'basic'
    let stream: any = {}
    try {
      stream = ob.stream_settings_json ? JSON.parse(ob.stream_settings_json) : {}
    } catch {
      /* 坏 stream JSON：按无 streamSettings 展示，保存时重建 */
    }
    try {
      const settings = ob.settings_json ? JSON.parse(ob.settings_json) : {}
      if (form.protocol === 'freedom') {
        // 解析策略的正式落点是 streamSettings.sockopt.domainStrategy；
        // settings.domainStrategy 是 xray v26.9.8 起废弃的旧位置，只作存量读取兜底。
        const rawDs = stream?.sockopt?.domainStrategy || settings.domainStrategy || 'AsIs'
        const matchedDs = DOMAIN_STRATEGY_OPTIONS.find(
          (o) => o.value.toLowerCase() === String(rawDs).trim().toLowerCase(),
        )
        form.domain_strategy = matchedDs ? matchedDs.value : rawDs
        form.block_private =
          Array.isArray(settings.finalRules) &&
          settings.finalRules.some(
            (r: any) => r.action === 'block' && Array.isArray(r.ip) && r.ip.includes('geoip:private'),
          )
        form.block_cn = !!settings.block_cn
        form.redirect = settings.redirect || ''
      } else {
        form.response_type = settings.response?.type || 'none'
      }
    } catch {
      /* 坏数据按默认展示，保存时重建 */
    }
    return
  }

  // 5. 旧版外部代理行（正常应在启动迁移时折叠为 outbound_json；这里只兜底坏数据/跳过项）
  if (ob.settings_json || ob.stream_settings_json) {
    legacyPayload.value = true
    mode.value = 'custom'
    form.outbound_json = composeLegacyJSON(ob)
    return
  }

  // 6. 兜底：其它无载荷行一律按引用形态打开
  mode.value = 'inbound_ref'
}

function composeLegacyJSON(ob: ServerOutbound): string {
  const item: Record<string, any> = {}
  try {
    const parsed = JSON.parse(ob.settings_json || '{}')
    if (parsed && typeof parsed === 'object' && ('protocol' in parsed || 'settings' in parsed)) {
      Object.assign(item, parsed)
    } else {
      item.settings = parsed
    }
  } catch {
    /* 坏 JSON 交给用户重写 */
  }
  try {
    if (ob.stream_settings_json) item.streamSettings = JSON.parse(ob.stream_settings_json)
  } catch {
    /* 坏 JSON 交给用户重写 */
  }
  if (!item.protocol) item.protocol = ob.protocol
  return JSON.stringify(item, null, 2)
}

function onModeChange(detail: { selectedId: string | number }) {
  mode.value = String(detail.selectedId) as OutboundMode
  if (mode.value === 'basic' && form.protocol !== 'freedom' && form.protocol !== 'blackhole') {
    form.protocol = 'freedom'
  }
}

function onBasicProtocolChange(v: any) {
  form.protocol = String(v)
}

function onRefServerChange(v: any) {
  refServerId.value = Number(v) || 0
  refInboundId.value = 0
  form.send_proxy_protocol = false
}

function onRefInboundChange(v: any) {
  refInboundId.value = Number(v) || 0
  const target = refTarget.value
  if (target) form.protocol = target.protocol
  // 换到非 VLESS 落地时开关没有意义，直接复位，避免留下一个发不出去的开关。
  if (!ppApplicable.value) form.send_proxy_protocol = false
}

function buildBasicSettingsJSON(): string {
  if (form.protocol === 'blackhole') {
    return JSON.stringify({ response: { type: form.response_type } })
  }
  // domainStrategy 不写在这里：freedom 的 settings.domainStrategy 自 xray v26.9.8 起废弃，
  // 唯一有效位置是 streamSettings.sockopt.domainStrategy（见 buildBasicStreamSettingsJSON）。
  const s: Record<string, any> = {}
  const redirect = form.redirect.trim()
  if (redirect) s.redirect = redirect
  if (form.block_cn) s.block_cn = true
  const rules: Record<string, any>[] = []
  if (form.block_private) rules.push({ action: 'block', ip: ['geoip:private'], delay: '0' })
  rules.push({ action: 'allow' })
  s.finalRules = rules
  return JSON.stringify(s)
}

// buildBasicStreamSettingsJSON 基础出口的 streamSettings：目前只承载域名解析策略。
// AsIs 是默认值，不落键（保持空 streamSettings，避免生成脏配置）。
function buildBasicStreamSettingsJSON(): string {
  if (form.protocol !== 'freedom') return ''
  const ds = form.domain_strategy
  if (!ds || ds === 'AsIs') return ''
  return JSON.stringify({ sockopt: { domainStrategy: ds } })
}

function validateCustomJSON(): Record<string, any> | null {
  const raw = form.outbound_json.trim()
  if (!raw) {
    toast.warning('请填写自定义 Outbound JSON')
    return null
  }
  let obj: any
  try {
    obj = JSON.parse(raw)
  } catch (e: any) {
    toast.error(`JSON 语法错误: ${e.message}`)
    return null
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
    toast.warning('Outbound JSON 必须为合法的 JSON 对象 {...}')
    return null
  }
  if (typeof obj.protocol !== 'string' || !obj.protocol.trim()) {
    toast.warning('Outbound JSON 必须包含非空 protocol 字段')
    return null
  }
  return obj
}

async function save() {
  if (!form.tag?.trim()) {
    toast.warning('请填写出站标签')
    return
  }
  const lowerTag = form.tag.trim().toLowerCase()
  if (!props.outbound && (lowerTag === 'direct' || lowerTag === 'blocked')) {
    toast.warning('direct 与 blocked 为系统内置预留出站，请使用其他 Tag')
    return
  }
  if (lowerTag.startsWith('pp-')) {
    toast.warning('pp- 为 PROXY Protocol 派生出站的保留前缀，请更换出站 Tag')
    return
  }

  if (mode.value === 'custom') {
    if (!validateCustomJSON()) return
  }
  if (mode.value === 'inbound_ref' && refInboundId.value > 0) {
    const target = refTarget.value
    if (!target) {
      toast.warning('目标入站已失效，请重新选择或在拓扑画布中改线')
      return
    }
    if (target.server_id === props.serverId) {
      toast.warning('引用目标必须在其他服务器上（同机会形成转发环路）')
      return
    }
    if (!REF_TARGET_PROTOCOLS.includes(target.protocol)) {
      toast.warning('引用目标仅支持 VLESS / Hysteria 2 入站')
      return
    }
    if (form.send_proxy_protocol && !ppApplicable.value) {
      toast.warning('PROXY Protocol 仅支持 VLESS + TCP 落地（Hysteria 2 走 QUIC/UDP，XHTTP 不解析 PP 头）')
      return
    }
  }

  const payload: any = {
    tag: form.tag.trim(),
    send_through: form.send_through?.trim() || '',
    enabled: form.enabled,
    priority: form.priority ?? 0,
    remark: form.remark || '',
    send_proxy_protocol: mode.value === 'inbound_ref' && !!form.send_proxy_protocol,
  }

  if (mode.value === 'basic') {
    payload.protocol = form.protocol
    payload.inbound_ref = 0
    payload.outbound_json = ''
    payload.settings_json = buildBasicSettingsJSON()
    payload.stream_settings_json = buildBasicStreamSettingsJSON()
  } else if (mode.value === 'inbound_ref') {
    payload.protocol = refTarget.value?.protocol || form.protocol || 'vless'
    payload.inbound_ref = refInboundId.value || 0
    payload.outbound_json = ''
    payload.settings_json = ''
    payload.stream_settings_json = ''
  } else {
    payload.protocol = 'custom'
    payload.inbound_ref = 0
    payload.outbound_json = form.outbound_json.trim()
    payload.settings_json = ''
    payload.stream_settings_json = ''
  }

  saving.value = true
  try {
    const { data } = props.outbound
      ? await updateServerOutbound(props.serverId, props.outbound.id, payload)
      : await createServerOutbound(props.serverId, payload)

    if (data.code === 0) {
      toast.success(props.outbound ? '出站已更新' : '出站已创建')
      emit('saved')
      handleClose()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}

function handleClose() {
  visible.value = false
  emit('close')
}

async function removeOutbound() {
  const ob = targetOutbound.value
  if (!ob?.id || !canDelete.value) return
  try {
    await messageBox.confirm(
      `确认删除出站「${ob.tag}」？引用该出站的路由规则会一并删除；若它是默认出口，将回退为 direct。`,
      '删除出站',
      { type: 'error' },
    )
  } catch {
    return
  }
  deleting.value = true
  try {
    const { data } = await deleteServerOutbound(props.serverId, ob.id)
    if (data.code === 0) {
      toast.success('已删除')
      emit('deleted')
      handleClose()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  } finally {
    deleting.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadRefTargets(), loadFullOutbound()])
  parseExisting()
  visible.value = true
})
</script>

<template>
  <CsModal
    :visible="visible"
    :header="outbound ? `编辑出站：${outbound.tag}` : '新建出站'"
    size="large"
    scrollable
    @close="handleClose"
    :close-on-click-overlay="false"
  >
    <CsForm variant="embedded" label-position="top">
      <CsAlert v-if="legacyPayload" type="warning" header="旧版外部代理配置">
        该行仍是旧版「外部代理节点」的 settings/stream 存储。已尽力预填为 JSON，请检查字段后保存，保存即完成转换。
      </CsAlert>

      <CsContainer header="公共元数据" style="margin-top: 16px">
        <template #actions>
          <div class="meta-toggle">
            <span class="cs-text-secondary">启用此出站</span>
            <CsToggle
              v-model="form.enabled"
              :disabled="isSystemReserved"
              aria-label="启用此出站"
            />
          </div>
        </template>
        <div class="form-grid-2">
          <CsFormItem label="出站标签 Tag" required>
            <CsInput
              v-model="form.tag"
              :disabled="isSystemReserved"
              class="mono"
              placeholder="如 proxy-out / via-japan"
            />
          </CsFormItem>
          <CsFormItem label="发送 IP (sendThrough)">
            <CsInput v-model="form.send_through" class="mono" placeholder="留空使用系统默认 IP" />
          </CsFormItem>
          <CsFormItem label="优先级 Priority">
            <template #info>
              <TipIcon content="数值越小，在 Xray outbounds 数组里越靠前。" />
            </template>
            <CsInputNumber v-model="form.priority" :min="0" :precision="0" style="width: 100%" />
          </CsFormItem>
          <CsFormItem label="备注说明">
            <template #info>
              <TipIcon content="仅面板内展示，不写入 Xray 配置。" />
            </template>
            <CsInput v-model="form.remark" placeholder="如 默认直连出口 / 日本落地中转" />
          </CsFormItem>
        </div>
      </CsContainer>

      <CsContainer header="出站形态" style="margin-top: 16px">
        <template #info>
          <TipIcon
            content="基础出口直接生成 freedom / blackhole；引用入站由目标入站自动拼装 vnext、传输与安全参数；自定义 JSON 原样交给 Xray。"
          />
        </template>
        <CsSegmentedControl
          :model-value="mode"
          :options="modeOptions"
          :full-width="true"
          @change="onModeChange"
        />
      </CsContainer>

      <!-- 基础出口 -->
      <CsContainer v-if="mode === 'basic'" header="基础出口策略" style="margin-top: 16px">
        <div class="form-grid-2">
          <CsFormItem label="出口协议" style="grid-column: 1 / -1">
            <CsSelect
              :model-value="form.protocol"
              :options="BASIC_PROTOCOL_OPTIONS"
              :disabled="isSystemReserved"
              @update:model-value="onBasicProtocolChange"
            />
          </CsFormItem>

          <template v-if="form.protocol === 'freedom'">
            <CsFormItem label="域名解析策略 domainStrategy">
              <template #info>
                <TipIcon
                  content="仅对域名目标生效（客户端直传的 IP 字面量不受限制）。Use 系查不到目标记录或解析失败时会静默回退 AsIs（例如无 A 记录的纯 IPv6 域名仍会走系统 IPv6）；Force 系绝不回退 AsIs，其中 ForceIPv4/ForceIPv6 无记录直接断开，ForceIPv4v6/ForceIPv6v4 可按顺序回退到另一协议栈。"
                />
              </template>
              <CsSelect
                :model-value="form.domain_strategy"
                :options="DOMAIN_STRATEGY_OPTIONS"
                @update:model-value="(v: any) => (form.domain_strategy = String(v))"
              />
            </CsFormItem>
            <CsFormItem label="redirect 目标">
              <CsInput v-model="form.redirect" class="mono" placeholder="host:port（留空不重定向）" />
            </CsFormItem>
            <div class="control-cell">
              <CsToggle v-model="form.block_private" label="屏蔽内网 / 保留网段（geoip:private）" />
            </div>
            <div class="control-cell">
              <CsToggle v-model="form.block_cn" label="阻断回国（geoip:cn）" />
            </div>
          </template>

          <template v-else>
            <CsFormItem label="黑洞响应方式" style="grid-column: 1 / -1">
              <CsSelect
                :model-value="form.response_type"
                :options="RESPONSE_TYPE_OPTIONS"
                @update:model-value="(v: any) => (form.response_type = String(v))"
              />
            </CsFormItem>
          </template>
        </div>
      </CsContainer>

      <!-- 引用入站 -->
      <CsContainer v-if="mode === 'inbound_ref'" header="引用落地入站" style="margin-top: 16px">
        <div class="form-grid-2">
          <CsFormItem label="目标服务器">
            <template #info>
              <TipIcon content="引用必须跨服务器；同机会形成转发环路，因此不会列出当前服务器。" />
            </template>
            <CsSelect
              :model-value="refServerId"
              :options="refServerOptions"
              filterable
              @update:model-value="onRefServerChange"
            />
          </CsFormItem>
          <CsFormItem label="目标入站">
            <template #info>
              <TipIcon content="仅列出已启用、支持客户端投影的 VLESS / Hysteria 2 入站。" />
            </template>
            <CsSelect
              :model-value="refInboundId"
              :options="refInboundOptions"
              filterable
              :disabled="!refServerId"
              @update:model-value="onRefInboundChange"
            />
          </CsFormItem>
        </div>

        <CsAlert
          v-if="refTargetMissing"
          type="warning"
          header="目标入站不可用"
          style="margin-top: 12px"
        >
          当前引用的入站已不在可引用列表（可能被停用/删除，或不是 VLESS / Hysteria 2）。请重新选择目标。
        </CsAlert>

        <div class="switch-row">
          <CsToggle
            :model-value="form.send_proxy_protocol && ppApplicable"
            :disabled="!ppApplicable"
            label="向落地发送 PROXY Protocol v2 报文"
            @update:model-value="(v: boolean) => (form.send_proxy_protocol = v)"
          />
          <TipIcon
            content="开启后由派生的 freedom 出站向落地发送 PROXY Protocol v2，携带客户端真实 IP；落地入站的接收侧会自动打开。仅 VLESS（TCP）落地支持——Hysteria 2 走 QUIC/UDP，不承载 PP 头。同一落地的所有链路必须开关一致。"
          />
        </div>
      </CsContainer>

      <!-- 自定义 JSON -->
      <CsContainer v-if="mode === 'custom'" header="自定义 Xray 出站 JSON" style="margin-top: 16px">
        <template #info>
          <TipIcon
            content='面板只覆盖 tag 与 sendThrough，并为 VLESS 缺省补 encryption: "none"，其余字段原样透传。字段语法与版本兼容性由 Xray 校验兜底；请按当前内核的字段名填写。'
          />
        </template>
        <CodeEditor
          v-model="form.outbound_json"
          language="json"
          height="320px"
          :placeholder="OUTBOUND_JSON_PLACEHOLDER"
        />
      </CsContainer>
    </CsForm>

    <template #footer>
      <div class="modal-footer-row">
        <CsButton
          v-if="canDelete"
          class="footer-delete"
          variant="danger-outline"
          icon-name="remove"
          :loading="deleting"
          @click="removeOutbound"
        >
          删除出站
        </CsButton>
        <CsButton variant="link" @click="handleClose">取消</CsButton>
        <CsButton variant="primary" :loading="saving" @click="save">保存</CsButton>
      </div>
    </template>
  </CsModal>
</template>

<style scoped>
/* 全局 .form-grid-2 的 280px 最小列宽在本弹窗（large，内容约 920px）会挤成 3 列；
   收到 350px 后宽屏稳定 2 列、窄屏自动落 1 列。行距沿用全局 12px，
   子项间距一律交给栅格，不再用子项 margin 拼（与 base.scss 的网格清零规则打架）。 */
.form-grid-2 {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 350px), 1fr));
  gap: 12px 16px;
}
.meta-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
}
.switch-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px 24px;
  margin-top: 4px;
}
.mono {
  font-family: var(--font-family-monospace-842lr2, ui-monospace, SFMono-Regular, Menlo, monospace);
  font-variant-numeric: tabular-nums;
}
.modal-footer-row {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
/* 破坏性操作靠左，与右侧的主操作（保存）拉开距离 */
.footer-delete {
  margin-inline-end: auto;
}
</style>
