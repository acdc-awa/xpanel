<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsButton,
  CsContainer,
  CsDateRangePicker,
  CsHeader,
  CsModal,
  CsPage,
  CsPaginationBar,
  CsPropertyFilter,
  CsSpinner,
  CsTable,
  CsTabs,
  CsToolbar,
} from '@acdc-awa/cloudscape-vue'
import type {
  DateRangeValue,
  PropertyFilterOption,
  PropertyFilterProperty,
  PropertyFilterQuery,
  PropertyFilterToken,
  TabItem,
  TableColumn,
} from '@acdc-awa/cloudscape-vue'
import { exportAuditLogs, getAuditLog, getAuditLogs, type AuditLog, type AuditLogQueryParams } from '@/api/admin'
import { getActionMeta, renderAudit, type AuditView } from '@/utils/auditRender'
import { formatDateTime } from '@/utils/timezone'
import { errMsg } from '@/api/http'
import { toast } from '@acdc-awa/cloudscape-vue'
import HighlightText from '@/components/base/HighlightText.vue'

const isMobile = useMediaQuery(MQ.tablet)
const list = ref<AuditLog[]>([])
const total = ref(0)
const loading = ref(false)
const page = ref(1)
const size = ref(10)

const filterQuery = ref<PropertyFilterQuery>({
  tokens: [],
  operation: 'and',
})
const draftTimeRange = ref<DateRangeValue | null>(null)

const filteringProperties: PropertyFilterProperty[] = [
  { key: 'category', propertyLabel: '分类', groupValuesLabel: '选择分类（支持手写 分类 != billing）', operators: ['=', '!='] },
  { key: 'operator_type', propertyLabel: '操作人类型', groupValuesLabel: '选择操作人类型（支持 !=）', operators: ['=', '!='] },
  {
    key: 'operator_name',
    propertyLabel: '操作人',
    groupValuesLabel: '选择或输入操作人邮箱（支持 !=）',
    operators: ['=', '!='],
    placeholder: '输入操作人邮箱后按回车',
  },
  {
    key: 'ip',
    propertyLabel: 'IP',
    groupValuesLabel: '选择或输入来源 IP（支持手写 IP != x.x.x.x）',
    operators: ['=', '!='],
    placeholder: '输入 IP 或手写 IP != 1.2.3.4',
  },
  { key: 'target_type', propertyLabel: '目标类型', groupValuesLabel: '选择目标类型（支持 !=）', operators: ['=', '!='] },
  {
    key: 'target_id',
    propertyLabel: '目标 ID',
    groupValuesLabel: '输入目标数字 ID（支持 !=）',
    operators: ['=', '!='],
    placeholder: '输入数字 ID 后按回车',
  },
  { key: 'result', propertyLabel: '结果', groupValuesLabel: '选择结果（支持 !=）', operators: ['=', '!='], single: true },
  {
    key: 'time_range',
    propertyLabel: '时间范围',
    groupValuesLabel: '选择起止时间范围',
    single: true,
    customControl: true,
    placeholder: '选择起止时间',
  },
  {
    key: 'action',
    propertyLabel: '动作码',
    groupValuesLabel: '输入精确动作码（支持 !=）',
    operators: ['=', '!='],
    placeholder: '如 subscription_expired',
  },
]

