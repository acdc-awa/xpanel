<script setup lang="ts">
import { computed, inject } from 'vue'
import { CsSegmentedControl } from '@acdc-awa/cloudscape-vue'
import { CsPieChart, type PieChartDatum } from '@acdc-awa/cloudscape-vue/chart'
import { formatBytes } from '@/utils/format'
import DashboardBoardItem from '../DashboardBoardItem.vue'
import { rankPeriodOptions } from '../rank-period'
import type { DashboardContext } from '../types'

const emit = defineEmits<{
  (e: 'remove'): void
}>()

const ctx = inject<DashboardContext>('adminDashboardContext')!

const serverRank = computed(() => ctx.dashData.value?.server_rank ?? [])

const totalBytes = computed(() =>
  serverRank.value.reduce((acc, s) => acc + (s.total_bytes || 0), 0),
)

const pieData = computed<PieChartDatum[]>(() =>
  serverRank.value
    .filter((s) => (s.total_bytes || 0) > 0)
    .map((s) => {
      const base = s.name || `服务器#${s.server_id}`
      const pct = s.percent !== undefined
        ? s.percent.toFixed(1)
        : totalBytes.value > 0
          ? (((s.total_bytes || 0) / totalBytes.value) * 100).toFixed(1)
          : '0.0'
      return {
        title: s.deleted ? `${base}（已删除）` : base,
        value: s.total_bytes,
        details: [
          { key: '承载用量', value: formatBytes(s.total_bytes) },
          { key: '全网流量占比', value: `${pct}%`, accent: true },
        ],
      }
    }),
)

const innerMetricValue = computed(() =>
  totalBytes.value > 0 ? formatBytes(totalBytes.value) : undefined,
)
</script>

<template>
  <DashboardBoardItem
    item-id="traffic-share"
    title="流量分布"
    no-padding
    fit-content
    @refresh="ctx.refreshDashboard"
    @remove="emit('remove')"
  >
    <template #actions>
      <CsSegmentedControl
        v-model="ctx.rankPeriod.value"
        :options="rankPeriodOptions"
        @change="ctx.refreshDashboard"
      />
    </template>
    <div class="chart-container">
      <CsPieChart
        :data="pieData"
        variant="donut"
        fit-height
        :inner-metric-value="innerMetricValue"
        inner-metric-description="总流量"
        aria-label="服务器流量分布"
        empty-text="暂无流量数据"
      />
    </div>
  </DashboardBoardItem>
</template>

<style scoped lang="scss">
.chart-container {
  width: 100%;
  height: 100%;
  min-height: 0;
  min-width: 0;
  flex: 1 1 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  box-sizing: border-box;
  padding: 0 12px 12px;
}

:global(.cs-board-single-col) .chart-container {
  height: 240px;
  flex: none;
}
</style>
