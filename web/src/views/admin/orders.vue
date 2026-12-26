<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import { formatMoney, formatOrderContent } from '@/utils/format'
import { formatDateTimeMinute } from '@/utils/timezone'
import { messageBox, toast } from '@acdc-awa/cloudscape-vue'
import {
  CsBadge,
  CsButton,
  CsContainer,
  CsDateRangePicker,
  CsHeader,
  CsPage,
  CsPaginationBar,
  CsPropertyFilter,
  CsTable,
  CsToolbar,
} from '@acdc-awa/cloudscape-vue'
import type {
  BadgeColor,
  DateRangeValue,
  PropertyFilterOption,
  PropertyFilterProperty,
  PropertyFilterQuery,
  TableColumn,
} from '@acdc-awa/cloudscape-vue'
import { adminCancelOrder, getOrders, type Order } from '@/api/admin'
import { errMsg } from '@/api/http'
import HighlightText from '@/components/base/HighlightText.vue'

const isMobile = useMediaQuery(MQ.tablet)
const list = ref<Order[]>([])
const total = ref(0)
const loading = ref(false)
const page = ref(1)
const size = ref(10)

const filterQuery = ref<PropertyFilterQuery>({ tokens: [], operation: 'and' })
const timeRangeDraft = ref<DateRangeValue | null>(null)

const FILTERING_PROPERTIES: PropertyFilterProperty[] = [
  { key: 'order_type', propertyLabel: '订单类型', groupValuesLabel: '选择订单类型', single: true },
  { key: 'status', propertyLabel: '状态', groupValuesLabel: '选择订单状态', single: true },
  {
    key: 'user',
    propertyLabel: '订购用户',
    groupValuesLabel: '选择或输入用户邮箱 / ID',
    single: true,
    placeholder: '输入邮箱或用户 ID',
  },
  { key: 'payment_method', propertyLabel: '支付方式', groupValuesLabel: '选择支付方式', single: true },
  {
    key: 'time_range',
    propertyLabel: '创建时间',
    groupValuesLabel: '选择起止时间范围',
    single: true,
    customControl: true,
    placeholder: '选择起止时间',
  },
]

const STATIC_FILTERING_OPTIONS: PropertyFilterOption[] = [
  { propertyKey: 'order_type', value: 'plan', label: '套餐订单' },
  { propertyKey: 'order_type', value: 'recharge', label: '充值订单' },
  { propertyKey: 'status', value: 'paid', label: '已支付' },
  { propertyKey: 'status', value: 'pending', label: '待支付' },
  { propertyKey: 'status', value: 'cancelled', label: '已取消' },
  { propertyKey: 'payment_method', value: 'balance', label: '余额' },
  { propertyKey: 'payment_method', value: 'gift_card', label: '卡密' },
  { propertyKey: 'payment_method', value: 'online', label: '在线支付' },
]

const filteringOptions = computed<PropertyFilterOption[]>(() => {
  const seen = new Set<string>()
  const dyn: PropertyFilterOption[] = []
  for (const row of list.value) {
    const email = row.email?.trim()
    if (!email || seen.has(email)) continue
    seen.add(email)
    dyn.push({ propertyKey: 'user', value: email, label: email })
  }
  return [...STATIC_FILTERING_OPTIONS, ...dyn]
})

const TIME_RANGE_SEP = ' ~ '

function parseTimeRangeValue(raw: string): DateRangeValue | null {
  const parts = raw.split(TIME_RANGE_SEP).map((s) => s.trim())
  if (parts.length !== 2 || !parts[0] || !parts[1]) return null
  return { start: parts[0], end: parts[1] }
}

function formatTimeRangeLabel(range: DateRangeValue): string {
  const fmt = (iso: string) => {
    const d = new Date(iso)
    if (Number.isNaN(d.getTime())) return iso
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
  }
  return `${fmt(range.start)} ~ ${fmt(range.end)}`
}

function onTimeRangePicked(
  range: DateRangeValue | null,
  commit: (value: string, label?: string) => void,
) {
  timeRangeDraft.value = range
  if (!range?.start || !range?.end) return
  commit(`${range.start}${TIME_RANGE_SEP}${range.end}`, formatTimeRangeLabel(range))
  timeRangeDraft.value = null
}

function currentFilters() {
  let orderType = ''
  let status = ''
  let paymentMethod = ''
  let startTime = ''
  let endTime = ''
  let email = ''
  let userId: number | undefined
  const freeTexts: string[] = []

  for (const tok of filterQuery.value.tokens) {
    const val = tok.value.trim()
    if (!val) continue
    if (!tok.propertyKey) {
      freeTexts.push(val)
      continue
    }
    switch (tok.propertyKey) {
      case 'order_type':
        orderType = val
        break
      case 'status':
        status = val
        break
      case 'user': {
        const cleaned = val.startsWith('#') ? val.slice(1) : val
        if (/^\d+$/.test(cleaned)) {
          const n = Number(cleaned)
          if (n > 0) userId = n
        } else {
          email = val
        }
        break
      }
      case 'payment_method':
        paymentMethod = val
        break
      case 'time_range': {
        const parsed = parseTimeRangeValue(val)
        if (parsed) {
          startTime = parsed.start
          endTime = parsed.end
        }
        break
      }
    }
  }
  return {
    orderType: orderType || undefined,
    status: status || undefined,
    keyword: freeTexts.length ? freeTexts.join(' ') : undefined,
    extra: {
      payment_method: paymentMethod || undefined,
      start_time: startTime || undefined,
      end_time: endTime || undefined,
      email: email || undefined,
      user_id: userId,
    },
  }
}

