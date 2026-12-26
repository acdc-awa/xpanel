<script setup lang="ts">
// 出站管理：从路由页拆出的独立页面（2026-10-22）。
// 只负责出站对象本身：列表、新建、编辑、启停、删除。
// 默认兜底出口与路由 DomainStrategy 属于全局路由策略，仍留在路由页。
// 四层直通的派生出口由通道/入站生命周期自动维护，本页只读展示。
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsBadge,
  CsButton,
  CsContainer,
  CsHeader,
  CsInput,
  CsPage,
  CsPaginationBar,
  CsSelect,
  CsTable,
  CsToggle,
  CsToolbar,
  CsTooltip,
  toast,
  type BadgeColor,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import { useServerInbounds, useServerScope } from '@/composables/useServerScope'
import {
  getServerOutbounds,
  reorderServerOutbounds,
  updateServerOutbound,
  type ServerOutbound,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { isReservedOutboundTag } from '@/utils/outbound'
import HighlightText from '@/components/base/HighlightText.vue'
import OutboundDrawer from './outbounds/OutboundDrawer.vue'

const route = useRoute()
const router = useRouter()
const isMobile = useMediaQuery(MQ.tablet)

const { servers, serverFilter, serverLoading, loadServers, syncServerQuery } = useServerScope()
const { ownerTagOf, loadServerInbounds } = useServerInbounds(serverFilter)

const serverOptions = computed(() =>
  servers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id })),
)

const outbounds = ref<ServerOutbound[]>([])
const loading = ref(false)

const keyword = ref('')
const page = ref(1)
const pageSize = ref(50)

type EffectiveOutbound = ServerOutbound & { ownerInboundTag?: string }

const displayOutbounds = computed<EffectiveOutbound[]>(() =>
  outbounds.value.map((o) => ({
    ...o,
    ownerInboundTag: o.owner_inbound_id ? ownerTagOf.value[o.owner_inbound_id] || '' : '',
  })),
)

// 待连线：没有任何引用目标、也没有载荷（基础 settings / 自定义 JSON）。
// freedom 也要算：以「引用入站」形态保存但还没选目标时，行协议仍是 freedom 且载荷为空。
function isDraftOutbound(row: EffectiveOutbound): boolean {
  if (row.owner_inbound_id || row.inbound_ref || row.outbound_json) return false
  if (row.settings_json || row.stream_settings_json) return false
  return row.protocol !== 'blackhole'
}

const hasFilters = computed(() => Boolean(keyword.value.trim()))

const filteredOutbounds = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return displayOutbounds.value.filter((row) => {
    if (!kw) return true
    const hitTag = (row.tag || '').toLowerCase().includes(kw)
    const hitProtocol = (row.protocol || '').toLowerCase().includes(kw)
    const hitBadge = protocolBadge(row).text.toLowerCase().includes(kw)
    const hitRemark = (row.remark || '').toLowerCase().includes(kw)
    return hitTag || hitProtocol || hitBadge || hitRemark
  })
})

watch([keyword, serverFilter], () => {
  page.value = 1
})

watch([() => filteredOutbounds.value.length, pageSize], ([len, size]) => {
  const maxPage = Math.max(1, Math.ceil(len / Math.max(1, size)))
  if (page.value > maxPage) page.value = maxPage
})

const pagedOutbounds = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filteredOutbounds.value.slice(start, start + pageSize.value)
})

const emptyText = computed(() => {
  if (!serverFilter.value) return '请先选择目标服务器'
  if (hasFilters.value) return '未找到匹配当前筛选的出站通道'
  return '该服务器暂无出站通道，点击右上角「新增出站」'
})

const outboundColumns: TableColumn[] = [
  { id: 'tag', header: '名称' },
  { id: 'protocol', header: '协议' },
  { id: 'remark', header: '备注' },
  { id: 'status', header: '状态' },
  { id: 'actions', header: '操作', width: '1%' },
]

// 首个已启用出站即 Xray outbounds[0]（默认兜底出口）。
const defaultOutboundId = computed(() => displayOutbounds.value.find((o) => o.enabled)?.id ?? 0)

// 筛选/搜索、加载中或存在多页截断时禁用拖拽，避免局部顺序写回全表。
const reorderEnabled = computed(
  () =>
    Boolean(serverFilter.value) &&
    !loading.value &&
    !hasFilters.value &&
    pagedOutbounds.value.length === outbounds.value.length &&
    outbounds.value.length > 1,
)

const containerDescription = computed(() => {
  const base = '按列表自上而下输出至 Xray，首个已启用出站作为默认兜底出口。'
  if (hasFilters.value) return `${base} 清空搜索后可拖拽调整顺序。`
  if (outbounds.value.length > pagedOutbounds.value.length) return `${base} 请将每页条数调至全部后拖拽调整顺序。`
  return `${base} 拖拽首列可调整顺序。`
})

