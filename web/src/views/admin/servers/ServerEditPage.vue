<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsEmpty,
  CsExpandableSection,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsInputNumber,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsToggle,
  toast,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import { getServers, updateServer, type NicQuotaDirection, type ServerItem } from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'

const route = useRoute()
const router = useRouter()

const serverId = computed(() => Number(route.params.id) || 0)
const detailRoute = () => ({ name: 'admin.server-detail', params: { id: serverId.value } })
const { goBack, goAfterSave } = usePageBack(detailRoute)
const server = ref<ServerItem | null>(null)
const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)

useAdminBreadcrumbs(
  computed(() => [
    {
      text: server.value?.name || `服务器 #${serverId.value}`,
      href: `/admin/servers/${serverId.value}`,
    },
    { text: '编辑' },
  ]),
)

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
  () => Boolean(server.value?.nic_cycle_start) || Number(server.value?.nic_cycle_days ?? 0) > 0,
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

watch(
  () => [form.nic_cycle_start, form.nic_cycle_days] as const,
  ([start, days]) => {
    if (!server.value) return
    const touched =
      norm(start) !== norm(server.value.nic_cycle_start) ||
      Number(days ?? 0) !== Number(server.value.nic_cycle_days ?? 0)
    if (touched && (norm(start).trim() || Number(days) > 0) && form.nic_reset_period) {
      form.nic_reset_period = ''
    }
  },
)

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
    nic_quota_direction: s.nic_quota_direction ?? 'total',
    show_in_availability: Boolean(s.show_in_availability),
    public_name: s.public_name ?? '',
  })
  errors.name = ''
  errors.host = ''
  errors.form = ''
}

async function loadServer() {
  loading.value = true
  notFound.value = false
  try {
    const { data } = await getServers()
    if (data.code === 0) {
      const found = data.data.items.find((s) => s.id === serverId.value) ?? null
      server.value = found
      notFound.value = !found
      if (found) populateForm(found)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载服务器信息失败'))
  } finally {
    loading.value = false
  }
}

watch(serverId, () => void loadServer(), { immediate: true })

function cancel() {
  goBack()
}

async function save() {
  if (!server.value) return
  errors.name = form.name.trim() ? '' : '请填写服务器名称'
  errors.host = form.host.trim() ? '' : '请填写主机地址'
  errors.form = ''
  if (errors.name || errors.host) {
    errors.form = '请先补全服务器名称与主机地址'
    return
  }
  if ((Number(form.nic_cycle_days) || 0) > 0 && !form.nic_cycle_start) {
    errors.form = '自定义周期天数需要同时填写统计周期起点'
    return
  }

  saving.value = true
  try {
    const { data } = await updateServer(server.value.id, {
      server_type: 'xray',
      name: form.name,
      host: form.host,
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
      toast.success('已保存')
      goAfterSave(detailRoute())
      return
    }
    errors.form = data.message || '保存失败'
  } catch (e) {
    errors.form = errMsg(e, '保存失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="edit-loading">
      <CsSpinner size="large" />
    </div>

    <CsContainer v-else-if="notFound || !server">
      <CsEmpty description="未找到该服务器">
        <CsButton @click="router.push('/admin/servers')">返回服务器列表</CsButton>
      </CsEmpty>
    </CsContainer>

    <CsForm v-else variant="full-page" :error-text="errors.form || undefined" @submit="save">
      <template #header>
        <PageBackButton :fallback="detailRoute" fallback-label="返回服务器详情" />
        <CsHeader variant="h1" description="修改服务器的基础资料、对外展示方式以及计费与流量周期配置。">
          编辑服务器：{{ server.name }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <!-- Container 1：基础信息（遵循 AWS 官方单列 66% 宽表单流） -->
        <CsContainer header="基础信息">
          <CsSpaceBetween size="l">
            <CsFormField label="服务器名称" required :error-text="errors.name">
              <CsInput v-model="form.name" placeholder="如 Tokyo-01 / 广州移动 BGP" autocomplete="off" />
            </CsFormField>

            <CsFormField label="主机地址 / 域名" required :error-text="errors.host">
              <CsInput v-model="form.host" placeholder="如 tokyo01.example.com / 120.232.x.x" autocomplete="off" />
            </CsFormField>

            <CsFormField label="地区位置">
              <CsInput v-model="form.location" placeholder="如 日本 / 广州（选填）" />
            </CsFormField>

            <CsFormField label="管理备注">
              <CsInput v-model="form.remark" placeholder="仅管理员可见（选填）" />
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
            >
              <CsInput
                v-model="form.public_name"
                placeholder="如 香港 BGP 01"
                clearable
              />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <!-- Container 2：计费与流量周期（成对短字段用 ColumnLayout + stretch） -->
        <CsContainer header="计费与流量周期（选填）">
          <template #info>
            <TipIcon content="流量周期默认跟随计费周期（月付=每月、季付=每季），以到期日为锚点向前推导；流量重置周期单独设置后以它为准（如年付但每月重置流量）。两者都没有或没有到期日时按自然月。每周期流量额度按同一周期计算，0 表示不限。" />
          </template>

          <CsSpaceBetween size="l">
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
                <CsInput v-model="form.price" placeholder="如 ¥35.00 / $24.99 / 120/年" clearable />
              </CsFormField>
              <CsFormField label="IDC 控制台地址" stretch>
                <CsInput v-model="form.idc_address" placeholder="控制台网址，如 https://..." clearable />
              </CsFormField>
            </CsColumnLayout>

            <CsColumnLayout :columns="2">
              <CsFormField label="流量重置周期" stretch>
                <CsSelect
                  :model-value="form.nic_reset_period"
                  :options="resetPeriodOptions"
                  placeholder="选择流量重置周期"
                  @update:model-value="(v: string | number | (string | number)[] | '') => setResetPeriod(String(v ?? ''))"
                />
              </CsFormField>
              <CsFormField label="每周期流量额度（GB）" constraint-text="0 表示不限" stretch>
                <CsInputNumber
                  v-model="form.nic_quota_gb"
                  :min="0"
                  :max="10000000"
                  placeholder="0"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField label="额度口径">
              <CsSelect
                :model-value="form.nic_quota_direction"
                :options="quotaDirectionOptions"
                @update:model-value="(v: string | number | (string | number)[] | '') => (form.nic_quota_direction = String(v || 'total') as NicQuotaDirection)"
              />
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
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton variant="link" @click="cancel">取消</CsButton>
          <CsButton variant="primary" :loading="saving" @click="save">保存修改</CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.edit-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}
</style>
