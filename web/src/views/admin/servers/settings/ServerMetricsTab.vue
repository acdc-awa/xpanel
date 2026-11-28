<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsHeader,
  CsSegmentedControl,
  CsSpaceBetween,
  toast,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import { CsLineChart, type LineSeries } from '@acdc-awa/cloudscape-vue/chart'
import TipIcon from '@/components/base/TipIcon.vue'
import { getServerMetrics } from '@/api/admin'
import { errMsg } from '@/api/http'
import { formatAxisTime } from '@/utils/timezone'
import type { ServerMetricsData } from '@/api/types'

const props = defineProps<{
  serverId: number
  active: boolean
}>()

const range = ref<'1h' | '6h' | '24h' | '7d' | '30d'>('1h')
const loading = ref(false)
let visiblePending = 0
let requestSeq = 0
const metricsData = ref<ServerMetricsData | null>(null)

const RANGE_SPAN_HOURS: Record<string, number> = { '1h': 1, '6h': 6, '24h': 24, '7d': 168, '30d': 720 }

let refreshTimer: ReturnType<typeof setInterval> | null = null

const axisLabels = computed<string[]>(() => {
  const data = metricsData.value
  if (!data) return []
  const spanHours = RANGE_SPAN_HOURS[range.value] ?? 1
  const raw = data.timestamps_iso || []
  return raw.length ? raw.map((t) => formatAxisTime(t, spanHours)) : data.timestamps || []
})

function lineSeries(
  title: string,
  color: string,
  values: number[] | undefined,
  format: (value: number) => string,
): LineSeries {
  return {
    type: 'line',
    title,
    color,
    data: axisLabels.value.map((label, index) => ({ x: label, y: Number(values?.[index] ?? 0) })),
    valueFormatter: format,
  }
}

const PALETTE = {
  blue: 'var(--color-charts-palette-categorical-1-r41m2k, #688ae8)',
  pink: 'var(--color-charts-palette-categorical-2-37jc27, #c33d69)',
  green: 'var(--color-charts-palette-categorical-3-2qk36g, #2ea597)',
  purple: 'var(--color-charts-palette-categorical-4-greu4f, #8456ce)',
  orange: 'var(--color-charts-palette-categorical-5-5cbtgt, #e07941)',
}

const mbps = (value: number) => `${value.toFixed(2)} Mbps`
const percent = (value: number) => `${value.toFixed(1)}%`
const people = (value: number) => `${value.toFixed(0)} 人`

const netSeries = computed<LineSeries[]>(() => {
  const data = metricsData.value
  return [
    lineSeries('下行 (Rx)', PALETTE.blue, data?.rx_mbps, mbps),
    lineSeries('上行 (Tx)', PALETTE.purple, data?.tx_mbps, mbps),
  ]
})

const cpuSeries = computed<LineSeries[]>(() => {
  const data = metricsData.value
  return [lineSeries('CPU 使用率', PALETTE.green, data?.cpu, percent)]
})

const memSeries = computed<LineSeries[]>(() => {
  const data = metricsData.value
  return [
    lineSeries('内存', PALETTE.pink, data?.mem_percent, percent),
    lineSeries('磁盘', PALETTE.orange, data?.disk_percent, percent),
  ]
})

const userSeries = computed<LineSeries[]>(() => {
  const data = metricsData.value
  return [lineSeries('在线人数', PALETTE.blue, data?.online_users, people)]
})

function gaugeSeries(title: string, color: string, values: number[] | undefined): LineSeries {
  const data = axisLabels.value.flatMap((label, index) => {
    const value = values?.[index]
    return value === undefined || value < 0 ? [] : [{ x: label, y: value }]
  })
  return { type: 'line', title, color, data, valueFormatter: (value) => `${value.toFixed(0)} 个` }
}

const connSeries = computed<LineSeries[]>(() => {
  const data = metricsData.value
  return [
    gaugeSeries('TCP', PALETTE.green, data?.conn_tcp_total),
    gaugeSeries('UDP', PALETTE.purple, data?.conn_udp),
  ]
})

const formatPercentTick = (value: number) => `${value}%`
const formatCountTick = (value: number) => String(value)

const rangeOptions: SegmentedOption[] = [
  { id: '1h', text: '1 小时' },
  { id: '6h', text: '6 小时' },
  { id: '24h', text: '24 小时' },
  { id: '7d', text: '7 天' },
  { id: '30d', text: '30 天' },
]

function onRangeChange(detail: { selectedId: string | number }) {
  range.value = detail.selectedId as typeof range.value
}

