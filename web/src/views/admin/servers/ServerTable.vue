<script setup lang="ts">
import { computed } from 'vue'
import {
  CsButton,
  CsCheckbox,
  CsIcon,
  CsProgressRing,
  CsStatusIndicator,
  CsTable,
  CsTooltip,
  type BadgeColor,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import type { ServerItem, ServerNicTraffic } from '@/api/admin'
import { compareVersion } from '@/utils/version'
import { formatDateTime } from '@/utils/timezone'
import { formatExpireDate, getExpiryStatus, isUrl, normalizeUrl } from '@/utils/vps'
import { indicatorTypeOf, onlineChip, pushStateChip, xrayChip } from '@/utils/server-status'
import {
  hasNicTrafficData,
  nicQuotaColor,
  nicResetText,
  nicTrafficOf,
  nicTrafficTooltip,
  nicUsageParts,
} from '@/utils/server-nic-traffic'

const props = defineProps<{
  servers: ServerItem[]
  selectedIds: number[]
  selectMode: boolean
  allSelected: boolean
  indeterminate: boolean
  canReorder: boolean
  latestAgentVersion?: string
  latestXrayVersion?: string
  inboundCountMap: Record<number, number>
}>()

const emit = defineEmits<{
  (e: 'toggle-select', id: number, checked: boolean): void
  (e: 'toggle-select-all', checked: boolean): void
  (e: 'open-settings', row: ServerItem): void
  (e: 'restart', row: ServerItem): void
  (e: 'metrics', row: ServerItem): void
  (e: 'go-inbounds', row: ServerItem): void
  (e: 'copy-text', text: string, label: string): void
  (e: 'reorder', orderedIds: number[]): void
}>()

function versionAlertOf(row: ServerItem): { text: string; tip: string } | null {
  const names: string[] = []
  const detail: string[] = []
  if (props.latestAgentVersion && row.agent_version && compareVersion(row.agent_version, props.latestAgentVersion) < 0) {
    names.push('Agent')
    detail.push(`Agent ${row.agent_version} → ${props.latestAgentVersion}`)
  }
  if (props.latestXrayVersion && row.xray_version && compareVersion(row.xray_version, props.latestXrayVersion) < 0) {
    names.push('Xray')
    detail.push(`Xray ${row.xray_version} → ${props.latestXrayVersion}`)
  }
  if (!names.length) return null
  return { text: `${names.join('、')} 有新版`, tip: detail.join('；') }
}

function connsSummary(row: ServerItem): string {
  if ((row.conn_tcp_established ?? -1) < 0) return '—'
  return `TCP ${row.conn_tcp_established}, UDP ${row.conn_udp}`
}

type TagTone = 'info' | 'warn' | 'error' | 'neutral'

function toneOfColor(color: BadgeColor): TagTone {
  switch (color) {
    case 'red':
    case 'severity-critical':
    case 'severity-high':
      return 'error'
    case 'severity-medium':
    case 'severity-low':
      return 'warn'
    case 'blue':
      return 'info'
    default:
      return 'neutral'
  }
}

function statusMetaOf(row: ServerItem) {
  const comm = onlineChip(row)
  const xray = xrayChip(row)
  const push = pushStateChip(row)
  const alert = versionAlertOf(row)
  const heartbeat = row.last_seen_at ? formatDateTime(row.last_seen_at, '—').slice(5, 16) : '—'

  const tipParts = [
    comm.tip || '与服务器 Agent 连接正常',
    `Xray：${xray.text}`,
    `配置：${push.text}`,
    `心跳：${heartbeat}`,
    `Agent：${row.agent_version || '—'}`,
    `内核：${row.xray_version || '—'}`,
    `连接：${connsSummary(row)}`,
  ]

  const extraBadges: Array<{ text: string; tone: TagTone; tip: string }> = []
  if (row.status === 1 && xray.color !== 'green') {
    extraBadges.push({ text: xray.text, tone: toneOfColor(xray.color), tip: xray.tip })
  }
  if (row.status === 1 && push.color !== 'green' && push.color !== 'grey') {
    extraBadges.push({ text: push.text, tone: toneOfColor(push.color), tip: push.tip })
  }
  if (alert) {
    extraBadges.push({ text: alert.text, tone: 'warn', tip: alert.tip })
  }

  return { comm, extraBadges, tip: tipParts.join('；') }
}

function assetMetaOf(row: ServerItem) {
  const expiry = getExpiryStatus(row.expire_at)
  const cyclePrice = [row.billing_cycle, row.price].filter(Boolean).join(' ')
  const titleParts: string[] = []
  if (expiry?.tip) titleParts.push(expiry.tip)
  else if (row.expire_at) titleParts.push(`到期日：${formatExpireDate(row.expire_at)}`)
  if (cyclePrice) titleParts.push(cyclePrice)

  return {
    expiry,
    cyclePrice,
    title: titleParts.join('；') || undefined,
    hasAny: Boolean(row.expire_at || cyclePrice || row.idc_address),
  }
}

function trafficMetaOf(nic: ServerNicTraffic | undefined) {
  const hasData = hasNicTrafficData(nic)
  const parts = nic && hasData ? nicUsageParts(nic) : null
  const color = nic ? nicQuotaColor(nic) : undefined
  const resetText = nic && hasData && nic.quota_bytes > 0 ? nicResetText(nic) : ''
  return {
    nic,
    hasData,
    parts,
    resetText,
    tip: nicTrafficTooltip(nic),
    color,
    colorStyle: color ? { color } : undefined,
  }
}

const rows = computed(() =>
  props.servers.map((row) => ({
    id: row.id,
    row,
    selected: props.selectedIds.includes(row.id),
    status: statusMetaOf(row),
    traffic: trafficMetaOf(nicTrafficOf(row)),
    asset: assetMetaOf(row),
    inboundCount: props.inboundCountMap[row.id] ?? 0,
  })),
)

// 多选与拖拽互斥，统一占据第一列：多选模式首列为复选框，非多选模式由 CsTable 内置首列抓手接管。
const columns = computed<TableColumn[]>(() => {
  const cols: TableColumn[] = []
  if (props.selectMode) {
    cols.push({ id: 'select', width: 38, align: 'center' })
  }
  cols.push(
    { id: 'server', header: '服务器', minWidth: 180 },
    { id: 'status', header: '状态', minWidth: 110 },
    { id: 'traffic', header: '周期流量', minWidth: 150 },
    { id: 'asset', header: '到期/资产', minWidth: 110 },
    { id: 'inbounds', header: '入站数', width: 72 },
    { id: 'actions', header: '操作', width: 176 },
  )
  return cols
})

function onTableReorder(detail: TableReorderDetail) {
  emit('reorder', detail.orderedKeys.map(Number))
}
</script>

<template>
  <CsTable
    class="server-cs-table"
    :items="rows"
    :columns="columns"
    track-by="id"
    row-density="comfortable"
    :draggable-rows="!selectMode && canReorder"
    drag-handle-label="拖拽调整服务器顺序"
    aria-label="服务器列表"
    :row-class="(item) => ({ 'server-row--selected': item.selected })"
    @reorder="onTableReorder"
  >
    <template #header-select>
      <CsCheckbox
        :model-value="allSelected"
        :indeterminate="indeterminate"
        aria-label="全选服务器"
        @change="(v: boolean) => emit('toggle-select-all', !!v)"
      />
    </template>

    <template #cell-select="{ item }">
      <CsCheckbox
        :model-value="item.selected"
        :aria-label="`选择服务器 ${item.row.name}`"
        @change="(v: boolean) => emit('toggle-select', item.row.id, !!v)"
      />
    </template>

    <template #cell-server="{ item }">
      <div class="server-cell">
        <div class="server-name-line">
          <button
            type="button"
            class="server-name-btn"
            :title="item.row.remark ? `备注：${item.row.remark}` : '点击打开服务器设置'"
            @click="emit('open-settings', item.row)"
          >
            {{ item.row.name }}
          </button>
          <span v-if="item.row.location" class="soft-tag soft-tag--info">{{ item.row.location }}</span>
        </div>
        <button
          type="button"
          class="server-host-btn cell-mono"
          :title="`点击复制服务器地址：${item.row.host}`"
          @click="emit('copy-text', item.row.host, '服务器地址')"
        >
          <span class="server-host-text">{{ item.row.host }}</span>
          <CsIcon name="copy" size="small" class="host-copy-icon" />
        </button>
      </div>
    </template>

    <template #cell-status="{ item }">
      <div class="status-cell">
        <CsTooltip :content="item.status.tip">
          <CsStatusIndicator
            :type="indicatorTypeOf(item.status.comm.color)"
            :text="item.status.comm.text"
          />
        </CsTooltip>
        <CsTooltip v-for="b in item.status.extraBadges" :key="b.text" :content="b.tip">
          <span class="soft-tag status-extra-badge" :class="`soft-tag--${b.tone}`">{{ b.text }}</span>
        </CsTooltip>
      </div>
    </template>

    <template #cell-traffic="{ item }">
      <CsTooltip :content="item.traffic.tip">
        <div v-if="item.traffic.nic && item.traffic.hasData && item.traffic.parts" class="traffic-stack">
          <div class="traffic-cell">
            <CsProgressRing
              v-if="item.traffic.nic.quota_bytes > 0"
              :value="item.traffic.nic.quota_used_bytes > 0 ? item.traffic.nic.quota_percent : 0"
              :color="item.traffic.color || undefined"
            />
            <span class="traffic-text cell-mono">
              <strong :style="item.traffic.colorStyle">{{ item.traffic.parts.used }}</strong>
              <span> / </span>
              <span v-if="item.traffic.nic.quota_bytes > 0">{{ item.traffic.parts.quota }}</span>
              <span v-else class="traffic-inf">∞</span>
            </span>
          </div>
          <span v-if="item.traffic.resetText" class="traffic-reset">{{ item.traffic.resetText }}</span>
        </div>
        <span v-else class="cell-muted">—</span>
      </CsTooltip>
    </template>

    <template #cell-asset="{ item }">
      <div v-if="item.asset.hasAny" class="asset-cell">
        <div v-if="item.row.expire_at" class="expire-stack" :title="item.asset.title">
          <span
            class="expire-date cell-mono"
            :style="item.asset.expiry?.isUrgent ? { color: item.asset.expiry.color, fontWeight: 600 } : undefined"
          >
            {{ formatExpireDate(item.row.expire_at) }}
          </span>
          <CsTooltip v-if="item.asset.expiry?.isUrgent" :content="item.asset.expiry.tip">
            <span class="expire-note" :style="{ color: item.asset.expiry.color }">
              {{ item.asset.expiry.text }}
            </span>
          </CsTooltip>
        </div>
        <span
          v-else-if="item.asset.cyclePrice"
          class="asset-cycle-text"
          :title="item.asset.title"
        >
          {{ item.asset.cyclePrice }}
        </span>
        <CsButton
          v-if="item.row.idc_address && isUrl(item.row.idc_address)"
          variant="inline-link"
          icon-name="external"
          :href="normalizeUrl(item.row.idc_address)"
          target="_blank"
          aria-label="打开 IDC 控制台"
        >
          IDC
        </CsButton>
        <CsButton
          v-else-if="item.row.idc_address"
          variant="inline-link"
          icon-name="copy"
          :aria-label="`复制 IDC 地址：${item.row.idc_address}`"
          @click="emit('copy-text', item.row.idc_address || '', 'IDC 地址')"
        >
          IDC
        </CsButton>
      </div>
      <span v-else class="cell-muted">—</span>
    </template>

    <template #cell-inbounds="{ item }">
      <CsButton variant="inline-link" aria-label="前往入站管理查看" @click="emit('go-inbounds', item.row)">
        <span class="cell-mono">{{ item.inboundCount }}</span>
      </CsButton>
    </template>

    <template #cell-actions="{ item }">
      <div class="row-actions">
        <CsButton :wrap-text="false" @click="emit('metrics', item.row)">监控</CsButton>
        <CsButton :wrap-text="false" @click="emit('open-settings', item.row)">设置</CsButton>
        <CsButton :wrap-text="false" @click="emit('restart', item.row)">重启</CsButton>
      </div>
    </template>
  </CsTable>
</template>

<style scoped lang="scss">
.server-cs-table :deep(tr.server-row--selected) {
  background: var(--color-background-status-info-lki61z);
}

.server-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.server-name-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.server-name-btn {
  padding: 0;
  border: 0;
  background: transparent;
  font-family: inherit;
  font-size: 14px;
  font-weight: 600;
  line-height: 20px;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  text-align: start;
  cursor: pointer;

  &:hover {
    text-decoration: underline;
  }
}

.server-host-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: 0;
  background: transparent;
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  text-align: start;
  cursor: pointer;
  width: fit-content;
  max-width: 100%;

  .host-copy-icon {
    opacity: 0;
    transition: opacity 0.15s ease;
    flex: none;
  }

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);

    .host-copy-icon {
      opacity: 1;
    }
  }
}

