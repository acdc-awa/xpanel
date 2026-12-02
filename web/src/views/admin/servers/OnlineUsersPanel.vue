<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  CsBadge,
  CsButton,
  CsContainer,
  CsOption,
  CsSelect,
  CsTable,
  CsTooltip,
  toast,
  type TableColumn,
  type TableSortingChangeDetail,
} from '@acdc-awa/cloudscape-vue'
import {
  getServerOnlineIPs,
  getServerUserRates,
  type OnlineUserIPItem,
  type UserRateItem,
} from '@/api/admin'
import TipIcon from '@/components/base/TipIcon.vue'
import { formatBytes } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'

// 节点在线用户面板（agent 心跳的连接级实时快照）：
// 服务器详情页与仪表盘监测抽屉共用；serverId 变化即自动加载。
const props = withDefaults(
  defineProps<{
    serverId: number
    /** 套卡片壳（刷新/说明进卡片头）；裸内容区时刷新/说明进顶部工具栏。 */
    boxed?: boolean
  }>(),
  { boxed: false },
)

const ONLINE_TIP =
  '当前持有活跃连接的用户与其连接来源 IP，随连接建立/断开实时变化（空闲保持的连接也计为在线）。列表为空表示当前无人在线，或服务器 Agent 版本过旧未上报。'
const RATE_TIP =
  '上行/下行是该用户最近一个采样窗口内的真实速率（按入站分别统计后合并）。速率来自节点快车道指标帧，刷新间隔由设置页「实时指标周期」决定（默认 3 秒）。'

/** 速率轮询周期：与主控默认的实时指标周期一致，纯内存读、开销可忽略。 */
const RATE_POLL_MS = 3000

const onlineUsers = ref<OnlineUserIPItem[]>([])
const onlineLoading = ref(false)

const rates = ref<UserRateItem[]>([])
const rateInbounds = ref<{ id: number; tag: string; name: string }[]>([])
const rateSupported = ref(false)
const sampledAt = ref(0)
/** 入站筛选：0 = 全部 */
const inboundFilter = ref(0)

/** 表头排序：默认按账号 ID 升序固定排列，3 秒轮询不会跳动；可点击上行/下行按速率排序。 */
const sortField = ref<'user_id' | 'up' | 'down'>('user_id')
const sortDescending = ref(false)

/** 多 IP 展开集合（按 email 持久化，跨 3 秒轮询保持展开态） */
const expandedUsers = ref<Set<string>>(new Set())

let pollTimer: number | undefined

async function loadOnlineUsers() {
  if (!props.serverId) return
  onlineLoading.value = true
  try {
    const { data } = await getServerOnlineIPs(props.serverId)
    if (data.code === 0) onlineUsers.value = data.data.users
  } catch {
    /* 面板内展示，失败不打扰 */
  } finally {
    onlineLoading.value = false
  }
}

async function loadRates() {
  if (!props.serverId) return
  try {
    const { data } = await getServerUserRates(props.serverId)
    if (data.code !== 0) return
    rates.value = data.data.rates ?? []
    // 入站下拉的选项只在集合真的变化时才替换，避免展开中的下拉被轮询收起
    const next = data.data.inbounds ?? []
    if (!sameInbounds(next, rateInbounds.value)) rateInbounds.value = next
    rateSupported.value = Boolean(data.data.supported)
    sampledAt.value = data.data.sampled_at ?? 0
    if (inboundFilter.value && !rateInbounds.value.some((i) => i.id === inboundFilter.value)) {
      inboundFilter.value = 0
    }
  } catch {
    /* 同上 */
  }
}

async function reload() {
  await Promise.all([loadOnlineUsers(), loadRates()])
}

function sameInbounds(
  a: { id: number; tag: string; name: string }[],
  b: { id: number; tag: string; name: string }[],
) {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i].id !== b[i].id || a[i].tag !== b[i].tag || a[i].name !== b[i].name) return false
  }
  return true
}

function startPoll() {
  stopPoll()
  pollTimer = window.setInterval(loadRates, RATE_POLL_MS)
}

