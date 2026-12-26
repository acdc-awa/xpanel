<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { toast } from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  CsBadge,
  CsBox,
  CsButton,
  CsConfirmDialog,
  CsContainer,
  CsDatePicker,
  CsDivider,
  CsInputNumber,
  CsLoading,
  CsMultiselect,
  CsPage,
  CsSegmentedControl,
  CsSelect,
  CsToggle,
  CsToolbar,
} from '@acdc-awa/cloudscape-vue'
import { CsBarChart } from '@acdc-awa/cloudscape-vue/chart'
import type { MultiselectOption, SegmentedOption } from '@acdc-awa/cloudscape-vue'
import type { BarSeries } from '@acdc-awa/cloudscape-vue/chart'
import {
  getLogStats,
  getAuditCleanupPreview,
  cleanupLogs,
  vacuumDatabase,
  updateSettings,
  updateAuditPolicy,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import type { LogStats, AuditCategoryStat, AuditCleanupPreview } from '@/api/admin'

/**
 * 破坏性操作确认统一走 CsConfirmDialog（AWS 控制台口径：红色 Warning 行 +
 * 红描边取消 / 红实心确认）。本页清理与 VACUUM 都不可逆。
 */
const confirmState = reactive({
  visible: false,
  header: '',
  warning: '',
  message: '',
  confirmText: '确认',
  action: null as null | (() => void | Promise<void>),
})

function askConfirm(opts: {
  header: string
  warning: string
  message?: string
  confirmText?: string
  action: () => void | Promise<void>
}) {
  confirmState.header = opts.header
  confirmState.warning = opts.warning
  confirmState.message = opts.message ?? ''
  confirmState.confirmText = opts.confirmText ?? '确认'
  confirmState.action = opts.action
  confirmState.visible = true
}

async function runConfirmed() {
  const action = confirmState.action
  confirmState.visible = false
  confirmState.action = null
  if (action) await action()
}

const loading = ref(false)
const stats = ref<LogStats | null>(null)
const rangeDays = ref<30 | 90>(30)

const rangeOptions: SegmentedOption[] = [
  { id: 30, text: '近 30 天' },
  { id: 90, text: '近 90 天' },
]

function onRangeChange(detail: { selectedId: string | number }) {
  rangeDays.value = Number(detail.selectedId) === 90 ? 90 : 30
}

// ---- 日志表定义 ----
type LogTableKey = 'traffic_logs' | 'node_reports' | 'audit_logs'
interface LogTableMeta {
  key: LogTableKey
  label: string
  desc: string
  color: string
}
const logTables: LogTableMeta[] = [
  {
    key: 'traffic_logs',
    label: '流量明细',
    desc: '每用户每小时的计费明细（历史分钟级数据可压缩归并），受计费周期与每日聚合保护',
    color: 'var(--color-charts-palette-categorical-1-r41m2k, #688ae8)',
  },
  {
    key: 'node_reports',
    label: '节点心跳',
    desc: '服务器心跳状态上报，仅用于节点监控曲线回看',
    color: 'var(--color-charts-palette-categorical-2-37jc27, #c33d69)',
  },
  {
    key: 'audit_logs',
    label: '审计日志',
    desc: '操作与登录审计记录，清理后不可再追溯',
    color: 'var(--color-charts-palette-categorical-3-2qk36g, #2ea597)',
  },
]

const logTableOptions = logTables.map((t) => ({ label: t.label, value: t.key }))

const chartSeries = computed<BarSeries[]>(() => {
  const days = stats.value?.days || []
  return logTables.map((t) => ({
    type: 'bar',
    title: t.label,
    color: t.color,
    data: days.map((d) => ({ x: d.date.slice(5), y: Number((d as unknown as Record<string, number>)[t.key] || 0) })),
    valueFormatter: (value) => `${value.toLocaleString()} 行`,
  }))
})

const formatRowCount = (value: number) => (value >= 10000 ? `${(value / 1000).toFixed(0)}k` : String(value))

// ---- 清理状态与审计分类实时预览 ----
const cleanupTable = ref<LogTableKey>('audit_logs')
const cleanupDate = ref<string | null>('')
const cleanupRunning = ref(false)
// 审计日志默认仅预选「入站证书 + 服务器」两个高频分类
const selectedAuditCategories = ref<string[]>(['inbounds', 'servers'])
const auditPreview = ref<AuditCleanupPreview | null>(null)
const auditPreviewLoading = ref(false)
let previewSeq = 0

const auditCategoryStats = computed<AuditCategoryStat[]>(() => stats.value?.audit_categories || [])

function auditCountFor(cat: AuditCategoryStat): number {
  if (cleanupDate.value && auditPreview.value && auditPreview.value.before === cleanupDate.value) {
    return auditPreview.value.counts?.[cat.code] ?? 0
  }
  return cat.total
}

const auditCategoryOptions = computed<MultiselectOption[]>(() =>
  auditCategoryStats.value.map((cat) => {
    const cnt = auditCountFor(cat)
    const suffix = cleanupDate.value ? `${fmtCount(cnt)} 条待删` : `共 ${fmtCount(cnt)} 条`
    return {
      value: cat.code,
      label: `${cat.label} (${fmtCount(cnt)})`,
      description: suffix,
      labelTag: cat.locked ? '核心' : undefined,
    }
  }),
)

const auditModelProxy = computed<(string | number)[]>({
  get: () => selectedAuditCategories.value,
  set: (vals) => {
    selectedAuditCategories.value = vals.map(String)
  },
})

const hasLockedAuditSelected = computed(() =>
  auditCategoryStats.value.some((c) => c.locked && selectedAuditCategories.value.includes(c.code)),
)

const selectedAuditPreviewCount = computed<number | null>(() => {
  if (cleanupTable.value !== 'audit_logs' || !cleanupDate.value || !auditPreview.value) return null
  if (auditPreview.value.before !== cleanupDate.value) return null
  let sum = 0
  for (const code of selectedAuditCategories.value) {
    sum += auditPreview.value.counts?.[code] ?? 0
  }
  return sum
})

const cleanupDisabled = computed(() => {
  if (!cleanupDate.value) return true
  if (cleanupTable.value === 'audit_logs' && selectedAuditCategories.value.length === 0) return true
  return false
})

const tableMeta = computed(() => logTables.find((t) => t.key === cleanupTable.value)!)

function fmtLocalDate(d: Date) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

const maxDeleteDate = computed(() => {
  if (cleanupTable.value === 'traffic_logs') return stats.value?.traffic_min_delete || ''
  return fmtLocalDate(new Date())
})

const estimatedRows = computed(() => {
  if (!stats.value || !cleanupDate.value) return null
  const first = stats.value.days[0]?.date
  if (!first) return null
  if (cleanupDate.value <= first) return { count: 0, fullOutside: true }
  let n = 0
  for (const d of stats.value.days) {
    if (d.date < cleanupDate.value) n += Number((d as unknown as Record<string, number>)[cleanupTable.value] || 0)
  }
  return { count: n, fullOutside: false }
})

function disabledDate(d: Date) {
  const s = fmtLocalDate(d)
  if (cleanupTable.value === 'traffic_logs') {
    const max = stats.value?.traffic_min_delete || ''
    return !max || s > max
  }
  return s > maxDeleteDate.value
}

async function fetchAuditPreview() {
  if (cleanupTable.value !== 'audit_logs' || !cleanupDate.value) {
    auditPreview.value = null
    return
  }
  const targetDate = cleanupDate.value
  const seq = ++previewSeq
  auditPreviewLoading.value = true
  try {
    const { data } = await getAuditCleanupPreview(targetDate)
    if (seq !== previewSeq) return
    if (data.code === 0) {
      auditPreview.value = data.data
    } else {
      auditPreview.value = null
    }
  } catch {
    if (seq === previewSeq) auditPreview.value = null
  } finally {
    if (seq === previewSeq) auditPreviewLoading.value = false
  }
}

async function load() {
  loading.value = true
  try {
    const { data } = await getLogStats(rangeDays.value)
    if (data.code === 0) {
      stats.value = data.data
      if (cleanupTable.value === 'audit_logs' && cleanupDate.value) {
        void fetchAuditPreview()
      }
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载数据统计失败'))
  } finally {
    loading.value = false
  }
}

// ---- 清理动作 ----
async function runCleanup() {
  if (!cleanupDate.value) {
    toast.warning('请先选择清理截止日期')
    return
  }
  const isAudit = cleanupTable.value === 'audit_logs'
  const selectedCats = isAudit ? [...selectedAuditCategories.value] : undefined
  if (isAudit && (!selectedCats || selectedCats.length === 0)) {
    toast.warning('请至少选择一个要清理的审计分类')
    return
  }
  const meta = tableMeta.value
  const before = cleanupDate.value
  const selectedLabels = isAudit
    ? auditCategoryStats.value
        .filter((c) => selectedCats!.includes(c.code))
        .map((c) => c.label)
        .join('、')
    : ''
  const previewSuffix =
    isAudit && selectedAuditPreviewCount.value !== null
      ? `（共 ${fmtCount(selectedAuditPreviewCount.value)} 条）`
      : ''
  const warning = isAudit
    ? hasLockedAuditSelected.value
      ? '已选择财务或认证核心分类，删除后将永久丢失对账与登录追溯记录，请务必确认。'
      : '删除后不可恢复，所选分类的相关操作记录将不再可追溯。'
    : '删除后不可恢复。'
  const message = isAudit
    ? `将删除审计日志中分类为「${selectedLabels}」且早于「${before} 00:00」的记录${previewSuffix}。`
    : `将删除${meta.label}中「${before} 00:00」之前的全部记录。`
  askConfirm({
    header: `清理${meta.label}？`,
    warning,
    message,
    confirmText: '清理',
    action: async () => {
      cleanupRunning.value = true
      try {
        const { data } = await cleanupLogs(cleanupTable.value, before, selectedCats)
        if (data.code === 0) {
          toast.success(`已清理 ${data.data.deleted.toLocaleString()} 条${meta.label}记录`)
          load()
        } else {
          toast.error(data.message)
        }
      } catch (e) {
        toast.error(errMsg(e, '清理失败'))
      } finally {
        cleanupRunning.value = false
      }
    },
  })
}

// ---- 数据库维护（空间回收） ----
const vacuumRunning = ref(false)
const vacuumResult = ref<{ reclaimed: number } | null>(null)

async function runVacuum() {
  askConfirm({
    header: '回收数据库空间？',
    warning: '回收期间数据库写入会短暂阻塞，建议在低峰时段执行。',
    message: 'VACUUM 会重写数据库文件以释放已删除数据占用的空间，需要约 2 倍文件大小的空闲磁盘。',
    confirmText: '开始回收',
    action: async () => {
      vacuumRunning.value = true
      try {
        const { data } = await vacuumDatabase()
        if (data.code === 0) {
          vacuumResult.value = data.data
          toast.success(`已回收 ${fmtSize(Math.max(0, data.data.reclaimed))}`)
          load()
        } else {
          toast.error(data.message)
        }
      } catch (e) {
        toast.error(errMsg(e, '空间回收失败'))
      } finally {
        vacuumRunning.value = false
      }
    },
  })
}

// ---- 统一表格：自动保留与审计策略 ----
const policySaving = ref(false)
const policyForm = reactive<{
  trafficDays: number | null
  nodeDays: number | null
  auditDisabled: Record<string, boolean>
  auditRetention: Record<string, number | null>
  skipRestartXray: boolean
}>({
  trafficDays: 90,
  nodeDays: 30,
  auditDisabled: {},
  auditRetention: {},
  skipRestartXray: false,
})

watch(
  () => [stats.value?.retention, stats.value?.audit_categories, stats.value?.audit_policy] as const,
  ([ret, cats, policy]) => {
    if (ret) {
      policyForm.trafficDays = Number(ret.retention_traffic_days) || 90
      policyForm.nodeDays = Number(ret.retention_node_reports_days) || 30
    }
    if (cats && policy) {
      const nextDisabled: Record<string, boolean> = {}
      const nextRetention: Record<string, number | null> = {}
      for (const c of cats) {
        nextDisabled[c.code] = !c.locked && policy.disabled_categories.includes(c.code)
        const d = policy.retention_days?.[c.code] ?? c.retention_days
        nextRetention[c.code] = d > 0 ? d : 180
      }
      policyForm.auditDisabled = nextDisabled
      policyForm.auditRetention = nextRetention
      policyForm.skipRestartXray = !!policy.skip_restart_xray
    }
  },
  { immediate: true },
)

async function savePolicy() {
  const trafficDays = policyForm.trafficDays
  const nodeDays = policyForm.nodeDays
  if (trafficDays === null || !Number.isInteger(trafficDays) || trafficDays < 1 || trafficDays > 3650) {
    toast.warning('「流量明细」保留天数需为 1–3650 的整数')
    return
  }
  if (nodeDays === null || !Number.isInteger(nodeDays) || nodeDays < 1 || nodeDays > 3650) {
    toast.warning('「节点心跳」保留天数需为 1–3650 的整数')
    return
  }

  const disabledCategories: string[] = []
  const retentionDays: Record<string, number> = {}
  for (const c of auditCategoryStats.value) {
    if (!c.locked && policyForm.auditDisabled[c.code]) {
      disabledCategories.push(c.code)
    }
    const raw = policyForm.auditRetention[c.code]
    if (raw === null || raw === undefined || !Number.isInteger(raw) || raw < 1 || raw > 3650) {
      toast.warning(`「审计-${c.label}」保留天数需为 1–3650 的整数`)
      return
    }
    retentionDays[c.code] = raw
  }

  policySaving.value = true
  try {
    const [retRes, auditRes] = await Promise.all([
      updateSettings({
        retention: {
          retention_traffic_days: String(trafficDays),
          retention_node_reports_days: String(nodeDays),
        },
      }),
      updateAuditPolicy({
        disabled_categories: disabledCategories,
        skip_restart_xray: policyForm.skipRestartXray,
        retention_days: retentionDays,
      }),
    ])
    if (retRes.data.code !== 0) {
      toast.error(retRes.data.message)
      return
    }
    if (auditRes.data.code !== 0) {
      toast.error(auditRes.data.message)
      return
    }
    toast.success('保留与审计策略已保存，每日凌晨自动清理将按新周期执行')
    load()
  } catch (e) {
    toast.error(errMsg(e, '保存策略失败'))
  } finally {
    policySaving.value = false
  }
}

function fmtSize(n?: number) {
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(v >= 100 || i === 0 ? 0 : 1)} ${units[i]}`
}

function fmtCount(n?: number) {
  return (n || 0).toLocaleString()
}

const totalDbSize = computed(() => (stats.value?.db_size || 0) + (stats.value?.wal_size || 0))

watch(rangeDays, () => load())
watch(cleanupTable, () => {
  cleanupDate.value = ''
  auditPreview.value = null
})
watch(cleanupDate, () => {
  if (cleanupTable.value === 'audit_logs') {
    void fetchAuditPreview()
  }
})

onMounted(() => {
  load()
})
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsBox variant="span" font-size="body-s" color="text-body-secondary">
        日志量统计、按日期清理与保留策略
      </CsBox>
      <template #actions>
        <CsButton :loading="loading" icon-name="refresh" @click="load">刷新</CsButton>
      </template>
    </CsToolbar>

    <!-- 卡片 1：日志量、清理与数据库维护 -->
    <CsContainer header="日志量与清理">
      <template #actions>
        <CsSegmentedControl :model-value="rangeDays" :options="rangeOptions" label="统计窗口" @change="onRangeChange" />
      </template>

      <CsLoading :loading="loading" min-height="240px">
        <div class="stat-row">
          <div v-for="t in logTables" :key="t.key" class="stat-cell">
            <span class="dot" :style="{ background: t.color }" />
            <CsBox variant="span" color="text-body-secondary">{{ t.label }}</CsBox>
            <CsBox variant="span" font-weight="bold">{{ fmtCount(stats?.totals?.[t.key]) }}</CsBox>
          </div>
          <div v-if="stats?.sqlite_avail" class="stat-cell">
            <span class="dot" style="background: var(--color-text-body-secondary-66ygbb, #656871)" />
            <CsBox variant="span" color="text-body-secondary">数据库文件</CsBox>
            <CsBox variant="span" font-weight="bold">
              {{ fmtSize(stats?.db_size) }} + WAL {{ fmtSize(stats?.wal_size) }} = {{ fmtSize(totalDbSize) }}
            </CsBox>
          </div>
        </div>

        <CsBarChart
          class="log-volume-chart"
          :series="chartSeries"
          :height="300"
          stacked-bars
          y-title="行"
          :y-tick-formatter="formatRowCount"
          aria-label="日志量趋势"
          empty-text="暂无日志数据"
        />

        <CsDivider style="margin: 12px 0" />

        <div class="cleanup-row">
          <CsSelect v-model="cleanupTable" :options="logTableOptions" style="width: 140px" aria-label="清理目标" />
          <CsDatePicker
            v-model="cleanupDate"
            type="date"
            value-format="YYYY-MM-DD"
            placeholder="截止日期（不含当日）"
            :disabled-date="disabledDate"
            aria-label="清理截止日期"
            style="width: 220px"
          />
          <CsMultiselect
            v-if="cleanupTable === 'audit_logs'"
            v-model="auditModelProxy"
            :options="auditCategoryOptions"
            placeholder="选择清理分类"
            inline-tokens
            :token-limit="3"
            enable-select-all
            :i18n-strings="{ selectAllText: '全选', emptyText: '暂无分类' }"
            aria-label="审计清理分类"
            style="min-width: 260px; flex: 1 1 260px; max-width: 460px"
          />
          <CsBox variant="span" font-size="body-s" color="text-body-secondary">
            <template v-if="cleanupTable === 'audit_logs'">
              <template v-if="!cleanupDate">选定日期后自动统计待删条数</template>
              <template v-else-if="auditPreviewLoading">统计中…</template>
              <template v-else-if="selectedAuditCategories.length === 0">请先选择至少一个分类</template>
              <template v-else-if="selectedAuditPreviewCount !== null">
                预计删除 <b>{{ fmtCount(selectedAuditPreviewCount) }}</b> 条（已选 {{ selectedAuditCategories.length }} 类）
              </template>
              <template v-else>—</template>
            </template>
            <template v-else-if="estimatedRows?.fullOutside">所选日期早于统计窗口，实际删除量以执行结果为准</template>
            <template v-else-if="estimatedRows">预估删除 {{ fmtCount(estimatedRows.count) }} 行（不含窗口外更早数据）</template>
            <template v-else>—</template>
          </CsBox>
          <CsButton
            variant="danger-outline"
            icon-name="remove"
            :loading="cleanupRunning"
            :disabled="cleanupDisabled"
            @click="runCleanup"
          >
            清理
          </CsButton>
        </div>

        <CsBox variant="p" font-size="body-s" color="text-body-secondary" :margin="{ top: 's' }">
          {{ tableMeta.desc }}。<template v-if="cleanupTable === 'traffic_logs'">
            仅可清理 <b>{{ maxDeleteDate || '—' }}</b> 及更早的日期（受计费周期与每日聚合窗口保护）。
          </template>
          <TipIcon
            v-if="cleanupTable === 'node_reports'"
            content="清理只缩短节点监控曲线的可回看窗口，不影响服务器状态。"
          />
          <TipIcon
            v-if="cleanupTable === 'audit_logs'"
            type="warn"
            content="审计日志删除后，对应时段的操作记录将无法追溯；财务/认证为核心分类，默认不选中。"
          />
        </CsBox>

        <CsDivider style="margin: 14px 0 12px" />

        <div class="maint-row">
          <div class="maint-actions">
            <CsBox variant="span" font-size="body-s" color="text-body-secondary" font-weight="bold">空间回收：</CsBox>
            <CsButton :loading="vacuumRunning" :disabled="!stats?.sqlite_avail" @click="runVacuum">
              回收空间（VACUUM）
            </CsButton>
            <TipIcon type="warn" content="SQLite 删除数据后文件不会自动缩小，VACUUM 会重写数据库文件以释放空间；期间写入会短暂阻塞，需约 2 倍文件大小的空闲磁盘。" />
          </div>
          <CsBox v-if="stats?.sqlite_avail" variant="span" font-size="body-s" color="text-body-secondary">
            当前占用：主库 <b>{{ fmtSize(stats?.db_size) }}</b> + WAL {{ fmtSize(stats?.wal_size) }} = <b>{{ fmtSize(totalDbSize) }}</b>
          </CsBox>
        </div>

        <CsBox v-if="vacuumResult" variant="div" font-size="body-s" color="text-body-secondary" :margin="{ top: 'xs' }">
          上次回收释放了 <b>{{ fmtSize(Math.max(0, vacuumResult.reclaimed)) }}</b>
        </CsBox>
      </CsLoading>
    </CsContainer>

    <!-- 卡片 2：自动保留与审计策略（统一表格 + 单一保存按钮） -->
    <CsContainer header="自动保留与审计策略">
      <template #info>
        <TipIcon content="每日凌晨 4 点按各行保留天数自动清理过期记录。每项保留天数均为必填具体值（1–3650 天）；财务/认证锁定不可关闭，系统设置/审计策略/日志清理操作始终留痕。" />
      </template>

      <div class="policy-table-wrap">
        <table class="policy-table">
          <thead>
            <tr>
              <th>数据类型 / 分类</th>
              <th class="col-num">当前条数</th>
              <th>自动记录</th>
              <th>保留天数</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>
                <span class="policy-label">流量明细</span>
                <TipIcon
                  type="warn"
                  content="建议 ≥ 在售套餐最长计费周期（如年付套餐建议 ≥ 366 天），否则自动清理会提前抹掉部分用户的已用流量。"
                />
              </td>
              <td class="col-num policy-count">{{ fmtCount(stats?.totals?.traffic_logs) }}</td>
              <td><span class="policy-always">始终记录</span></td>
              <td>
                <div class="retention-item">
                  <CsInputNumber v-model="policyForm.trafficDays" :min="1" :max="3650" style="width: 112px" />
                  <span class="cs-text-secondary policy-unit">天</span>
                </div>
              </td>
            </tr>
            <tr>
              <td>
                <span class="policy-label">节点心跳</span>
              </td>
              <td class="col-num policy-count">{{ fmtCount(stats?.totals?.node_reports) }}</td>
              <td><span class="policy-always">始终记录</span></td>
              <td>
                <div class="retention-item">
                  <CsInputNumber v-model="policyForm.nodeDays" :min="1" :max="3650" style="width: 112px" />
                  <span class="cs-text-secondary policy-unit">天</span>
                </div>
              </td>
            </tr>
            <tr v-for="cat in auditCategoryStats" :key="cat.code">
              <td>
                <CsBadge color="grey" style="margin-right: 6px">审计</CsBadge>
                <span class="policy-label">{{ cat.label }}</span>
                <CsBadge v-if="cat.locked" color="blue" style="margin-left: 6px">核心锁定</CsBadge>
              </td>
              <td class="col-num policy-count">{{ fmtCount(cat.total) }}</td>
              <td>
                <CsToggle
                  :model-value="cat.locked ? true : !policyForm.auditDisabled[cat.code]"
                  :disabled="cat.locked"
                  @update:model-value="(val: boolean) => { if (!cat.locked) policyForm.auditDisabled[cat.code] = !val }"
                >
                  {{ cat.locked ? '始终记录' : (!policyForm.auditDisabled[cat.code] ? '记录' : '已关闭') }}
                </CsToggle>
              </td>
              <td>
                <div class="retention-item">
                  <CsInputNumber v-model="policyForm.auditRetention[cat.code]" :min="1" :max="3650" style="width: 112px" />
                  <span class="cs-text-secondary policy-unit">天</span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <CsDivider style="margin: 12px 0" />

      <div class="maint-row">
        <CsToggle v-model="policyForm.skipRestartXray">
          忽略高频 <code>restart_xray</code> 指令日志（保留服务器增删改、出站与路由等变更）
        </CsToggle>
        <CsButton variant="primary" :loading="policySaving" @click="savePolicy">保存</CsButton>
      </div>
    </CsContainer>

    <CsConfirmDialog
      v-model:visible="confirmState.visible"
      :header="confirmState.header"
      :warning="confirmState.warning"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      :loading="cleanupRunning || vacuumRunning"
      @confirm="runConfirmed"
    />
  </CsPage>
</template>

<style scoped>
.log-volume-chart {
  margin-top: 8px;
}

.stat-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 28px;
  font-size: 13px;
}
.stat-cell {
  display: flex;
  align-items: center;
  gap: 7px;
}
.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}
.cleanup-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 12px;
}
.maint-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
}
.maint-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
}
.policy-table-wrap {
  width: 100%;
  overflow-x: auto;
}
.policy-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}
.policy-table th,
.policy-table td {
  padding: 8px 10px;
  text-align: left;
  border-bottom: 1px solid var(--color-border-divider-default-diwd4w, rgba(128, 128, 128, 0.16));
  vertical-align: middle;
  white-space: nowrap;
}
.policy-table th {
  font-weight: 600;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-size: 12px;
}
.policy-table tbody tr:last-child td {
  border-bottom: none;
}
.policy-table .col-num {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.policy-label {
  font-weight: 500;
}
.policy-count {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}
.policy-always {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}
.retention-item {
  display: flex;
  align-items: center;
  gap: 6px;
}
.policy-unit {
  font-size: 12px;
}
</style>
