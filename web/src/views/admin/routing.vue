<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  toast,
  CsBadge,
  CsButton,
  CsContainer,
  CsHeader,
  CsInput,
  CsLink,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsTable,
  CsTabs,
  CsToggle,
  CsToolbar,
  CsTooltip,
  type BadgeColor,
  type TabItem,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import HighlightText from '@/components/base/HighlightText.vue'
import RoutingRuleEditor from './servers/RoutingRuleEditor.vue'
import TopologyCanvas from '@/components/topology/TopologyCanvas.vue'
import {
  getServerOutbounds,
  getServerRoutingRules,
  getTopology,
  reorderServerRoutingRules,
  updateServer,
  updateServerRoutingRule,
  type ServerOutbound,
  type ServerRoutingRule,
  type TopologyData,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useServerInbounds, useServerScope } from '@/composables/useServerScope'

const route = useRoute()
const router = useRouter()

const isMobile = useMediaQuery(MQ.tablet)

const { servers, serverFilter, currentServer, serverLoading, loadServers, syncServerQuery } =
  useServerScope()
const { inboundTags, ownerTagOf, loadServerInbounds } = useServerInbounds(serverFilter)

const serverOptions = computed(() =>
  servers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id }))
)

// CsSelect 的 v-model 类型是 string | number，这里显式收窄。
function onServerFilterChange(value: string | number | (string | number)[] | '') {
  const raw = Array.isArray(value) ? value[0] : value
  const id = Number(raw)
  serverFilter.value = Number.isFinite(id) && id > 0 ? id : undefined
}

// ---- 顶层 Tab：拓扑图 / 路由规则 ----
const activeTab = ref<'topology' | 'rules'>('topology')

const tabItems: TabItem[] = [
  { id: 'topology', label: '拓扑图' },
  { id: 'rules', label: '路由规则' },
]

function onTabChange(detail: { activeTabId: string }) {
  activeTab.value = detail.activeTabId === 'rules' ? 'rules' : 'topology'
}

// ---- 路由匹配策略（随服务器切换，位于路由表格上方） ----
// 出站域名解析策略（freedom settings.domainStrategy）不在此处：它是出站级属性，
// 唯一入口是出站管理页的编辑面板。
const routingDomainStrategy = ref('AsIs')
const strategySaving = ref(false)

const domainStrategyOptions = [
  { label: 'AsIs（仅按原始请求匹配）', value: 'AsIs' },
  { label: 'IPIfNonMatch（域名未命中则解析 IP 再匹配）', value: 'IPIfNonMatch' },
  { label: 'IPOnDemand（遇 IP 规则立即解析）', value: 'IPOnDemand' },
]

function onDomainStrategyChange(value: string | number | (string | number)[] | '') {
  routingDomainStrategy.value = Array.isArray(value) ? String(value[0] ?? '') : String(value)
}

watch(currentServer, (s) => {
  if (s) {
    routingDomainStrategy.value = s.routing_domain_strategy || 'AsIs'
  }
})

interface RuleChip {
  label: string
  value: string
  full: string
}

const VISIBLE_RULE_CHIP_LIMIT = 4

type EffectiveRoutingRule = ServerRoutingRule & {
  /** 派生自四层直通：可编辑（改指向/加条件/调优先级），不可删除 */
  ownerInboundTag?: string
  inboundTagList: string[]
  visibleChips: RuleChip[]
  hiddenCount: number
  hiddenTooltip: string
}

// 出站列表作为路由规则编辑器的目标出站选项来源；出站对象的增删改在「出站管理」页。
const outbounds = ref<ServerOutbound[]>([])
const outboundTags = computed(() => outbounds.value.map((o) => o.tag))

async function loadOutboundOptions() {
  if (!serverFilter.value) {
    outbounds.value = []
    return
  }
  try {
    const { data } = await getServerOutbounds(serverFilter.value)
    if (data.code === 0) outbounds.value = data.data.items
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载出站选项失败'))
  }
}

