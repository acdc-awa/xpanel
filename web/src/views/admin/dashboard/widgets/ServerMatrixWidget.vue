<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref } from 'vue'
import {
  CsButton,
  CsList,
  CsProgressBar,
  CsProgressRing,
  CsStatusIndicator,
  CsTable,
  CsTextFilter,
  type TableColumn,
} from '@acdc-awa/cloudscape-vue'
import { useSettleMeasure } from '@/composables/useSettleMeasure'
import { formatDateTime } from '@/utils/timezone'
import type { ServerMatrixItem } from '@/api/types'
import DashboardBoardItem from '../DashboardBoardItem.vue'
import HighlightText from '@/components/base/HighlightText.vue'
import type { DashboardContext } from '../types'

const emit = defineEmits<{
  (e: 'remove'): void
}>()

const ctx = inject<DashboardContext>('adminDashboardContext')!
const dashData = ctx.dashData

const serverColumns: TableColumn[] = [
  { id: 'name', header: '服务器', minWidth: 80 },
  { id: 'status', header: '状态', width: 86 },
  { id: 'load', header: 'CPU / 内存', width: 128 },
  { id: 'rate', header: '速率 / 在线', minWidth: 108 },
  { id: 'actions', header: '历史', width: 44 },
]

/** 窄卡片下让表格保持可读列宽并横向滚动，而不是把每列压到逐字换行。 */
const tableMinWidth = serverColumns.reduce(
  (sum, column) => sum + Number(column.width ?? column.minWidth ?? 120),
  0
)

const serverSearchText = ref('')
const filteredServerMatrix = computed(() => {
  const list = dashData.value?.server_matrix || []
  if (!serverSearchText.value.trim()) return list
  const q = serverSearchText.value.trim().toLowerCase()
  return list.filter((s) => s.name?.toLowerCase().includes(q) || s.host?.toLowerCase().includes(q))
})

/**
 * 五列表格最小需要 446px，加上左右 32px 内边距共 478px；
 * 仅在卡片真正放不下五列时切换为 CsList 分割线列表，避免桌面端稍窄窗口过早跳到移动端视图。
 */
const bodyRef = ref<HTMLElement | null>(null)
const compactLayout = ref(false)
const COMPACT_LAYOUT_WIDTH = 480
let bodyObserver: ResizeObserver | null = null

function syncCompactLayout() {
  const width = bodyRef.value?.clientWidth ?? 0
  if (width > 0) {
    compactLayout.value = width < COMPACT_LAYOUT_WIDTH
  }
}

const settle = useSettleMeasure(syncCompactLayout)

onMounted(() => {
  syncCompactLayout()
  if (bodyRef.value && typeof ResizeObserver !== 'undefined') {
    bodyObserver = new ResizeObserver(syncCompactLayout)
    bodyObserver.observe(bodyRef.value)
  }
  // 外壳定宽与看板排版可能晚于挂载，ResizeObserver 在部分切换路径里只回调第一次
  settle.start()
  window.addEventListener('resize', settle.start)
})

onUnmounted(() => {
  bodyObserver?.disconnect()
  bodyObserver = null
  window.removeEventListener('resize', settle.start)
})

function cpuPercent(row: ServerMatrixItem): number {
  return Math.min(100, Math.round(row.cpu || 0))
}

function memPercent(row: ServerMatrixItem): number {
  return row.mem_total ? Math.min(100, Math.round((row.mem / row.mem_total) * 100)) : 0
}

function loadColor(percent: number, status: number): string {
  // 离线行的读数是旧值，按严重度上色会让人误以为正在过载，统一退成中性灰。
  if (status !== 1) return 'var(--color-text-status-inactive-fqjc97)'
  if (percent > 80) return 'var(--color-text-status-error-ri38gt)'
  if (percent > 50) return 'var(--color-text-status-warning-fabq6h)'
  return 'var(--color-text-status-success-1i2jf8)'
}

