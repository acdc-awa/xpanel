<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsExpandableSection,
  CsForm,
  CsFormField,
  CsInput,
  CsInputNumber,
  CsKeyValuePairs,
  CsProgressBar,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
  toast,
  type KeyValuePair,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import { updateServer, type CommandResult, type NicQuotaDirection, type ServerItem } from '@/api/admin'
import { errMsg } from '@/api/http'
import { formatBytes } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'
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

const emit = defineEmits<{
  (e: 'saved'): void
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

// ---- 网卡周期流量 ----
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

// ---- 内联编辑表单（原 ServerEditPage 扁平化至此） ----
const baseBillingOptions = [
  { label: '月付', value: '月付' },
  { label: '季付', value: '季付' },
  { label: '半年付', value: '半年付' },
  { label: '年付', value: '年付' },
  { label: '两年付', value: '两年付' },
  { label: '三年付', value: '三年付' },
  { label: '一次性 / 永久', value: '一次性' },
]

const quotaDirectionOptions = [
  { label: '双向合计', value: 'total' },
  { label: '仅下行（Rx）', value: 'rx' },
  { label: '仅上行（Tx）', value: 'tx' },
  { label: '双向取较大值', value: 'max' },
]

const resetPeriodOptions = [
  { label: '跟随计费周期', value: '' },
  { label: '每月（按到期日）', value: '1m' },
  { label: '每季（按到期日）', value: '3m' },
  { label: '每半年（按到期日）', value: '6m' },
  { label: '自然月（每月 1 日）', value: 'natural_month' },
]

const saving = ref(false)
const form = reactive({
  name: '',
  host: '',
  location: '',
  remark: '',
  expire_at: '' as string | null,
  billing_cycle: '',
  price: '',
  idc_address: '',
  nic_reset_period: '',
  nic_cycle_start: '' as string | null,
  nic_cycle_days: 0 as number | null,
  nic_quota_gb: 0 as number | null,
  nic_quota_direction: 'total' as NicQuotaDirection,
  show_in_availability: false,
  public_name: '',
})
const errors = reactive({ name: '', host: '', form: '' })

const billingOptions = computed(() => {
  const current = form.billing_cycle.trim()
  if (current && !baseBillingOptions.some((o) => o.value === current)) {
    return [...baseBillingOptions, { label: `${current}（旧值，请改选）`, value: current }]
  }
  return baseBillingOptions
})

const hasCustomCycle = computed(
  () => Boolean(props.server.nic_cycle_start) || Number(props.server.nic_cycle_days ?? 0) > 0,
)

function norm(v: unknown) {
  return v === undefined || v === null ? '' : String(v)
}

function setResetPeriod(v: string) {
  form.nic_reset_period = v
  if (v) {
    form.nic_cycle_start = null
    form.nic_cycle_days = 0
  }
}

function populateForm(s: ServerItem) {
  Object.assign(form, {
    name: s.name ?? '',
    host: s.host ?? '',
    location: s.location ?? '',
    remark: s.remark ?? '',
    expire_at: s.expire_at || null,
    billing_cycle: s.billing_cycle ?? '',
    price: s.price ?? '',
    idc_address: s.idc_address ?? '',
    nic_reset_period: s.nic_reset_period ?? '',
    nic_cycle_start: s.nic_cycle_start || null,
    nic_cycle_days: s.nic_cycle_days ?? 0,
    nic_quota_gb: s.nic_quota_gb ?? 0,
    nic_quota_direction: (s.nic_quota_direction || 'total') as NicQuotaDirection,
    show_in_availability: Boolean(s.show_in_availability),
    public_name: s.public_name ?? '',
  })
  errors.name = ''
  errors.host = ''
  errors.form = ''
}

const isDirty = computed(() => {
  const s = props.server
  return (
    form.name !== (s.name ?? '') ||
    form.host !== (s.host ?? '') ||
    form.location !== (s.location ?? '') ||
    form.remark !== (s.remark ?? '') ||
    norm(form.expire_at) !== norm(s.expire_at || '') ||
    form.billing_cycle !== (s.billing_cycle ?? '') ||
    form.price !== (s.price ?? '') ||
    form.idc_address !== (s.idc_address ?? '') ||
    form.nic_reset_period !== (s.nic_reset_period ?? '') ||
    norm(form.nic_cycle_start) !== norm(s.nic_cycle_start || '') ||
    Number(form.nic_cycle_days ?? 0) !== Number(s.nic_cycle_days ?? 0) ||
    Number(form.nic_quota_gb ?? 0) !== Number(s.nic_quota_gb ?? 0) ||
    form.nic_quota_direction !== ((s.nic_quota_direction || 'total') as NicQuotaDirection) ||
    form.show_in_availability !== Boolean(s.show_in_availability) ||
    form.public_name !== (s.public_name ?? '')
  )
})

function resetForm() {
  populateForm(props.server)
}

async function save() {
  errors.name = ''
  errors.host = ''
  errors.form = ''
  if (!form.name.trim()) {
    errors.name = '请填写服务器名称'
    errors.form = '请检查必填项'
    return
  }
  if (!form.host.trim()) {
    errors.host = '请填写主机地址或域名'
    errors.form = '请检查必填项'
    return
  }
  saving.value = true
  try {
    const { data } = await updateServer(props.server.id, {
      name: form.name.trim(),
      host: form.host.trim(),
      location: form.location,
      remark: form.remark,
      expire_at: form.expire_at || null,
      billing_cycle: form.billing_cycle,
      price: form.price,
      idc_address: form.idc_address,
      nic_reset_period: form.nic_reset_period,
      nic_cycle_start: form.nic_cycle_start || '',
      nic_cycle_days: Number(form.nic_cycle_days) || 0,
      nic_quota_gb: Number(form.nic_quota_gb) || 0,
      nic_quota_direction: form.nic_quota_direction,
      show_in_availability: form.show_in_availability,
      public_name: form.public_name.trim(),
    })
    if (data.code === 0) {
      toast.success('服务器配置已保存')
      emit('saved')
      return
    }
    errors.form = data.message || '保存失败'
  } catch (e) {
    errors.form = errMsg(e, '保存失败')
  } finally {
    saving.value = false
  }
}

watch(
  () => props.server,
  (s) => {
    if (s) populateForm(s)
  },
  { immediate: true },
)

watch(
  () => [form.nic_cycle_start, form.nic_cycle_days] as const,
  ([start, days]) => {
    const touched =
      norm(start) !== norm(props.server.nic_cycle_start) ||
      Number(days ?? 0) !== Number(props.server.nic_cycle_days ?? 0)
    if (touched && (norm(start).trim() || Number(days) > 0) && form.nic_reset_period) {
      form.nic_reset_period = ''
    }
  },
)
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

    <!-- Container 3 & 4：基础信息与计费周期（左右并排，窄屏自动折行） -->
    <CsForm :error-text="errors.form || undefined" @submit="save">
      <div class="overview-form-grid">
        <CsContainer header="基础信息" fit-height>
          <CsSpaceBetween size="m">
            <CsFormField label="服务器名称" required :error-text="errors.name" stretch>
              <CsInput v-model="form.name" placeholder="如 Tokyo-01 / 广州移动 BGP" autocomplete="off" />
            </CsFormField>

            <CsFormField label="主机地址 / 域名" required :error-text="errors.host" stretch>
              <CsInput v-model="form.host" placeholder="如 tokyo01.example.com / 120.232.x.x" autocomplete="off" />
            </CsFormField>

            <CsColumnLayout :columns="2">
              <CsFormField label="地区位置" stretch>
                <CsInput v-model="form.location" placeholder="如 日本 / 广州（选填）" />
              </CsFormField>

              <CsFormField label="管理备注" stretch>
                <CsInput v-model="form.remark" placeholder="仅管理员可见（选填）" />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField
              label="节点可用性展示"
              description="开启后在用户端「节点可用性」栏目展示该服务器的在线状态，顺序跟随服务器列表排序。"
            >
              <CsToggle v-model="form.show_in_availability">向用户端展示</CsToggle>
            </CsFormField>

            <CsFormField
              v-if="form.show_in_availability"
              label="对外展示名"
              constraint-text="选填。留空时用户端回退显示「地区 + 服务器名」，填写后隐藏内部机器名。"
              stretch
            >
              <CsInput
                v-model="form.public_name"
                placeholder="如 香港 BGP 01"
                clearable
              />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <CsContainer header="计费与流量周期（选填）" fit-height>
          <template #info>
            <TipIcon content="流量周期默认跟随计费周期（月付=每月、季付=每季），以到期日为锚点向前推导；流量重置周期单独设置后以它为准（如年付但每月重置流量）。两者都没有或没有到期日时按自然月。每周期流量额度按同一周期计算，0 表示不限。" />
          </template>

          <CsSpaceBetween size="m">
            <CsColumnLayout :columns="2">
              <CsFormField label="到期日期" stretch>
                <CsDatePicker
                  v-model="form.expire_at"
                  type="date"
                  value-format="YYYY-MM-DD"
                  placeholder="选择到期日期"
                />
              </CsFormField>
              <CsFormField label="计费周期" stretch>
                <CsSelect
                  :model-value="form.billing_cycle"
                  :options="billingOptions"
                  filterable
                  clearable
                  placeholder="选择计费周期"
                  @update:model-value="(v: string | number | (string | number)[] | '') => (form.billing_cycle = String(v ?? ''))"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsColumnLayout :columns="2">
              <CsFormField label="续费价格" stretch>
                <CsInput v-model="form.price" placeholder="如 ¥35.00 / $24.99" clearable />
              </CsFormField>
              <CsFormField label="流量重置周期" stretch>
                <CsSelect
                  :model-value="form.nic_reset_period"
                  :options="resetPeriodOptions"
                  placeholder="选择流量重置周期"
                  @update:model-value="(v: string | number | (string | number)[] | '') => setResetPeriod(String(v ?? ''))"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsColumnLayout :columns="2">
              <CsFormField label="每周期流量额度（GB）" constraint-text="0 表示不限" stretch>
                <CsInputNumber
                  v-model="form.nic_quota_gb"
                  :min="0"
                  :max="10000000"
                  placeholder="0"
                />
              </CsFormField>
              <CsFormField label="额度口径" stretch>
                <CsSelect
                  :model-value="form.nic_quota_direction"
                  :options="quotaDirectionOptions"
                  @update:model-value="(v: string | number | (string | number)[] | '') => (form.nic_quota_direction = String(v || 'total') as NicQuotaDirection)"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField label="IDC 控制台地址" stretch>
              <CsInput v-model="form.idc_address" placeholder="控制台网址，如 https://..." clearable />
            </CsFormField>

            <CsExpandableSection
              header="自定义统计周期"
              header-description="手动覆盖周期（高级）：填写后将清空「流量重置周期」，且优先于计费周期推导。"
              :default-expanded="hasCustomCycle"
            >
              <CsColumnLayout :columns="2">
                <CsFormField label="统计周期起点" stretch>
                  <CsDatePicker
                    v-model="form.nic_cycle_start"
                    type="date"
                    value-format="YYYY-MM-DD"
                    placeholder="留空 = 自动"
                  />
                </CsFormField>
                <CsFormField label="周期天数" stretch>
                  <CsInputNumber
                    v-model="form.nic_cycle_days"
                    :min="0"
                    :max="3650"
                    placeholder="留空 = 按计费周期"
                  />
                </CsFormField>
              </CsColumnLayout>
            </CsExpandableSection>
          </CsSpaceBetween>
        </CsContainer>
      </div>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton :disabled="!isDirty || saving" @click="resetForm">还原更改</CsButton>
          <CsButton variant="primary" :loading="saving" :disabled="!isDirty" @click="save">保存修改</CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsSpaceBetween>
</template>

<style scoped lang="scss">
.overview-form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 400px), 1fr));
  gap: 20px;
  align-items: stretch;
}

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
