<script setup lang="ts">
import { formatMoney } from '@/utils/format'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { BP, MQ } from '@/utils/media'
import SortHandle from '@/components/base/SortHandle.vue'
import {
  CsButton,
  CsCard,
  CsCardFact,
  CsCardFacts,
  CsCardGrid,
  CsCheckbox,
  CsContainer,
  CsEmpty,
  CsPage,
  CsSpinner,
  CsTable,
  CsToolbar,
  toast,
  messageBox,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import { deletePlan, getPermissionGroups, getPlans, reorderPlans, restorePlan, updatePlan, type PermissionGroup, type Plan } from '@/api/admin'
import { errMsg } from '@/api/http'
import { useCardDragSort } from '@/composables/useCardDragSort'

const router = useRouter()

const list = ref<Plan[]>([])
const loading = ref(false)
// 默认只看在售/下架中的套餐；已归档套餐只在显式打开时出现（2026-10-25 删除语义改造）
const showArchived = ref(false)

const isMobile = ref(false)
let mobileMq: MediaQueryList | null = null
const onMobileMq = () => {
  isMobile.value = window.matchMedia(MQ.tablet).matches || window.innerWidth <= BP.tabletMin
}

async function load() {
  loading.value = true
  try {
    const { data } = await getPlans(showArchived.value)
    if (data.code === 0) {
      list.value = data.data.items
      syncSnapshot()
    } else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载套餐失败'))
  } finally {
    loading.value = false
  }
}

// ---- 排序（拖拽）----
// 顺序即商城展示顺序（sort_order 升序）。已归档套餐不参与重排：后端 order 接口
// 只收未归档 ID，故「显示已归档」时必须禁用拖拽（混排语义不清）。
const desktopReorderEnabled = computed(() => !isMobile.value && !showArchived.value && !loading.value)

const planColumns: TableColumn[] = [
  { id: 'name', header: '套餐', minWidth: 180 },
  { id: 'price', header: '价格', width: 96 },
  { id: 'quota', header: '流量 / 周期', width: 150 },
  { id: 'group', header: '权限组', minWidth: 110 },
  { id: 'status', header: '上架状态', width: 130 },
  { id: 'actions', header: '操作', width: 128 },
]

let planReorderSaving = false
async function onTableReorder(detail: TableReorderDetail<Plan>) {
  if (planReorderSaving) return
  const snapshot = [...list.value]
  list.value = detail.items
  planReorderSaving = true
  try {
    const { data } = await reorderPlans(detail.items.map((p) => p.id))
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
    planReorderSaving = false
  }
}

const mobileReorderEnabled = computed(() => isMobile.value && !showArchived.value && !loading.value)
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
  idOf: (p) => p.id,
  enabled: mobileReorderEnabled,
  persist: reorderPlans,
})

// Phase T：权限组下拉（套餐自动授权）
const groups = ref<PermissionGroup[]>([])
async function loadGroups() {
  try {
    const { data } = await getPermissionGroups()
    if (data.code === 0) groups.value = data.data.items
  } catch { /* 权限组加载失败不阻塞 */ }
}

onMounted(() => {
  mobileMq = window.matchMedia(MQ.tablet)
  onMobileMq()
  mobileMq.addEventListener('change', onMobileMq)
  // matchMedia 为主；再挂 resize 兜住不派发 change 的嵌入环境（IAB/WebView）
  window.addEventListener('resize', onMobileMq)
  load()
  loadGroups()
})
onUnmounted(() => {
  mobileMq?.removeEventListener('change', onMobileMq)
  window.removeEventListener('resize', onMobileMq)
})

function openCreate() {
  void router.push({ name: 'admin.plan-create' })
}

function openEdit(row: Plan) {
  if (row.archived) return
  void router.push({ name: 'admin.plan-edit', params: { id: row.id } })
}

// 卡片徽标快捷切换（可新购/可续费）
async function toggleFlag(row: any, flag: 'purchasable' | 'renewable') {
  try {
    const { data } = await updatePlan(row.id, { [flag]: !row[flag] })
    if (data.code === 0) load()
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  }
}

function priceLabel(cents: number) {
  return formatMoney(cents)
}

function trafficLabel(gib: number) {
  return gib >= 1024 ? `${(gib / 1024).toFixed(1)} TiB` : `${gib} GiB`
}

function groupNameOf(id?: number) {
  if (!id) return '未绑定'
  return groups.value.find((g) => g.id === id)?.name || `#${id}`
}