let outboundReorderSaving = false
async function onOutboundReorder(detail: TableReorderDetail<EffectiveOutbound>) {
  if (!serverFilter.value || outboundReorderSaving) return
  const snapshot = [...outbounds.value]
  const byId = new Map(snapshot.map((o) => [o.id, o]))
  const orderedIds = detail.orderedKeys.map(Number)
  const next = orderedIds.map((id) => byId.get(id)).filter((o): o is ServerOutbound => Boolean(o))
  if (next.length !== snapshot.length) return
  outbounds.value = next
  outboundReorderSaving = true
  try {
    const { data } = await reorderServerOutbounds(serverFilter.value, orderedIds)
    if (data.code !== 0) {
      outbounds.value = snapshot
      toast.error(data.message || '保存排序失败，已恢复原顺序')
    }
  } catch (err) {
    outbounds.value = snapshot
    toast.error(errMsg(err, '保存排序失败，已恢复原顺序'))
  } finally {
    outboundReorderSaving = false
  }
}

async function loadOutbounds() {
  if (!serverFilter.value) {
    outbounds.value = []
    return
  }
  loading.value = true
  try {
    const { data } = await getServerOutbounds(serverFilter.value)
    if (data.code === 0) outbounds.value = data.data.items
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载出站失败'))
  } finally {
    loading.value = false
  }
}

async function reloadList() {
  await Promise.all([loadOutbounds(), loadServerInbounds()])
}

async function refreshAll() {
  await loadServers()
  await reloadList()
}

const drawerOpen = ref(false)
const editingOutbound = ref<ServerOutbound | null>(null)

function openCreate() {
  if (!serverFilter.value) {
    toast.warning('请先选择目标服务器')
    return
  }
  editingOutbound.value = null
  drawerOpen.value = true
}

function openEdit(row: EffectiveOutbound) {
  if (row.owner_inbound_id || !serverFilter.value) return
  editingOutbound.value = row
  drawerOpen.value = true
}