.server-host-text {
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.status-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}

.status-extra-badge {
  cursor: help;
}

.traffic-cell {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  vertical-align: middle;
  white-space: nowrap;
}




.traffic-stack {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.traffic-reset {
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  white-space: nowrap;
}

.traffic-text {
  font-variant-numeric: tabular-nums;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.traffic-inf {
  font-family: var(--font-family-base-c9u5cr, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif);
  font-size: 14px;
}

.asset-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}

.expire-stack {
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.expire-date {
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.expire-note {
  font-size: 12px;
  line-height: 16px;
  font-weight: 500;
  cursor: help;
}

.asset-cycle-text {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.soft-tag {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
  font-size: 12px;
  font-weight: 500;
  line-height: 16px;
  white-space: nowrap;
  flex-shrink: 0;
}

.soft-tag--info {
  color: var(--color-text-status-info-su6k9n);
  background: var(--color-background-status-info-lki61z);
  border-color: var(--color-border-status-info-e5c14y);
}

.soft-tag--warn {
  color: var(--color-text-status-warning-fabq6h, #8d6605);
  background: var(--color-background-status-warning-52cylj);
  border-color: rgba(245, 158, 11, 0.3);
}

.soft-tag--error {
  color: var(--color-text-status-error-ri38gt, #db0000);
  background: var(--color-background-status-error-edh6bo);
  border-color: rgba(239, 68, 68, 0.3);
}

.soft-tag--neutral {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  background: var(--color-background-cell-shaded-twxsbz);
  border-color: var(--color-border-divider-default-diwd4w, #e9ebed);
}

.row-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
</style>
