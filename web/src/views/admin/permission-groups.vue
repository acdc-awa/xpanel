<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { MQ, useMediaQuery } from '@/utils/media'
import { toast } from '@acdc-awa/cloudscape-vue'
import {
  CsBadge,
  CsButton,
  CsContainer,
  CsEmpty,
  CsPage,
  CsSpinner,
  CsTable,
  CsToolbar,
  type BadgeColor,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import {
  getPermissionGroups,
  reorderPermissionGroups,
  type PermissionGroup,
} from '@/api/admin'
import { errMsg } from '@/api/http'

const router = useRouter()
const isMobile = useMediaQuery(MQ.tablet)

const list = ref<PermissionGroup[]>([])
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    const { data } = await getPermissionGroups()
    if (data.code === 0) {
      list.value = data.data.items
    } else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载权限组失败'))
  } finally {
    loading.value = false
  }
}

// ---- 排序（拖拽）----
// 只影响管理端列表与下拉展示顺序；组内接入点优先级仍由编辑器单独维护。
const reorderEnabled = computed(() => !loading.value)

const pgColumns: TableColumn[] = [
  { id: 'name', header: '权限组', minWidth: 130 },
  { id: 'template', header: '订阅模板', width: 140 },
  { id: 'aps', header: '包含接入点', width: 96 },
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
    }
  } catch (err) {
    list.value = snapshot
    toast.error(errMsg(err, '保存排序失败，已恢复原顺序'))
  } finally {
    pgReorderSaving = false
  }
}

onMounted(() => {
  load()
})

function openCreate() {
  void router.push({ name: 'admin.permission-group-create' })
}

function openEdit(row: PermissionGroup) {
  void router.push({ name: 'admin.permission-group-edit', params: { id: row.id } })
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

function templateBadgeColor(row: PermissionGroup): BadgeColor {
  return row.template_mode === 'bound' || row.template_source === 'custom' ? 'blue' : 'grey'
}

function apCount(row: PermissionGroup): number {
  if (typeof row.access_point_count === 'number') return row.access_point_count
  return row.access_point_ids?.length ?? row.access_point_names?.length ?? 0
}
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsButton
        v-if="isMobile"
        class="pg-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="load"
      />
      <CsButton
        v-if="isMobile"
        class="pg-add-inline"
        variant="primary"
        icon-name="add-plus"
        aria-label="新建权限组"
        @click="openCreate"
      />
      <template #actions>
        <template v-if="!isMobile">
          <CsButton icon-name="refresh" @click="load">刷新</CsButton>
          <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新建权限组</CsButton>
        </template>
      </template>
    </CsToolbar>

    <CsContainer header="权限分组列表">
      <div v-if="loading" style="padding: 48px 0; text-align: center">
        <CsSpinner size="large" />
      </div>

      <CsEmpty v-else-if="list.length === 0" icon-name="folder-open" description="尚无权限组，点击右上角「新增权限组」" />

      <CsTable
        v-else
        :items="list"
        :columns="pgColumns"
        track-by="id"
        :draggable-rows="reorderEnabled"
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
            <CsBadge :color="templateBadgeColor(row)">
              {{ templateBadge(row) }}
            </CsBadge>
          </button>
        </template>

        <template #cell-aps="{ row }">
          <span v-if="apCount(row) > 0" class="pg-ap-count">{{ apCount(row) }} 个</span>
          <span v-else class="pg-empty">暂无接入点</span>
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
    </CsContainer>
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

  :deep(.cs-badge) {
    cursor: pointer;
    transition: filter 0.15s ease;
  }

  &:hover :deep(.cs-badge) {
    filter: brightness(0.96);
  }
}

.pg-ap-count {
  font-variant-numeric: tabular-nums;
  font-weight: 500;
}

.pg-empty {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .pg-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }

  .pg-add-inline {
    flex: 0 0 auto;
  }
}
</style>

