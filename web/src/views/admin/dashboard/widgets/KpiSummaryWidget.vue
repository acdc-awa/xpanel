<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { CsLink } from '@acdc-awa/cloudscape-vue'
import { useSettleMeasure } from '@/composables/useSettleMeasure'
import { formatBytes, formatMoney, formatMoneyNumber } from '@/utils/format'
import DashboardBoardItem from '../DashboardBoardItem.vue'
import type { DashboardContext } from '../types'

const emit = defineEmits<{
  (e: 'remove'): void
}>()

const router = useRouter()
const ctx = inject<DashboardContext>('adminDashboardContext')!
const dashData = ctx.dashData

const onlineServersCount = computed(() => dashData.value?.summary.online_servers || 0)
const totalServersCount = computed(() => dashData.value?.summary.total_servers || 0)
const offlineServersCount = computed(() => Math.max(0, totalServersCount.value - onlineServersCount.value))
const onlineServersRatio = computed(() => {
  if (!totalServersCount.value) return 100
  return Math.round((onlineServersCount.value / totalServersCount.value) * 100)
})

function formatBandwidth(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '0.00 Mbps'
  const mbps = (bytesPerSec * 8) / 1_000_000
  if (mbps >= 1000) return `${(mbps / 1000).toFixed(2)} Gbps`
  return `${mbps.toFixed(2)} Mbps`
}

function formatCompactRate(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '0.00 M'
  const mbps = (bytesPerSec * 8) / 1_000_000
  if (mbps >= 1000) return `${(mbps / 1000).toFixed(1)} G`
  return `${mbps.toFixed(2)} M`
}

function goRoute(path: string, event: Event) {
  const me = event as MouseEvent
  if (me.metaKey || me.ctrlKey || me.shiftKey || me.altKey) return
  event.preventDefault()
  void router.push(path)
}

/**
 * 依据卡片实际可用宽高在 4 / 2 / 1 列间切换：
 * 宽屏 4 列排成一排；固定高度卡片放不下两行时优先保 4 列，避免换行后把内容挤进滚动条。
 */
const wrapRef = ref<HTMLElement | null>(null)
const columnCount = ref<4 | 2 | 1>(4)
const wrapWidth = ref(0)
let wrapObserver: ResizeObserver | null = null

const dense = computed(() => columnCount.value === 4 && wrapWidth.value > 0 && wrapWidth.value < 820)

const TWO_ROW_MIN_HEIGHT = 156
const FOUR_COLUMN_MIN_WIDTH = 620

function resolveColumnCount(width: number, height: number): 4 | 2 | 1 {
  let columns: 4 | 2 | 1 = width >= 760 ? 4 : width >= 380 ? 2 : 1
  if (columns < 4 && width >= FOUR_COLUMN_MIN_WIDTH && height > 0 && height < TWO_ROW_MIN_HEIGHT) {
    columns = 4
  }
  return columns
}

function syncColumnCount() {
  const el = wrapRef.value
  if (!el) return
  const width = el.clientWidth
  const viewportEl = el.closest<HTMLElement>("[class*='content-fit-height']")
  const height = viewportEl ? Math.max(0, viewportEl.clientHeight - 24) : el.clientHeight
  if (width > 0) {
    wrapWidth.value = width
    columnCount.value = resolveColumnCount(width, height)
  }
}

const settle = useSettleMeasure(syncColumnCount)

onMounted(() => {
  syncColumnCount()
  if (wrapRef.value && typeof ResizeObserver !== 'undefined') {
    wrapObserver = new ResizeObserver(syncColumnCount)
    wrapObserver.observe(wrapRef.value)
  }
  settle.start()
  window.addEventListener('resize', settle.start)
})

onUnmounted(() => {
  wrapObserver?.disconnect()
  wrapObserver = null
  window.removeEventListener('resize', settle.start)
})
</script>