async function remove(row: any) {
  try {
    await messageBox.confirm(
      `确认归档套餐「${row.name}」？归档后不再出现在套餐列表与商城，并自动解除权限组绑定，历史订单与统计保留；可在「显示已归档」中恢复。`,
      '归档套餐',
      { type: 'warning' },
    )
  } catch {
    return
  }
  try {
    const { data } = await deletePlan(row.id)
    if (data.code === 0) {
      toast.success('已归档')
      load()
    }
  } catch (e) {
    toast.error(errMsg(e, '归档失败'))
  }
}

// 取消归档：恢复后仍是停售/停续状态，需再按需开启
async function restore(row: any) {
  try {
    const { data } = await restorePlan(row.id)
    if (data.code === 0) {
      toast.success('已恢复（仍为停售/停续，请按需开启）')
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '恢复失败'))
  }
}
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsCheckbox v-model="showArchived" @change="load">显示已归档</CsCheckbox>
      <CsButton icon-name="refresh" @click="load">刷新</CsButton>
      <template #actions>
        <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新增套餐</CsButton>
      </template>
    </CsToolbar>

    <CsContainer header="套餐列表">
      <div v-if="loading" style="padding: 48px 0; text-align: center">
        <CsSpinner size="large" />
      </div>

      <CsEmpty v-else-if="list.length === 0" icon-name="ticket" description="暂无套餐，点击右上角「新增套餐」" />

      <!-- 桌面端表格 -->
      <CsTable
        v-else-if="!isMobile"
        class="plan-cs-table"
        :items="list"
        :columns="planColumns"
        track-by="id"
        :draggable-rows="desktopReorderEnabled"
        drag-handle-label="拖拽调整套餐顺序（同步商城）"
        aria-label="套餐列表"
        :row-class="(row: Plan) => ({ 'plan-row--archived': Boolean(row.archived) })"
        @reorder="onTableReorder"
      >
        <template #cell-name="{ row }">
          <div class="plan-name-cell">
            <button
              type="button"
              class="plan-name-btn"
              :title="row.archived ? '已归档，恢复后可编辑' : '点击编辑套餐'"
              :disabled="row.archived"
              @click="openEdit(row)"
            >
              {{ row.name }}
            </button>
            <span class="plan-id">#{{ row.id }}</span>
            <span v-if="row.is_featured && !row.archived" class="soft-tag soft-tag--warn">热门推荐</span>
          </div>
        </template>

        <template #cell-price="{ row }">
          <span
            class="plan-table-price"
            :class="{ 'plan-price--muted': row.archived || (!row.purchasable && !row.renewable) }"
          >
            {{ priceLabel(row.price_cents) }}
          </span>
        </template>

        <template #cell-quota="{ row }">
          <span class="plan-quota">{{ trafficLabel(row.traffic_gb) }} / {{ row.duration_days }} 天</span>
        </template>

        <template #cell-group="{ row }">
          <span :class="{ 'cell-muted': !row.permission_group_id }">{{ groupNameOf(row.permission_group_id) }}</span>
        </template>

        <template #cell-status="{ row }">
          <span v-if="row.archived" class="soft-tag soft-tag--neutral">已归档</span>
          <div v-else class="plan-flags">
            <button
              type="button"
              class="plan-flag"
              title="可新购：商店展示并允许非持有者购买，点击切换"
              @click="toggleFlag(row, 'purchasable')"
            >
              <span class="soft-tag soft-tag--clickable" :class="row.purchasable ? 'soft-tag--success' : 'soft-tag--neutral'">
                {{ row.purchasable ? '可新购' : '停售' }}
              </span>
            </button>
            <button
              type="button"
              class="plan-flag"
              title="可续费：持有者余额直付顺延，点击切换"
              @click="toggleFlag(row, 'renewable')"
            >
              <span class="soft-tag soft-tag--clickable" :class="row.renewable ? 'soft-tag--info' : 'soft-tag--neutral'">
                {{ row.renewable ? '可续费' : '停续' }}
              </span>
            </button>
          </div>
        </template>

        <template #cell-actions="{ row }">
          <div class="row-actions">
            <CsButton v-if="row.archived" :wrap-text="false" @click="restore(row)">恢复</CsButton>
            <template v-else>
              <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
              <CsButton :wrap-text="false" @click="remove(row)">归档</CsButton>
            </template>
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
          :class="{ 'plan-card--archived': row.archived, 'plan-card--dragging': cardDraggingId === row.id }"
          :data-sort-id="row.id"
        >
          <template #header>
            <div class="plan-head">
              <SortHandle v-if="canCardReorder" title="拖拽调整套餐顺序（同步商城）" />
              <button
                type="button"
                class="plan-name"
                :title="row.archived ? '已归档，恢复后可编辑' : '点击编辑套餐'"
                :disabled="row.archived"
                @click="openEdit(row)"
              >
                {{ row.name }}
              </button>
            </div>
            <div class="plan-meta">
              <span class="plan-id">#{{ row.id }}</span>
              <span v-if="row.archived" class="soft-tag soft-tag--neutral">已归档</span>
              <template v-else>
                <button
                  type="button"
                  class="plan-flag"
                  title="可新购：商店展示并允许非持有者购买，点击切换"
                  @click="toggleFlag(row, 'purchasable')"
                >
                  <span class="soft-tag soft-tag--clickable" :class="row.purchasable ? 'soft-tag--success' : 'soft-tag--neutral'">
                    {{ row.purchasable ? '可新购' : '停售' }}
                  </span>
                </button>
                <button
                  type="button"
                  class="plan-flag"
                  title="可续费：持有者余额直付顺延，点击切换"
                  @click="toggleFlag(row, 'renewable')"
                >
                  <span class="soft-tag soft-tag--clickable" :class="row.renewable ? 'soft-tag--info' : 'soft-tag--neutral'">
                    {{ row.renewable ? '可续费' : '停续' }}
                  </span>
                </button>
                <span v-if="row.is_featured" class="soft-tag soft-tag--warn">热门推荐</span>
              </template>
            </div>
          </template>
          <template #actions>
            <span
              class="plan-price"
              :class="{ 'plan-price--muted': row.archived || (!row.purchasable && !row.renewable) }"
            >
              {{ priceLabel(row.price_cents) }}
            </span>
          </template>

          <CsCardFacts>
            <CsCardFact label="流量 / 周期" :value="`${trafficLabel(row.traffic_gb)} / ${row.duration_days} 天`" mono />
            <CsCardFact label="权限组" :value="groupNameOf(row.permission_group_id)" />
          </CsCardFacts>

          <template #footer>
            <template v-if="row.archived">
              <CsButton :wrap-text="false" @click="restore(row)">恢复</CsButton>
            </template>
            <template v-else>
              <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
              <CsButton :wrap-text="false" @click="remove(row)">归档</CsButton>
            </template>
          </template>
        </CsCard>
      </CsCardGrid>
    </CsContainer>
  </CsPage>
