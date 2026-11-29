<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { BP, MQ } from '@/utils/media'
import { toast } from '@acdc-awa/cloudscape-vue'
import {
  CsButton,
  CsCard,
  CsCardFact,
  CsCardFacts,
  CsCardGrid,
  CsContainer,
  CsEmpty,
  CsPage,
  CsSpinner,
  CsTable,
  CsToolbar,
  CsTooltip,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import {
  getPermissionGroups,
  reorderPermissionGroups,
  type PermissionGroup,
} from '@/api/admin'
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

function openCreate() {
  void router.push({ name: 'admin.permission-group-create' })
}

function openEdit(row: PermissionGroup) {
  void router.push({ name: 'admin.permission-group-edit', params: { id: row.id } })
}

function openAPEditor(row: PermissionGroup) {
  void router.push({ name: 'admin.permission-group-edit', params: { id: row.id }, hash: '#access-points' })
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
</style>