<template>
  <DashboardBoardItem
    item-id="kpi-summary"
    title="数据总览"
    badge="实时采样"
    @refresh="ctx.refreshDashboard"
    @remove="emit('remove')"
  >
    <div ref="wrapRef" class="kpi-wrap" :class="{ 'kpi-dense': dense }">
      <div
        class="kpi-grid"
        :class="`is-cols-${columnCount}`"
        :style="{ gridTemplateColumns: `repeat(${columnCount}, minmax(0, 1fr))` }"
      >
        <div class="kpi-item">
          <div class="kpi-label">
            <CsLink href="/admin/orders" font-size="body-s" @follow="(_, e) => goRoute('/admin/orders', e)">
              营收概览
            </CsLink>
          </div>
          <div class="kpi-value">
            <span class="kpi-currency">¥</span>{{ formatMoneyNumber(dashData?.summary.today_revenue_cents || 0) }}
          </div>
          <div class="kpi-sub">
            <span>本月 {{ formatMoney(dashData?.summary.month_revenue_cents || 0) }}</span>
            <span class="kpi-sep">｜</span>
            <span>累计 {{ formatMoney(dashData?.summary.total_revenue_cents || 0) }}</span>
          </div>
        </div>

        <div class="kpi-item">
          <div class="kpi-label">
            <CsLink href="/admin/servers" font-size="body-s" @follow="(_, e) => goRoute('/admin/servers', e)">
              网络与流量
            </CsLink>
          </div>
          <div class="kpi-value">
            {{ formatBandwidth((dashData?.summary.realtime_rx_rate || 0) + (dashData?.summary.realtime_tx_rate || 0)) }}
          </div>
          <div class="kpi-sub">
            <span>↓ {{ formatCompactRate(dashData?.summary.realtime_rx_rate || 0) }} ↑ {{ formatCompactRate(dashData?.summary.realtime_tx_rate || 0) }}</span>
            <span class="kpi-sep">｜</span>
            <span>今日 {{ formatBytes(dashData?.summary.today_traffic_total || 0) }}</span>
          </div>
        </div>

        <div class="kpi-item">
          <div class="kpi-label">
            <CsLink href="/admin/servers" font-size="body-s" @follow="(_, e) => goRoute('/admin/servers', e)">
              服务器在线
            </CsLink>
          </div>
          <div class="kpi-value">
            {{ onlineServersCount }}<span class="kpi-unit"> / {{ totalServersCount }}</span>
          </div>
          <div class="kpi-sub">
            <span>离线 {{ offlineServersCount }}</span>
            <span class="kpi-sep">｜</span>
            <span>在线率 {{ onlineServersRatio }}%</span>
          </div>
        </div>

        <div class="kpi-item">
          <div class="kpi-label">
            <CsLink href="/admin/users" font-size="body-s" @follow="(_, e) => goRoute('/admin/users', e)">
              有效用户与订单
            </CsLink>
          </div>
          <div class="kpi-value">
            {{ dashData?.summary.active_users || 0 }}<span class="kpi-unit"> / {{ dashData?.summary.total_users || 0 }}</span>
          </div>
          <div class="kpi-sub">
            <span>今日成交 {{ dashData?.summary.today_orders || 0 }} 单</span>
            <span class="kpi-sep">｜</span>
            <span>累计 {{ dashData?.summary.total_orders || 0 }} 单</span>
          </div>
        </div>
      </div>
    </div>
  </DashboardBoardItem>
</template>

<style scoped lang="scss">
.kpi-wrap {
  width: 100%;
  flex: 1 0 auto;
  height: auto;
  min-height: 100%;
  display: flex;
  align-items: center;
}

.kpi-grid {
  display: grid;
  width: 100%;
  align-content: start;
  box-sizing: border-box;
  row-gap: 16px;
}

.kpi-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  color: var(--color-text-body-default-b2us04, #0f141a);
  box-sizing: border-box;
}

/* 类似 Cloudscape ColumnLayout text-grid：列间使用细垂直分割线，不套内层底色卡片 */
.kpi-grid.is-cols-4 {
  .kpi-item {
    padding-inline: 20px;

    &:first-child {
      padding-inline-start: 0;
    }

    &:last-child {
      padding-inline-end: 0;
    }

    &:not(:first-child) {
      border-inline-start: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
    }
  }
}

.kpi-grid.is-cols-2 {
  .kpi-item {
    &:nth-child(odd) {
      padding-inline-end: 16px;
    }

    &:nth-child(even) {
      padding-inline-start: 16px;
      border-inline-start: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
    }
  }
}

.kpi-grid.is-cols-1 {
  row-gap: 12px;

  .kpi-item:not(:first-child) {
    padding-block-start: 12px;
    border-block-start: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
  }
}

.kpi-label {
  font-size: 12px;
  line-height: 1.5;
  display: flex;
  align-items: center;
}

.kpi-value {
  font-size: 24px;
  line-height: 1.25;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.kpi-currency {
  font-weight: 700;
}

.kpi-unit {
  font-size: 14px;
  line-height: 1.55;
  font-weight: 400;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.kpi-sub {
  font-size: 12px;
  line-height: 1.5;
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 2px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}

.kpi-sep {
  color: var(--color-border-divider-default-diwd4w, #e9ebed);
  user-select: none;
}

.kpi-dense {
  .kpi-grid.is-cols-4 .kpi-item {
    padding-inline: 12px;

    &:first-child {
      padding-inline-start: 0;
    }

    &:last-child {
      padding-inline-end: 0;
    }
  }

  .kpi-value {
    font-size: 20px;
    line-height: 1.25;
  }
}
</style>
