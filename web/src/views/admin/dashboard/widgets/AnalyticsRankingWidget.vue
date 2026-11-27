<script setup lang="ts">
import { computed, inject, nextTick, onUnmounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import {
  CsBox,
  CsSegmentedControl,
  CsTable,
  CsTabs,
  type TableColumn,
} from '@acdc-awa/cloudscape-vue'
import { CsBarChart, type BarSeries } from '@acdc-awa/cloudscape-vue/chart'
import type { RankPeriod } from '@/api/admin'
import { useThemeStore } from '@/stores/theme'
import { formatBytes, formatMoney } from '@/utils/format'
import DashboardBoardItem from '../DashboardBoardItem.vue'
import { CHART_FONT_FAMILY, escapeChartHtml, getChartPalette, readChartToken } from '../chart-theme'
import { rankPeriodOptions } from '../rank-period'
import type { DashboardContext } from '../types'

const emit = defineEmits<{
  (e: 'remove'): void
}>()

const ctx = inject<DashboardContext>('adminDashboardContext')!
const theme = useThemeStore()

/**
 * 只认自己的数据：`rankingData` 由 dashboard.vue 维护，粒度与饼图相同时它指向
 * 主数据、不同时是单独拉的那份。这里不做 `|| dashData` 兜底——否则饼图换粒度
 * 的瞬间主数据先变、排行数据还没到，会闪一下饼图的粒度。
 */
const rankSource = computed(() => ctx.rankingData.value)

const activeTab = ref('users')

function onPeriodChange(detail: { selectedId: string | number }) {
  void ctx.setRankingPeriod(detail.selectedId as RankPeriod)
}

const dashboardTabs = computed(() => [
  { id: 'users', label: '用户排行' },
  { id: 'nodes', label: '服务器排行' },
  { id: 'revenue', label: '收入趋势' },
])

const userColumns = computed<TableColumn[]>(() => [
  { id: 'rank', header: '#', minWidth: 40 },
  { id: 'user-main', header: '用户', minWidth: 110 },
  { id: 'user-plan', header: '套餐', minWidth: 90 },
  { id: 'user-usage', header: '用量', minWidth: 105 },
])

const nodeColumns = computed<TableColumn[]>(() => [
  { id: 'rank', header: '#', minWidth: 40 },
  { id: 'node-main', header: '服务器', minWidth: 110 },
  { id: 'node-percent', header: '占比', minWidth: 70 },
  { id: 'node-usage', header: '用量', minWidth: 105 },
])

/**
 * 列宽合计作为表格最小宽度：不设时 table 会把每列挤到几十像素（文字逐字换行），
 * 既难读也永远不会产生横向滚动。设了之后窄卡片里由表格自带的 wrapper 横向滚动。
 */
function columnsMinWidth(columns: TableColumn[]): number {
  return columns.reduce((sum, column) => sum + Number(column.minWidth ?? 120), 0)
}

const isRevenueTab = computed(() => activeTab.value === 'revenue')
const isTodayRevenue = computed(() => ctx.rankingPeriod.value === 'today')
const revenueBreakdown = computed(() => rankSource.value?.revenue_breakdown || [])

/** 7天 / 30天 柱状图序列：按支付渠道拆色堆叠（渠道顺序与金额总榜一致）。 */
const revenueBarSeries = computed<BarSeries[]>(() => {
  const trend = rankSource.value?.revenue_trend || []
  if (!trend.length) return []

  const channelNames = new Map<string, string>()
  const channelTotals = new Map<string, number>()

  for (const item of revenueBreakdown.value) {
    channelNames.set(item.channel, item.channel_name)
    channelTotals.set(item.channel, item.amount_cents)
  }
  for (const pt of trend) {
    for (const ch of pt.by_channel || []) {
      if (!channelNames.has(ch.channel)) {
        channelNames.set(ch.channel, ch.channel_name)
      }
      if (!channelTotals.has(ch.channel)) {
        channelTotals.set(ch.channel, (channelTotals.get(ch.channel) || 0) + ch.amount_cents)
      }
    }
  }

  const orderedChannels = Array.from(channelNames.keys()).sort((a, b) => {
    const diff = (channelTotals.get(b) || 0) - (channelTotals.get(a) || 0)
    return diff !== 0 ? diff : a.localeCompare(b)
  })
  if (!orderedChannels.length) return []

  return orderedChannels.map((channel) => ({
    type: 'bar',
    title: channelNames.get(channel) || channel,
    data: trend.map((pt) => {
      const hit = pt.by_channel?.find((item) => item.channel === channel)
      return {
        x: pt.date.slice(5),
        y: Number(((hit?.amount_cents || 0) / 100).toFixed(2)),
      }
    }),
    valueFormatter: (value) => `¥${value.toFixed(2)}`,
  }))
})

const formatRevenueAxis = (value: number) => (value >= 1000 ? `${(value / 1000).toFixed(1)}k` : String(value))

/** 今日模式环形饼图（同服务器流量分布图风格） */
const pieChartRef = ref<HTMLDivElement | null>(null)
let pieChart: echarts.ECharts | null = null
let pieRo: ResizeObserver | null = null
let lastNarrow: boolean | null = null

function disposePieChart() {
  pieRo?.disconnect()
  pieRo = null
  pieChart?.dispose()
  pieChart = null
  lastNarrow = null
}

function updatePieChart() {
  const el = pieChartRef.value
  if (!el || !isRevenueTab.value || !isTodayRevenue.value || !revenueBreakdown.value.length) {
    return
  }
  if (el.clientWidth <= 0 || el.clientHeight <= 0) {
    return
  }
  if (!pieChart) {
    pieChart = echarts.init(el)
  }

  const hostEl = document.body || el
  const textColor = readChartToken(hostEl, '--color-text-body-secondary-66ygbb', '--x-text-2')
  const titleColor = readChartToken(hostEl, '--color-text-body-default-b2us04', '--x-text')
  const accentColor = readChartToken(hostEl, '--color-text-link-default-qabnuk', '--x-primary')
  const tooltipBg = readChartToken(hostEl, '--color-background-container-content-mjfil9', '--x-card')
  const tooltipBorder = readChartToken(hostEl, '--color-border-divider-default-diwd4w', '--x-border')
  const chartPalette = getChartPalette(hostEl)

  const pieData = revenueBreakdown.value.map((item) => ({
    name: item.channel_name || item.channel,
    value: Number((item.amount_cents / 100).toFixed(2)),
    amountCents: item.amount_cents,
    count: item.count,
    percent: item.percent,
  }))

  const isNarrow = el.clientWidth < 420
  lastNarrow = isNarrow

  pieChart.setOption({
    animationDuration: 300,
    color: chartPalette,
    tooltip: {
      trigger: 'item',
      backgroundColor: tooltipBg,
      borderColor: tooltipBorder,
      borderWidth: 1,
      textStyle: { color: titleColor, fontSize: 12, fontFamily: CHART_FONT_FAMILY },
      formatter: (params: any) => {
        const item = params.data
        const pct = item.percent !== undefined ? item.percent.toFixed(1) : params.percent
        return `<div style="font-weight:700;margin-bottom:4px;color:${titleColor}">${escapeChartHtml(params.name)}</div>
        <div style="display:flex;align-items:center;justify-content:space-between;gap:16px">
          <span style="color:${textColor};font-size:12px">实收金额</span>
          <b style="color:${titleColor};font-variant-numeric:tabular-nums">${escapeChartHtml(formatMoney(item.amountCents || 0))}</b>
        </div>
        <div style="display:flex;align-items:center;justify-content:space-between;gap:16px;margin-top:2px">
          <span style="color:${textColor};font-size:12px">入账笔数</span>
          <b style="color:${titleColor};font-variant-numeric:tabular-nums">${item.count || 0} 笔</b>
        </div>
        <div style="display:flex;align-items:center;justify-content:space-between;gap:16px;margin-top:2px">
          <span style="color:${textColor};font-size:12px">渠道占比</span>
          <b style="color:${accentColor};font-variant-numeric:tabular-nums">${pct}%</b>
        </div>`
      },
    },
    legend: isNarrow
      ? {
          orient: 'horizontal',
          bottom: 4,
          left: 'center',
          itemWidth: 8,
          itemHeight: 8,
          textStyle: { color: textColor, fontSize: 12, fontFamily: CHART_FONT_FAMILY },
        }
      : {
          orient: 'vertical',
          right: '8%',
          top: 'middle',
          itemWidth: 9,
          itemHeight: 9,
          textStyle: { color: textColor, fontSize: 12, fontFamily: CHART_FONT_FAMILY },
        },
    series: [
      {
        name: '今日收入分布',
        type: 'pie',
        radius: isNarrow ? ['46%', '72%'] : ['58%', '84%'],
        center: isNarrow ? ['50%', '38%'] : ['34%', '52%'],
        avoidLabelOverlap: false,
        itemStyle: {
          borderRadius: 3,
          borderColor: tooltipBg,
          borderWidth: 2,
        },
        label: { show: false },
        labelLine: { show: false },
        emphasis: {
          scale: true,
          scaleSize: 5,
        },
        data: pieData,
      },
    ],
  }, true)
}

watch(
  [pieChartRef, isRevenueTab, isTodayRevenue, revenueBreakdown, () => theme.isDark],
  ([el, revTab, todayMode, breakdown]) => {
    if (!el || !revTab || !todayMode || !breakdown.length) {
      disposePieChart()
      return
    }
    void nextTick(() => {
      updatePieChart()
      if (pieChartRef.value && !pieRo) {
        pieRo = new ResizeObserver(() => {
          if (!pieChartRef.value) return
          if (!pieChart) {
            updatePieChart()
            return
          }
          const narrow = pieChartRef.value.clientWidth < 420
          if (lastNarrow !== null && narrow !== lastNarrow) {
            updatePieChart()
          }
          pieChart.resize()
        })
        pieRo.observe(pieChartRef.value)
      }
    })
  },
  { flush: 'post' },
)

onUnmounted(() => {
  disposePieChart()
})
</script>

<template>
  <DashboardBoardItem
    item-id="analytics-ranking"
    title="排行榜"
    no-padding
    :fit-content="isRevenueTab"
    @refresh="ctx.refreshDashboard"
    @remove="emit('remove')"
  >
    <template #actions>
      <CsSegmentedControl
        :model-value="ctx.rankingPeriod.value"
        :options="rankPeriodOptions"
        label="统计粒度"
        @change="onPeriodChange"
      />
    </template>
    <div class="ranking-tab-container" :class="{ 'is-chart-tab': isRevenueTab }">
      <div class="tabs-header-wrapper">
        <CsTabs v-model="activeTab" :tabs="dashboardTabs" disable-content-paddings>
          <!-- 1. 用户流量排行 -->
          <div
            v-if="activeTab === 'users'"
            class="ranking-tab-content"
            :style="{ '--analytics-table-min-width': `${columnsMinWidth(userColumns)}px` }"
          >
            <CsTable
              row-density="compact"
              :items="rankSource?.user_rank || []"
              :columns="userColumns"
              :wrap-lines="false"
              track-by="email"
              empty-text="暂无用户流量数据"
            >
              <template #cell-rank="{ index }">
                <span class="tabular-num rank-badge" :class="`rank-pos-${index + 1}`">
                  {{ index + 1 }}
                </span>
              </template>
              <template #cell-user-main="{ row }">
                <span class="user-main-name">{{ row.email }}</span>
              </template>
              <template #cell-user-plan="{ row }">
                <span class="user-plan">{{ row.plan_name }}</span>
              </template>
              <template #cell-user-usage="{ row }">
                <span class="tabular-num usage-val">
                  {{ formatBytes(row.total_bytes) }}
                </span>
              </template>
            </CsTable>
          </div>

          <!-- 2. 服务器流量排行 -->
          <div
            v-else-if="activeTab === 'nodes'"
            class="ranking-tab-content"
            :style="{ '--analytics-table-min-width': `${columnsMinWidth(nodeColumns)}px` }"
          >
            <CsTable
              row-density="compact"
              :items="rankSource?.server_rank || []"
              :columns="nodeColumns"
              :wrap-lines="false"
              track-by="server_id"
              empty-text="暂无服务器流量数据"
            >
              <template #cell-rank="{ index }">
                <span class="tabular-num rank-badge" :class="`rank-pos-${index + 1}`">
                  {{ index + 1 }}
                </span>
              </template>
              <template #cell-node-main="{ row }">
                <span class="user-main-name">
                  {{ row.name || `服务器#${row.server_id}` }}
                  <span v-if="row.deleted" class="deleted-tag">已删除</span>
                </span>
                <div class="user-sub-email tabular-num">{{ row.location || '—' }}</div>
              </template>
              <template #cell-node-percent="{ row }">
                <span class="tabular-num muted-percent">{{ (row.percent || 0).toFixed(1) }}%</span>
              </template>
              <template #cell-node-usage="{ row }">
                <span class="tabular-num usage-val">
                  {{ formatBytes(row.total_bytes) }}
                </span>
              </template>
            </CsTable>
          </div>

          <!-- 3. 收入趋势（今日：渠道环形饼图；7天/30天：按渠道分色堆叠柱状图） -->
          <div v-else-if="activeTab === 'revenue'" class="revenue-chart-wrap">
            <template v-if="isTodayRevenue">
              <div v-if="revenueBreakdown.length" ref="pieChartRef" class="aws-echart"></div>
              <div v-else class="revenue-empty">
                <CsBox color="text-body-secondary" font-size="body-s">今日暂无收入数据</CsBox>
              </div>
            </template>
            <CsBarChart
              v-else
              :series="revenueBarSeries"
              stacked-bars
              fit-height
              y-title="¥"
              :y-tick-formatter="formatRevenueAxis"
              aria-label="收入趋势"
              empty-text="暂无收入数据"
            />
          </div>
        </CsTabs>
      </div>
    </div>
  </DashboardBoardItem>
</template>

<style scoped lang="scss">
.tabs-header-wrapper {
  width: 100%;
  padding: 0 16px;
  flex: 1 0 auto;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
}

.ranking-tab-container {
  width: 100%;
  min-width: 0;
  flex: 1 0 auto;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  padding-bottom: 16px;
}

.ranking-tab-container.is-chart-tab {
  flex: 1 1 0;
  height: 100%;
  min-height: 0;
  padding-bottom: 12px;

  .tabs-header-wrapper {
    flex: 1 1 0;
    min-height: 0;
  }

  /* vendor 规则带 :not(#\9) 设了 display: block，必须用 !important 覆盖为纵向 flex 才能让图表撑满卡片高度 */
  :deep(.cs-tabs-root),
  :deep(.cs-tabs-body),
  :deep([class*='tabs-content-wrapper']),
  :deep([class*='tabs-content-active']) {
    display: flex !important;
    flex-direction: column !important;
    flex: 1 1 0 !important;
    min-height: 0 !important;
  }
}

.ranking-tab-content {
  width: 100%;
  min-width: 0;
}

.revenue-chart-wrap {
  width: 100%;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex: 1 1 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  padding-top: 8px;
  box-sizing: border-box;
}

.aws-echart {
  width: 100%;
  min-width: 0;
  min-height: 0;
  flex: 1 1 0;
}

.revenue-empty {
  width: 100%;
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
}

/* 窄卡片里页签标签不要折成两行：交给 CsTabs 的左右翻页按钮横向滚动 */
.ranking-tab-container :deep([class*='tabs-tab-label']) {
  white-space: nowrap;
}

/* 列宽合计作为表格下限，窄卡片里由 CsTable 自带的 wrapper 横向滚动，
   纵向滚动统一交给 CsBoardItem 原生容器避免双滚动条 */
.ranking-tab-content :deep(table) {
  min-inline-size: var(--analytics-table-min-width, 0);
}

.user-plan {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  white-space: nowrap;
}

.tabular-num {
  font-variant-numeric: tabular-nums;
  font-feature-settings: 'tnum' 1;
}

.rank-badge {
  font-size: 12px;
  font-weight: 700;

  &.rank-pos-1 {
    color: var(--color-text-status-warning-fabq6h, #ec7211);
  }

  &.rank-pos-2 {
    color: var(--color-text-body-secondary-66ygbb, #656871);
  }

  &.rank-pos-3 {
    color: var(--color-text-status-inactive-fqjc97, #879596);
  }
}

.user-main-name {
  font-weight: 700;
  color: var(--color-text-body-default-b2us04, #0f141a);
  font-size: 13px;
}

.user-sub-email {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  margin-top: 1px;
}

.usage-val {
  font-weight: 700;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  font-size: 12px;
}

.muted-percent {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-size: 12px;
}

.deleted-tag {
  display: inline-block;
  margin-inline-start: 6px;
  padding: 0 6px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  line-height: 16px;
  vertical-align: 1px;
  background: var(--color-background-container-header-irktp5, #f2f3f3);
  color: var(--color-text-status-inactive-fqjc97, #879596);
}
</style>
