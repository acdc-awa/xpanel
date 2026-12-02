<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsButton,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsOption,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsTable,
  toast,
  messageBox,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  bindPermissionGroupSubTemplate,
  clearPermissionGroupSubTemplate,
  createPermissionGroup,
  deletePermissionGroup,
  getAccessPoints,
  getPermissionGroups,
  getSubTemplates,
  setPermissionGroupAccessPoints,
  updatePermissionGroup,
  type PermissionGroup,
  type SubTemplate,
} from '@/api/admin'
import type { UserAccessPoint } from '@/api/types'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'

const route = useRoute()
const router = useRouter()

const routeGroupId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => routeGroupId.value > 0)

const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)
const deleting = ref(false)

const currentGroup = ref<PermissionGroup | null>(null)
const form = reactive({
  name: '',
  remark: '',
})
const initialName = ref('')
const initialRemark = ref('')

const subTemplates = ref<SubTemplate[]>([])
const selectedTemplateId = ref<number>(0)
const initialTemplateId = ref<number>(0)

const allAPs = ref<UserAccessPoint[]>([])
const orderedApIds = ref<number[]>([])
const initialApIds = ref<number[]>([])
const selectedApId = ref<number | undefined>(undefined)

const unboundOptionLabel = computed(() => {
  if (initialTemplateId.value > 0) return '不绑定（转为自定义模板）'
  if (isEdit.value && currentGroup.value?.template_source === 'custom') return '自定义模板（不绑定）'
  return '不绑定（使用系统默认）'
})

const templateOptions = computed(() => {
  const opts: { label: string; value: number }[] = [
    { label: unboundOptionLabel.value, value: 0 },
    ...subTemplates.value.map((t) => ({ label: t.name, value: t.id })),
  ]
  if (
    initialTemplateId.value > 0 &&
    !subTemplates.value.some((t) => t.id === initialTemplateId.value)
  ) {
    opts.splice(1, 0, {
      label: currentGroup.value?.sub_template_name || `模板 #${initialTemplateId.value}`,
      value: initialTemplateId.value,
    })
  }
  return opts
})

const templateFieldDesc = computed(() => {
  if (selectedTemplateId.value > 0) {
    return '活引用模式：该权限组订阅将实时同步所选模板库内容，无需逐组维护。'
  }
  if (initialTemplateId.value > 0) {
    return '保存后将解除绑定并保留当前模板内容为组内自定义副本，订阅输出不会跳变。'
  }
  if (isEdit.value && currentGroup.value?.template_source === 'custom') {
    return '当前使用组内自定义模板；如需修改 YAML 正文，请点击右上角前往「订阅模板」页。'
  }
  return '未绑定时使用系统默认模板；也可以选择模板库条目建立活引用。'
})

function openSubTemplatesPage() {
  if (isEdit.value) {
    void router.push({ path: '/admin/sub-templates', query: { group: String(routeGroupId.value) } })
  } else {
    void router.push({ path: '/admin/sub-templates' })
  }
}

interface OrderedApRow {
  id: number
  order: number
  name: string
  host?: string
  enabled: boolean
}

const apMap = computed(() => {
  const m = new Map<number, UserAccessPoint>()
  for (const ap of allAPs.value) m.set(ap.id, ap)
  return m
})

const availableAPs = computed(() =>
  allAPs.value.filter((ap) => ap.enabled && !orderedApIds.value.includes(ap.id)),
)

const orderedApRows = computed<OrderedApRow[]>(() =>
  orderedApIds.value.map((id, idx) => {
    const ap = apMap.value.get(id)
    const host = ap?.resolved_host || ap?.custom_host
    const port = ap?.resolved_port || ap?.custom_port
    return {
      id,
      order: idx + 1,
      name: ap?.name || `#${id}`,
      host: host && port ? `${host}:${port}` : host || undefined,
      enabled: ap ? ap.enabled : false,
    }
  }),
)

const apColumns: TableColumn[] = [
  { id: 'order', header: '顺序', width: 72 },
  { id: 'name', header: '接入点', minWidth: 180 },
  { id: 'endpoint', header: '入口地址', minWidth: 160 },
  { id: 'actions', header: '操作', width: 84 },
]