</template>

<style scoped lang="scss">
.plan-cs-table :deep(tr.plan-row--archived) {
  opacity: 0.72;
  background: var(--color-background-cell-shaded-twxsbz, #f8fafc);
}

.plan-name-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.plan-name-btn {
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

  &:disabled {
    color: var(--color-text-body-secondary-66ygbb, #656871);
    cursor: default;

    &:hover {
      text-decoration: none;
    }
  }
}

.plan-table-price {
  font-size: 14px;
  line-height: 20px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.plan-quota {
  font-size: 13px;
  line-height: 18px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.plan-flags {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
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

.soft-tag--success {
  color: var(--color-text-status-success-1i2jf8, #00802f);
  background: var(--color-background-status-success-1woffs);
  border-color: var(--color-border-status-success-zsy8d6, #037f0c);
}

.soft-tag--warn {
  color: var(--color-text-status-warning-fabq6h, #8d6605);
  background: var(--color-background-status-warning-52cylj);
  border-color: var(--color-border-status-warning-zj1tu9, #8d6605);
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

.plan-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-inline-size: 0;
}

.plan-card--dragging {
  opacity: 0.45;
}

.plan-name {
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

  &:disabled {
    cursor: default;

    &:hover {
      color: inherit;
    }
  }
}

.plan-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-block-start: 4px;
}

.plan-id {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
  font-size: 12px;
  line-height: 16px;
  font-weight: 400;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.plan-flag {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  cursor: pointer;
  line-height: 0;
}

.plan-price {
  font-size: 16px;
  line-height: 22px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.plan-price--muted {
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.plan-card--archived {
  opacity: 0.72;
  background: var(--color-background-cell-shaded-twxsbz);
}
</style>
