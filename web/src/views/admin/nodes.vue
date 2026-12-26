<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsBadge,
  CsButton,
  CsContainer,
  CsHeader,
  CsPage,
  CsPaginationBar,
  CsProgressRing,
  CsPropertyFilter,
  CsTable,
  CsTabs,
  CsToggle,
  CsToolbar,
  CsTooltip,
  toast,
  type PropertyFilterOption,
  type PropertyFilterProperty,
  type PropertyFilterQuery,
  type TabItem,
  type TableColumn,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import HighlightText from '@/components/base/HighlightText.vue'
import AccessPointDialog from './servers/AccessPointDialog.vue'
import {
  getInbounds,
  getPermissionGroups,
  toggleInbound,
  updateAccessPoint,
  getAccessPoints,
  type InboundItem,
  type PermissionGroup,
  type UserAccessPoint,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { formatBytes } from '@/utils/format'
import { formatDateOnly } from '@/utils/timezone'
import { useServerScope } from '@/composables/useServerScope'
import { isUdsListen } from '@/components/topology/model'

const route = useRoute()
const router = useRouter()
const isMobile = useMediaQuery(MQ.tablet)

// 入站页保留「全部服务器」语义：未选服务器时展示所有服务器的入站。
const { servers, serverFilter, loadServers, syncServerQuery } = useServerScope({
  autoSelectFirst: false,
})

const tabs: TabItem[] = [
  { id: 'inbounds', label: '入站' },
  { id: 'access_points', label: '接入点' },
]
const activeTab = ref('inbounds')

const inboundFilterProperties: PropertyFilterProperty[] = [
  { key: 'server_id', propertyLabel: '服务器', groupValuesLabel: '选择服务器', single: true },
  { key: 'protocol', propertyLabel: '协议', groupValuesLabel: '选择协议', single: true },
  { key: 'status', propertyLabel: '状态', groupValuesLabel: '选择状态', single: true },
]

const inboundFilterOptions = computed<PropertyFilterOption[]>(() => [
  ...servers.value.map((s) => ({ propertyKey: 'server_id', value: String(s.id), label: s.name })),
  { propertyKey: 'protocol', value: 'vless', label: 'VLESS' },
  { propertyKey: 'protocol', value: 'hysteria', label: 'Hysteria 2' },
  { propertyKey: 'protocol', value: 'tunnel', label: 'Tunnel' },
  { propertyKey: 'status', value: 'enabled', label: '启用' },
  { propertyKey: 'status', value: 'disabled', label: '停用' },
])

const inboundFilterQuery = ref<PropertyFilterQuery>({ tokens: [], operation: 'and' })

const list = ref<InboundItem[]>([])
const loading = ref(false)
const inboundPage = ref(1)
const inboundSize = ref(10)

const inboundKeyword = computed(() =>
  inboundFilterQuery.value.tokens
    .filter((t) => !t.propertyKey)
    .map((t) => t.value.trim())
    .filter(Boolean)
    .join(' '),
)
const protocolFilter = computed(
  () => inboundFilterQuery.value.tokens.find((t) => t.propertyKey === 'protocol')?.value || '',
)
const inboundStatusFilter = computed(
  () => inboundFilterQuery.value.tokens.find((t) => t.propertyKey === 'status')?.value || '',
)

const hasInboundFilters = computed(() => inboundFilterQuery.value.tokens.length > 0)

function onInboundFilterChange(next: PropertyFilterQuery) {
  inboundFilterQuery.value = next
  const sidToken = next.tokens.find((t) => t.propertyKey === 'server_id')
  const nextSid = sidToken ? Number(sidToken.value) : 0
  serverFilter.value = Number.isFinite(nextSid) && nextSid > 0 ? nextSid : undefined
  inboundPage.value = 1
}

function resetInboundFilters() {
  inboundFilterQuery.value = { tokens: [], operation: 'and' }
  serverFilter.value = undefined
  inboundPage.value = 1
}

function normalizedInboundProtocol(row: InboundItem): 'vless' | 'hysteria' | 'tunnel' {
  const p = (row.protocol || '').toLowerCase()
  if (p === 'tunnel' || p === 'dokodemo-door' || row.type === 'tunnel' || row.type === 'forward' || row.type === 'channel') {
    return 'tunnel'
  }
  if (p === 'hysteria') return 'hysteria'
  return 'vless'
}

// 本地过滤（列表数据已全量在本地，按协议筛选）
const filteredInbounds = computed(() => {
  const kw = inboundKeyword.value.trim().toLowerCase()
  return list.value.filter((r) => {
    if (protocolFilter.value && normalizedInboundProtocol(r) !== protocolFilter.value) return false
    if (inboundStatusFilter.value === 'enabled' && !r.enabled) return false
    if (inboundStatusFilter.value === 'disabled' && r.enabled) return false
    if (kw) {
      const hitTag = (r.tag || '').toLowerCase().includes(kw)
      const hitRemark = (r.remark || '').toLowerCase().includes(kw)
      const hitPort = String(r.port ?? '').includes(kw)
      const hitListen = (r.listen || '').toLowerCase().includes(kw)
      if (!hitTag && !hitRemark && !hitPort && !hitListen) return false
    }
    return true
  })
})

watch([protocolFilter, inboundStatusFilter, inboundKeyword, serverFilter], () => {
  inboundPage.value = 1
})

watch([() => filteredInbounds.value.length, inboundSize], ([len, size]) => {
  const maxPage = Math.max(1, Math.ceil(len / Math.max(1, size)))
  if (inboundPage.value > maxPage) inboundPage.value = maxPage
})

const pagedInbounds = computed(() => {
  const start = (inboundPage.value - 1) * inboundSize.value
  return filteredInbounds.value.slice(start, start + inboundSize.value)
})

const inboundColumns: TableColumn[] = [
  { id: 'id', header: '编号' },
  { id: 'inbound', header: '入站' },
  { id: 'server', header: '所属服务器' },
  { id: 'protocol', header: '协议 / 端口' },
  { id: 'transport', header: '传输 / TLS' },
  { id: 'traffic', header: '用量' },
  { id: 'status', header: '状态' },
  { id: 'actions', header: '操作', width: '1%' },
]

type BadgeColor =
  | 'grey'
  | 'green'
  | 'blue'
  | 'red'
  | 'severity-medium'
  | 'severity-neutral'

function inboundChipText(row: InboundItem): string {
  const p = normalizedInboundProtocol(row)
  if (p === 'tunnel') return 'Tunnel'
  if (p === 'hysteria') return 'Hysteria 2'
  return 'VLESS'
}

function inboundChipColor(row: InboundItem): BadgeColor {
  const p = normalizedInboundProtocol(row)
  if (p === 'tunnel') return 'grey'
  if (p === 'hysteria') return 'green'
  return 'blue'
}

function serverName(id: number) {
  return servers.value.find((s) => s.id === id)?.name ?? `#${id}`
}

async function load() {
  loading.value = true
  try {
    // CsSelect 清空时写回 ''，这里统一归一化为「全部服务器」
    const sid = typeof serverFilter.value === 'number' ? serverFilter.value : undefined
    const { data } = await getInbounds(sid)
    if (data.code === 0) list.value = data.data.items
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载入站失败'))
  } finally {
    loading.value = false
  }
}

function syncTabQuery() {
  const query: LocationQueryRaw = { ...route.query }
  if (activeTab.value === 'access_points') query.tab = 'access_points'
  else delete query.tab
  router.replace({ query })
}

// 用量轮询（20s）：只就地回填 up/down/enabled，不整表替换——整行换新会让卡片重建、
// 开关与滚动位置闪动。页面不可见、有弹窗打开或正在保存/加载时跳过。
const USAGE_REFRESH_MS = 20000
let usageTimer: number | undefined
// 写操作在途（启停/删除/保存）：轮询让路，避免把开关状态刷回旧值
const mutating = ref(false)

async function refreshUsage() {
  if (document.visibilityState !== 'visible') return
  if (activeTab.value !== 'inbounds' || loading.value || mutating.value) return
  const sid = typeof serverFilter.value === 'number' ? serverFilter.value : undefined
  try {
    const { data } = await getInbounds(sid)
    if (data.code !== 0) return
    const byId = new Map(list.value.map((r) => [r.id, r]))
    for (const fresh of data.data.items) {
      const row = byId.get(fresh.id)
      if (!row) continue
      row.up = fresh.up
      row.down = fresh.down
      // 配额/到期触发的自动停用发生在后端 cron，就地跟上开关状态
      row.enabled = fresh.enabled
    }
  } catch {
    /* 轮询失败静默：下次进入可见/下次 tick 再试，不弹 toast 打扰 */
  }
}

let initialized = false

onMounted(async () => {
  // 从服务器页跳转进入：?server_id=X 预选过滤
  const q = Number(route.query.server_id)
  if (q > 0) serverFilter.value = q
  await loadServers()
  if (serverFilter.value) {
    const srv = servers.value.find((s) => s.id === serverFilter.value)
    inboundFilterQuery.value = {
      operation: 'and',
      tokens: [
        {
          propertyKey: 'server_id',
          operator: '=',
          value: String(serverFilter.value),
          label: srv?.name || `#${serverFilter.value}`,
        },
      ],
    }
  }
  await Promise.all([load(), loadAccessPoints(), loadPermissionGroups()])
  if (route.query.tab === 'access_points') activeTab.value = 'access_points'
  initialized = true
  syncServerQuery()
  usageTimer = window.setInterval(refreshUsage, USAGE_REFRESH_MS)
})

onUnmounted(() => {
  if (usageTimer !== undefined) window.clearInterval(usageTimer)
  usageTimer = undefined
})

watch(serverFilter, () => {
  if (!initialized) return
  syncServerQuery()
  load()
})

watch(activeTab, () => {
  if (!initialized) return
  syncTabQuery()
})

// ---- 用户接入点（Access Points）统一管理 ----
const apList = ref<UserAccessPoint[]>([])
const apLoading = ref(false)
const apGroups = ref<PermissionGroup[]>([])
const allInbounds = ref<InboundItem[]>([])
const apFilterProperties: PropertyFilterProperty[] = [
  { key: 'group_id', propertyLabel: '权限组', groupValuesLabel: '选择权限组', single: true },
  { key: 'status', propertyLabel: '状态', groupValuesLabel: '选择状态', single: true },
]

const apFilterOptions = computed<PropertyFilterOption[]>(() => [
  { propertyKey: 'group_id', value: 'none', label: '无权限组' },
  ...apGroups.value.map((g) => ({ propertyKey: 'group_id', value: String(g.id), label: g.name })),
  { propertyKey: 'status', value: 'enabled', label: '启用' },
  { propertyKey: 'status', value: 'disabled', label: '停用' },
])

const apFilterQuery = ref<PropertyFilterQuery>({ tokens: [], operation: 'and' })
const apPage = ref(1)
const apSize = ref(10)

const apKeyword = computed(() =>
  apFilterQuery.value.tokens
    .filter((t) => !t.propertyKey)
    .map((t) => t.value.trim())
    .filter(Boolean)
    .join(' '),
)
const apGroupFilter = computed(
  () => apFilterQuery.value.tokens.find((t) => t.propertyKey === 'group_id')?.value || '',
)
const apStatusFilter = computed(
  () => apFilterQuery.value.tokens.find((t) => t.propertyKey === 'status')?.value || '',
)

const hasApFilters = computed(() => apFilterQuery.value.tokens.length > 0)

function onApFilterChange(next: PropertyFilterQuery) {
  apFilterQuery.value = next
  apPage.value = 1
}

function resetApFilters() {
  apFilterQuery.value = { tokens: [], operation: 'and' }
  apPage.value = 1
}

const filteredAccessPoints = computed(() => {
  const kw = apKeyword.value.trim().toLowerCase()
  return apList.value.filter((row) => {
    if (apStatusFilter.value === 'enabled' && !row.enabled) return false
    if (apStatusFilter.value === 'disabled' && row.enabled) return false
    if (apGroupFilter.value === 'none') {
      if (row.permission_group_ids && row.permission_group_ids.length > 0) return false
    } else if (apGroupFilter.value) {
      const gid = Number(apGroupFilter.value)
      if (!row.permission_group_ids?.includes(gid)) return false
    }
    if (kw) {
      const hitName = (row.name || '').toLowerCase().includes(kw)
      const hitRemark = (row.remark || '').toLowerCase().includes(kw)
      const hitTarget = apTargetDesc(row).toLowerCase().includes(kw)
      const hitHost = (row.custom_host || '').toLowerCase().includes(kw)
      if (!hitName && !hitRemark && !hitTarget && !hitHost) return false
    }
    return true
  })
})

watch([apKeyword, apGroupFilter, apStatusFilter], () => {
  apPage.value = 1
})

watch([() => filteredAccessPoints.value.length, apSize], ([len, size]) => {
  const maxPage = Math.max(1, Math.ceil(len / Math.max(1, size)))
  if (apPage.value > maxPage) apPage.value = maxPage
})

const pagedAccessPoints = computed(() => {
  const start = (apPage.value - 1) * apSize.value
  return filteredAccessPoints.value.slice(start, start + apSize.value)
})

const apColumns: TableColumn[] = [
  { id: 'id', header: '编号' },
  { id: 'name', header: '接入点' },
  { id: 'groups', header: '开放权限组' },
  { id: 'target', header: '目标绑定' },
  { id: 'endpoint', header: '连接地址' },
  { id: 'security', header: '安全层' },
  { id: 'status', header: '状态' },
  { id: 'actions', header: '操作', width: '1%' },
]

async function loadPermissionGroups() {
  try {
    const { data } = await getPermissionGroups()
    if (data.code === 0) apGroups.value = data.data.items
  } catch {
    /* 忽略 */
  }
}

function groupName(id: number) {
  return apGroups.value.find((g) => g.id === id)?.name ?? `#${id}`
}

function apGroupTitle(ap: UserAccessPoint): string {
  if (!ap.permission_group_ids || ap.permission_group_ids.length === 0) return '未分配权限组（全员不可见）'
  return ap.permission_group_ids.map((gid) => groupName(gid)).join('、')
}

function apTargetDesc(ap: any): string {
  if (ap.target_type === 'inbound' && ap.target_inbound_tag) {
    if (ap.is_tunnel) {
      const landing = ap.tunnel_landing_desc ? ` → ${ap.tunnel_landing_desc}` : ''
      return `Tunnel → ${ap.target_inbound_tag}${landing}`
    }
    return ap.target_inbound_tag
  }
  return '无'
}

function apTargetColor(ap: any): BadgeColor {
  if (apTargetDesc(ap) === '无') return 'severity-medium'
  if (ap.is_tunnel) return 'grey'
  return 'blue'
}

function apSecurityText(ap: UserAccessPoint): string {
  const sec = (ap.resolved_security || '').toLowerCase()
  if (!sec) return '—'
  if (sec === 'reality') return 'REALITY'
  if (sec === 'tls') return 'TLS'
  return '明文'
}

function apSecurityColor(ap: UserAccessPoint): BadgeColor {
  const sec = (ap.resolved_security || '').toLowerCase()
  if (sec === 'tls') return 'green'
  if (sec === 'reality') return 'blue'
  return 'grey'
}

function apEndpointText(ap: UserAccessPoint): string {
  if (ap.custom_host || ap.custom_port) {
    const h = ap.custom_host || ap.resolved_host || '自动'
    const p = ap.custom_port ? String(ap.custom_port) : (ap.resolved_port ? String(ap.resolved_port) : '自动')
    return `${h}:${p}`
  }
  return ''
}

function apIPVersionLabel(ver?: string): string {
  switch (ver) {
    case 'dual':
      return '双栈'
    case 'ipv4':
      return 'IPv4'
    case 'ipv6':
      return 'IPv6'
    case 'ipv4-prefer':
      return 'IPv4优先'
    case 'ipv6-prefer':
      return 'IPv6优先'
    default:
      return ''
  }
}

async function loadAccessPoints() {
  apLoading.value = true
  try {
    const [res, inbRes] = await Promise.all([getAccessPoints(), getInbounds(undefined)])
    if (res.data.code === 0) apList.value = res.data.data.items
    else toast.error(res.data.message)
    if (inbRes.data.code === 0) allInbounds.value = inbRes.data.data.items
  } catch (e) {
    toast.error(errMsg(e, '加载接入点失败'))
  } finally {
    apLoading.value = false
  }
}

const apDialogOpen = ref(false)
const apEditingItem = ref<UserAccessPoint | null>(null)

function openCreateAccessPoint() {
  apEditingItem.value = null
  apDialogOpen.value = true
}

function openEditAccessPoint(ap: UserAccessPoint) {
  apEditingItem.value = ap
  apDialogOpen.value = true
}

async function toggleAccessPoint(ap: any) {
  try {
    const { data } = await updateAccessPoint(ap.id, {
      name: ap.name,
      enabled: !ap.enabled,
      custom_host: ap.custom_host,
      custom_port: ap.custom_port || 0,
      client_tls: ap.client_tls ?? null,
      remark: ap.remark || '',
      target_type: ap.target_type,
      target_inbound_id: ap.target_inbound_id,
    })
    if (data.code === 0) {
      toast.success(ap.enabled ? '接入点已停用' : '接入点已启用')
      loadAccessPoints()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  }
}

// ---- 新增 / 编辑（跳转独立全页表单） ----
function openCreate() {
  const sid = typeof serverFilter.value === 'number' ? serverFilter.value : undefined
  void router.push({
    name: 'admin.node-create',
    query: sid ? { server_id: String(sid) } : {},
  })
}

function openEdit(row: InboundItem) {
  const sid = typeof serverFilter.value === 'number' ? serverFilter.value : undefined
  void router.push({
    name: 'admin.node-edit',
    params: { id: row.id },
    query: sid ? { server_id: String(sid) } : {},
  })
}

// ---- 启用 ----
async function toggle(row: InboundItem) {
  // 与用量轮询互斥：否则轮询可能在 toggle 请求在途时把开关刷回旧值
  mutating.value = true
  try {
    const { data } = await toggleInbound(row.id)
    if (data.code === 0) {
      toast.success(row.enabled ? '已停用' : '已启用')
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  } finally {
    mutating.value = false
  }
}

function transportOf(row: any): string {
  try {
    const ss = JSON.parse(row.stream_settings || '{}')
    return `${ss.network || '—'}/${ss.security || '—'}`
  } catch {
    return '—'
  }
}

const BYTES_PER_GB = 1024 * 1024 * 1024
const RESET_TEXT: Record<string, string> = { daily: '每天重置', weekly: '每周重置', monthly: '每月重置' }

// 本周期已用字节：inbounds.up/down 由 agent 的 inbound>>> 计数器累计，
// 口径与限额判定完全一致（都按字节比配额），tunnel 入站同样计数。
function usedBytes(row: InboundItem): number {
  return (row.up || 0) + (row.down || 0)
}

function quotaBytes(row: InboundItem): number {
  return (row.total_gb || 0) * BYTES_PER_GB
}

function usagePercent(row: InboundItem): number {
  const quota = quotaBytes(row)
  if (quota <= 0) return 0
  return Math.min(100, Math.round((usedBytes(row) / quota) * 100))
}

// 停用原因：cron 自动停用不写标记，只能按同一口径反推（与后端 QuotaExhausted 对齐）。
// 没有这层提示时，超额/到期入站在列表上与「管理员手动停用」长得一模一样。
function stopReason(row: InboundItem): string {
  if (row.enabled) return ''
  if (row.total_gb && usedBytes(row) >= quotaBytes(row)) return '超额停用'
  if (row.expiry_time && new Date(row.expiry_time).getTime() <= Date.now()) return '到期停用'
  return ''
}

function resetTextOf(row: InboundItem): string {
  return (row.traffic_reset && RESET_TEXT[row.traffic_reset]) || '不自动重置'
}

function inboundTrafficTitle(row: InboundItem): string {
  const parts = [row.total_gb ? `已用 ${usagePercent(row)}%` : '不限流量', resetTextOf(row)]
  if (row.expiry_time) {
    parts.push(`到期：${formatDateOnly(row.expiry_time)}`)
  }
  return parts.join('｜')
}
</script>

<template>
  <CsPage>
    <CsTabs v-model="activeTab" :tabs="tabs" aria-label="入站与接入点">
      <!-- ==================== Tab 1: 入站 (Inbounds) ==================== -->
      <div v-if="activeTab === 'inbounds'" class="nodes-tab-body">
        <CsToolbar>
          <CsPropertyFilter
            v-model:query="inboundFilterQuery"
            class="nodes-filter"
            :filtering-properties="inboundFilterProperties"
            :filtering-options="inboundFilterOptions"
            filtering-placeholder="按服务器、协议、状态筛选，或搜索标签 / 备注 / 端口"
            inline-tokens
            @change="onInboundFilterChange"
            @clear-all="resetInboundFilters"
          />
          <CsButton
            v-if="isMobile"
            class="nodes-refresh-inline"
            variant="icon"
            icon-name="refresh"
            aria-label="刷新"
            @click="load"
          />
          <CsButton
            v-if="isMobile"
            class="nodes-add-inline"
            variant="primary"
            icon-name="add-plus"
            aria-label="新增入站"
            @click="openCreate"
          />
          <template #actions>
            <template v-if="!isMobile">
              <CsButton icon-name="refresh" @click="load">刷新</CsButton>
              <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新增入站</CsButton>
            </template>
          </template>
        </CsToolbar>

        <CsContainer>
          <template #header>
            <div class="nodes-list-head">
              <span class="nodes-list-title">
                <CsHeader variant="h2">入站列表</CsHeader>
              </span>
              <TipIcon
                content="在此为 Xray 服务器配置入站：VLESS / Hysteria 2 代理入站支持多源复用（同时承载用户与链式中继），Tunnel 入站用于端口转发与多级穿透。新增/编辑/停用后自动生成配置推送到服务器（离线保存，上线补推）。"
              />
              <span class="nodes-list-count">共 {{ filteredInbounds.length }} 个入站</span>
            </div>
          </template>
          <CsTable
            :wrap-lines="false"
            track-by="id"
            :items="pagedInbounds"
            :columns="inboundColumns"
            :loading="loading"
            loading-text="加载中…"
            :empty-text="
              hasInboundFilters
                ? '未找到匹配当前筛选的入站'
                : '尚未为任何服务器添加入站，点击右上角「新增入站」开始配置。'
            "
          >
            <template #cell-id="{ row }">
              <span class="row-id">#{{ row.id }}</span>
            </template>

            <template #cell-inbound="{ row }">
              <div class="name-cell">
                <div class="name-cell-main">
                  <button
                    type="button"
                    class="name-link-btn"
                    :class="{ 'is-muted': !row.enabled }"
                    title="点击编辑入站"
                    @click="openEdit(row)"
                  >
                    <HighlightText :text="row.tag" :keyword="inboundKeyword" />
                  </button>
                </div>
                <div v-if="row.remark" class="row-remark" :title="row.remark">
                  备注：<HighlightText :text="row.remark" :keyword="inboundKeyword" />
                </div>
              </div>
            </template>

            <template #cell-server="{ row }">
              <span :class="{ 'cell-muted': !row.enabled }">{{ serverName(row.server_id) }}</span>
            </template>

            <template #cell-protocol="{ row }">
              <div class="proto-cell">
                <CsBadge :color="inboundChipColor(row)">{{ inboundChipText(row) }}</CsBadge>
                <template v-if="isUdsListen(row.listen)">
                  <CsBadge color="grey">UDS</CsBadge>
                  <span
                    class="cell-mono uds-path-cell"
                    :class="{ 'cell-muted': !row.enabled }"
                    :title="row.listen"
                  >
                    <HighlightText :text="row.listen" :keyword="inboundKeyword" />
                  </span>
                </template>
                <span v-else class="cell-mono" :class="{ 'cell-muted': !row.enabled }">:<HighlightText :text="row.port" :keyword="inboundKeyword" /></span>
              </div>
            </template>

            <template #cell-transport="{ row }">
              <span class="cell-mono" :class="{ 'cell-muted': !row.enabled }">{{ transportOf(row) }}</span>
            </template>

            <template #cell-traffic="{ row }">
              <div class="traffic-cell" :title="inboundTrafficTitle(row)">
                <CsProgressRing
                  v-if="row.total_gb"
                  :value="usedBytes(row) > 0 ? usagePercent(row) : 0"
                  :status="usagePercent(row) > 90 ? 'error' : 'normal'"
                />
                <span class="traffic-text cell-mono" :class="{ 'cell-muted': !row.enabled }">
                  <strong>{{ formatBytes(usedBytes(row)) }}</strong> /
                  {{ row.total_gb ? formatBytes(quotaBytes(row)) : '不限' }}
                </span>
              </div>
            </template>

            <template #cell-status="{ row }">
              <div class="status-cell">
                <CsTooltip :content="row.enabled ? '已启用，点击禁用' : '已禁用，点击启用'">
                  <CsToggle
                    :model-value="row.enabled"
                    :aria-label="`启用入站 ${row.tag}`"
                    @change="toggle(row)"
                  />
                </CsTooltip>
                <CsBadge v-if="stopReason(row)" color="red">{{ stopReason(row) }}</CsBadge>
              </div>
            </template>

            <template #cell-actions="{ row }">
              <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
            </template>
          </CsTable>

          <template #footer>
            <CsPaginationBar
              v-if="filteredInbounds.length > 0"
              v-model:current-page="inboundPage"
              v-model:page-size="inboundSize"
              :total="filteredInbounds.length"
              :page-sizes="[10, 20, 50, 100]"
              show-total
              show-page-sizes
              @size-change="inboundPage = 1"
            />
          </template>
        </CsContainer>
      </div>

      <!-- ==================== Tab 2: 用户接入点 (Access Points) ==================== -->
      <div v-else class="nodes-tab-body">
        <CsToolbar>
          <CsPropertyFilter
            v-model:query="apFilterQuery"
            class="nodes-filter"
            :filtering-properties="apFilterProperties"
            :filtering-options="apFilterOptions"
            filtering-placeholder="按权限组、状态筛选，或搜索名称 / 备注 / 目标"
            inline-tokens
            @change="onApFilterChange"
            @clear-all="resetApFilters"
          />
          <CsButton
            v-if="isMobile"
            class="nodes-refresh-inline"
            variant="icon"
            icon-name="refresh"
            aria-label="刷新"
            @click="loadAccessPoints"
          />
          <CsButton
            v-if="isMobile"
            class="nodes-add-inline"
            variant="primary"
            icon-name="add-plus"
            aria-label="新建接入点"
            @click="openCreateAccessPoint"
          />
          <template #actions>
            <template v-if="!isMobile">
              <CsButton icon-name="refresh" @click="loadAccessPoints">刷新</CsButton>
              <CsButton variant="primary" icon-name="add-plus" @click="openCreateAccessPoint">新建接入点</CsButton>
            </template>
          </template>
        </CsToolbar>

        <CsContainer>
          <template #header>
            <div class="nodes-list-head">
              <span class="nodes-list-title">
                <CsHeader variant="h2">接入点分发列表</CsHeader>
              </span>
              <TipIcon
                content="接入点是用户订阅中实际看到的「节点」，通过白名单权限组控制哪些权限组可见。接入点可直接绑定入站，亦可在拓扑中参与链式转发中转。"
              />
              <span class="nodes-list-count">共 {{ filteredAccessPoints.length }} 个接入点</span>
            </div>
          </template>
          <CsTable
            :wrap-lines="false"
            track-by="id"
            :items="pagedAccessPoints"
            :columns="apColumns"
            :loading="apLoading"
            loading-text="加载中…"
            :empty-text="
              hasApFilters
                ? '未找到匹配当前筛选的接入点'
                : '尚未创建任何接入点。新建后即可作为用户订阅的入口（订阅仅从接入点生成）。'
            "
          >
            <template #cell-id="{ row }">
              <span class="row-id">#{{ row.id }}</span>
            </template>

            <template #cell-name="{ row }">
              <div class="name-cell">
                <div class="name-cell-main">
                  <button
                    type="button"
                    class="name-link-btn"
                    :class="{ 'is-muted': !row.enabled }"
                    title="点击编辑接入点"
                    @click="openEditAccessPoint(row)"
                  >
                    <HighlightText :text="row.name" :keyword="apKeyword" />
                  </button>
                </div>
                <div v-if="row.remark" class="row-remark" :title="row.remark">
                  备注：<HighlightText :text="row.remark" :keyword="apKeyword" />
                </div>
              </div>
            </template>

            <template #cell-target="{ row }">
              <CsBadge
                :color="apTargetColor(row)"
                :title="apTargetDesc(row) === '无' ? '未绑定入站（可在编辑或拓扑中连线）' : undefined"
              >
                <HighlightText :text="apTargetDesc(row)" :keyword="apKeyword" />
              </CsBadge>
            </template>

            <template #cell-endpoint="{ row }">
              <div class="endpoint-cell">
                <span v-if="apEndpointText(row)" class="cell-mono" :class="{ 'cell-muted': !row.enabled }">
                  <HighlightText :text="apEndpointText(row)" :keyword="apKeyword" />
                </span>
                <span v-else class="cell-muted">自动继承</span>
                <CsBadge
                  v-if="apIPVersionLabel(row.ip_version)"
                  :color="row.enabled ? 'blue' : 'grey'"
                  :title="`ip-version: ${row.ip_version}`"
                >
                  {{ apIPVersionLabel(row.ip_version) }}
                </CsBadge>
              </div>
            </template>

            <template #cell-security="{ row }">
              <CsBadge
                v-if="row.resolved_security"
                :color="apSecurityColor(row)"
              >
                {{ apSecurityText(row) }}
              </CsBadge>
              <span v-else class="cell-muted">—</span>
            </template>

            <template #cell-groups="{ row }">
              <div class="ap-group-badges" :title="apGroupTitle(row)">
                <template v-if="row.permission_group_ids && row.permission_group_ids.length > 0">
                  <CsBadge
                    v-for="gid in row.permission_group_ids.slice(0, 3)"
                    :key="gid"
                    color="blue"
                  >
                    {{ groupName(gid) }}
                  </CsBadge>
                  <CsBadge v-if="row.permission_group_ids.length > 3" color="grey">
                    +{{ row.permission_group_ids.length - 3 }}
                  </CsBadge>
                </template>
                <CsBadge v-else color="severity-medium">无</CsBadge>
              </div>
            </template>

            <template #cell-status="{ row }">
              <div class="status-cell">
                <CsTooltip :content="row.enabled ? '已启用，点击禁用' : '已禁用，点击启用'">
                  <CsToggle
                    :model-value="row.enabled"
                    :aria-label="`启用接入点 ${row.name}`"
                    @change="toggleAccessPoint(row)"
                  />
                </CsTooltip>
              </div>
            </template>

            <template #cell-actions="{ row }">
              <CsButton :wrap-text="false" @click="openEditAccessPoint(row)">编辑</CsButton>
            </template>
          </CsTable>

          <template #footer>
            <CsPaginationBar
              v-if="filteredAccessPoints.length > 0"
              v-model:current-page="apPage"
              v-model:page-size="apSize"
              :total="filteredAccessPoints.length"
              :page-sizes="[10, 20, 50, 100]"
              show-total
              show-page-sizes
              @size-change="apPage = 1"
            />
          </template>
        </CsContainer>

        <!-- 新建/编辑用户接入点（右侧停靠抽屉） -->
        <AccessPointDialog
          v-model="apDialogOpen"
          :access-point="apEditingItem"
          :servers="servers"
          :inbounds="allInbounds"
          :permission-groups="apGroups"
          @saved="loadAccessPoints"
          @deleted="loadAccessPoints"
        />
      </div>
    </CsTabs>
  </CsPage>
</template>

<style scoped lang="scss">
/* CsTabs 内容区默认只有上 16px 内边距（左右为 0），这里补工具栏与列表之间的 20px */
.nodes-tab-body {
  display: flex;
  flex-direction: column;
  gap: 20px;
  min-inline-size: 0;
}

.row-id {
  flex: none;
  font-family: var(--x-font-mono);
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.name-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.name-cell-main {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.name-link-btn {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  font-family: inherit;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
  text-align: start;
  cursor: pointer;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
    text-decoration: underline;
  }

  &.is-muted {
    color: var(--color-text-status-inactive-fqjc97, #656871);
  }
}

.row-remark {
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.proto-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  vertical-align: middle;
}

.uds-path-cell {
  display: inline-block;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.traffic-cell {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  vertical-align: middle;
}





.traffic-text {
  font-variant-numeric: tabular-nums;
}

.endpoint-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  vertical-align: middle;
}

.status-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  vertical-align: middle;
}

.ap-group-badges {
  display: inline-flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: 4px;
}

.nodes-filter {
  flex: 1 1 260px;
  max-inline-size: 560px;
  min-inline-size: 0;
}

:deep(.cs-toolbar) {
  align-items: flex-start;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
    align-items: flex-start;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .nodes-filter {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .nodes-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
    margin-block-start: 2px;
  }

  .nodes-add-inline {
    flex: 0 0 auto;
  }
}

.nodes-list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  min-inline-size: 0;

  .nodes-list-title {
    display: inline-flex;
    flex: 0 0 auto;
    min-inline-size: 0;
  }
}

.nodes-list-count {
  margin-inline-start: auto;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
</style>