async function toggleOutbound(row: EffectiveOutbound) {
  if (!serverFilter.value) return
  try {
    const { data } = await updateServerOutbound(serverFilter.value, row.id, { enabled: !row.enabled })
    if (data.code === 0) {
      toast.success(data.data.outbound.enabled ? '已启用' : '已停用')
      loadOutbounds()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  }
}

function protocolBadge(row: EffectiveOutbound): { text: string; color: BadgeColor } {
  if (isDraftOutbound(row)) return { text: '待连线', color: 'severity-medium' }
  switch (row.protocol) {
    case 'freedom':
      return { text: '直连 (freedom)', color: 'green' }
    case 'vless':
      return { text: 'VLESS 链', color: 'blue' }
    case 'hysteria':
      return { text: 'Hysteria 2', color: 'blue' }
    case 'socks':
      return { text: 'SOCKS5', color: 'severity-medium' }
    case 'http':
      return { text: 'HTTP(S)', color: 'severity-neutral' }
    case 'blackhole':
      return { text: '黑洞 (blackhole)', color: 'red' }
    case 'custom':
      return { text: '原生 JSON', color: 'severity-medium' }
    default:
      return { text: row.protocol, color: 'grey' }
  }
}

function derivedTooltip(row: EffectiveOutbound): string {
  return `随 Tunnel 入站「${row.ownerInboundTag || '#' + row.owner_inbound_id}」自动维护，目标在入站页修改`
}

function statusTooltip(row: EffectiveOutbound): string {
  if (row.owner_inbound_id) {
    return `随 Tunnel 入站「${row.ownerInboundTag || '#' + row.owner_inbound_id}」自动维护，不可单独启停`
  }
  if (isReservedOutboundTag(row.tag)) {
    return '系统内置出站不可停用'
  }
  return row.enabled ? '已启用，点击停用' : '已停用，点击启用'
}

let initialized = false
watch(serverFilter, (v) => {
  if (!initialized) return
  drawerOpen.value = false
  editingOutbound.value = null
  syncServerQuery()
  if (!v) {
    outbounds.value = []
    return
  }
  loadOutbounds()
  loadServerInbounds()
})

onMounted(async () => {
  const q = Number(route.query.server_id)
  if (q > 0) serverFilter.value = q
  await loadServers()
  await reloadList()
  initialized = true
  syncServerQuery()

  if (route.query.create === '1') {
    if (serverFilter.value) {
      editingOutbound.value = null
      drawerOpen.value = true
    }
    const nextQuery = { ...route.query }
    delete nextQuery.create
    void router.replace({ query: nextQuery })
  }
})
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsSelect
        v-model="serverFilter"
        :options="serverOptions"
        :loading="serverLoading"
        filterable
        placeholder="选择目标服务器"
        aria-label="选择目标服务器"
        class="filter-select filter-select--server"
      />
      <CsInput
        v-model="keyword"
        placeholder="搜索出站标识 / 协议 / 备注"
        clearable
        prefix-icon="search"
        class="filter-search"
      />
      <CsButton
        v-if="isMobile"
        class="outbound-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="refreshAll"
      />
      <CsButton
        v-if="isMobile"
        class="outbound-add-inline"
        variant="primary"
        icon-name="add-plus"
        :disabled="!serverFilter"
        aria-label="新增出站"
        @click="openCreate"
      />
      <template #actions>
        <template v-if="!isMobile">
          <CsButton icon-name="refresh" @click="refreshAll">刷新</CsButton>
          <CsButton variant="primary" icon-name="add-plus" :disabled="!serverFilter" @click="openCreate">
            新增出站
          </CsButton>
        </template>
      </template>
    </CsToolbar>

    <CsContainer>
      <template #header>
        <CsHeader variant="h2" :description="containerDescription">
          出站管理
        </CsHeader>
      </template>
      <CsTable
        :wrap-lines="false"
        track-by="id"
        :items="pagedOutbounds"
        :columns="outboundColumns"
        :loading="loading"
        loading-text="加载中…"
        :empty-text="emptyText"
        :draggable-rows="reorderEnabled"
        drag-handle-label="拖拽调整出站顺序（首个已启用出站为默认兜底出口）"
        aria-label="出站管理列表"
        @reorder="onOutboundReorder"
      >
        <template #cell-tag="{ row }">
          <div class="tag-cell">
            <button
              v-if="!row.owner_inbound_id"
              type="button"
              class="name-link-btn cell-mono"
              :class="{ 'is-muted': !row.enabled }"
              title="点击编辑出站"
              @click="openEdit(row)"
            >
              <HighlightText :text="row.tag" :keyword="keyword" />
            </button>
            <span
              v-else
              class="name-readonly cell-mono"
              :class="{ 'is-muted': !row.enabled }"
              :title="derivedTooltip(row)"
            >
              <HighlightText :text="row.tag" :keyword="keyword" />
            </span>
            <CsBadge v-if="row.id === defaultOutboundId" color="blue">默认出口</CsBadge>
          </div>
        </template>

        <template #cell-protocol="{ row }">
          <CsBadge :color="protocolBadge(row).color">
            <HighlightText :text="protocolBadge(row).text" :keyword="keyword" />
          </CsBadge>
        </template>

        <template #cell-remark="{ row }">
          <span
            v-if="row.remark"
            class="row-remark-cell"
            :class="{ 'cell-muted': !row.enabled }"
            :title="row.remark"
          >
            <HighlightText :text="row.remark" :keyword="keyword" />
          </span>
          <span v-else class="cell-muted">无</span>
        </template>

        <template #cell-status="{ row }">
          <CsTooltip :content="statusTooltip(row)">
            <CsToggle
              :model-value="row.enabled"
              :disabled="isReservedOutboundTag(row.tag) || !!row.owner_inbound_id"
              :aria-label="`启用出站 ${row.tag}`"
              @change="toggleOutbound(row)"
            />
          </CsTooltip>
        </template>

        <template #cell-actions="{ row }">
          <CsTooltip v-if="row.owner_inbound_id" :content="derivedTooltip(row)">
            <CsButton :wrap-text="false" disabled>编辑</CsButton>
          </CsTooltip>
          <CsButton v-else :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
        </template>
      </CsTable>

      <template #footer>
        <CsPaginationBar
          v-if="filteredOutbounds.length > 0"
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="filteredOutbounds.length"
          :page-sizes="[10, 20, 50, 100]"
          show-total
          show-page-sizes
          @size-change="page = 1"
        />
      </template>
    </CsContainer>

    <!-- 新建/编辑出站（右侧停靠抽屉） -->
    <OutboundDrawer
      v-model:visible="drawerOpen"
      :server-id="serverFilter ?? 0"
      :outbound="editingOutbound"
      @saved="reloadList"
      @deleted="reloadList"
    />
  </CsPage>
</template>

<style scoped lang="scss">
.filter-select--server {
  width: 240px;
}

.filter-search {
  width: 240px;
}

.tag-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-inline-size: 0;
}

.name-link-btn,
.name-readonly {
  display: inline-block;
  max-width: 280px;
  vertical-align: middle;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;

  &.is-muted {
    color: var(--color-text-status-inactive-fqjc97, #656871);
  }
}

.name-link-btn {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  text-align: start;
  cursor: pointer;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
    text-decoration: underline;
  }
}

.row-remark-cell {
  display: inline-block;
  max-width: 260px;
  vertical-align: middle;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .filter-select--server {
    flex: 1 1 100%;
    inline-size: 100%;
  }

  .filter-search {
    flex: 1 1 120px;
    inline-size: auto;
    min-inline-size: 0;
  }

  .filter-search :deep(input) {
    min-inline-size: 0;
  }

  .outbound-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }

  .outbound-add-inline {
    flex: 0 0 auto;
  }
}
</style>