/** 离线行的负载 / 速率 / 在线人数都是离线前最后一次上报的值，灰显并给出悬停说明。 */
const STALE_TIP = '服务器离线，以下为离线前最后一次上报'

function formatBandwidth(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '0.00 Mbps'
  const mbps = (bytesPerSec * 8) / 1_000_000
  if (mbps >= 1000) {
    return `${(mbps / 1000).toFixed(2)} Gbps`
  }
  return `${mbps.toFixed(2)} Mbps`
}

function fmtTime(t: string | null) {
  if (!t) return '—'
  return formatDateTime(t, '—')
}
</script>

<template>
  <DashboardBoardItem
    item-id="server-matrix"
    title="节点监控"
    :badge="`${dashData?.server_matrix?.length || 0} 实例`"
    no-padding
    @refresh="ctx.refreshDashboard"
    @remove="emit('remove')"
  >
    <template #actions>
      <CsTextFilter
        v-model="serverSearchText"
        filtering-placeholder="筛选名称/主机"
        class="compact-filter"
      />
    </template>

    <div ref="bodyRef" class="matrix-body">
      <!-- 窄卡片：高行高分割线列表（CsList comfortable），3 层紧凑排布 -->
      <div v-if="compactLayout" class="list-container">
        <CsList
          :items="filteredServerMatrix"
          track-by="id"
          row-density="comfortable"
          empty-text="暂无服务器"
        >
          <template #item="{ row }">
            <div class="sl-row">
              <div class="sl-top">
                <span class="sl-name" :title="row.host || row.name">
                  <HighlightText :text="row.name" :keyword="serverSearchText" />
                </span>
                <CsStatusIndicator
                  class="sl-status"
                  :type="row.status === 1 ? 'success' : 'error'"
                  :text="row.status === 1 ? '在线' : '离线'"
                />
                <CsButton
                  class="sl-history"
                  variant="icon"
                  icon-name="history"
                  :aria-label="`查看 ${row.name || row.host} 的历史数据`"
                  @click="ctx.openServerMetrics(row as ServerMatrixItem)"
                />
              </div>

              <div
                class="sl-metrics tabular-num"
                :class="{ 'is-stale': row.status !== 1 }"
                :title="row.status !== 1 ? STALE_TIP : undefined"
              >
                <span class="sl-metric">
                  <CsProgressRing
                    :value="cpuPercent(row)"
                    :size="16"
                    :color="loadColor(cpuPercent(row), row.status)"
                    :aria-label="`CPU 使用率 ${cpuPercent(row)}%`"
                  />
                  <span class="sl-metric-lbl">CPU</span>
                  <span class="sl-metric-val">{{ cpuPercent(row) }}%</span>
                </span>
                <span class="sl-metric">
                  <CsProgressRing
                    :value="row.mem_total ? memPercent(row) : null"
                    :size="16"
                    :color="row.status === 1 ? 'var(--color-text-link-default-qabnuk)' : 'var(--color-text-status-inactive-fqjc97)'"
                    :aria-label="`内存使用率 ${memPercent(row)}%`"
                  />
                  <span class="sl-metric-lbl">MEM</span>
                  <span class="sl-metric-val">{{ row.mem_total ? `${memPercent(row)}%` : '—' }}</span>
                </span>
              </div>

              <div
                class="sl-foot tabular-num"
                :class="{ 'is-stale': row.status !== 1 }"
                :title="row.status !== 1 ? STALE_TIP : undefined"
              >
                <span class="sl-rate">
                  <span class="rate-rx">↓ {{ formatBandwidth(row.rx_rate) }}</span>
                  <span class="rate-tx">↑ {{ formatBandwidth(row.tx_rate) }}</span>
                </span>
                <span v-if="row.status === 1" class="online-users-sub">
                  在线：<b class="aws-interactive-link" @click="ctx.openOnlineUsers(row as ServerMatrixItem)">{{ row.online_users || 0 }}</b> 人
                </span>
                <span v-else class="online-users-sub">在线：—</span>
              </div>
            </div>
          </template>
        </CsList>
      </div>

      <div v-else class="table-container" :style="{ '--server-table-min-width': `${tableMinWidth}px` }">
        <CsTable
          row-density="comfortable"
          :items="filteredServerMatrix"
          :columns="serverColumns"
          :wrap-lines="false"
          track-by="id"
          empty-text="暂无服务器"
        >
          <!-- 1. 服务器（主机地址放进 title，列宽让给状态与负载） -->
          <template #cell-name="{ row }">
            <div class="server-name-cell" :title="row.host || row.name">
              <span class="server-name">
                <HighlightText :text="row.name" :keyword="serverSearchText" />
              </span>
            </div>
          </template>

          <!-- 2. 状态与心跳 -->
          <template #cell-status="{ row }">
            <CsStatusIndicator
              :type="row.status === 1 ? 'success' : 'error'"
              :text="row.status === 1 ? '在线' : '离线'"
            />
            <div class="server-heartbeat tabular-num">
              {{ row.last_seen_at ? fmtTime(row.last_seen_at).slice(5, 16) : '—' }}
            </div>
          </template>

          <!-- 3. 系统负载 -->
          <template #cell-load="{ row }">
            <div
              class="aws-load-row tabular-num"
              :class="{ 'is-stale': row.status !== 1 }"
              :title="row.status !== 1 ? STALE_TIP : undefined"
            >
              <span class="load-lbl">CPU</span>
              <CsProgressBar
                class="load-bar"
                :value="Math.min(100, Math.round(row.cpu || 0))"
                :bar-height="5"
                hide-text
                :color="
                  row.status !== 1
                    ? 'var(--color-text-status-inactive-fqjc97)'
                    : row.cpu > 80
                      ? 'var(--color-text-status-error-ri38gt)'
                      : row.cpu > 50
                        ? 'var(--color-text-status-warning-fabq6h)'
                        : 'var(--color-text-status-success-1i2jf8)'
                "
                :aria-label="`CPU 使用率 ${Math.round(row.cpu || 0)}%`"
              />
              <span class="load-val">{{ (row.cpu || 0).toFixed(0) }}%</span>
            </div>
            <div
              class="aws-load-row tabular-num"
              style="margin-top: 3px"
              :class="{ 'is-stale': row.status !== 1 }"
              :title="row.status !== 1 ? STALE_TIP : undefined"
            >
              <span class="load-lbl">MEM</span>
              <CsProgressBar
                class="load-bar"
                :value="row.mem_total ? Math.min(100, Math.round((row.mem / row.mem_total) * 100)) : 0"
                :bar-height="5"
                hide-text
                :color="row.status === 1 ? 'var(--color-text-link-default-qabnuk)' : 'var(--color-text-status-inactive-fqjc97)'"
                :aria-label="`内存使用率 ${row.mem_total ? Math.round((row.mem / row.mem_total) * 100) : 0}%`"
              />
              <span class="load-val">{{ row.mem_total ? `${Math.round((row.mem / row.mem_total) * 100)}%` : '—' }}</span>
            </div>
          </template>

          <!-- 4. 实时速率与在线设备 -->
          <template #cell-rate="{ row }">
            <div
              class="tabular-num rate-dual-line"
              :class="{ 'is-stale': row.status !== 1 }"
              :title="row.status !== 1 ? STALE_TIP : undefined"
            >
              <span class="rate-rx">↓ {{ formatBandwidth(row.rx_rate) }}</span>
              <span class="rate-tx">↑ {{ formatBandwidth(row.tx_rate) }}</span>
            </div>
            <div v-if="row.status === 1" class="online-users-sub tabular-num">
              在线：<b class="aws-interactive-link" @click="ctx.openOnlineUsers(row as ServerMatrixItem)">{{ row.online_users || 0 }}</b> 人
            </div>
            <div v-else class="online-users-sub tabular-num is-stale">在线：—</div>
          </template>

          <!-- 5. 历史数据 -->
          <template #cell-actions="{ row }">
            <CsButton
              variant="icon"
              icon-name="history"
              :aria-label="`查看 ${row.name || row.host} 的历史数据`"
              @click="ctx.openServerMetrics(row as ServerMatrixItem)"
            />
          </template>
        </CsTable>
      </div>
    </div>
  </DashboardBoardItem>