function stopPoll() {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

function kindText(kind: OnlineUserIPItem['kind']) {
  if (kind === 'user') return '用户'
  if (kind === 'relay') return '中转'
  return '其他'
}

function kindColor(kind: OnlineUserIPItem['kind']) {
  if (kind === 'user') return 'green' as const
  if (kind === 'relay') return 'blue' as const
  return 'grey' as const
}

function inboundLabel(inb: { id: number; tag: string; name: string }) {
  return inb.name || inb.tag || `#${inb.id}`
}

/** 按筛选条件把 (用户, 入站) 速率行合并成 userId → {up, down}。 */
const rateByUser = computed(() => {
  const m = new Map<number, { up: number; down: number }>()
  for (const r of rates.value) {
    if (!r.user_id) continue
    if (inboundFilter.value && r.inbound_id !== inboundFilter.value) continue
    const cur = m.get(r.user_id) ?? { up: 0, down: 0 }
    cur.up += r.up
    cur.down += r.down
    m.set(r.user_id, cur)
  }
  return m
})

interface Row extends OnlineUserIPItem {
  rate?: { up: number; down: number }
}

function compareByIdentity(a: Row, b: Row): number {
  const aid = a.user_id ?? Number.MAX_SAFE_INTEGER
  const bid = b.user_id ?? Number.MAX_SAFE_INTEGER
  if (aid !== bid) return aid - bid
  return a.email.localeCompare(b.email)
}

const rows = computed<Row[]>(() => {
  const list: Row[] = onlineUsers.value.map((u) => ({
    ...u,
    rate: u.user_id ? rateByUser.value.get(u.user_id) : undefined,
  }))

  if (rateSupported.value) {
    const seen = new Set(onlineUsers.value.map((u) => u.user_id).filter((id): id is number => !!id))
    for (const [userId, agg] of rateByUser.value) {
      if (seen.has(userId)) continue
      const sample = rates.value.find((r) => r.user_id === userId)
      list.push({
        email: sample?.email ?? `#${userId}`,
        kind: 'user',
        user_id: userId,
        ips: [],
        rate: agg,
      })
    }
  }

  const filtered = rateSupported.value && inboundFilter.value ? list.filter((u) => u.rate) : list
  const dir = sortDescending.value ? -1 : 1

  return [...filtered].sort((a, b) => {
    let cmp = 0
    if (sortField.value === 'up') {
      cmp = (a.rate?.up ?? -1) - (b.rate?.up ?? -1)
    } else if (sortField.value === 'down') {
      cmp = (a.rate?.down ?? -1) - (b.rate?.down ?? -1)
    } else {
      cmp = compareByIdentity(a, b)
    }
    if (cmp !== 0) return cmp * dir
    return compareByIdentity(a, b)
  })
})

const columns = computed<TableColumn[]>(() => {
  const cols: TableColumn[] = [
    { id: 'user', header: '用户', sortingField: 'user_id', minWidth: 160 },
    { id: 'ips', header: '来源 IP', minWidth: 180 },
  ]
  if (rateSupported.value) {
    cols.push(
      { id: 'up', header: '上行', align: 'end', width: 96, sortingField: 'up', defaultSortDescending: true },
      { id: 'down', header: '下行', align: 'end', width: 96, sortingField: 'down', defaultSortDescending: true },
    )
  }
  return cols
})

const sortingColumn = computed(() => ({ sortingField: sortField.value }))

function onSortingChange(detail: TableSortingChangeDetail) {
  const field = detail.sortingColumn.sortingField
  if (field === 'user_id' || field === 'up' || field === 'down') {
    sortField.value = field
    sortDescending.value = detail.isDescending
  }
}

function fmtRate(v: number) {
  return `${formatBytes(Math.round(v))}/s`
}

function isUserExpanded(email: string): boolean {
  return expandedUsers.value.has(email)
}

function toggleExpandUser(email: string) {
  const next = new Set(expandedUsers.value)
  if (next.has(email)) next.delete(email)
  else next.add(email)
  expandedUsers.value = next
}

function visibleIpsOf(row: Row): string[] {
  if (!row.ips.length) return []
  return isUserExpanded(row.email) ? row.ips : row.ips.slice(0, 1)
}

async function copyIp(ip: string) {
  try {
    await navigator.clipboard.writeText(ip)
    toast.success(`已复制 ${ip}`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

/** 采样时刻（HH:mm:ss）：让管理员一眼看出这份速率有多新。 */
const sampledText = computed(() => {
  if (!rateSupported.value || !sampledAt.value) return ''
  const iso = new Date(sampledAt.value * 1000).toISOString()
  const text = formatDateTime(iso, '')
  return text ? `采样于 ${text.slice(-8)}` : ''
})

watch(
  () => props.serverId,
  (id) => {
    onlineUsers.value = []
    rates.value = []
    rateInbounds.value = []
    rateSupported.value = false
    inboundFilter.value = 0
    expandedUsers.value = new Set()
    sortField.value = 'user_id'
    sortDescending.value = false
    stopPoll()
    if (id) {
      void reload()
      startPoll()
    }
  },
  { immediate: true },
)

onBeforeUnmount(stopPoll)

// 供宿主在 Tab 重新激活/抽屉重开时强制重拉（serverId 未变时 watch 不触发）
defineExpose({ reload })
</script>

<template>
  <component :is="boxed ? CsContainer : 'div'" :header="boxed ? '在线用户' : undefined">
    <template v-if="boxed" #actions>
      <CsButton icon-name="refresh" :loading="onlineLoading" @click="reload">刷新</CsButton>
    </template>
    <template v-if="boxed" #info>
      <TipIcon :content="rateSupported ? `${ONLINE_TIP}${RATE_TIP}` : ONLINE_TIP" />
    </template>

    <div v-if="sampledText || (rateSupported && rateInbounds.length > 1) || !boxed" class="online-toolbar">
      <span v-if="sampledText" class="online-sampled">{{ sampledText }}</span>
      <CsSelect
        v-if="rateSupported && rateInbounds.length > 1"
        v-model="inboundFilter"
        class="online-filter"
        aria-label="按入站筛选"
      >
        <CsOption :value="0" label="全部入站" />
        <CsOption v-for="inb in rateInbounds" :key="inb.id" :value="inb.id" :label="inboundLabel(inb)" />
      </CsSelect>
      <template v-if="!boxed">
        <CsButton icon-name="refresh" :loading="onlineLoading" @click="reload">刷新</CsButton>
        <TipIcon :content="rateSupported ? `${ONLINE_TIP}${RATE_TIP}` : ONLINE_TIP" />
      </template>
    </div>

    <CsTable
      :items="rows"
      :columns="columns"
      :loading="onlineLoading && onlineUsers.length === 0"
      loading-text="正在获取在线用户…"
      empty-text="当前没有在线用户"
      track-by="email"
      row-density="compact"
      :sorting-column="sortingColumn"
      :sorting-descending="sortDescending"
      @sorting-change="onSortingChange"
    >
      <template #cell-user="{ row }">
        <div class="online-user-cell">
          <CsBadge class="online-kind-badge" :color="kindColor(row.kind)">{{ kindText(row.kind) }}</CsBadge>
          <CsTooltip :content="row.user_id ? `${row.email}（ID #${row.user_id}）` : row.email">
            <span class="online-email">{{ row.email }}</span>
          </CsTooltip>
        </div>
      </template>

      <template #cell-ips="{ row }">
        <div v-if="row.ips.length" class="online-ips-cell">
          <CsTooltip
            v-for="ip in visibleIpsOf(row)"
            :key="ip"
            :content="`${ip}（点击复制）`"
          >
            <button type="button" class="online-ip-chip" @click="copyIp(ip)">
              <code class="online-ip-text">{{ ip }}</code>
            </button>
          </CsTooltip>
          <button
            v-if="row.ips.length > 1"
            type="button"
            class="online-ip-more"
            :aria-expanded="isUserExpanded(row.email)"
            @click="toggleExpandUser(row.email)"
          >
            {{ isUserExpanded(row.email) ? '收起' : `+${row.ips.length - 1}` }}
          </button>
        </div>
        <span v-else class="online-muted">—</span>
      </template>

      <template #cell-up="{ row }">
        <span class="online-rate-value">{{ row.rate ? fmtRate(row.rate.up) : '—' }}</span>
      </template>

      <template #cell-down="{ row }">
        <span class="online-rate-value">{{ row.rate ? fmtRate(row.rate.down) : '—' }}</span>
      </template>
    </CsTable>
  </component>
</template>

<style scoped lang="scss">
.online-toolbar {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.online-sampled {
  margin-inline-end: auto;
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.online-filter {
  width: 220px;
}

.online-user-cell {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-inline-size: 100%;
  min-inline-size: 0;
}

.online-kind-badge {
  flex-shrink: 0;
  white-space: nowrap;
}

.online-email {
  display: inline-block;
  min-inline-size: 0;
  max-inline-size: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 500;
}

.online-ips-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-inline-size: 0;
}

.online-ip-chip {
  appearance: none;
  display: inline-flex;
  align-items: center;
  max-inline-size: 168px;
  padding: 2px 8px;
  border-radius: 8px;
  border: 1px solid var(--color-border-divider-default-diwd4w, #dedee3);
  background: var(--color-background-cell-shaded-twxsbz, transparent);
  color: var(--color-text-body-default-b2us04, #0f141a);
  cursor: pointer;
  transition: border-color 0.15s ease;

  &:hover {
    border-color: var(--color-border-input-focused-ppoq5z, #006ce0);
  }
}

.online-ip-text {
  display: block;
  max-inline-size: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--x-font-mono);
  font-size: 12px;
}

.online-ip-more {
  appearance: none;
  padding: 2px 7px;
  border-radius: 8px;
  border: 1px solid var(--color-border-divider-default-diwd4w, #dedee3);
  background: transparent;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;

  &:hover {
    border-color: var(--color-border-item-selected-7104rh, #006ce0);
    background: var(--color-background-item-selected-dotkup, rgba(0, 108, 224, 0.08));
  }
}

.online-muted {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.online-rate-value {
  font-family: var(--x-font-mono);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
</style>
