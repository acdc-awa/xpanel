<script setup lang="ts">
import { computed } from 'vue'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsContainer,
  CsKeyValuePairs,
  CsLink,
  CsProgressBar,
  CsSpaceBetween,
  toast,
  type KeyValuePair,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import type { CommandResult, ServerItem } from '@/api/admin'
import { formatBytes } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'
import { formatExpireDate, getExpiryStatus } from '@/utils/vps'
import {
  hasNicTrafficData,
  nicCycleRangeText,
  nicPartialText,
  nicQuotaColor,
  nicQuotaPercentText,
  nicQuotaStateText,
  nicTrafficOf,
  nicTrafficTooltip,
  nicUsageHeadline,
  quotaDirectionLabel,
} from '@/utils/server-nic-traffic'

const props = defineProps<{
  server: ServerItem
  statusData: CommandResult<any> | null
  statusLoading: boolean
}>()

const status = computed(() => (props.statusData?.data ?? null) as any)
const offline = computed(() => props.server.status !== 1)

function fmtTime(t: string | null | undefined) {
  if (!t) return '—'
  return formatDateTime(t, '—')
}

function formatUptime(sec: number) {
  if (!sec) return '0 秒'
  if (sec < 60) return `${sec} 秒`
  const m = Math.floor(sec / 60)
  const h = Math.floor(m / 60)
  const d = Math.floor(h / 24)
  if (d) return `${d} 天 ${h % 24} 小时`
  if (h) return `${h} 小时 ${m % 60} 分`
  return `${m} 分`
}

const hasConns = computed(() => (props.server.conn_tcp_established ?? -1) >= 0)
const connsText = computed(
  () =>
    `TCP 已建立 ${props.server.conn_tcp_established}，连接表 ${props.server.conn_tcp_total}，UDP socket ${props.server.conn_udp}`,
)

const processText = computed(() => {
  if (offline.value) return '服务器离线，无法查询实时进程'
  const s = status.value
  if (!s) return props.statusLoading ? '加载中…' : '未获取到进程信息'
  const parts: string[] = []
  if (s.pid) parts.push(`PID ${s.pid}`)
  if (s.uptime_sec !== undefined && s.uptime_sec !== null) parts.push(`已运行 ${formatUptime(s.uptime_sec)}`)
  if (s.started_at) parts.push(`启动于 ${fmtTime(s.started_at)}`)
  if (s.config_path) parts.push(s.config_path)
  return parts.join('，') || '未获取到进程信息'
})

const envItems = computed<KeyValuePair[]>(() => {
  const items: KeyValuePair[] = [
    { key: 'agent', label: 'Agent 版本', value: props.server.agent_version || '—' },
    { key: 'xray', label: 'Xray 内核', value: props.server.xray_version || '—' },
    { key: 'node_id', label: 'Node ID', value: props.server.node_id || '—' },
    { key: 'process', label: '实时进程', value: processText.value },
  ]
  if (hasConns.value) {
    items.push({ key: 'conns', label: '连接数', value: connsText.value })
  }
  return items
})

const expiryText = computed(() => {
  if (!props.server.expire_at) return '—'
  const st = getExpiryStatus(props.server.expire_at)
  const dateStr = formatExpireDate(props.server.expire_at)
  return st ? `${dateStr}（${st.text}）` : dateStr
})

const availabilityText = computed(() => {
  if (!props.server.show_in_availability) return '未公开'
  const pub = (props.server.public_name || '').trim()
  return pub ? `已展示（对外名：${pub}）` : '已展示（默认名称）'
})

const assetItems = computed<KeyValuePair[]>(() => [
  { key: 'host', label: '主机地址 / 域名', value: props.server.host || '—' },
  { key: 'location', label: '地区位置', value: props.server.location || '—' },
  { key: 'expire', label: '到期日期', value: expiryText.value },
  { key: 'billing', label: '计费周期 / 续费价格', value: [props.server.billing_cycle, props.server.price].filter(Boolean).join(' / ') || '—' },
  { key: 'idc', label: 'IDC 控制台', value: props.server.idc_address || '—' },
  { key: 'availability', label: '用户端可用性展示', value: availabilityText.value },
  { key: 'remark', label: '管理备注', value: props.server.remark || '—' },
])

