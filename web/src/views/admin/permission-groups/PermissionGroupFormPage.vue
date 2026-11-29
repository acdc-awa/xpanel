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
  createPermissionGroup,
  deletePermissionGroup,
  getAccessPoints,
  getPermissionGroups,
  setPermissionGroupAccessPoints,
  updatePermissionGroup,
  type PermissionGroup,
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

const allAPs = ref<UserAccessPoint[]>([])
const orderedApIds = ref<number[]>([])
const initialApIds = ref<number[]>([])
const selectedApId = ref<number | undefined>(undefined)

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

    if (isEdit.value) {
      const [{ data }] = await Promise.all([getPermissionGroups(), apPromise])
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
      orderedApIds.value = [...(found.access_point_ids || [])]
      initialApIds.value = [...orderedApIds.value]
    } else {
      await apPromise
      form.name = ''
      form.remark = ''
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
  if (!form.name.trim()) {
    toast.warning('请填写权限组名称')
    return
  }
  saving.value = true
  try {
    if (isEdit.value) {
      const { data } = await updatePermissionGroup(routeGroupId.value, {
        name: form.name.trim(),
        remark: form.remark,
      })
      if (data.code !== 0) {
        toast.error(data.message)
        return
      }
      if (apListChanged()) {
        const apRes = await setPermissionGroupAccessPoints(routeGroupId.value, orderedApIds.value)
        if (apRes.data.code !== 0) {
          toast.error(apRes.data.message || '基础信息已保存，但接入点顺序保存失败')
          return
        }
      }
      toast.success('权限组已更新')
      goBackToList()
    } else {
      const { data } = await createPermissionGroup({
        name: form.name.trim(),
        remark: form.remark,
      })
      if (data.code !== 0) {
        toast.error(data.message)
        return
      }
      const createdId = data.data?.group?.id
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
              <CsInput v-model="form.name" placeholder="如 VIP 1 / 基础套餐组" />
            </CsFormField>
            <CsFormField label="备注说明">
              <CsInput v-model="form.remark" placeholder="选填，如 普通节点权限组" />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <!-- 2. 组内接入点绑定与排序 -->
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
