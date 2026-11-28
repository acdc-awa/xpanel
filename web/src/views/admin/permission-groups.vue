<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { BP, MQ } from '@/utils/media'
import { toast, messageBox } from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  CsButton,
  CsCard,
  CsCardFact,
  CsCardFacts,
  CsCardGrid,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormItem,
  CsInput,
  CsModal,
  CsOption,
  CsPage,
  CsSelect,
  CsSpinner,
  CsTable,
  CsToolbar,
  CsTooltip,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import {
  createPermissionGroup,
  deletePermissionGroup,
  getPermissionGroups,
  getAccessPoints,
  reorderPermissionGroups,
  setPermissionGroupAccessPoints,
  updatePermissionGroup,
  type PermissionGroup,
} from '@/api/admin'
import type { UserAccessPoint } from '@/api/types'
import { errMsg } from '@/api/http'
import SortHandle from '@/components/base/SortHandle.vue'
import { useCardDragSort } from '@/composables/useCardDragSort'

const router = useRouter()

const list = ref<PermissionGroup[]>([])
const loading = ref(false)

const isMobile = ref(false)
let mobileMq: MediaQueryList | null = null
const onMobileMq = () => {
  isMobile.value = window.matchMedia(MQ.tablet).matches || window.innerWidth <= BP.tabletMin
}

async function load() {
  loading.value = true
  try {
    const { data } = await getPermissionGroups()
    if (data.code === 0) {
      list.value = data.data.items
      syncSnapshot()
    } else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载权限组失败'))
  } finally {
    loading.value = false
  }
}

// ---- 排序（拖拽）----
// 只影响管理端列表与下拉展示顺序；组内接入点优先级仍由编辑器单独维护。
const desktopReorderEnabled = computed(() => !isMobile.value && !loading.value)

const pgColumns: TableColumn[] = [
  { id: 'name', header: '权限组', minWidth: 150 },
  { id: 'template', header: '订阅模板', width: 120 },
  { id: 'aps', header: '包含接入点', minWidth: 220 },
  { id: 'remark', header: '备注', minWidth: 120 },
  { id: 'actions', header: '操作', width: 84 },
]

let pgReorderSaving = false
async function onTableReorder(detail: TableReorderDetail<PermissionGroup>) {
  if (pgReorderSaving) return
  const snapshot = [...list.value]
  list.value = detail.items
  pgReorderSaving = true
  try {
    const { data } = await reorderPermissionGroups(detail.items.map((g) => g.id))
    if (data.code !== 0) {
      list.value = snapshot
      toast.error(data.message || '保存排序失败，已恢复原顺序')
    } else {
      syncSnapshot()
    }
  } catch (err) {
    list.value = snapshot
    toast.error(errMsg(err, '保存排序失败，已恢复原顺序'))
  } finally {
    pgReorderSaving = false
  }
}

const mobileReorderEnabled = computed(() => isMobile.value && !loading.value)
const {
  canReorder: canCardReorder,
  draggingId: cardDraggingId,
  onDragStart,
  onDragOver,
  onDrop,
  onDragEnd,
  syncSnapshot,
} = useCardDragSort({
  list,
  idOf: (g) => g.id,
  enabled: mobileReorderEnabled,
  persist: reorderPermissionGroups,
})

onMounted(() => {
  mobileMq = window.matchMedia(MQ.tablet)
  onMobileMq()
  mobileMq.addEventListener('change', onMobileMq)
  // matchMedia 为主；再挂 resize 兜住不派发 change 的嵌入环境（IAB/WebView）
  window.addEventListener('resize', onMobileMq)
  load()
})
onUnmounted(() => {
  mobileMq?.removeEventListener('change', onMobileMq)
  window.removeEventListener('resize', onMobileMq)
})

// ---- 创建/编辑基础信息 ----
const formOpen = ref(false)
const editing = ref<PermissionGroup | null>(null)
const saving = ref(false)
const form = reactive({ name: '', remark: '' })

function openCreate() {
  editing.value = null
  form.name = ''
  form.remark = ''
  formOpen.value = true
}

function openEdit(row: any) {
  editing.value = row
  form.name = row.name
  form.remark = row.remark
  formOpen.value = true
}

