<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  CsAlert,
  CsButton,
  CsCheckbox,
  CsColumnLayout,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsInputNumber,
  CsOption,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsToggle,
  toast,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  createPlan,
  getPermissionGroups,
  getPlans,
  updatePlan,
  type PermissionGroup,
  type Plan,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'
import { DEFAULT_PLAN_MARKDOWN, renderPlanMarkdown } from '@/utils/markdown'

const route = useRoute()

const routePlanId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => routePlanId.value > 0)

const loading = ref(true)
const notFound = ref(false)
const archivedPlan = ref<Plan | null>(null)
const saving = ref(false)
const groups = ref<PermissionGroup[]>([])
const descInputRef = ref<any>(null)

const form = reactive({
  id: 0,
  name: '',
  description: DEFAULT_PLAN_MARKDOWN,
  price_yuan: 25,
  traffic_gb: 200,
  duration_days: 30,
  permission_group_id: 0,
  is_featured: false,
  purchasable: true,
  renewable: true,
  sync_users: false,
})

useAdminBreadcrumbs(
  computed(() => {
    if (isEdit.value) {
      return [{ text: `编辑：${form.name || archivedPlan.value?.name || `套餐 #${routePlanId.value}`}` }]
    }
    return [{ text: '新建套餐' }]
  }),
)

const descPreviewHtml = computed(() =>
  renderPlanMarkdown(form.description, {
    trafficGb: Number(form.traffic_gb) || 0,
    priceCents: Math.round((Number(form.price_yuan) || 0) * 100),
    durationDays: Number(form.duration_days) || 0,
  }),
)

const { goBack, goAfterSave } = usePageBack('/admin/plans')

function goBackToList() {
  goAfterSave()
}

function resetCreateForm() {
  Object.assign(form, {
    id: 0,
    name: '',
    description: DEFAULT_PLAN_MARKDOWN,
    price_yuan: 25,
    traffic_gb: 200,
    duration_days: 30,
    permission_group_id: 0,
    is_featured: false,
    purchasable: true,
    renewable: true,
    sync_users: false,
  })
}

async function loadData() {
  loading.value = true
  notFound.value = false
  archivedPlan.value = null
  try {
    const groupPromise = getPermissionGroups()
      .then(({ data }) => {
        if (data.code === 0) groups.value = data.data.items
      })
      .catch(() => {
        /* 权限组加载失败不阻塞 */
      })

    if (isEdit.value) {
      const [{ data }] = await Promise.all([getPlans(true), groupPromise])
      if (data.code !== 0) {
        toast.error(data.message)
        notFound.value = true
        return
      }
      const found = data.data.items.find((p) => p.id === routePlanId.value) ?? null
      if (!found) {
        notFound.value = true
        return
      }
      if (found.archived) {
        archivedPlan.value = found
        return
      }
      Object.assign(form, {
        id: found.id,
        name: found.name,
        description: found.description || '',
        price_yuan: Number((found.price_cents / 100).toFixed(2)),
        traffic_gb: found.traffic_gb,
        duration_days: found.duration_days,
        permission_group_id: found.permission_group_id || 0,
        is_featured: !!found.is_featured,
        purchasable: !!found.purchasable,
        renewable: !!found.renewable,
        sync_users: false,
      })
    } else {
      await groupPromise
      resetCreateForm()
    }
  } catch (e) {
    toast.error(errMsg(e, '加载套餐数据失败'))
    if (isEdit.value) notFound.value = true
  } finally {
    loading.value = false
  }
}

watch(
  () => route.params.id,
  () => {
    void loadData()
  },
  { immediate: true },
)

function insertPlaceholder(placeholder: string) {
  const el = (descInputRef.value?.textarea ||
    descInputRef.value?.$el?.querySelector('textarea')) as HTMLTextAreaElement | undefined

  if (!el) {
    form.description += (form.description.endsWith('\n') || !form.description ? '' : '\n') + placeholder
    toast.success(`已插入占位符 ${placeholder}`)
    return
  }

  const start = el.selectionStart ?? form.description.length
  const end = el.selectionEnd ?? form.description.length
  const text = form.description || ''

  form.description = text.substring(0, start) + placeholder + text.substring(end)
  toast.success(`已在光标处插入 ${placeholder}`)

  nextTick(() => {
    el.focus()
    const newPos = start + placeholder.length
    el.setSelectionRange(newPos, newPos)
  })
}

async function handleSubmit() {
  if (!form.name.trim() || form.price_yuan < 0 || form.traffic_gb < 1 || form.duration_days < 1) {
    toast.warning('请填写完整套餐信息')
    return
  }
  saving.value = true
  try {
    const payload: Record<string, any> = {
      name: form.name.trim(),
      description: form.description,
      price_cents: Math.round(form.price_yuan * 100),
      traffic_gb: form.traffic_gb,
      duration_days: form.duration_days,
      // 0 是有效终态（解绑），不可传 undefined
      permission_group_id: form.permission_group_id ? Number(form.permission_group_id) : 0,
      is_featured: form.is_featured,
      purchasable: form.purchasable,
      renewable: form.renewable,
    }
    if (isEdit.value) payload.sync_users = form.sync_users

    const { data } = isEdit.value
      ? await updatePlan(form.id, payload)
      : await createPlan(payload)
    if (data.code === 0) {
      toast.success(isEdit.value ? '套餐已保存' : '套餐已创建')
      goBackToList()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存套餐失败'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="page-loading">
      <CsSpinner size="large" aria-label="加载套餐信息" />
    </div>

    <CsEmpty v-else-if="notFound" description="未找到该套餐记录，可能已被移除。">
      <template #actions>
        <CsButton variant="primary" @click="goBackToList">返回套餐列表</CsButton>
      </template>
    </CsEmpty>

    <CsAlert v-else-if="archivedPlan" type="info" header="已归档套餐不可直接编辑">
      套餐「{{ archivedPlan.name }}」处于归档状态，请先在套餐列表打开「显示已归档」并点击恢复后再编辑。
      <template #action>
        <CsButton @click="goBackToList">返回套餐列表</CsButton>
      </template>
    </CsAlert>

    <CsForm v-else variant="full-page" @submit="handleSubmit">
      <template #header>
        <PageBackButton fallback="/admin/plans" fallback-label="返回套餐管理" />
        <CsHeader
          variant="h1"
          :description="
            isEdit
              ? '修改套餐价格、流量配额、商城文案与权限组绑定；默认不影响存量用户快照。'
              : '配置新套餐的价格、配额、商城展示文案与自动授权权限组。'
          "
        >
          {{ isEdit ? `编辑套餐：${form.name || '#' + routePlanId}` : '新建套餐' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <!-- 1. 基本信息与配额 -->
        <CsContainer header="基本信息与配额">
          <CsSpaceBetween size="m">
            <CsFormField label="套餐名称">
              <CsInput v-model="form.name" placeholder="如 月付 200G" />
            </CsFormField>

            <CsColumnLayout :columns="3">
              <CsFormField label="价格（元）">
                <CsInputNumber
                  v-model="form.price_yuan"
                  :min="0"
                  :step="1"
                  :precision="2"
                  style="width: 100%"
                />
              </CsFormField>
              <CsFormField label="有效期（天）">
                <CsInputNumber v-model="form.duration_days" :min="1" style="width: 100%" />
              </CsFormField>
              <CsFormField label="流量配额（GB）">
                <CsInputNumber v-model="form.traffic_gb" :min="1" style="width: 100%" />
              </CsFormField>
            </CsColumnLayout>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 2. 套餐文案（宽屏左右双栏，窄屏上下堆叠） -->
        <CsContainer
          header="套餐文案"
          description="支持 Markdown 与 <u>下划线</u>，留空则使用系统默认模板。"
        >
          <CsSpaceBetween size="s">
            <div class="placeholder-chips">
              <span class="chip-label">快捷插入占位符：</span>
              <button type="button" class="placeholder-tag" @click="insertPlaceholder('{{traffic}}')">
                &#123;&#123;traffic&#125;&#125; (流量)
              </button>
              <button type="button" class="placeholder-tag" @click="insertPlaceholder('{{price}}')">
                &#123;&#123;price&#125;&#125; (价格)
              </button>
              <button type="button" class="placeholder-tag" @click="insertPlaceholder('{{duration}}')">
                &#123;&#123;duration&#125;&#125; (周期)
              </button>
            </div>

            <div class="plan-md-split">
              <div class="plan-md-pane">
                <span class="plan-md-label">Markdown 源码</span>
                <CsInput
                  ref="descInputRef"
                  v-model="form.description"
                  type="textarea"
                  :rows="9"
                  placeholder="支持 # 标题、**加粗**、~~删除线~~、<u>下划线</u> 与列表"
                />
              </div>
              <div class="plan-md-pane">
                <span class="plan-md-label">实时预览</span>
                <div class="plan-preview-box">
                  <div class="plan-preview-body" v-html="descPreviewHtml" />
                </div>
              </div>
            </div>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 3. 上架状态与权限绑定 -->
        <CsContainer header="上架状态与权限绑定">
          <CsSpaceBetween size="m">
            <CsColumnLayout :columns="2">
              <CsFormField label="绑定权限组（选填）" description="购买或续费后自动授权组内接入点">
                <CsSelect v-model="form.permission_group_id" style="width: 100%" clearable placeholder="不绑定">
                  <CsOption label="不绑定" :value="0" />
                  <CsOption v-for="g in groups" :key="g.id" :label="g.name" :value="g.id" />
                </CsSelect>
              </CsFormField>

              <CsFormField label="热门推荐">
                <div class="control-cell">
                  <CsToggle v-model="form.is_featured" />
                  <span class="toggle-desc">商城展示「热门推荐」徽标并高亮</span>
                  <TipIcon content="多个标记时仅排最前的生效" />
                </div>
              </CsFormField>
            </CsColumnLayout>

            <CsFormField>
              <template #label>
                上架状态
                <TipIcon
                  content="商店按身份过滤：非持有者只见「可新购」套餐；持有者额外可见自己「可续费」的当前套餐（用于续费）。停售老套餐但保留续费：关闭「可新购」，保留「可续费」。"
                />
              </template>
              <div class="plan-status-grid">
                <div class="control-cell">
                  <CsToggle v-model="form.purchasable" />
                  <span class="toggle-title">可新购</span>
                  <span class="cs-text-secondary toggle-hint">商店展示并允许非持有者购买</span>
                </div>
                <div class="control-cell">
                  <CsToggle v-model="form.renewable" />
                  <span class="toggle-title">可续费</span>
                  <span class="cs-text-secondary toggle-hint">持有者余额直付顺延</span>
                </div>
              </div>
            </CsFormField>

            <CsFormField v-if="isEdit">
              <div class="sync-users-row">
                <CsCheckbox v-model="form.sync_users">同步存量用户</CsCheckbox>
                <TipIcon
                  type="warn"
                  content="默认关闭：本次修改仅影响新购买 / 续费，存量用户按购买时的快照额度与权限组继续使用，直到下次分配或续费。勾选后立即把新的额度 / 权限组应用到当前所有订阅用户并同步至服务器（超量用户会被即时踢下线）。"
                />
              </div>
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton :disabled="saving" @click="goBack">取消</CsButton>
          <CsButton variant="primary" :loading="saving" @click="handleSubmit">
            {{ isEdit ? '保存修改' : '创建套餐' }}
          </CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.page-loading {
  padding: 64px 0;
  text-align: center;
}

.placeholder-chips {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 12px;

  .chip-label {
    color: var(--color-text-body-secondary-66ygbb);
    font-size: 12px;
  }

  .placeholder-tag {
    appearance: none;
    display: inline-flex;
    align-items: center;
    padding: 2px 8px;
    border-radius: 4px;
    border: 1px solid var(--color-border-status-info-e5c14y, #0972d3);
    background: var(--color-background-status-info-lki61z, #f0fbff);
    color: var(--color-text-status-info-su6k9n, #0972d3);
    cursor: pointer;
    font-family: var(--font-family-monospace-842lr2);
    font-size: 12px;
    line-height: 16px;
    user-select: none;
    transition: all 0.15s ease;

    &:hover,
    &:focus-visible {
      background: var(--color-background-item-selected-dotkup);
      border-color: var(--color-text-link-default-qabnuk);
      color: var(--color-text-link-default-qabnuk);
    }

    &:focus-visible {
      outline: 2px solid var(--color-border-item-focused-sewkzn, #0972d3);
      outline-offset: 1px;
    }
  }
}

.plan-md-split {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  align-items: stretch;

  @media (max-width: 768px) {
    grid-template-columns: 1fr;
  }
}

.plan-md-pane {
  display: flex;
  flex-direction: column;
  min-inline-size: 0;
  min-block-size: 0;
}

.plan-md-label {
  margin-bottom: 4px;
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb);
}

.plan-preview-box {
  flex: 1 1 auto;
  padding: 12px 14px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  background: var(--color-background-cell-shaded-twxsbz);
  overflow-y: auto;
}

.plan-preview-body {
  font-size: 13px;
  line-height: 1.65;
  color: var(--color-text-body-default-b2us04);

  :deep(h1),
  :deep(h2),
  :deep(h3),
  :deep(h4) {
    margin: 0 0 6px;
    font-weight: 700;
    line-height: 1.35;
  }

  :deep(h1) { font-size: 24px; }
  :deep(h2) { font-size: 20px; }
  :deep(h3) { font-size: 16px; }
  :deep(h4) { font-size: 14px; }

  :deep(p),
  :deep(ul),
  :deep(ol) {
    margin: 0 0 6px;
  }

  :deep(ul),
  :deep(ol) {
    padding-inline-start: 18px;
  }

  :deep(> :last-child) {
    margin-bottom: 0;
  }
}

.plan-status-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px 16px;
  width: 100%;

  @media (max-width: 640px) {
    grid-template-columns: 1fr;
  }
}

.control-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  min-block-size: 32px;
}

.toggle-title {
  font-size: 13px;
  font-weight: 500;
}

.toggle-desc {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
}

.toggle-hint {
  font-size: 12px;
}

.sync-users-row {
  display: flex;
  align-items: center;
  gap: 6px;
}
</style>