const STATIC_FILTER_OPTIONS: PropertyFilterOption[] = [
  { propertyKey: 'category', value: 'servers', label: '服务器管理' },
  { propertyKey: 'category', value: 'users', label: '用户管理' },
  { propertyKey: 'category', value: 'billing', label: '财务套餐' },
  { propertyKey: 'category', value: 'inbounds', label: '入站证书' },
  { propertyKey: 'category', value: 'settings', label: '系统设置' },
  { propertyKey: 'category', value: 'auth', label: '身份认证' },
  { propertyKey: 'category', value: 'other', label: '其他' },
  { propertyKey: 'operator_type', value: 'admin', label: '管理员' },
  { propertyKey: 'operator_type', value: 'user', label: '普通用户' },
  { propertyKey: 'operator_type', value: 'system', label: '系统任务' },
  { propertyKey: 'target_type', value: 'user', label: '用户' },
  { propertyKey: 'target_type', value: 'server', label: '服务器' },
  { propertyKey: 'target_type', value: 'inbound', label: '入站' },
  { propertyKey: 'target_type', value: 'plan', label: '套餐' },
  { propertyKey: 'target_type', value: 'order', label: '订单' },
  { propertyKey: 'target_type', value: 'cert', label: '证书' },
  { propertyKey: 'target_type', value: 'ca_cert', label: 'CA 证书' },
  { propertyKey: 'target_type', value: 'permission_group', label: '权限组' },
  { propertyKey: 'target_type', value: 'access_point', label: '接入点' },
  { propertyKey: 'target_type', value: 'sub_template', label: '订阅模板' },
  { propertyKey: 'target_type', value: 'notice', label: '公告' },
  { propertyKey: 'target_type', value: 'gift_card', label: '礼品卡' },
  { propertyKey: 'target_type', value: 'invitation', label: '邀请码' },
  { propertyKey: 'target_type', value: 'backup', label: '备份' },
  { propertyKey: 'target_type', value: 'media', label: '媒体文件' },
  { propertyKey: 'result', value: 'success', label: '成功' },
  { propertyKey: 'result', value: 'fail', label: '失败' },
]

// 静态枚举 + 当前已加载日志中出现过的操作人邮箱与来源 IP，方便下拉直选
const filteringOptions = computed<PropertyFilterOption[]>(() => {
  const seenOps = new Set<string>()
  const seenIPs = new Set<string>()
  const dyn: PropertyFilterOption[] = []
  for (const row of list.value) {
    const name = row.operator_name?.trim()
    if (name && !seenOps.has(name)) {
      seenOps.add(name)
      dyn.push({ propertyKey: 'operator_name', value: name, label: name })
    }
    const ip = row.ip?.trim()
    if (ip && !seenIPs.has(ip)) {
      seenIPs.add(ip)
      dyn.push({ propertyKey: 'ip', value: ip, label: ip })
    }
  }
  return [...STATIC_FILTER_OPTIONS, ...dyn]
})

const exporting = ref(false)

// 结束时间按「所选那一秒的末日」提交：日期选择器只到秒，直接 toISOString 会把
// 23:59:59 之后的操作排除在外（看起来像「明明刚发生却搜不到」）。
function endTimeISO(v: string | null) {
  if (!v) return undefined
  return new Date(new Date(v).getTime() + 999).toISOString()
}