async function save() {
  if (!form.name.trim()) {
    toast.warning('请填写名称')
    return
  }
  saving.value = true
  try {
    const { data } = editing.value
      ? await updatePermissionGroup(editing.value.id, { name: form.name.trim(), remark: form.remark })
      : await createPermissionGroup({ name: form.name.trim(), remark: form.remark })
    if (data.code === 0) {
      toast.success(editing.value ? '权限组已更新' : '权限组已创建')
      formOpen.value = false
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}

// ===== 组内接入点优先级编辑器（2026-09-03：订阅节点输出顺序同此）=====
const apDialogOpen = ref(false)
const apTarget = ref<PermissionGroup | null>(null)
const orderingSaving = ref(false)
const orderedApIds = ref<number[]>([])
const selectedApId = ref<number | undefined>(undefined)
const allAPs = ref<UserAccessPoint[]>([])

const apNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const ap of allAPs.value) m.set(ap.id, ap.name)
  return m
})
// 可选未加入列表的接入点（仅启用项可加入）
const availableAPs = computed(() => allAPs.value.filter((ap) => ap.enabled && !orderedApIds.value.includes(ap.id)))

async function openAPEditor(row: any) {
  apTarget.value = row
  orderedApIds.value = [...(row.access_point_ids || [])]
  apDialogOpen.value = true
  if (allAPs.value.length === 0) {
    try {
      const { data } = await getAccessPoints()
      if (data.code === 0) allAPs.value = data.data.items
    } catch (e) {
      toast.error(errMsg(e, '加载接入点失败'))
    }
  }
}

function addAP() {
  const id = Number(selectedApId.value)
  if (!id || orderedApIds.value.includes(id)) return
  orderedApIds.value.push(id)
  selectedApId.value = undefined
}

function moveAP(idx: number, dir: -1 | 1) {
  const j = idx + dir
  if (j < 0 || j >= orderedApIds.value.length) return
  const arr = orderedApIds.value
  ;[arr[idx], arr[j]] = [arr[j], arr[idx]]
}

function removeAP(idx: number) {
  orderedApIds.value.splice(idx, 1)
}