async function loadData(background = false) {
  if (!props.serverId) return
  if (background && visiblePending > 0) return
  const seq = ++requestSeq
  if (!background) {
    visiblePending += 1
    loading.value = true
  }
  try {
    const { data } = await getServerMetrics(props.serverId, range.value)
    if (seq !== requestSeq) return
    if (data.code === 0) {
      metricsData.value = data.data
    } else if (!background) {
      toast.error(data.message)
    }
  } catch (e: any) {
    if (seq === requestSeq && !background) toast.error(errMsg(e, '加载监控数据失败'))
  } finally {
    if (!background) {
      visiblePending = Math.max(0, visiblePending - 1)
      loading.value = visiblePending > 0
    }
  }
}

function stopTimer() {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
}

watch(
  () => props.active,
  (active) => {
    if (active) {
      void loadData()
      stopTimer()
      refreshTimer = setInterval(() => void loadData(true), 15000)
    } else {
      stopTimer()
    }
  },
  { immediate: true },
)

watch(range, () => {
  if (props.active) void loadData()
})

watch(
  () => props.serverId,
  () => {
    metricsData.value = null
    if (props.active) void loadData()
  },
)

onUnmounted(stopTimer)
</script>

<template>
  <CsSpaceBetween size="l">
    <div class="metrics-toolbar">
      <div class="metrics-range">
        <CsSegmentedControl
          :model-value="range"
          :options="rangeOptions"
          label="监控时间范围"
          @change="onRangeChange"
        />
      </div>
      <CsButton icon-name="refresh" :loading="loading" @click="loadData()">刷新</CsButton>
    </div>

    <CsColumnLayout :columns="2">
      <CsContainer>
        <template #header>
          <CsHeader variant="h2">
            网络速率
            <template #info>
              <TipIcon content="整机物理网卡聚合速率，含节点上所有进程的流量，不只是 xray。" />
            </template>
          </CsHeader>
        </template>
        <CsLineChart
          class="chart-box"
          :series="netSeries"
          :height="220"
          :loading="loading"
          legend-align="center"
          y-title="Mbps"
          :y-tick-formatter="formatCountTick"
          aria-label="网络速率"
          empty-text="暂无监控数据"
        />
      </CsContainer>

      <CsContainer>
        <template #header>
          <CsHeader variant="h2">CPU 使用率</CsHeader>
        </template>
        <CsLineChart
          class="chart-box"
          :series="cpuSeries"
          :height="220"
          :loading="loading"
          legend-align="center"
          y-title="%"
          :y-tick-formatter="formatPercentTick"
          aria-label="CPU 使用率"
          empty-text="暂无监控数据"
        />
      </CsContainer>

      <CsContainer>
        <template #header>
          <CsHeader variant="h2">
            内存与磁盘
            <template #info>
              <TipIcon content="磁盘统计的是根分区（/）的用量。" />
            </template>
          </CsHeader>
        </template>
        <CsLineChart
          class="chart-box"
          :series="memSeries"
          :height="220"
          :loading="loading"
          legend-align="center"
          y-title="%"
          :y-tick-formatter="formatPercentTick"
          aria-label="内存与磁盘"
          empty-text="暂无监控数据"
        />
      </CsContainer>

      <CsContainer>
        <template #header>
          <CsHeader variant="h2">
            TCP/UDP 连接数
            <template #info>
              <TipIcon content="整机 socket 口径，含节点上所有进程。TCP 为连接表项总数（不含 LISTEN，含 TIME_WAIT 等残留）；UDP 是绑定的 socket 数，不是会话数。" />
            </template>
          </CsHeader>
        </template>
        <CsLineChart
          class="chart-box"
          :series="connSeries"
          :height="220"
          :loading="loading"
          legend-align="center"
          y-title="个"
          :y-tick-formatter="formatCountTick"
          aria-label="TCP/UDP 连接数"
          empty-text="暂无连接数数据"
        />
      </CsContainer>
    </CsColumnLayout>

    <CsContainer>
      <template #header>
        <CsHeader variant="h2">
          在线用户数
          <template #info>
            <TipIcon content="来自 xray 在线统计，同一用户的多个入站连接合并计数。" />
          </template>
        </CsHeader>
      </template>
      <CsLineChart
        class="chart-box"
        :series="userSeries"
        :height="220"
        :loading="loading"
        legend-align="center"
        y-title="人"
        :y-tick-formatter="formatCountTick"
        aria-label="在线用户数"
        empty-text="暂无监控数据"
      />
    </CsContainer>
  </CsSpaceBetween>
</template>

<style scoped lang="scss">
.metrics-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.metrics-range {
  flex: 1 1 auto;
  min-width: 0;
  overflow-x: auto;

  :deep(button) {
    white-space: nowrap;
  }
}

.chart-box {
  width: 100%;
}
</style>