function formatCompactTime(raw: string, includeYear: boolean): string {
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  const pad = (n: number) => String(n).padStart(2, '0')
  const md = `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
  return includeYear ? `${d.getFullYear()}-${md}` : md
}

function formatTimeRangeLabel(range: DateRangeValue): string {
  const s = new Date(range.start)
  const e = new Date(range.end)
  const nowYear = new Date().getFullYear()
  const includeYear =
    Number.isNaN(s.getTime()) ||
    Number.isNaN(e.getTime()) ||
    s.getFullYear() !== nowYear ||
    e.getFullYear() !== nowYear
  return `${formatCompactTime(range.start, includeYear)} ~ ${formatCompactTime(range.end, includeYear)}`
}

function onTimeRangePicked(
  val: DateRangeValue | null,
  apply: (value: string, label?: string) => void,
) {
  if (!val?.start || !val?.end) return
  apply(`${val.start}|${val.end}`, formatTimeRangeLabel(val))
  draftTimeRange.value = null
}

function currentQuery(): AuditLogQueryParams {
  const params: AuditLogQueryParams = {}
  const multi: Record<string, string[]> = {}
  const push = (k: string, v: string) => {
    if (!multi[k]) multi[k] = []
    if (!multi[k].includes(v)) multi[k].push(v)
  }
  for (const tok of filterQuery.value.tokens) {
    const val = tok.value.trim()
    if (!val) continue
    const neg = tok.operator === '!=' || tok.operator === '!:'
    switch (tok.propertyKey) {
      case undefined:
      case '':
        params.keyword = val
        break
      case 'category':
        push(neg ? 'exclude_category' : 'category', val)
        break
      case 'operator_type':
        push(neg ? 'exclude_operator_type' : 'operator_type', val)
        break
      case 'operator_name':
        push(neg ? 'exclude_operator_name' : 'operator_name', val)
        break
      case 'ip':
        push(neg ? 'exclude_ip' : 'ip', val)
        break
      case 'target_type':
        push(neg ? 'exclude_target_type' : 'target_type', val)
        break
      case 'target_id': {
        const id = Number(val)
        if (Number.isInteger(id) && id > 0) push(neg ? 'exclude_target_id' : 'target_id', String(id))
        break
      }
      case 'result':
        if (val === 'success' || val === 'fail') {
          if (neg) params.exclude_result = val
          else params.result = val
        }
        break
      case 'time_range': {
        const [st, et] = val.split('|')
        if (st) params.start_time = new Date(st).toISOString()
        if (et) params.end_time = endTimeISO(et)
        break
      }
      case 'action':
        push(neg ? 'exclude_action' : 'action', val)
        break
    }
  }
  for (const [k, vals] of Object.entries(multi)) {
    ;(params as Record<string, string>)[k] = vals.join(',')
  }
  return params
}

async function load() {
  loading.value = true
  try {
    const { data } = await getAuditLogs(page.value, size.value, currentQuery())
    if (data.code === 0) {
      list.value = data.data.items
      total.value = data.data.total
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载审计日志失败'))
  } finally {
    loading.value = false
  }
}

function onFilterChange() {
  page.value = 1
  load()
}

function resetFilters() {
  filterQuery.value = { tokens: [], operation: 'and' }
  draftTimeRange.value = null
  page.value = 1
  load()
}

function upsertTokens(incoming: PropertyFilterToken[]) {
  const next = [...filterQuery.value.tokens]
  for (const tok of incoming) {
    const key = tok.propertyKey || ''
    const idx = next.findIndex((t) => (t.propertyKey || '') === key)
    if (idx >= 0) next.splice(idx, 1, tok)
    else next.push(tok)
  }
  filterQuery.value = { ...filterQuery.value, tokens: next }
  onFilterChange()
}

// 「刷新」也回到第一页：否则新增日志会让后续页内容整体后移，看起来像数据错乱。
function refresh() {
  page.value = 1
  load()
}

// 按操作人筛选（点表格上的邮箱即可追加/替换「操作人」Token）
function filterByOperator(name?: string) {
  if (!name) return
  upsertTokens([{ propertyKey: 'operator_name', operator: '=', value: name, label: name }])
}

// 按目标筛选（点表格上的目标即可定位该对象的全部操作轨迹）
function filterByTarget(row: AuditLog) {
  if (!row.target_type) return
  const tokens: PropertyFilterToken[] = [
    {
      propertyKey: 'target_type',
      operator: '=',
      value: row.target_type,
      label: targetLabel(row.target_type),
    },
  ]
  if (row.target_id && row.target_id > 0) {
    tokens.push({
      propertyKey: 'target_id',
      operator: '=',
      value: String(row.target_id),
      label: row.target_name ? `${row.target_name} (#${row.target_id})` : `#${row.target_id}`,
    })
  } else if (row.target_name) {
    tokens.push({ operator: ':', value: row.target_name })
  }
  upsertTokens(tokens)
}

async function doExport() {
  exporting.value = true
  try {
    const { data } = await exportAuditLogs(currentQuery())
    const url = URL.createObjectURL(data)
    const a = document.createElement('a')
    a.href = url
    a.download = `audit-logs-${new Date().toISOString().slice(0, 10)}.csv`
    a.click()
    URL.revokeObjectURL(url)
    toast.success('已导出当前筛选结果')
  } catch (e) {
    toast.error(errMsg(e, '导出失败'))
  } finally {
    exporting.value = false
  }
}