useAdminBreadcrumbs(
  computed(() => {
    if (isEdit.value) {
      return [{ text: `编辑：${form.name || currentGroup.value?.name || `权限组 #${routeGroupId.value}`}` }]
    }
    return [{ text: '新建权限组' }]
  }),
)

const { goBack, goAfterSave } = usePageBack('/admin/permission-groups')

function goBackToList() {
  goAfterSave()
}

async function loadData() {
  loading.value = true
  notFound.value = false
  currentGroup.value = null
  selectedApId.value = undefined
  try {
    const apPromise = getAccessPoints()
      .then(({ data }) => {
        if (data.code === 0) allAPs.value = data.data.items
      })
      .catch((e) => {
        toast.error(errMsg(e, '加载接入点失败'))
      })

    const tplPromise = getSubTemplates()
      .then(({ data }) => {
        if (data.code === 0) subTemplates.value = data.data
      })
      .catch((e) => {
        toast.error(errMsg(e, '加载订阅模板库失败'))
      })

    if (isEdit.value) {
      const [{ data }] = await Promise.all([getPermissionGroups(), apPromise, tplPromise])
      if (data.code !== 0) {
        toast.error(data.message)
        notFound.value = true
        return
      }
      const found = data.data.items.find((g) => g.id === routeGroupId.value) ?? null
      if (!found) {
        notFound.value = true
        return
      }
      currentGroup.value = found
      form.name = found.name
      form.remark = found.remark || ''
      initialName.value = form.name
      initialRemark.value = form.remark
      const boundId = found.template_mode === 'bound' && found.sub_template_id ? found.sub_template_id : 0
      selectedTemplateId.value = boundId
      initialTemplateId.value = boundId
      orderedApIds.value = [...(found.access_point_ids || [])]
      initialApIds.value = [...orderedApIds.value]
    } else {
      await Promise.all([apPromise, tplPromise])
      form.name = ''
      form.remark = ''
      initialName.value = ''
      initialRemark.value = ''
      selectedTemplateId.value = 0
      initialTemplateId.value = 0
      orderedApIds.value = []
      initialApIds.value = []
    }
  } catch (e) {
    toast.error(errMsg(e, '加载权限组数据失败'))
    if (isEdit.value) notFound.value = true
  } finally {
    loading.value = false
    if (route.hash === '#access-points') {
      await nextTick()
      document.getElementById('access-points')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }
}

watch(
  () => route.params.id,
  () => {
    void loadData()
  },
  { immediate: true },
)

function addAP() {
  const id = Number(selectedApId.value)
  if (!id || orderedApIds.value.includes(id)) return
  orderedApIds.value.push(id)
  selectedApId.value = undefined
}

function removeAP(id: number) {
  orderedApIds.value = orderedApIds.value.filter((item) => item !== id)
}

function onApReorder(detail: TableReorderDetail<OrderedApRow>) {
  orderedApIds.value = detail.items.map((row) => row.id)
}

function apListChanged(): boolean {
  if (orderedApIds.value.length !== initialApIds.value.length) return true
  return orderedApIds.value.some((id, idx) => id !== initialApIds.value[idx])
}

async function handleSubmit() {
  const trimmedName = form.name.trim()
  if (!trimmedName) {
    toast.warning('请填写权限组名称')
    return
  }
  saving.value = true
  try {
    if (isEdit.value) {
      const basicChanged = trimmedName !== initialName.value || form.remark !== initialRemark.value
      const tplChanged = selectedTemplateId.value !== initialTemplateId.value
      const apsChanged = apListChanged()

      if (!basicChanged && !tplChanged && !apsChanged) {
        goBackToList()
        return
      }

      if (basicChanged) {
        const { data } = await updatePermissionGroup(routeGroupId.value, {
          name: trimmedName,
          remark: form.remark,
        })
        if (data.code !== 0) {
          toast.error(data.message)
          return
        }
        initialName.value = trimmedName
        initialRemark.value = form.remark
      }

      if (tplChanged) {
        const tplRes =
          selectedTemplateId.value > 0
            ? await bindPermissionGroupSubTemplate(routeGroupId.value, selectedTemplateId.value)
            : await clearPermissionGroupSubTemplate(routeGroupId.value)
        if (tplRes.data.code !== 0) {
          toast.error(tplRes.data.message || '订阅模板绑定保存失败')
          return
        }
        initialTemplateId.value = selectedTemplateId.value
      }

      if (apsChanged) {
        const apRes = await setPermissionGroupAccessPoints(routeGroupId.value, orderedApIds.value)
        if (apRes.data.code !== 0) {
          toast.error(apRes.data.message || '基础信息已保存，但接入点顺序保存失败')
          return
        }
        initialApIds.value = [...orderedApIds.value]
      }

      toast.success('权限组已更新')
      goBackToList()
    } else {
      const { data } = await createPermissionGroup({
        name: trimmedName,
        remark: form.remark,
      })
      if (data.code !== 0) {
        toast.error(data.message)
        return
      }
      const createdId = data.data?.group?.id
      if (createdId && selectedTemplateId.value > 0) {
        try {
          const tplRes = await bindPermissionGroupSubTemplate(createdId, selectedTemplateId.value)
          if (tplRes.data.code !== 0) {
            toast.warning(tplRes.data.message || '权限组已创建，但订阅模板绑定失败，请重试')
            void router.replace({ name: 'admin.permission-group-edit', params: { id: createdId } })
            return
          }
        } catch (e) {
          toast.warning(errMsg(e, '权限组已创建，但订阅模板绑定失败，请重试'))
          void router.replace({ name: 'admin.permission-group-edit', params: { id: createdId } })
          return
        }
      }
      if (createdId && orderedApIds.value.length > 0) {
        try {
          const apRes = await setPermissionGroupAccessPoints(createdId, orderedApIds.value)
          if (apRes.data.code !== 0) {
            toast.warning(apRes.data.message || '权限组已创建，但接入点保存失败，请重试')
            void router.replace({ name: 'admin.permission-group-edit', params: { id: createdId } })
            return
          }
        } catch (e) {
          toast.warning(errMsg(e, '权限组已创建，但接入点保存失败，请重试'))
          void router.replace({ name: 'admin.permission-group-edit', params: { id: createdId } })
          return
        }
      }
      toast.success('权限组已创建')
      goBackToList()
    }
  } catch (e) {
    toast.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete() {
  if (!isEdit.value) return
  try {
    await messageBox.confirm(
      `确认删除权限组「${form.name || currentGroup.value?.name || '#' + routeGroupId.value}」？关联的套餐和节点权限引用将一并解除。`,
      '删除权限组',
      { type: 'error' },
    )
  } catch {
    return
  }
  deleting.value = true
  try {
    const { data } = await deletePermissionGroup(routeGroupId.value)
    if (data.code === 0) {
      toast.success('已删除')
      goBackToList()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="page-loading">
      <CsSpinner size="large" aria-label="加载权限组信息" />
    </div>

    <CsEmpty v-else-if="notFound" description="未找到该权限组记录，可能已被删除。">
      <template #actions>
        <CsButton variant="primary" @click="goBackToList">返回权限组列表</CsButton>
      </template>
    </CsEmpty>

    <CsForm v-else variant="full-page" @submit="handleSubmit">
      <template #header>
        <PageBackButton fallback="/admin/permission-groups" fallback-label="返回权限组管理" />
        <CsHeader
          variant="h1"
          :description="
            isEdit
              ? '维护权限组基础信息及组内接入点绑定顺序；订阅节点将按此处排列输出。'
              : '创建新的权限分组，并可一步绑定与排序组内接入点。'
          "
        >
          {{ isEdit ? `编辑权限组：${form.name || '#' + routeGroupId}` : '新建权限组' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <!-- 1. 基础信息 -->
        <CsContainer header="基础信息">
          <CsSpaceBetween size="m">
            <CsFormField label="名称">
              <CsInput v-model="form.name" placeholder="权限组名称" />
            </CsFormField>
            <CsFormField label="备注说明">
              <CsInput v-model="form.remark" placeholder="备注（选填）" />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 2. 订阅模板绑定 -->
        <CsContainer header="订阅模板">
          <template #actions>
            <CsButton variant="link" icon-name="external" :wrap-text="false" @click="openSubTemplatesPage">
              前往订阅模板页编辑内容
            </CsButton>
          </template>
          <CsFormField label="绑定模板" :description="templateFieldDesc">
            <CsSelect
              v-model="selectedTemplateId"
              placeholder="选择要绑定的订阅模板"
              filterable
            >
              <CsOption v-for="opt in templateOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
            </CsSelect>
          </CsFormField>
        </CsContainer>

        <!-- 3. 组内接入点绑定与排序 -->
        <div id="access-points">
          <CsContainer
            header="包含接入点与优先级"
            description="拖拽表格行即可调整顺序；列表顺序即该组订阅中节点的输出顺序。"
          >
            <CsSpaceBetween size="m">
              <CsFormField>
                <template #label>
                  添加接入点
                  <TipIcon content="列表顺序即该组订阅中节点的输出顺序（$PROXIES$ 注入与客户端显示同序）；同组调整不影响该接入点在其他组中的优先级。" />
                </template>
                <div class="ap-picker-row">
                  <CsSelect
                    v-model="selectedApId"
                    placeholder="选择启用中的接入点"
                    style="flex: 1"
                    :disabled="availableAPs.length === 0"
                    filterable
                  >
                    <CsOption v-for="ap in availableAPs" :key="ap.id" :label="ap.name" :value="ap.id" />
                  </CsSelect>
                  <CsButton variant="primary" icon-name="add-plus" :disabled="!selectedApId" @click="addAP">
                    加入
                  </CsButton>
                </div>
              </CsFormField>

              <CsEmpty
                v-if="orderedApRows.length === 0"
                icon-name="share"
                description="当前未绑定接入点（订阅将无节点），可从上方下拉框选择加入"
              />

              <CsTable
                v-else
                :items="orderedApRows"
                :columns="apColumns"
                track-by="id"
                density="compact"
                :draggable-rows="orderedApRows.length > 1"
                drag-handle-label="拖拽调整接入点顺序"
                aria-label="已绑定接入点列表"
                @reorder="onApReorder"
              >
                <template #cell-order="{ row }">
                  <span class="order-badge">{{ row.order }}</span>
                </template>
                <template #cell-name="{ row }">
                  <div class="ap-name-cell">
                    <span class="ap-name">{{ row.name }}</span>
                    <span v-if="!row.enabled" class="ap-disabled-tag">已停用</span>
                  </div>
                </template>
                <template #cell-endpoint="{ row }">
                  <span class="ap-endpoint">{{ row.host || '—' }}</span>
                </template>
                <template #cell-actions="{ row }">
                  <CsButton variant="inline-link" @click="removeAP(row.id)">移除</CsButton>
                </template>
              </CsTable>
            </CsSpaceBetween>
          </CsContainer>
        </div>
      </CsSpaceBetween>

      <template #actions>
        <div class="form-actions-bar">
          <div>
            <CsButton
              v-if="isEdit"
              variant="danger-outline"
              icon-name="remove"
              :loading="deleting"
              :disabled="saving"
              @click="handleDelete"
            >
              删除权限组
            </CsButton>
          </div>
          <CsSpaceBetween direction="horizontal" size="xs">
            <CsButton :disabled="saving || deleting" @click="goBack">取消</CsButton>
            <CsButton variant="primary" :loading="saving" :disabled="deleting" @click="handleSubmit">
              {{ isEdit ? '保存修改' : '创建权限组' }}
            </CsButton>
          </CsSpaceBetween>
        </div>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.page-loading {
  padding: 64px 0;
  text-align: center;
}

.ap-picker-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.order-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-inline-size: 22px;
  block-size: 22px;
  padding: 0 6px;
  border-radius: 999px;
  background: var(--color-background-item-selected-dotkup);
  color: var(--color-text-link-default-qabnuk);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.ap-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  min-inline-size: 0;
}

.ap-name {
  font-size: 14px;
  font-weight: 500;
  color: var(--color-text-body-default-b2us04);
}

.ap-disabled-tag {
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  background: var(--color-background-cell-shaded-twxsbz);
  color: var(--color-text-body-secondary-66ygbb);
  font-size: 12px;
  line-height: 16px;
}

.ap-endpoint {
  font-family: var(--x-font-mono);
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
}

.form-actions-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}
</style>