async function saveOrdering() {
  if (!apTarget.value) return
  orderingSaving.value = true
  try {
    const { data } = await setPermissionGroupAccessPoints(apTarget.value.id, orderedApIds.value)
    if (data.code === 0) {
      toast.success('接入点优先级已保存，订阅节点顺序即此排列')
      apDialogOpen.value = false
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存优先级失败'))
  } finally {
    orderingSaving.value = false
  }
}

// 订阅模板已独立成页；这里只做带目标组的跳转，编辑入口集中在「订阅与财务 · 订阅模板」
function openTemplates(row: PermissionGroup) {
  router.push({ path: '/admin/sub-templates', query: { group: String(row.id) } })
}

// 模板状态三态：绑定模板库（活引用）/ 组内自定义副本 / 系统默认。
// template_mode/template_source 由后端按唯一口径解析（悬挂绑定会显示为自定义）。
function templateBadge(row: PermissionGroup) {
  if (row.template_mode === 'bound') return `绑定「${row.sub_template_name || '模板'}」`
  return row.template_source === 'custom' ? '自定义模板' : '系统默认'
}

function templateBadgeTone(row: PermissionGroup): 'info' | 'neutral' {
  return row.template_mode === 'bound' || row.template_source === 'custom' ? 'info' : 'neutral'
}

function visibleAPs(row: PermissionGroup): string[] {
  return (row.access_point_names || []).slice(0, 3)
}

function extraAPCount(row: PermissionGroup): number {
  return Math.max(0, (row.access_point_names?.length || 0) - 3)
}

function apFullTooltip(row: PermissionGroup): string {
  return (row.access_point_names || []).map((n, i) => `${i + 1}. ${n}`).join('；')
}

async function remove(row: any) {
  try {
    await messageBox.confirm(`确认删除权限组「${row.name}」？关联的套餐和节点权限引用将一并解除。`, '删除权限组', { type: 'error' })
  } catch {
    return
  }
  try {
    const { data } = await deletePermissionGroup(row.id)
    if (data.code === 0) {
      toast.success('已删除')
      formOpen.value = false
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  }
}
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsButton icon-name="refresh" @click="load">刷新</CsButton>
      <template #actions>
        <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新建权限组</CsButton>
      </template>
    </CsToolbar>

    <CsContainer header="权限分组列表">
      <div v-if="loading" style="padding: 48px 0; text-align: center">
        <CsSpinner size="large" />
      </div>

      <CsEmpty v-else-if="list.length === 0" icon-name="folder-open" description="尚无权限组，点击右上角「新增权限组」" />

      <!-- 桌面端表格 -->
      <CsTable
        v-else-if="!isMobile"
        :items="list"
        :columns="pgColumns"
        track-by="id"
        :draggable-rows="desktopReorderEnabled"
        drag-handle-label="拖拽调整权限组顺序"
        aria-label="权限分组列表"
        @reorder="onTableReorder"
      >
        <template #cell-name="{ row }">
          <div class="pg-name-cell">
            <button type="button" class="pg-name-btn" title="点击编辑权限组" @click="openEdit(row)">
              {{ row.name }}
            </button>
            <span class="pg-id pg-id--inline">#{{ row.id }}</span>
          </div>
        </template>

        <template #cell-template="{ row }">
          <button
            type="button"
            class="pg-template-flag"
            title="点击前往「订阅模板」页调整模板或绑定"
            @click="openTemplates(row)"
          >
            <span class="soft-tag soft-tag--clickable" :class="`soft-tag--${templateBadgeTone(row)}`">
              {{ templateBadge(row) }}
            </span>
          </button>
        </template>

        <template #cell-aps="{ row }">
          <div class="pg-aps">
            <template v-if="row.access_point_names && row.access_point_names.length">
              <span v-for="(name, idx) in visibleAPs(row)" :key="`${idx}-${name}`" class="soft-tag soft-tag--info">
                {{ idx + 1 }}. {{ name }}
              </span>
              <CsTooltip v-if="extraAPCount(row) > 0" :content="apFullTooltip(row)">
                <span class="soft-tag soft-tag--neutral pg-ap-more">+{{ extraAPCount(row) }}</span>
              </CsTooltip>
              <CsButton variant="inline-link" :wrap-text="false" @click="openAPEditor(row)">调整顺序</CsButton>
            </template>
            <template v-else>
              <span class="pg-empty">暂无接入点</span>
              <CsButton variant="inline-link" :wrap-text="false" @click="openAPEditor(row)">添加</CsButton>
            </template>
          </div>
        </template>

        <template #cell-remark="{ row }">
          <span :class="{ 'cell-muted': !row.remark }">{{ row.remark || '—' }}</span>
        </template>

        <template #cell-actions="{ row }">
          <div class="row-actions">
            <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
          </div>
        </template>
      </CsTable>

      <!-- 移动端精简卡片 -->
      <CsCardGrid
        v-else
        :min-width="320"
        @dragstart="onDragStart"
        @dragover="onDragOver"
        @drop="onDrop"
        @dragend="onDragEnd"
      >
        <CsCard
          v-for="row in list"
          :key="row.id"
          :class="{ 'pg-card--dragging': cardDraggingId === row.id }"
          :data-sort-id="row.id"
        >
          <template #header>
            <div class="pg-head">
              <SortHandle v-if="canCardReorder" title="拖拽调整权限组顺序" />
              <button type="button" class="pg-name" title="点击编辑权限组" @click="openEdit(row)">
                {{ row.name }}
              </button>
            </div>
            <div class="pg-id">#{{ row.id }}</div>
          </template>
          <template #actions>
            <button
              type="button"
              class="pg-template-flag"
              title="点击前往「订阅模板」页调整模板或绑定"
              @click="openTemplates(row)"
            >
              <span class="soft-tag soft-tag--clickable" :class="`soft-tag--${templateBadgeTone(row)}`">
                {{ templateBadge(row) }}
              </span>
            </button>
          </template>

          <CsCardFacts>
            <CsCardFact v-if="row.remark" label="备注说明" :value="row.remark" full-width />
            <CsCardFact label="包含接入点" full-width>
              <div class="pg-aps">
                <template v-if="row.access_point_names && row.access_point_names.length">
                  <span v-for="(name, idx) in visibleAPs(row)" :key="`${idx}-${name}`" class="soft-tag soft-tag--info">
                    {{ idx + 1 }}. {{ name }}
                  </span>
                  <CsTooltip v-if="extraAPCount(row) > 0" :content="apFullTooltip(row)">
                    <span class="soft-tag soft-tag--neutral pg-ap-more">+{{ extraAPCount(row) }}</span>
                  </CsTooltip>
                  <CsButton variant="inline-link" @click="openAPEditor(row)">调整顺序</CsButton>
                </template>
                <template v-else>
                  <span class="pg-empty">暂无接入点</span>
                  <CsButton variant="inline-link" @click="openAPEditor(row)">添加</CsButton>
                </template>
              </div>
            </CsCardFact>
          </CsCardFacts>

          <template #footer>
            <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
          </template>
        </CsCard>
      </CsCardGrid>
    </CsContainer>

    <!-- ===== 权限组基础信息编辑弹窗 ===== -->
    <CsModal
      v-model:visible="formOpen"
      :header="editing ? `编辑权限组：${editing.name}` : '新建权限组'"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="名称"><CsInput v-model="form.name" placeholder="如 VIP 1 / 基础套餐组" /></CsFormItem>
        <CsFormItem label="备注说明"><CsInput v-model="form.remark" placeholder="选填，如 普通节点权限组" /></CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton
          v-if="editing"
          variant="danger-outline"
          style="margin-inline-end: auto"
          @click="remove(editing)"
        >
          删除
        </CsButton>
        <CsButton @click="formOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="saving" @click="save">保存</CsButton>
      </template>
    </CsModal>

    <!-- ===== 组内接入点优先级编辑弹窗 ===== -->
    <CsModal
      v-model:visible="apDialogOpen"
      :header="`接入点优先级：${apTarget?.name || ''}`"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem>
          <template #label>
            添加接入点（下方列表调整顺序）
            <TipIcon content="列表顺序即该组订阅中节点的输出顺序（$PROXIES$ 注入与客户端显示同序）；同组调整不影响该接入点在其他组中的优先级。" />
          </template>
          <div style="display: flex; gap: 8px; width: 100%">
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
        </CsFormItem>

        <div v-if="orderedApIds.length === 0" class="cs-text-secondary" style="font-size: 13px; padding: 16px 0; text-align: center">
          当前权限组未绑定接入点（订阅将无节点）
        </div>
        <div v-else class="order-list">
          <div v-for="(apId, idx) in orderedApIds" :key="apId" class="order-row">
            <span class="order-idx">{{ idx + 1 }}</span>
            <span class="order-name">{{ apNameMap.get(apId) || ('#' + apId) }}</span>
            <div class="order-actions">
              <CsButton variant="icon" icon-name="arrow-up" aria-label="上移" :disabled="idx === 0" @click="moveAP(idx, -1)" />
              <CsButton variant="icon" icon-name="arrow-down" aria-label="下移" :disabled="idx === orderedApIds.length - 1" @click="moveAP(idx, 1)" />
              <CsButton variant="icon" icon-name="remove" aria-label="移除" @click="removeAP(idx)" />
            </div>
          </div>
        </div>
      </CsForm>
      <template #footer>
        <CsButton @click="apDialogOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="orderingSaving" @click="saveOrdering">保存顺序</CsButton>
      </template>
    </CsModal>
  </CsPage>
</template>

<style scoped lang="scss">
.pg-name-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.pg-name-btn {
  padding: 0;
  border: 0;
  background: transparent;
  font-family: inherit;
  font-size: 14px;
  font-weight: 600;
  line-height: 20px;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  text-align: start;
  cursor: pointer;
  overflow-wrap: anywhere;

  &:hover {
    text-decoration: underline;
  }
}

.row-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.soft-tag {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
  font-size: 12px;
  font-weight: 500;
  line-height: 16px;
  white-space: nowrap;
  flex-shrink: 0;
}

.soft-tag--info {
  color: var(--color-text-status-info-su6k9n);
  background: var(--color-background-status-info-lki61z);
  border-color: var(--color-border-status-info-e5c14y);
}

.soft-tag--neutral {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  background: var(--color-background-cell-shaded-twxsbz);
  border-color: var(--color-border-divider-default-diwd4w, #e9ebed);
}

.soft-tag--clickable {
  cursor: pointer;
  transition: filter 0.15s ease;

  &:hover {
    filter: brightness(0.96);
  }
}

.pg-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-inline-size: 0;
}

.pg-card--dragging {
  opacity: 0.45;
}

.pg-name {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  font: inherit;
  color: inherit;
  text-align: start;
  cursor: pointer;
  overflow-wrap: anywhere;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
  }
}

.pg-id {
  margin-block-start: 2px;
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
  font-size: 12px;
  line-height: 16px;
  font-weight: 400;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.pg-id--inline {
  margin-block-start: 0;
}

.pg-template-flag {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  cursor: pointer;
  line-height: 0;
}

.pg-aps {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.pg-table .pg-aps {
  flex-wrap: nowrap;
  white-space: nowrap;
}

.pg-ap-more {
  cursor: help;
}

.pg-empty {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.order-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 320px;
  overflow-y: auto;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  padding: 8px;
}
.order-row {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--color-background-cell-shaded-twxsbz);
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  padding: 6px 10px;
}
.order-idx {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--color-background-item-selected-dotkup);
  color: var(--color-text-link-default-qabnuk);
  font-size: 12px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.order-name {
  flex: 1;
  font-size: 13px;
  color: var(--color-text-body-default-b2us04);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.order-actions {
  display: flex;
  gap: 2px;
}
</style>

