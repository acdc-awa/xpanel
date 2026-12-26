<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsForm,
  CsFormField,
  CsInput,
  CsInputNumber,
  CsKeyValuePairs,
  CsModal,
  CsMultiselect,
  CsProgressBar,
  CsSegmentedControl,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
  toast,
  type KeyValuePair,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  calibrateServerNic,
  updateServer,
  type CommandResult,
  type NicQuotaDirection,
  type NicResetMode,
  type ServerItem,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { formatDecimalBytes } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'
import {
  hasNicTrafficData,
  nicCycleRangeText,
  nicPartialText,
  nicQuotaColor,
  nicQuotaPercentText,
  nicQuotaStateText,
  nicResetText,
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
  (e: 'config-saved'): void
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

const activeNicSummary = computed(() => {
  const detected = props.server.detected_nics ?? []
  const selected = detected.filter((n) => n.selected).map((n) => n.name)
  if (selected.length > 0) {
    const mode = (props.server.nic_interfaces?.length ?? 0) > 0 ? '手动指定' : '自动识别'
    return `${selected.join(', ')}（${mode}）`
  }
  if ((props.server.nic_interfaces?.length ?? 0) > 0) {
    return `${props.server.nic_interfaces!.join(', ')}（手动指定）`
  }
  return '自动识别（待上报）'
})

const envItems = computed<KeyValuePair[]>(() => {
  const items: KeyValuePair[] = [
    { key: 'agent', label: 'Agent 版本', value: props.server.agent_version || '—' },
    { key: 'xray', label: 'Xray 内核', value: props.server.xray_version || '—' },
    { key: 'node_id', label: 'Node ID', value: props.server.node_id || '—' },
    { key: 'process', label: '实时进程', value: processText.value },
    { key: 'nics', label: '统计网卡', value: activeNicSummary.value },
  ]
  if (hasConns.value) {
    items.push({ key: 'conns', label: '连接数', value: connsText.value })
  }
  return items
})

// ---- 网卡周期流量（1000 进制 GB） ----
const nic = computed(() => nicTrafficOf(props.server))
const nicHasData = computed(() => hasNicTrafficData(nic.value))
const nicRx = computed(() => (nic.value && nicHasData.value ? formatDecimalBytes(nic.value.rx_bytes) : '—'))
const nicTx = computed(() => (nic.value && nicHasData.value ? formatDecimalBytes(nic.value.tx_bytes) : '—'))
const nicTotal = computed(() => (nic.value && nicHasData.value ? formatDecimalBytes(nic.value.total_bytes) : '—'))
const nicRange = computed(() => (nic.value ? nicCycleRangeText(nic.value) : '—'))
const nicCycleLabel = computed(() => nic.value?.cycle_label ?? '')
const nicResetCountdown = computed(() => (nic.value ? nicResetText(nic.value) : ''))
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
  { key: 'total', label: '合计（1000 进制 GB）', value: nicTotal.value },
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

// ---- 本周期手动校准弹窗 ----
const calModalOpen = ref(false)
const calSaving = ref(false)
const calError = ref('')
const calForm = reactive({
  mode: 'total' as 'total' | 'split',
  used_gb: 0 as number | null,
  rx_gb: 0 as number | null,
  tx_gb: 0 as number | null,
})

const calModeOptions: SegmentedOption[] = [
  { id: 'total', text: '按当前口径填总量' },
  { id: 'split', text: '分别填下行 / 上行' },
]

function bytesToDecimalGB(bytes: number | undefined): number {
  if (!bytes || bytes <= 0) return 0
  return Math.round((bytes / 1_000_000_000) * 100) / 100
}

function openCalibrationModal() {
  calError.value = ''
  const t = nic.value
  calForm.mode = 'total'
  const curUsed = t ? (t.quota_bytes > 0 ? t.quota_used_bytes : t.total_bytes) : 0
  calForm.used_gb = bytesToDecimalGB(curUsed)
  calForm.rx_gb = bytesToDecimalGB(t?.rx_bytes)
  calForm.tx_gb = bytesToDecimalGB(t?.tx_bytes)
  calModalOpen.value = true
}

async function submitCalibration(clear = false) {
  calError.value = ''
  calSaving.value = true
  try {
    const payload = clear
      ? { clear: true }
      : calForm.mode === 'split'
        ? {
            mode: 'split' as const,
            rx_gb: Number(calForm.rx_gb) || 0,
            tx_gb: Number(calForm.tx_gb) || 0,
          }
        : {
            mode: 'total' as const,
            used_gb: Number(calForm.used_gb) || 0,
          }
    const { data } = await calibrateServerNic(props.server.id, payload)
    if (data.code === 0) {
      toast.success(clear ? '已清除本周期校准' : '本周期流量已校准')
      calModalOpen.value = false
      emit('saved')
      return
    }
    calError.value = data.message || '校准失败'
  } catch (e) {
    calError.value = errMsg(e, '校准失败')
  } finally {
    calSaving.value = false
  }
}

// ---- 内联编辑表单 ----
const quotaDirectionOptions = [
  { label: '双向合计', value: 'total' },
  { label: '仅下行（Rx）', value: 'rx' },
  { label: '仅上行（Tx）', value: 'tx' },
  { label: '双向取较大值', value: 'max' },
]

const resetModeOptions: Array<{ label: string; value: NicResetMode }> = [
  { label: '自然月（每月 1 日）', value: 'natural_month' },
  { label: '每月重置（固定日号）', value: 'monthly' },
  { label: '每季重置（每 3 个月）', value: 'quarterly' },
  { label: '每半年重置（每 6 个月）', value: 'semi_annual' },
  { label: '每年重置（每 12 个月）', value: 'yearly' },
  { label: '固定天数滚动（如每 30 天）', value: 'fixed_days' },
  { label: '不重置（累计总量）', value: 'none' },
]

const saving = ref(false)
const form = reactive({
  name: '',
  host: '',
  location: '',
  remark: '',
  expire_at: '' as string | null,
  price: '',
  idc_address: '',
  nic_reset_mode: 'natural_month' as NicResetMode,
  nic_anchor_date: '' as string | null,
  nic_anchor_time: '00:00',
  nic_reset_days: 30 as number | null,
  nic_interfaces: [] as string[],
  nic_quota_gb: 0 as number | null,
  nic_quota_direction: 'total' as NicQuotaDirection,
  show_in_availability: false,
  public_name: '',
})
const errors = reactive({ name: '', host: '', anchor: '', form: '' })

const nicOptions = computed(() => {
  const map = new Map<string, { label: string; value: string }>()
  for (const n of props.server.detected_nics ?? []) {
    const tags: string[] = []
    if (n.is_default) tags.push('默认路由')
    if (n.is_virtual) tags.push('虚拟/隧道')
    if (n.selected) tags.push('当前统计')
    const total = formatDecimalBytes((n.rx_bytes || 0) + (n.tx_bytes || 0))
    const suffix = tags.length > 0 ? `（${tags.join(' ｜ ')} ｜ 累计 ${total}）` : `（累计 ${total}）`
    map.set(n.name, { label: `${n.name}${suffix}`, value: n.name })
  }
  for (const name of form.nic_interfaces) {
    if (name && !map.has(name)) {
      map.set(name, { label: `${name}（已配置，未上报）`, value: name })
    }
  }
  return Array.from(map.values())
})

const needsAnchorDate = computed(() => form.nic_reset_mode !== 'natural_month')
const anchorDateRequired = computed(
  () => form.nic_reset_mode !== 'natural_month' && form.nic_reset_mode !== 'none',
)

function splitAnchor(mode: NicResetMode, raw: string | undefined): { date: string | null; time: string } {
  const s = (raw || '').trim()
  if (mode === 'natural_month') {
    return { date: null, time: s || '00:00' }
  }
  if (!s) {
    return { date: null, time: '00:00' }
  }
  const parts = s.split(' ')
  return {
    date: parts[0] || null,
    time: parts[1] || '00:00',
  }
}

function buildAnchorValue(): string {
  const clock = (form.nic_anchor_time || '00:00').trim() || '00:00'
  if (form.nic_reset_mode === 'natural_month') {
    return clock
  }
  const d = (form.nic_anchor_date || '').trim()
  if (!d) return ''
  return `${d} ${clock}`
}

function norm(v: unknown) {
  return v === undefined || v === null ? '' : String(v)
}

function fillAnchorFromExpire() {
  if (form.expire_at) {
    form.nic_anchor_date = form.expire_at
  }
}

function populateForm(s: ServerItem) {
  const mode = (s.nic_reset_mode || 'natural_month') as NicResetMode
  const { date, time } = splitAnchor(mode, s.nic_reset_anchor)
  Object.assign(form, {
    name: s.name ?? '',
    host: s.host ?? '',
    location: s.location ?? '',
    remark: s.remark ?? '',
    expire_at: s.expire_at || null,
    price: s.price ?? '',
    idc_address: s.idc_address ?? '',
    nic_reset_mode: mode,
    nic_anchor_date: date,
    nic_anchor_time: time,
    nic_reset_days: s.nic_reset_days && s.nic_reset_days > 0 ? s.nic_reset_days : 30,
    nic_interfaces: [...(s.nic_interfaces ?? [])],
    nic_quota_gb: s.nic_quota_gb ?? 0,
    nic_quota_direction: (s.nic_quota_direction || 'total') as NicQuotaDirection,
    show_in_availability: Boolean(s.show_in_availability),
    public_name: s.public_name ?? '',
  })
  errors.name = ''
  errors.host = ''
  errors.anchor = ''
  errors.form = ''
}

function sameList(a: string[], b: string[]) {
  if (a.length !== b.length) return false
  const sa = [...a].sort()
  const sb = [...b].sort()
  return sa.every((v, i) => v === sb[i])
}

const isDirty = computed(() => {
  const s = props.server
  const srvMode = (s.nic_reset_mode || 'natural_month') as NicResetMode
  const srvAnchor = srvMode === 'natural_month' ? s.nic_reset_anchor || '00:00' : s.nic_reset_anchor || ''
  const srvDays = srvMode === 'fixed_days' ? Number(s.nic_reset_days ?? 0) : 0
  const curDays = form.nic_reset_mode === 'fixed_days' ? Number(form.nic_reset_days ?? 0) : 0

  return (
    form.name !== (s.name ?? '') ||
    form.host !== (s.host ?? '') ||
    form.location !== (s.location ?? '') ||
    form.remark !== (s.remark ?? '') ||
    norm(form.expire_at) !== norm(s.expire_at || '') ||
    form.price !== (s.price ?? '') ||
    form.idc_address !== (s.idc_address ?? '') ||
    form.nic_reset_mode !== srvMode ||
    buildAnchorValue() !== srvAnchor ||
    curDays !== srvDays ||
    !sameList(form.nic_interfaces, s.nic_interfaces ?? []) ||
    Number(form.nic_quota_gb ?? 0) !== Number(s.nic_quota_gb ?? 0) ||
    form.nic_quota_direction !== ((s.nic_quota_direction || 'total') as NicQuotaDirection) ||
    form.show_in_availability !== Boolean(s.show_in_availability) ||
    form.public_name !== (s.public_name ?? '')
  )
})

function resetForm() {
  populateForm(props.server)
}

function onNicInterfacesChange(v: (string | number)[]) {
  form.nic_interfaces = v.map((item) => String(item))
}

async function save() {
  errors.name = ''
  errors.host = ''
  errors.anchor = ''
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
  if (anchorDateRequired.value && !norm(form.nic_anchor_date).trim()) {
    errors.anchor = '请选择基准重置日期'
    errors.form = '请补全流量重置基准日期'
    return
  }
  const clock = (form.nic_anchor_time || '00:00').trim()
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(clock)) {
    errors.anchor = '重置时刻格式需为 HH:MM（如 08:00、14:30）'
    errors.form = '请检查重置时刻格式'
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
      price: form.price,
      idc_address: form.idc_address,
      nic_reset_mode: form.nic_reset_mode,
      nic_reset_anchor: buildAnchorValue(),
      nic_reset_days: form.nic_reset_mode === 'fixed_days' ? Number(form.nic_reset_days) || 30 : 0,
      nic_interfaces: form.nic_interfaces,
      nic_quota_gb: Number(form.nic_quota_gb) || 0,
      nic_quota_direction: form.nic_quota_direction,
      show_in_availability: form.show_in_availability,
      public_name: form.public_name.trim(),
    })
    if (data.code === 0) {
      toast.success('服务器配置已保存')
      emit('config-saved')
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
  (s, prev) => {
    if (!s) return
    // 切换服务器或当前表单无未保存修改时才回填，避免校准弹窗/外层刷新冲掉用户正在编辑的内容
    if (!prev || s.id !== prev.id || !isDirty.value) {
      populateForm(s)
    }
  },
  { immediate: true },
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
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsBadge v-if="nic?.calibrated" color="blue">已校准</CsBadge>
          <CsBadge v-if="nicState" :color="nic?.quota_state === 'exceeded' ? 'red' : 'severity-medium'">
            {{ nicState }}
          </CsBadge>
          <CsButton variant="normal" @click="openCalibrationModal">校准流量</CsButton>
        </CsSpaceBetween>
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
          {{ nicRange }}（{{ nicCycleLabel }}）<template v-if="nicResetCountdown"> ｜ {{ nicResetCountdown }}</template><template v-if="nicPartial">，{{ nicPartial }}</template>
        </div>

        <CsAlert v-if="nic && !nicHasData" type="info">
          服务器尚未上报可用的网卡计数（需要 Agent 升级或服务器在线，也可点击「校准流量」手动登记当前已用）。
        </CsAlert>
        <CsAlert v-else-if="nic?.partial && !nic?.calibrated" type="info">
          本周期数据自 {{ nic.tracked_since }} 起，之前的部分不计入用量；如需对齐 IDC 后台可使用「校准流量」。
        </CsAlert>
      </CsSpaceBetween>
    </CsContainer>

    <!-- Container 3 & 4：基础信息与资产/网卡流量周期 -->
    <CsForm :error-text="errors.form || undefined" @submit="save">
      <div class="overview-form-grid">
        <CsContainer header="基础信息与 VPS 资产" fit-height>
          <CsSpaceBetween size="m">
            <CsFormField label="服务器名称" required :error-text="errors.name" stretch>
              <CsInput v-model="form.name" placeholder="如 Tokyo-01" autocomplete="off" />
            </CsFormField>

            <CsFormField label="主机地址 / 域名" required :error-text="errors.host" stretch>
              <CsInput v-model="form.host" placeholder="域名或 IP" autocomplete="off" />
            </CsFormField>

            <CsColumnLayout :columns="2">
              <CsFormField label="地区位置" stretch>
                <CsInput v-model="form.location" placeholder="地区（选填）" />
              </CsFormField>

              <CsFormField label="管理备注" stretch>
                <CsInput v-model="form.remark" placeholder="管理员备注（选填）" />
              </CsFormField>
            </CsColumnLayout>

            <CsColumnLayout :columns="2">
              <CsFormField label="到期日期" constraint-text="仅用于到期提醒" stretch>
                <CsDatePicker
                  v-model="form.expire_at"
                  type="date"
                  value-format="YYYY-MM-DD"
                  placeholder="选择到期日期"
                  clearable
                />
              </CsFormField>
              <CsFormField label="续费价格 / 备注" stretch>
                <CsInput v-model="form.price" placeholder="如 年付 ¥120 / $5.99/月" clearable />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField label="IDC 控制台地址" stretch>
              <CsInput v-model="form.idc_address" placeholder="https://..." clearable />
            </CsFormField>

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
                placeholder="展示名称（选填）"
                clearable
              />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <CsContainer header="网卡流量重置与额度（1000 进制 GB）" fit-height>
          <template #info>
            <TipIcon content="与 VPS 到期日独立配置，统一按面板业务时区结算并精确到分钟（如 UTC 00:00 重置在东八区填 08:00）。流量与额度均按 1000 进制 GB（1 GB = 1,000,000,000 B）与 IDC 账单对齐。" />
          </template>

          <CsSpaceBetween size="m">
            <CsFormField label="流量重置方式" stretch>
              <CsSelect
                :model-value="form.nic_reset_mode"
                :options="resetModeOptions"
                @update:model-value="(v: string | number | (string | number)[] | '') => (form.nic_reset_mode = String(v || 'natural_month') as NicResetMode)"
              />
            </CsFormField>

            <CsColumnLayout v-if="needsAnchorDate" :columns="2">
              <CsFormField
                :label="form.nic_reset_mode === 'none' ? '统计起点日期（选填）' : '基准 / 下次重置日期'"
                :required="anchorDateRequired"
                :error-text="errors.anchor"
                stretch
              >
                <div class="anchor-date-row">
                  <CsDatePicker
                    v-model="form.nic_anchor_date"
                    type="date"
                    value-format="YYYY-MM-DD"
                    placeholder="选择日期"
                    clearable
                  />
                  <CsButton
                    v-if="form.expire_at"
                    variant="inline-link"
                    @click="fillAnchorFromExpire"
                  >
                    填入到期日
                  </CsButton>
                </div>
              </CsFormField>
              <CsFormField
                label="重置时刻（HH:MM）"
                :constraint-text="form.nic_reset_mode === 'none' && !form.nic_anchor_date ? '先选择统计起点日期后可设置时刻' : '面板业务时区，如 08:00、14:30'"
                stretch
              >
                <CsInput
                  v-model="form.nic_anchor_time"
                  placeholder="00:00"
                  :disabled="form.nic_reset_mode === 'none' && !form.nic_anchor_date"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField
              v-else
              label="自然月重置时刻（HH:MM）"
              :error-text="errors.anchor"
              constraint-text="每月 1 日该时刻归零（UTC 00:00 在东八区填 08:00）"
              stretch
            >
              <CsInput v-model="form.nic_anchor_time" placeholder="00:00" />
            </CsFormField>

            <CsFormField
              v-if="form.nic_reset_mode === 'fixed_days'"
              label="滚动周期天数"
              constraint-text="从基准时刻起每 N 天重置一次（如 30 天）"
              stretch
            >
              <CsInputNumber
                v-model="form.nic_reset_days"
                :min="1"
                :max="3650"
                placeholder="30"
              />
            </CsFormField>

            <CsColumnLayout :columns="2">
              <CsFormField label="每周期流量额度（GB）" constraint-text="1000 进制 GB，0 表示不限" stretch>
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

            <CsFormField
              label="统计网卡（留空自动识别）"
              constraint-text="留空时自动取 IPv4 + IPv6 默认路由主网卡并排除隧道/虚拟与内网口；特殊多口机可手动多选。"
              stretch
            >
              <CsMultiselect
                :model-value="form.nic_interfaces"
                :options="nicOptions"
                inline-tokens
                placeholder="自动识别默认路由主网卡"
                aria-label="统计网卡"
                @update:model-value="onNicInterfacesChange"
              />
            </CsFormField>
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

    <!-- 本周期手动校准弹窗 -->
    <CsModal
      v-model:visible="calModalOpen"
      header="校准本周期网卡流量"
      size="small"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsSpaceBetween size="m">
        <CsAlert v-if="calError" type="error">{{ calError }}</CsAlert>
        <div v-if="nic" class="cal-summary">
          <div>当前周期：{{ nicRange }}（{{ nicCycleLabel }}）</div>
          <div>
            Agent 原始实测：下行 {{ formatDecimalBytes(nic.raw_rx_bytes) }}，上行
            {{ formatDecimalBytes(nic.raw_tx_bytes) }}，合计
            {{ formatDecimalBytes(nic.raw_rx_bytes + nic.raw_tx_bytes) }}
          </div>
          <div class="cal-hint">校准以偏移量保存，仅在当前周期生效，进入下一周期自动归零。单位为 1000 进制 GB。</div>
        </div>

        <CsSegmentedControl
          :model-value="calForm.mode"
          :options="calModeOptions"
          @update:model-value="(v: string | number) => (calForm.mode = String(v) as 'total' | 'split')"
        />

        <CsFormField
          v-if="calForm.mode === 'total'"
          :label="`IDC 后台当前已用（GB，按${nicDirection}）`"
          stretch
        >
          <CsInputNumber v-model="calForm.used_gb" :min="0" :max="10000000" :precision="2" :step="10" />
        </CsFormField>

        <CsColumnLayout v-else :columns="2">
          <CsFormField label="下行已用（GB）" stretch>
            <CsInputNumber v-model="calForm.rx_gb" :min="0" :max="10000000" :precision="2" :step="10" />
          </CsFormField>
          <CsFormField label="上行已用（GB）" stretch>
            <CsInputNumber v-model="calForm.tx_gb" :min="0" :max="10000000" :precision="2" :step="10" />
          </CsFormField>
        </CsColumnLayout>
      </CsSpaceBetween>

      <template #footer>
        <div class="cal-modal-footer">
          <CsButton
            v-if="nic?.calibrated"
            variant="normal"
            :disabled="calSaving"
            @click="submitCalibration(true)"
          >
            清除校准
          </CsButton>
          <span v-else />
          <CsSpaceBetween direction="horizontal" size="xs">
            <CsButton :disabled="calSaving" @click="calModalOpen = false">取消</CsButton>
            <CsButton variant="primary" :loading="calSaving" @click="submitCalibration(false)">保存校准</CsButton>
          </CsSpaceBetween>
        </div>
      </template>
    </CsModal>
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
  font-family: var(--x-font-mono);
  font-size: 13px;
  word-break: break-all;
}

.kv-secondary {
  font-family: inherit;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-metric {
  font-family: var(--x-font-mono);
  font-size: 16px;
  font-weight: 600;
}

.traffic-quota {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.traffic-head {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-value {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  font-family: var(--x-font-mono);
}

.traffic-percent {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.traffic-meta {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.anchor-date-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.cal-summary {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.cal-hint {
  font-size: 12px;
}

.cal-modal-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  width: 100%;
}
</style>