async function saveRoutingStrategy() {
  if (!currentServer.value) return
  strategySaving.value = true
  try {
    const { data } = await updateServer(currentServer.value.id, {
      routing_domain_strategy: routingDomainStrategy.value,
    })
    if (data.code === 0) {
      toast.success('路由匹配策略已更新，下次配置推送生效')
      const s = currentServer.value
      if (s) {
        s.routing_domain_strategy = routingDomainStrategy.value
      }
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存路由匹配策略失败'))
  } finally {
    strategySaving.value = false
  }
}

// 辅助：将多行或逗号分隔的文本拆解为数组
function parseTagList(val?: string): string[] {
  if (!val) return []
  return val.split(/[\n,]+/).map((s) => s.trim()).filter(Boolean)
}

function buildRuleChips(r: ServerRoutingRule): RuleChip[] {
  const chips: RuleChip[] = []
  if (r.rule_json?.trim()) {
    chips.push({ label: 'JSON', value: '自定义规则', full: '自定义 JSON 规则' })
  }
  for (const item of parseTagList(r.domain)) {
    chips.push({ label: '域名', value: item, full: `域名: ${item}` })
  }
  for (const item of parseTagList(r.ip)) {
    chips.push({ label: 'IP', value: item, full: `IP: ${item}` })
  }
  if (r.port?.trim()) {
    const port = r.port.trim()
    chips.push({ label: '端口', value: port, full: `端口: ${port}` })
  }
  if (r.network?.trim()) {
    const net = r.network.trim().toUpperCase()
    chips.push({ label: '网络', value: net, full: `网络: ${net}` })
  }
  for (const p of parseTagList(r.protocol)) {
    chips.push({ label: '协议', value: p, full: `协议: ${p}` })
  }
  return chips
}

function outboundBadgeColor(tag: string): BadgeColor {
  if (tag === 'direct') return 'green'
  if (tag === 'blocked' || tag === 'blackhole') return 'red'
  return 'blue'
}

// ---- 路由规则 ----
const routingRules = ref<ServerRoutingRule[]>([])
const routingLoading = ref(false)
const ruleEditorOpen = ref(false)
const ruleEditing = ref<ServerRoutingRule | null>(null)
const ruleKeyword = ref('')
const hasRuleFilters = computed(() => Boolean(ruleKeyword.value.trim()))

const routingColumns: TableColumn[] = [
  { id: 'inbound', header: '来源入站' },
  { id: 'rules', header: '匹配规则' },
  { id: 'outbound', header: '目标出站' },
  { id: 'remark', header: '备注' },
  { id: 'enabled', header: '启用' },
  { id: 'actions', header: '操作', width: '1%' },
]

// 筛选/搜索或加载中禁用拖拽——部分视图下「插到哪」没有确定语义。
const reorderEnabled = computed(
  () => Boolean(serverFilter.value) && !routingLoading.value && !hasRuleFilters.value,
)

let routingReorderSaving = false
async function onRoutingReorder(detail: TableReorderDetail<EffectiveRoutingRule>) {
  if (!serverFilter.value || routingReorderSaving) return
  const snapshot = [...routingRules.value]
  const byId = new Map(snapshot.map((r) => [r.id, r]))
  const orderedIds = detail.orderedKeys.map(Number)
  const next = orderedIds.map((id) => byId.get(id)).filter((r): r is ServerRoutingRule => Boolean(r))
  if (next.length !== snapshot.length) return
  routingRules.value = next
  routingReorderSaving = true
  try {
    const { data } = await reorderServerRoutingRules(serverFilter.value, orderedIds)
    if (data.code !== 0) {
      routingRules.value = snapshot
      toast.error(data.message || '保存排序失败，已恢复原顺序')
    }
  } catch (err) {
    routingRules.value = snapshot
    toast.error(errMsg(err, '保存排序失败，已恢复原顺序'))
  } finally {
    routingReorderSaving = false
  }
}

const displayRoutingRules = computed<EffectiveRoutingRule[]>(() =>
  routingRules.value.map((r) => {
    const chips = buildRuleChips(r)
    const hidden = chips.slice(VISIBLE_RULE_CHIP_LIMIT)
    return {
      ...r,
      ownerInboundTag: r.owner_inbound_id ? ownerTagOf.value[r.owner_inbound_id] || '' : '',
      inboundTagList: parseTagList(r.inbound_tag),
      visibleChips: chips.slice(0, VISIBLE_RULE_CHIP_LIMIT),
      hiddenCount: hidden.length,
      hiddenTooltip: hidden.map((c) => c.full).join('、'),
    }
  })
)

const filteredRoutingRules = computed<EffectiveRoutingRule[]>(() => {
  const kw = ruleKeyword.value.trim().toLowerCase()
  return displayRoutingRules.value.filter((row) => {
    if (kw) {
      const haystack = [
        row.inbound_tag,
        row.outbound_tag,
        row.domain,
        row.ip,
        row.port,
        row.protocol,
        row.network,
        row.remark,
        row.rule_json,
        row.ownerInboundTag,
      ]
        .filter(Boolean)
        .join('\n')
        .toLowerCase()
      if (!haystack.includes(kw)) return false
    }
    return true
  })
})

const ruleEmptyText = computed(() => {
  if (!serverFilter.value) return '请在上方选择目标服务器'
  if (hasRuleFilters.value) return '没有匹配的路由规则'
  return '该服务器暂无路由规则，点击右上角「新增规则」'
})

async function loadRouting() {
  if (!serverFilter.value) {
    routingRules.value = []
    return
  }
  routingLoading.value = true
  try {
    const { data } = await getServerRoutingRules(serverFilter.value)
    if (data.code === 0) routingRules.value = data.data.items
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载路由规则失败'))
  } finally {
    routingLoading.value = false
  }
}

function openRuleCreate() {
  ruleEditing.value = null
  ruleEditorOpen.value = true
}

function openRuleEdit(row: EffectiveRoutingRule) {
  ruleEditing.value = row
  ruleEditorOpen.value = true
}

async function toggleRule(row: EffectiveRoutingRule) {
  if (!serverFilter.value) return
  try {
    const { data } = await updateServerRoutingRule(serverFilter.value, row.id, { enabled: !row.enabled })
    if (data.code === 0) {
      toast.success(data.data.rule.enabled ? '已启用' : '已停用')
      loadRouting()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  }
}

function goOutbounds() {
  router.push({
    path: '/admin/outbounds',
    query: serverFilter.value ? { server_id: String(serverFilter.value) } : {},
  })
}

// ---- 服务器切换：重载表格数据（保留 view/tab 等其他 query） ----
let initialized = false
watch(serverFilter, (v) => {
  if (!initialized) return
  ruleKeyword.value = ''
  syncServerQuery()
  if (!v) {
    outbounds.value = []
    routingRules.value = []
  }
  loadOutboundOptions()
  loadRouting()
  loadServerInbounds()
})

async function reloadTable() {
  await loadServers()
  await Promise.all([loadOutboundOptions(), loadRouting(), loadServerInbounds()])
}

// ---- T8：画布视图 ----
const topology = ref<TopologyData | null>(null)

async function loadTopology() {
  try {
    const { data } = await getTopology()
    if (data.code === 0) topology.value = data.data
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载拓扑失败'))
  }
}

watch(activeTab, (tab) => {
  if (tab === 'topology') loadTopology()
})

// 双击画布盒子 → 跳转服务器详情页
function openServer(serverId: number) {
  void router.push({ name: 'admin.server-detail', params: { id: serverId } })
}

function openInboundCreateForServer(serverId: number) {
  openServer(serverId)
}

onMounted(async () => {
  // 旧深链兼容：出站 Tab 已拆成独立页面。
  if (route.query.tab === 'outbounds') {
    const query: LocationQueryRaw = { ...route.query }
    delete query.tab
    router.replace({ path: '/admin/outbounds', query })
    return
  }

  const q = Number(route.query.server_id)
  if (q > 0) {
    serverFilter.value = q
    activeTab.value = 'rules'
  }
  if (route.query.view === 'table' || route.query.tab === 'rules' || route.query.tab === 'settings') {
    activeTab.value = 'rules'
  } else if (route.query.view === 'canvas' || route.query.tab === 'topology') {
    activeTab.value = 'topology'
  } else if (isMobile.value) {
    activeTab.value = 'rules'
  }

  await loadServers()
  await Promise.all([loadOutboundOptions(), loadRouting(), loadServerInbounds()])
  initialized = true
  syncServerQuery()
  if (activeTab.value === 'topology') {
    await loadTopology()
  }
})
</script>

<template>
  <CsPage>
    <CsTabs :model-value="activeTab" :tabs="tabItems" aria-label="拓扑图与路由规则" @change="onTabChange">
      <!-- Tab 1: 拓扑图 -->
      <div v-if="activeTab === 'topology'" class="routing-tab-body">
        <CsToolbar>
          <span class="topo-count">共 {{ topology?.servers?.length || 0 }} 台服务器</span>
          <CsButton
            v-if="isMobile"
            class="routing-refresh-inline"
            variant="icon"
            icon-name="refresh"
            aria-label="刷新"
            @click="loadTopology"
          />
          <template #actions>
            <CsButton v-if="!isMobile" icon-name="refresh" @click="loadTopology">刷新</CsButton>
          </template>
        </CsToolbar>

        <TopologyCanvas
          :topology="topology"
          :editable="true"
          @changed="loadTopology"
          @open-server="openServer"
          @open-create-inbound="openInboundCreateForServer"
        />
      </div>

      <!-- Tab 2: 路由规则（服务器 + 搜索栏 → 全局策略 → 路由规则表格） -->
      <div v-else class="routing-tab-body">
        <CsSpaceBetween size="m">
          <CsToolbar class="rule-toolbar">
            <CsSelect
              :model-value="serverFilter ?? null"
              :options="serverOptions"
              :loading="serverLoading"
              placeholder="选择目标服务器"
              aria-label="选择目标服务器"
              class="server-filter"
              @change="onServerFilterChange"
            />
            <CsInput
              v-model="ruleKeyword"
              placeholder="搜索入站 / 出站 / 域名 / IP / 备注"
              clearable
              prefix-icon="search"
              class="rule-filter-search"
            />
            <CsButton
              v-if="isMobile"
              class="routing-refresh-inline"
              variant="icon"
              icon-name="refresh"
              aria-label="刷新"
              @click="reloadTable"
            />
            <template #actions>
              <CsButton v-if="!isMobile" icon-name="refresh" @click="reloadTable">刷新</CsButton>
            </template>
          </CsToolbar>

          <CsContainer v-if="currentServer">
            <template #header>
              <CsHeader
                variant="h2"
                :description="`配置「${currentServer.name}」的全局路由匹配策略，保存后下次推送生效。`"
              >
                全局策略
              </CsHeader>
            </template>

            <div class="global-policy-row">
              <div class="policy-field">
                <div class="policy-label">
                  <span>路由匹配策略</span>
                  <TipIcon
                    content="Xray 路由规则匹配阶段的域名与 IP 解析策略，作用于全部路由规则。freedom 出站自身的连接域名解析策略在出站管理页的出站列表内设置。"
                  />
                </div>
                <CsSelect
                  :model-value="routingDomainStrategy"
                  :options="domainStrategyOptions"
                  aria-label="路由匹配策略"
                  @change="onDomainStrategyChange"
                />
              </div>

              <div class="policy-action">
                <CsButton
                  variant="primary"
                  :loading="strategySaving"
                  icon-name="check"
                  @click="saveRoutingStrategy"
                >
                  保存策略
                </CsButton>
              </div>
            </div>

            <p class="policy-hint">
              未命中任何路由规则的流量默认走首个出站，请在
              <CsLink @follow="goOutbounds">出站管理</CsLink>
              中将默认 freedom 出口置于首位。
            </p>
          </CsContainer>

          <CsContainer>
            <template #header>
              <CsHeader variant="h2" description="按列表自上而下依次匹配（首条命中生效），拖拽首列可调整顺序。">
                路由规则列表
                <template #actions>
                  <CsButton
                    variant="primary"
                    :disabled="!serverFilter"
                    icon-name="add-plus"
                    @click="openRuleCreate"
                  >
                    新增规则
                  </CsButton>
                </template>
              </CsHeader>
            </template>
            <CsTable
              :wrap-lines="false"
              track-by="id"
              :items="filteredRoutingRules"
              :columns="routingColumns"
              :loading="routingLoading"
              loading-text="加载中…"
              :empty-text="ruleEmptyText"
              :draggable-rows="reorderEnabled"
              drag-handle-label="拖拽调整路由规则匹配顺序"
              aria-label="路由规则列表"
              @reorder="onRoutingReorder"
            >
              <template #cell-inbound="{ row }">
                <div v-if="row.inboundTagList.length" class="chip-container" :class="{ 'is-muted': !row.enabled }">
                  <span v-for="tag in row.inboundTagList" :key="tag" class="tag-chip">
                    <HighlightText :text="tag" :keyword="ruleKeyword" />
                  </span>
                </div>
                <span v-else class="cell-muted">全部入站</span>
              </template>

              <template #cell-rules="{ row }">
                <div v-if="row.visibleChips.length" class="chip-container" :class="{ 'is-muted': !row.enabled }">
                  <span
                    v-for="(chip, idx) in row.visibleChips"
                    :key="idx"
                    class="rule-chip"
                    :title="chip.full"
                  >
                    <span class="rule-chip-label">{{ chip.label }}</span>
                    <span class="rule-chip-value">
                      <HighlightText :text="chip.value" :keyword="ruleKeyword" />
                    </span>
                  </span>
                  <CsTooltip v-if="row.hiddenCount > 0" :content="row.hiddenTooltip">
                    <span class="rule-chip rule-chip--more">+{{ row.hiddenCount }}</span>
                  </CsTooltip>
                </div>
                <span v-else class="cell-muted">全部流量</span>
              </template>

              <template #cell-outbound="{ row }">
                <div class="outbound-cell" :class="{ 'is-muted': !row.enabled }">
                  <CsBadge :color="outboundBadgeColor(row.outbound_tag)">
                    <HighlightText :text="row.outbound_tag" :keyword="ruleKeyword" />
                  </CsBadge>
                  <CsBadge v-if="row.owner_inbound_id" color="grey">系统直通</CsBadge>
                </div>
              </template>

              <template #cell-remark="{ row }">
                <span
                  v-if="row.remark"
                  class="row-remark-cell"
                  :class="{ 'cell-muted': !row.enabled }"
                  :title="row.remark"
                >
                  <HighlightText :text="row.remark" :keyword="ruleKeyword" />
                </span>
                <span v-else class="cell-muted">—</span>
              </template>

              <template #cell-enabled="{ row }">
                <CsTooltip
                  :disabled="!row.owner_inbound_id"
                  :content="`随 Tunnel 入站「${row.ownerInboundTag || '#' + row.owner_inbound_id}」自动维护，不可单独启停`"
                >
                  <CsToggle
                    :model-value="row.enabled"
                    :disabled="!!row.owner_inbound_id"
                    aria-label="启用此路由规则"
                    @change="toggleRule(row)"
                  />
                </CsTooltip>
              </template>

              <template #cell-actions="{ row }">
                <CsButton :wrap-text="false" @click="openRuleEdit(row)">编辑</CsButton>
              </template>
            </CsTable>
          </CsContainer>
        </CsSpaceBetween>
      </div>
    </CsTabs>

    <!-- 路由规则编辑器（右侧停靠抽屉） -->
    <RoutingRuleEditor
      v-model:visible="ruleEditorOpen"
      :server-id="serverFilter ?? 0"
      :rule="ruleEditing"
      :outbound-tags="outboundTags"
      :inbound-tags="inboundTags"
      @saved="loadRouting"
    />
  </CsPage>
</template>

<style scoped lang="scss">
.routing-tab-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-m-k69v02, 16px);
}