onMounted(load)

// 翻译层：每行一次解析（摘要 + 字段表 + 大文本预览 + 分类元信息）
interface RowView {
  id: number
  row: AuditLog
  view: AuditView
  categoryName: string
  categoryColor: 'primary' | 'success' | 'warning' | 'danger' | 'info'
  title: string
}

// 分类展示口径由后端单源给出（category + category_label）；颜色按模块固定。
// 旧数据（无 category 字段）回退到 action 推导的 getActionMeta，保证历史记录不丢角标。
const CATEGORY_META: Record<string, { color: RowView['categoryColor'] }> = {
  servers: { color: 'primary' },
  users: { color: 'success' },
  billing: { color: 'warning' },
  inbounds: { color: 'info' },
  settings: { color: 'danger' },
  auth: { color: 'info' },
  other: { color: 'info' },
}

const rows = computed<RowView[]>(() =>
  list.value.map((row) => {
    // 列表对超长 detail 做过截断（不是合法 JSON）：列表只给提示，完整内容走「查看原文」
    const view = row.detail_truncated
      ? { ...renderAudit(row.action, '', row.target_name ?? ''), summary: '内容较长，已截断；点「查看原文」加载全文' }
      : renderAudit(row.action, row.detail, row.target_name ?? '')
    const meta = getActionMeta(row.action, view.method, row.detail)
    const categoryMeta = row.category ? CATEGORY_META[row.category] : undefined
    return {
      id: row.id,
      row,
      view,
      categoryName: row.category_label || meta.categoryName,
      categoryColor: categoryMeta?.color ?? meta.categoryColor,
      title: meta.title,
    }
  }),
)

const auditColumns: TableColumn[] = [
  { id: 'created_at', header: '时间' },
  { id: 'category', header: '分类' },
  { id: 'action', header: '操作', minWidth: '240px' },
  { id: 'operator', header: '操作人' },
  { id: 'target', header: '目标' },
  { id: 'result', header: '结果' },
  { id: 'ip', header: 'IP' },
  { id: 'actions', header: '操作', width: '1%' },
]

const hasFilters = computed(() => filterQuery.value.tokens.length > 0)
const countText = computed(() => (total.value > 0 ? `共 ${total.value} 条` : ''))

const emptyText = computed(() => (hasFilters.value ? '无符合条件的审计日志' : '暂无审计日志'))

function hasDistinctSummary(rv: RowView) {
  const s = rv.view.summary?.trim()
  return Boolean(s && s !== '—' && s !== rv.title)
}

function actionTooltip(rv: RowView) {
  const parts = [rv.title]
  if (hasDistinctSummary(rv)) parts.push(rv.view.summary)
  if (rv.row.action) parts.push(`动作码：${rv.row.action}`)
  return parts.join('\n')
}

// 目标类型展示名（与后端 target_type 取值一一对应）
const TARGET_LABELS: Record<string, string> = {
  user: '用户',
  server: '服务器',
  inbound: '入站',
  plan: '套餐',
  order: '订单',
  cert: '证书',
  ca_cert: 'CA 证书',
  permission_group: '权限组',
  access_point: '接入点',
  sub_template: '订阅模板',
  notice: '公告',
  gift_card: '礼品卡',
  invitation: '邀请码',
  backup: '备份',
  media: '媒体文件',
}
function targetLabel(t?: string) {
  if (!t) return ''
  return TARGET_LABELS[t] ?? t
}

const detailModalOpen = ref(false)
const detailTab = ref('translated')
const detailTabs: TabItem[] = [
  { id: 'translated', label: '翻译视图' },
  { id: 'raw', label: '原文' },
]
const currentView = ref<AuditView | null>(null)
const detailLoading = ref(false)