async function load() {
  loading.value = true
  try {
    const f = currentFilters()
    const { data } = await getOrders(page.value, size.value, f.status, f.keyword, f.orderType, f.extra)
    if (data.code === 0) {
      list.value = data.data.items
      total.value = data.data.total
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载订单失败'))
  } finally {
    loading.value = false
  }
}

function onQueryChange(next: PropertyFilterQuery) {
  filterQuery.value = next
  page.value = 1
  load()
}

function filterByEmail(email: string) {
  const trimmed = email.trim()
  if (!trimmed) return
  const rest = filterQuery.value.tokens.filter((t) => t.propertyKey !== 'user')
  filterQuery.value = {
    operation: 'and',
    tokens: [...rest, { propertyKey: 'user', operator: '=', value: trimmed, label: trimmed }],
  }
  page.value = 1
  load()
}

onMounted(load)

const hasFilters = computed(() => filterQuery.value.tokens.length > 0)

const freeKeywords = computed(() =>
  filterQuery.value.tokens
    .filter((t) => !t.propertyKey && t.value.trim())
    .map((t) => t.value.trim()),
)

const emailKeywords = computed(() => {
  const kws = [...freeKeywords.value]
  for (const t of filterQuery.value.tokens) {
    if (t.propertyKey === 'user') {
      const v = t.value.trim()
      if (v && !/^#?\d+$/.test(v)) kws.push(v)
    }
  }
  return kws
})

const emptyText = computed(() =>
  hasFilters.value ? '未找到符合条件的订单记录' : '暂无订购记录',
)

const orderColumns: TableColumn[] = [
  { id: 'id', header: '#ID' },
  { id: 'plan_name', header: '订单内容' },
  { id: 'email', header: '订购用户' },
  { id: 'status', header: '状态' },
  { id: 'amount', header: '金额' },
  { id: 'payment_method', header: '支付方式' },
  { id: 'created_at', header: '创建时间' },
  { id: 'paid_at', header: '支付时间' },
  { id: 'order_no', header: '订单号' },
  { id: 'actions', header: '操作' },
]

const cancellingOrderNo = ref('')

const cancelReasonLabelMap: Record<string, string> = {
  timeout: '超时未支付自动关闭',
  user_cancel: '用户手动取消',
  admin_cancel: '管理员手动取消',
  replaced: '被新订单替换',
}

function orderStatusTitle(row: Order): string | undefined {
  if (row.status !== 'cancelled' || !row.cancel_reason) return undefined
  return cancelReasonLabelMap[row.cancel_reason] ?? row.cancel_reason
}

async function handleCancelOrder(row: Order) {
  if (row.status !== 'pending' || cancellingOrderNo.value) return
  try {
    await messageBox.confirm(
      `确认取消待支付订单 ${row.order_no}？取消后无法恢复，迟到的支付回调也不会自动入账。`,
      '取消订单',
      {
        type: 'warning',
        confirmButtonText: '确认取消',
        cancelButtonText: '返回',
      },
    )
  } catch {
    return
  }
  cancellingOrderNo.value = row.order_no
  try {
    const { data } = await adminCancelOrder(row.order_no)
    if (data.code === 0) {
      toast.success('订单已取消')
      await load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '取消订单失败'))
  } finally {
    cancellingOrderNo.value = ''
  }
}

const orderStatusMap: Record<string, { color: BadgeColor; text: string }> = {
  pending: { color: 'severity-medium', text: '待支付' },
  paid: { color: 'green', text: '已支付' },
  cancelled: { color: 'grey', text: '已取消' },
}

function fmtTime(t: string | null) {
  return t ? formatDateTimeMinute(t) : '—'
}

function orderHasAmountChange(row: Order) {
  return row.status === 'paid' && row.amount_cents > 0
}

function formatOrderAmount(row: Order) {
  if (row.amount_cents === 0) return formatMoney(0)
  const prefix = row.order_type === 'recharge' ? '+' : '-'
  return `${prefix}${formatMoney(row.amount_cents)}`
}

function orderMethodLabel(row: Order) {
  if (row.payment_method === 'balance') return '余额'
  if (row.payment_method === 'gift_card') return '卡密'
  return row.payment_channel || row.payment_method || '—'
}
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsPropertyFilter
        class="orders-filter"
        :query="filterQuery"
        :filtering-properties="FILTERING_PROPERTIES"
        :filtering-options="filteringOptions"
        filtering-placeholder="按订单类型、状态、订购用户、支付方式筛选，或搜索订单号"
        inline-tokens
        @change="onQueryChange"
      >
        <template #custom-control="{ property, apply }">
          <div v-if="property.key === 'time_range'" class="orders-time-control">
            <CsDateRangePicker
              :model-value="timeRangeDraft"
              show-time
              placeholder="点击选择起止时间（支持快捷预设）"
              @update:model-value="(val) => onTimeRangePicked(val, apply)"
            />
          </div>
        </template>
      </CsPropertyFilter>
      <CsButton
        v-if="isMobile"
        class="orders-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="load"
      />
      <template #actions>
        <CsButton v-if="!isMobile" icon-name="refresh" @click="load">刷新</CsButton>
      </template>
    </CsToolbar>

    <CsContainer>
      <template #header>
        <div class="orders-list-head">
          <span class="orders-list-title"><CsHeader variant="h2">服务订购记录</CsHeader></span>
          <span class="orders-list-count">共 {{ total }} 条订单</span>
        </div>
      </template>

      <CsTable
        :wrap-lines="false"
        :items="list"
        :columns="orderColumns"
        :loading="loading"
        loading-text="加载中…"
        track-by="id"
        :empty-text="emptyText"
      >
        <template #cell-id="{ row }">
          <span class="cell-mono order-id">#{{ row.id }}</span>
        </template>
        <template #cell-plan_name="{ row }">
          <span>{{ formatOrderContent(row) }}</span>
        </template>
        <template #cell-email="{ row }">
          <button
            v-if="row.email"
            type="button"
            class="cell-mono order-email-btn"
            title="点击按此用户筛选订单"
            @click="filterByEmail(row.email)"
          >
            <HighlightText :text="row.email" :keyword="emailKeywords" />
          </button>
          <span v-else class="cell-muted">—</span>
        </template>
        <template #cell-status="{ row }">
          <span :title="orderStatusTitle(row)">
            <CsBadge :color="orderStatusMap[row.status]?.color ?? 'grey'">
              {{ orderStatusMap[row.status]?.text ?? row.status }}
            </CsBadge>
          </span>
        </template>
        <template #cell-amount="{ row }">
          <span
            class="cell-mono"
            :class="orderHasAmountChange(row) ? 'amount-changed' : 'amount-unchanged'"
          >
            <strong>{{ formatOrderAmount(row) }}</strong>
          </span>
        </template>
        <template #cell-payment_method="{ row }">
          <span v-if="orderMethodLabel(row) !== '—'">{{ orderMethodLabel(row) }}</span>
          <span v-else class="cell-muted">—</span>
        </template>
        <template #cell-created_at="{ row }">
          <span class="cell-mono">{{ fmtTime(row.created_at) }}</span>
        </template>
        <template #cell-paid_at="{ row }">
          <span v-if="row.paid_at" class="cell-mono">{{ fmtTime(row.paid_at) }}</span>
          <span v-else class="cell-muted">—</span>
        </template>
        <template #cell-order_no="{ row }">
          <code class="cell-mono"><HighlightText :text="row.order_no" :keyword="freeKeywords" /></code>
        </template>
        <template #cell-actions="{ row }">
          <CsButton
            v-if="row.status === 'pending'"
            variant="danger-outline"
            :wrap-text="false"
            :loading="cancellingOrderNo === row.order_no"
            @click="handleCancelOrder(row)"
          >
            取消
          </CsButton>
          <span v-else class="cell-muted">—</span>
        </template>
      </CsTable>

      <template #footer>
        <CsPaginationBar
          v-if="total > 0"
          v-model:current-page="page"
          v-model:page-size="size"
          :total="total"
          :page-sizes="[10, 20, 50, 100]"
          show-total
          show-page-sizes
          @current-change="load"
          @size-change="() => { page = 1; load() }"
        />
      </template>
    </CsContainer>
  </CsPage>
</template>

<style scoped lang="scss">
.orders-filter {
  flex: 1 1 260px;
  max-inline-size: 560px;
  min-inline-size: 0;
}

:deep(.cs-toolbar) {
  align-items: flex-start;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
    align-items: flex-start;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .orders-filter {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .orders-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
    margin-block-start: 2px;
  }
}

.orders-list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  min-inline-size: 0;

  .orders-list-title {
    display: inline-flex;
    flex: 0 0 auto;
    min-inline-size: 0;
  }
}

.orders-list-count {
  margin-inline-start: auto;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.orders-time-control {
  padding: 2px 0;
}

.order-id {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.order-email-btn {
  appearance: none;
  border: 0;
  background: transparent;
  padding: 0;
  color: var(--color-text-body-default-b2us04, #0f141a);
  cursor: pointer;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
    text-decoration: underline;
  }
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.amount-changed {
  color: var(--color-text-link-default-qabnuk, #0972d3);
}

.amount-unchanged {
  color: var(--color-text-body-default-b2us04, #0f141a);
}
</style>