.server-filter {
  flex: 0 0 220px;
  inline-size: 220px;
}

.global-policy-row {
  display: grid;
  grid-template-columns: minmax(260px, 1fr) auto;
  gap: var(--space-m-k69v02, 16px);
  align-items: end;
}

.policy-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-inline-size: 0;
}

.policy-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  font-weight: 500;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.policy-action {
  display: flex;
  justify-content: flex-end;
}

.policy-hint {
  margin: var(--space-xs-m9b7jf, 8px) 0 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.chip-container {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  align-items: center;

  &.is-muted {
    opacity: 0.6;
  }
}
.tag-chip,
.rule-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  line-height: 1.4;
  font-variant-numeric: tabular-nums;
  color: var(--color-text-body-default-b2us04, #0f141a);
  background: var(--color-background-cell-shaded-twxsbz);
  border: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
  padding: 1px 6px;
  border-radius: 4px;
  white-space: nowrap;
}
.rule-chip-label {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}
.rule-chip-value {
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.rule-chip--more {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  cursor: default;
}
.outbound-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;

  &.is-muted {
    opacity: 0.6;
  }
}
.row-remark-cell {
  display: inline-block;
  max-width: 180px;
  vertical-align: middle;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.topo-count {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.rule-filter-search {
  flex: 0 1 300px;
  inline-size: 300px;
  min-inline-size: 160px;
}

@media (max-width: $bp-tablet-max) {
  .global-policy-row {
    grid-template-columns: 1fr;
  }

  .policy-action {
    justify-content: flex-start;
  }

  .server-filter {
    flex: 1 1 100%;
    inline-size: 100%;
  }

  .rule-toolbar {
    gap: var(--space-xs-m9b7jf, 8px);
  }

  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .rule-filter-search {
    flex: 1 1 120px;
    inline-size: auto;
    min-inline-size: 0;
  }

  .rule-filter-search :deep(input) {
    min-inline-size: 0;
  }

  .routing-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }
}
</style>