// 打开详情：列表里的 detail 超过 8 KB 会被后端截断，此时按需拉完整原文再渲染。
async function openDetail(row: AuditLog) {
  detailModalOpen.value = true
  detailTab.value = 'translated'
  currentView.value = renderAudit(row.action, row.detail, row.target_name ?? '')
  if (!row.detail_truncated) return
  detailLoading.value = true
  try {
    const { data } = await getAuditLog(row.id)
    if (data.code === 0) currentView.value = renderAudit(data.data.action, data.data.detail, data.data.target_name ?? '')
  } catch (e) {
    toast.error(errMsg(e, '加载完整日志失败'))
  } finally {
    detailLoading.value = false
  }
}

// 后端时间是 UTC（进程固定 time.Local=UTC），必须按面板「展示时区」渲染，
// 直接字符串截断会让非 UTC 时区的管理员看到 8 小时偏差。
function fmtTime(t: string) {
  return formatDateTime(t, '')
}

const freeKeywords = computed(() =>
  filterQuery.value.tokens
    .filter((t) => !t.propertyKey && t.value.trim())
    .map((t) => t.value.trim()),
)

const operatorKeywords = computed(() => {
  const kws = [...freeKeywords.value]
  for (const t of filterQuery.value.tokens) {
    if (t.propertyKey === 'operator_name' && t.value.trim()) {
      kws.push(t.value.trim())
    }
  }
  return kws
})
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsPropertyFilter
        v-model:query="filterQuery"
        class="audit-filter"
        :filtering-properties="filteringProperties"
        :filtering-options="filteringOptions"
        filtering-placeholder="按分类、操作人、目标类型、时间范围筛选，或搜索关键词"
        inline-tokens
        @change="onFilterChange"
        @clear-all="resetFilters"
      >
        <template #custom-control="{ property, apply }">
          <CsDateRangePicker
            v-if="property.key === 'time_range'"
            v-model="draftTimeRange"
            show-time
            placeholder="点击选择起止时间（支持快捷预设）"
            style="width: 100%"
            @change="(val) => onTimeRangePicked(val, apply)"
          />
        </template>
      </CsPropertyFilter>
      <CsButton
        v-if="isMobile"
        class="audit-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="refresh"
      />
      <CsButton
        v-if="isMobile"
        class="audit-export-inline"
        icon-name="download"
        :loading="exporting"
        aria-label="导出"
        @click="doExport"
      />
      <template #actions>
        <template v-if="!isMobile">
          <CsButton icon-name="refresh" @click="refresh">刷新</CsButton>
          <CsButton icon-name="download" :loading="exporting" @click="doExport">导出</CsButton>
        </template>
      </template>
    </CsToolbar>

    <CsContainer>
      <template #header>
        <div class="audit-list-head">
          <span class="audit-list-title"><CsHeader variant="h2">系统审计日志</CsHeader></span>
          <span v-if="countText" class="audit-list-count">{{ countText }}</span>
        </div>
      </template>

      <CsTable
        :wrap-lines="false"
        :items="rows"
        :columns="auditColumns"
        :loading="loading"
        loading-text="加载中…"
        track-by="id"
        :empty-text="emptyText"
      >
        <template #cell-created_at="{ row }">
          <span class="cell-mono">{{ fmtTime(row.row.created_at) }}</span>
        </template>
        <template #cell-category="{ row }">
          <span :class="`category-${row.categoryColor}`">{{ row.categoryName }}</span>
        </template>
        <template #cell-action="{ row }">
          <div class="audit-action-cell" :title="actionTooltip(row)">
            <span class="audit-action-title"><HighlightText :text="row.title" :keyword="freeKeywords" /></span>
            <span v-if="hasDistinctSummary(row)" class="audit-action-summary">
              <HighlightText :text="row.view.summary" :keyword="freeKeywords" />
            </span>
          </div>
        </template>
        <template #cell-operator="{ row }">
          <div class="audit-operator-cell">
            <span class="audit-operator-role">
              {{ row.row.operator_type === 'admin' ? '管理员' : row.row.operator_type === 'system' ? '系统' : '用户' }}
            </span>
            <button
              v-if="row.row.operator_type !== 'system'"
              type="button"
              class="audit-operator--link"
              :title="row.row.operator_name ? `按操作人 ${row.row.operator_name} 筛选` : undefined"
              @click="filterByOperator(row.row.operator_name)"
            >
              <HighlightText
                :text="row.row.operator_name || `#${row.row.operator_id}`"
                :keyword="operatorKeywords"
              />
            </button>
          </div>
        </template>
        <template #cell-target="{ row }">
          <button
            v-if="row.row.target_type"
            type="button"
            class="audit-target-btn"
            :title="`按目标筛选：${[targetLabel(row.row.target_type), row.row.target_name, row.row.target_id ? `#${row.row.target_id}` : ''].filter(Boolean).join(' ')}`"
            @click="filterByTarget(row.row)"
          >
            <span class="audit-target-type">{{ targetLabel(row.row.target_type) }}</span>
            <template v-if="row.row.target_name">
              <span class="audit-target-name">
                <HighlightText :text="row.row.target_name" :keyword="freeKeywords" />
              </span>
            </template>
            <span v-if="row.row.target_id" class="cell-mono cell-muted">#{{ row.row.target_id }}</span>
          </button>
          <span v-else class="cell-muted">—</span>
        </template>
        <template #cell-result="{ row }">
          <span v-if="(row.row.status ?? 0) >= 400" class="status-fail">失败 {{ row.row.status }}</span>
          <span v-else-if="(row.row.status ?? 0) > 0" class="status-success">成功</span>
          <span v-else class="cell-muted">—</span>
        </template>
        <template #cell-ip="{ row }">
          <span class="cell-mono" :class="{ 'cell-muted': !row.row.ip }" :title="row.row.ip || undefined">
            <HighlightText v-if="row.row.ip" :text="row.row.ip" :keyword="freeKeywords" />
            <template v-else>—</template>
          </span>
        </template>
        <template #cell-actions="{ row }">
          <CsButton variant="inline-link" :wrap-text="false" @click="openDetail(row.row)">
            {{ row.row.detail_truncated ? '查看原文' : '详情' }}
          </CsButton>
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

    <!-- 详情弹窗：翻译视图 / 原文 -->
    <CsModal v-model:visible="detailModalOpen" header="操作详情" size="large" scrollable>
      <div v-if="detailLoading" class="state-block"><CsSpinner size="large" /></div>
      <CsTabs v-else-if="currentView" v-model="detailTab" :tabs="detailTabs">
        <div v-if="detailTab === 'translated'">
          <div class="audit-modal-summary">{{ currentView.summary || '—' }}</div>
          <div v-if="currentView.fields.length" class="modal-fields">
            <div v-for="(f, i) in currentView.fields" :key="i" class="modal-field-row">
              <span class="mf-label">{{ f.label }}</span>
              <span class="mf-value" :class="{ 'cell-mono': f.mono }">{{ f.value }}</span>
            </div>
          </div>
          <div v-for="(t, i) in currentView.texts" :key="i" class="modal-text">
            <div class="mt-head">
              {{ t.title }}<span class="mt-meta">{{ t.meta }}</span>
            </div>
            <pre class="audit-pre">{{ t.preview }}</pre>
          </div>
          <div v-if="!currentView.fields.length && !currentView.texts.length" style="color: var(--color-text-body-secondary-66ygbb); font-size: 13px; padding: 8px 0">
            无结构化字段，可切到「原文」查看。
          </div>
        </div>
        <div v-else>
          <pre class="audit-pre">{{ currentView.raw }}</pre>
        </div>
      </CsTabs>
      <template #footer>
        <CsButton @click="detailModalOpen = false">关闭</CsButton>
      </template>
    </CsModal>
  </CsPage>