// 网卡周期流量
const nic = computed(() => nicTrafficOf(props.server))
const nicHasData = computed(() => hasNicTrafficData(nic.value))
const nicRx = computed(() => (nic.value && nicHasData.value ? formatBytes(nic.value.rx_bytes) : '—'))
const nicTx = computed(() => (nic.value && nicHasData.value ? formatBytes(nic.value.tx_bytes) : '—'))
const nicTotal = computed(() => (nic.value && nicHasData.value ? formatBytes(nic.value.total_bytes) : '—'))
const nicRange = computed(() => (nic.value ? nicCycleRangeText(nic.value) : '—'))
const nicCycleLabel = computed(() => nic.value?.cycle_label ?? '')
const nicPartial = computed(() => nicPartialText(nic.value))
const nicUsage = computed(() => (nic.value && nicHasData.value ? nicUsageHeadline(nic.value) : '—'))
const nicPercent = computed(() =>
  nic.value && nic.value.quota_bytes > 0 && nicHasData.value ? nicQuotaPercentText(nic.value) : '',
)
const nicBarColor = computed(() => nicQuotaColor(nic.value))
const nicState = computed(() => nicQuotaStateText(nic.value))
const nicTip = computed(() => nicTrafficTooltip(nic.value))
const nicDirection = computed(() => quotaDirectionLabel(nic.value?.quota_direction))

const trafficItems = computed<KeyValuePair[]>(() => [
  { key: 'rx', label: '下行（Rx）', value: nicRx.value },
  { key: 'tx', label: '上行（Tx）', value: nicTx.value },
  { key: 'total', label: '合计', value: nicTotal.value },
])

async function copyText(text: string, label: string) {
  if (!text || text === '—') return
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}
</script>

<template>
  <CsSpaceBetween size="l">
    <!-- Container 1：运行环境 -->
    <CsContainer header="运行环境">
      <CsKeyValuePairs :items="envItems" :columns="2">
        <template #value="{ item }">
          <span v-if="item.key === 'node_id'" class="kv-copy-cell">
            <code class="kv-mono">{{ item.value }}</code>
            <CsButton
              v-if="server.node_id"
              variant="inline-icon"
              icon-name="copy"
              aria-label="复制 Node ID"
              @click="copyText(server.node_id, 'Node ID')"
            />
          </span>
          <span
            v-else
            class="kv-mono"
            :class="{ 'kv-secondary': item.key === 'process' && offline }"
          >{{ item.value }}</span>
        </template>
      </CsKeyValuePairs>
    </CsContainer>

    <!-- Container 2：网卡流量（本周期） -->
    <CsContainer header="网卡流量（本周期）">
      <template #info>
        <TipIcon :content="nicTip" />
      </template>
      <template #actions>
        <CsBadge v-if="nicState" :color="nic?.quota_state === 'exceeded' ? 'red' : 'severity-medium'">
          {{ nicState }}
        </CsBadge>
      </template>

      <CsSpaceBetween size="m">
        <CsKeyValuePairs :items="trafficItems" :columns="3">
          <template #value="{ item }">
            <span class="traffic-metric">{{ item.value }}</span>
          </template>
        </CsKeyValuePairs>

        <div v-if="nic && nic.quota_bytes > 0" class="traffic-quota">
          <div class="traffic-head">
            <span>额度进度（{{ nicDirection }}）</span>
            <span class="traffic-value">
              <strong :style="nicBarColor ? { color: nicBarColor } : {}">{{ nicUsage }}</strong>
              <span v-if="nicPercent" class="traffic-percent">({{ nicPercent }})</span>
            </span>
          </div>
          <CsProgressBar
            :value="nicHasData ? nic.quota_percent : 0"
            :bar-height="6"
            hide-text
            :color="nicBarColor"
            :aria-label="nicPercent ? `周期流量已用 ${nicPercent}` : '周期流量进度'"
          />
        </div>

        <div v-if="nic" class="traffic-meta">
          {{ nicRange }}（{{ nicCycleLabel }}）<template v-if="nicPartial">，{{ nicPartial }}</template>
        </div>

        <CsAlert v-if="nic && !nicHasData" type="info">
          服务器尚未上报可用的网卡计数（需要 Agent 升级或服务器在线）。
        </CsAlert>
        <CsAlert v-else-if="nic?.partial" type="info">
          本周期数据自 {{ nic.tracked_since }} 起，之前的部分不计入用量。
        </CsAlert>
      </CsSpaceBetween>
    </CsContainer>

    <!-- Container 3：基础资料与资产 -->
    <CsContainer header="基础资料与资产">
      <CsKeyValuePairs :items="assetItems" :columns="3">
        <template #value="{ item }">
          <CsLink
            v-if="item.key === 'idc' && server.idc_address"
            :href="server.idc_address"
            external
          >{{ server.idc_address }}</CsLink>
          <span v-else-if="item.key === 'host'" class="kv-mono">{{ item.value }}</span>
          <span v-else>{{ item.value }}</span>
        </template>
      </CsKeyValuePairs>
    </CsContainer>
  </CsSpaceBetween>
</template>

<style scoped lang="scss">
.kv-copy-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.kv-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  word-break: break-all;
}

.kv-secondary {
  font-family: inherit;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-metric {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.traffic-quota {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.traffic-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-value {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  font-variant-numeric: tabular-nums;
}

.traffic-percent {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-meta {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
}
</style>