</template>

<style scoped lang="scss">
.matrix-body {
  width: 100%;
  min-width: 0;
  flex: 1 0 auto;
  display: flex;
  flex-direction: column;
}

.table-container {
  width: 100%;
  min-width: 0;
  flex: 1 0 auto;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  padding: 0 16px 16px;

  :deep(table) {
    min-width: var(--server-table-min-width, 0);
  }
}

/* 窄卡片：CsList 分割线列表容器，垂直滚动统一交给 CsBoardItem 原生容器。 */
.list-container {
  width: 100%;
  min-width: 0;
  flex: 1 0 auto;
  box-sizing: border-box;
  padding: 0 12px 12px;
}

.sl-row {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.sl-top {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.sl-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 800;
  font-size: 16px;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.sl-status,
.sl-history {
  flex: 0 0 auto;
}

.sl-metrics {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 18px;
  min-width: 0;
  font-size: 12px;
}

.sl-metric {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.sl-metric-lbl {
  font-weight: 700;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.sl-metric-val {
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.sl-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 10px;
  min-width: 0;
  font-size: 12px;

  .online-users-sub {
    margin-top: 0;
    flex: 0 0 auto;
    white-space: nowrap;
  }
}

.sl-rate {
  display: flex;
  gap: 8px;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  font-size: 12px;
  font-weight: 600;

  .rate-rx {
    color: var(--color-text-link-default-qabnuk, #006ce0);
  }

  .rate-tx {
    color: var(--color-text-accent-1mglsg, #006ce0);
  }
}

.compact-filter :deep(input) {
  block-size: 28px !important;
}

.tabular-num {
  font-variant-numeric: tabular-nums;
  font-feature-settings: 'tnum' 1;
}

.server-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;

  .server-name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 700;
    font-size: 16px;
    color: var(--color-text-body-default-b2us04, #0f141a);
  }
}

.server-heartbeat {
  font-size: 12px;
  color: var(--color-text-status-inactive-fqjc97, #879596);
  margin-top: 2px;
}

.aws-load-row {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;

  .load-lbl {
    font-size: 12px;
    font-weight: 700;
    color: var(--color-text-body-secondary-66ygbb, #656871);
    width: 30px;
    flex-shrink: 0;
  }

  .load-bar {
    flex: 1;
  }

  .load-val {
    font-size: 12px;
    font-weight: 600;
    width: 32px;
    text-align: right;
    flex-shrink: 0;
  }
}

.rate-dual-line {
  display: flex;
  flex-direction: column;
  gap: 1px;
  font-size: 12px;
  font-weight: 600;

  .rate-rx {
    color: var(--color-text-link-default-qabnuk, #006ce0);
  }

  .rate-tx {
    color: var(--color-text-accent-1mglsg, #006ce0);
  }
}

.online-users-sub {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  margin-top: 2px;
}

.aws-interactive-link {
  color: var(--color-text-link-default-qabnuk, #006ce0);
  cursor: pointer;
  border-bottom: 1px dashed var(--color-text-link-default-qabnuk, #006ce0);

  &:hover {
    color: var(--color-text-link-hover-n1r6g0, #004a9e);
    border-bottom-style: solid;
  }
}

/* 离线行：读数保留（排障要看离线前最后值）但退成次要色，不再像实时数字 */
.is-stale {
  .load-val,
  .rate-rx,
  .rate-tx {
    color: var(--color-text-body-secondary-66ygbb, #656871);
  }
}
</style>