</template>

<style scoped lang="scss">
.audit-filter {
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

  .audit-filter {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .audit-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
    margin-block-start: 2px;
  }

  .audit-export-inline {
    flex: 0 0 auto;
  }
}

.audit-list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  min-inline-size: 0;

  .audit-list-title {
    display: inline-flex;
    flex: 0 0 auto;
    min-inline-size: 0;
  }
}

.audit-list-count {
  margin-inline-start: auto;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.audit-target-btn {
  display: inline-flex;
  align-items: baseline;
  gap: 5px;
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  color: var(--color-text-body-default-b2us04);
  cursor: pointer;
  max-inline-size: 100%;
  text-align: start;

  &:hover .audit-target-name,
  &:hover .audit-target-type {
    color: var(--color-text-link-default-qabnuk);
    text-decoration: underline;
  }
}

.audit-target-type {
  flex: 0 0 auto;
  color: var(--color-text-body-secondary-66ygbb);
}

.audit-target-name {
  color: var(--color-text-link-default-qabnuk);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.range-filter {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  max-width: 100%;

  @media (max-width: 767px) {
    width: 100%;

    > * {
      flex: 1 1 140px;
      min-width: 0;
    }

    .range-sep {
      flex: 0 0 auto;
    }
  }
}

.range-sep {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
}

.state-block {
  padding: 48px 0;
  text-align: center;
}

/* ================= 审计日志列表单元格 ================= */
.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.category-primary {
  color: var(--color-text-status-info-su6k9n, #0972d3);
}

.category-success {
  color: var(--color-text-status-success-1i2jf8, #00802f);
}

.category-warning {
  color: var(--color-text-status-warning-fabq6h, #855900);
}

.category-danger {
  color: var(--color-text-status-error-ri38gt, #d91515);
}

.category-info {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.status-success {
  color: var(--color-text-status-success-1i2jf8, #00802f);
}

.status-fail {
  color: var(--color-text-status-error-ri38gt, #d91515);
  font-weight: 600;
}

.audit-action-cell {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-inline-size: 420px;
}

.audit-action-title {
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.audit-action-summary {
  margin-inline-start: 8px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.audit-operator-cell {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  max-inline-size: 100%;
  overflow: hidden;
}

.audit-operator-role {
  flex: 0 0 auto;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

/* 操作人可点：按该邮箱筛选（搜索框搜不到名字的旧问题从此有入口） */
.audit-operator--link {
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  color: var(--color-text-link-default-qabnuk, #0972d3);
  cursor: pointer;
  text-decoration: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.audit-operator--link:hover {
  text-decoration: underline;
}


/* 详情弹窗：翻译视图 */
.audit-modal-summary {
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04);
  padding: 2px 0 10px;
  word-break: break-all;
}

.modal-fields {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  overflow: hidden;
}

.modal-field-row {
  display: flex;
  gap: 10px;
  padding: 6px 10px;
  font-size: 13px;
  line-height: 1.5;

  &:nth-child(odd) {
    background: var(--color-background-cell-shaded-twxsbz);
  }

  .mf-label {
    flex: 0 0 128px;
    color: var(--color-text-body-secondary-66ygbb);
  }

  .mf-value {
    flex: 1;
    color: var(--color-text-body-secondary-66ygbb);
    word-break: break-all;
  }
}

.modal-text {
  margin-top: 10px;

  .mt-head {
    font-size: 12px;
    color: var(--color-text-body-secondary-66ygbb);
    margin-bottom: 4px;
    display: flex;
    align-items: baseline;
    gap: 8px;

    .mt-meta {
      color: var(--color-text-body-secondary-66ygbb);
      font-size: 12px;
    }
  }
}

.audit-pre {
  background: var(--color-background-cell-shaded-twxsbz);
  padding: 12px 14px;
  border-radius: 8px;
  font-family: var(--x-font-mono);
  font-size: 13px;
  line-height: 1.5;
  color: var(--color-text-body-default-b2us04);
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 380px;
  overflow-y: auto;
  margin: 0;
}
</style>
