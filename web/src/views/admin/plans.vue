<script setup lang="ts">
import { formatMoney } from '@/utils/format'
import { DEFAULT_PLAN_MARKDOWN, renderPlanMarkdown } from '@/utils/markdown'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { BP, MQ } from '@/utils/media'
import TipIcon from '@/components/base/TipIcon.vue'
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
  CsForm,
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsModal,
  CsOption,
  CsPage,
  CsSelect,
  CsSpinner,
  CsToggle,
  CsToolbar,
  toast,
  messageBox,
} from '@acdc-awa/cloudscape-vue'
import { createPlan, deletePlan, getPermissionGroups, getPlans, reorderPlans, restorePlan, updatePlan, type PermissionGroup, type Plan } from '@/api/admin'
import { errMsg } from '@/api/http'
import { useCardDragSort } from '@/composables/useCardDragSort'
import { useTableRowDrag } from '@/composables/useTableRowDrag'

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
const {
  canReorder: canTableReorder,
  draggingId: tableDraggingId,
  onPointerDown: onTablePointerDown,
} = useTableRowDrag({
  list,
  enabled: desktopReorderEnabled,
  persist: reorderPlans,
})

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

const formOpen = ref(false)
const editing = ref(false)
const descInputRef = ref<any>(null)
const form = reactive({
  id: 0,
  name: '',
  description: '',
  price_yuan: 25,
  traffic_gb: 200,
  duration_days: 30,
  permission_group_id: 0,
  is_featured: false,
  purchasable: true, // 可新购：商店展示并允许非持有者购买
  renewable: true, // 可续费：持有者余额直付顺延
  sync_users: false, // 编辑保存时是否把新套餐值同步到存量用户（默认关：只影响新购/续费）
})
const saving = ref(false)

const defaultPlanDesc = DEFAULT_PLAN_MARKDOWN

const descPreviewHtml = computed(() =>
  renderPlanMarkdown(form.description, {
    trafficGb: Number(form.traffic_gb) || 0,
    priceCents: Math.round((Number(form.price_yuan) || 0) * 100),
    durationDays: Number(form.duration_days) || 0,
  }),
)

function insertPlaceholder(placeholder: string) {
  const el = (descInputRef.value?.textarea ||
    descInputRef.value?.$el?.querySelector('textarea')) as HTMLTextAreaElement | undefined

  if (!el) {
    // 降级：未获取到 textarea 元素时追加到末尾
    form.description += (form.description.endsWith('\n') || !form.description ? '' : '\n') + placeholder
    toast.success(`已插入占位符 ${placeholder}`)
    return
  }

  const start = el.selectionStart ?? form.description.length
  const end = el.selectionEnd ?? form.description.length
  const text = form.description || ''

  const before = text.substring(0, start)
  const after = text.substring(end)
  form.description = before + placeholder + after

  toast.success(`已在光标处插入 ${placeholder}`)

  // 恢复光标至插入内容之后并保持聚焦
  nextTick(() => {
    el.focus()
    const newPos = start + placeholder.length
    el.setSelectionRange(newPos, newPos)
  })
}

function openCreate() {
  editing.value = false
  Object.assign(form, {
    id: 0,
    name: '',
    description: defaultPlanDesc,
    price_yuan: 25,
    traffic_gb: 200,
    duration_days: 30,
    permission_group_id: 0,
    is_featured: false,
    purchasable: true,
    renewable: true,
    sync_users: false,
  })
  formOpen.value = true
}

function openEdit(row: any) {
  editing.value = true
  Object.assign(form, {
    id: row.id,
    name: row.name,
    description: row.description || '',
    price_yuan: Number((row.price_cents / 100).toFixed(2)),
    traffic_gb: row.traffic_gb,
    duration_days: row.duration_days,
    permission_group_id: row.permission_group_id || 0,
    is_featured: !!row.is_featured,
    purchasable: !!row.purchasable,
    renewable: !!row.renewable,
    sync_users: false, // 每次打开默认不勾，避免误触发批量同步
  })
  formOpen.value = true
}

async function save() {
  if (!form.name || form.price_yuan < 0 || form.traffic_gb < 1 || form.duration_days < 1) {
    toast.warning('请填写完整套餐信息')
    return
  }
  saving.value = true
  try {
    const payload: Record<string, any> = {
      name: form.name,
      description: form.description,
      price_cents: Math.round(form.price_yuan * 100),
      traffic_gb: form.traffic_gb,
      duration_days: form.duration_days,
      // 0 是有效终态（解绑），不能 `|| undefined`：后端收 nil 会保留旧值，界面显示已保存但绑定没变。
      permission_group_id: form.permission_group_id ? Number(form.permission_group_id) : 0,
      is_featured: form.is_featured,
      purchasable: form.purchasable,
      renewable: form.renewable,
    }
    if (editing.value) payload.sync_users = form.sync_users
    const { data } = editing.value ? await updatePlan(form.id, payload) : await createPlan(payload)
    if (data.code === 0) {
      toast.success(editing.value ? '已保存' : '已创建')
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

function trafficLabel(gb: number) {
  return gb >= 1024 ? `${(gb / 1024).toFixed(1)} TB` : `${gb} GB`
}

function groupNameOf(id?: number) {
  if (!id) return '未绑定'
  return groups.value.find((g) => g.id === id)?.name || `#${id}`
}

async function remove(row: any) {
  try {
    await messageBox.confirm(
      `确认归档套餐「${row.name}」？归档后不再出现在套餐列表与商城，历史订单与统计保留；可在「显示已归档」中恢复。`,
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

      <!-- 桌面端紧凑表格 -->
      <div v-else-if="!isMobile" class="plan-table-wrap" @dragstart.prevent>
        <table
          class="plan-table"
          :class="{ 'plan-table--dragging': tableDraggingId !== null }"
          aria-label="套餐列表"
        >
          <thead>
            <tr>
              <th v-if="canTableReorder" class="col-sort" aria-label="拖拽排序" />
              <th>套餐</th>
              <th class="col-price">价格</th>
              <th class="col-quota">流量 / 周期</th>
              <th>权限组</th>
              <th class="col-status">上架状态</th>
              <th class="col-actions">操作</th>
            </tr>
          </thead>
          <tbody @pointerdown="onTablePointerDown">
            <tr
              v-for="row in list"
              :key="row.id"
              class="plan-row"
              :class="{ 'plan-row--dragging': tableDraggingId === row.id, 'plan-row--archived': row.archived }"
              :data-sort-id="row.id"
            >
              <td v-if="canTableReorder" class="col-sort">
                <SortHandle :draggable="false" title="拖拽调整套餐顺序（同步商城）" />
              </td>

              <td>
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
              </td>

              <td class="col-price">
                <span
                  class="plan-table-price"
                  :class="{ 'plan-price--muted': row.archived || (!row.purchasable && !row.renewable) }"
                >
                  {{ priceLabel(row.price_cents) }}
                </span>
              </td>

              <td class="col-quota">
                <span class="plan-quota">{{ trafficLabel(row.traffic_gb) }} / {{ row.duration_days }} 天</span>
              </td>

              <td>
                <span :class="{ 'cell-muted': !row.permission_group_id }">{{ groupNameOf(row.permission_group_id) }}</span>
              </td>

              <td class="col-status">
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
              </td>

              <td class="col-actions">
                <div class="row-actions">
                  <CsButton v-if="row.archived" :wrap-text="false" @click="restore(row)">恢复</CsButton>
                  <template v-else>
                    <CsButton :wrap-text="false" @click="openEdit(row)">编辑</CsButton>
                    <CsButton :wrap-text="false" @click="remove(row)">归档</CsButton>
                  </template>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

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

    <CsModal
      v-model:visible="formOpen"
      :header="editing ? `编辑套餐：${form.name}` : '新建套餐'"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="名称"><CsInput v-model="form.name" placeholder="如 月付 200G" /></CsFormItem>
        <CsFormItem label="套餐文案（支持 Markdown 与 <u>下划线</u>，留空则使用默认模板）">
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
          <CsInput
            ref="descInputRef"
            v-model="form.description"
            type="textarea"
            :rows="6"
            placeholder="支持 # 标题、**加粗**、~~删除线~~、<u>下划线</u> 与列表"
          />
          <div class="plan-preview-box">
            <div class="plan-preview-label">实时预览</div>
            <div class="plan-preview-body" v-html="descPreviewHtml" />
          </div>
        </CsFormItem>
        <div class="form-grid-2">
          <CsFormItem label="价格（元）">
            <CsInputNumber v-model="form.price_yuan" :min="0" :step="1" :precision="2" style="width: 100%" />
          </CsFormItem>
          <CsFormItem label="有效期（天）">
            <CsInputNumber v-model="form.duration_days" :min="1" style="width: 100%" />
          </CsFormItem>
          <CsFormItem label="流量配额（GB）">
            <CsInputNumber v-model="form.traffic_gb" :min="1" style="width: 100%" />
          </CsFormItem>
          <CsFormItem label="热门推荐">
            <div class="control-cell">
              <CsToggle v-model="form.is_featured" />
              <TipIcon content="商城展示「热门推荐」徽标并高亮（多个标记时仅排最前的生效）" />
            </div>
          </CsFormItem>
        </div>
        <CsFormItem>
          <template #label>
            上架状态
            <TipIcon
              content="商店按身份过滤：非持有者只见「可新购」套餐；持有者额外可见自己「可续费」的当前套餐（用于续费）。停售老套餐但保留续费：关闭「可新购」，保留「可续费」。"
            />
          </template>
          <div class="plan-status-grid">
            <div class="control-cell">
              <CsToggle v-model="form.purchasable" />
              <span style="font-size: 13px">可新购</span>
              <span class="cs-text-secondary" style="font-size: 12px">商店展示并允许非持有者购买</span>
            </div>
            <div class="control-cell">
              <CsToggle v-model="form.renewable" />
              <span style="font-size: 13px">可续费</span>
              <span class="cs-text-secondary" style="font-size: 12px">持有者余额直付顺延</span>
            </div>
          </div>
        </CsFormItem>
        <CsFormItem label="权限组（选填，购买后自动授权组内入站）">
          <CsSelect v-model="form.permission_group_id" style="width: 100%" clearable placeholder="不绑定">
            <CsOption label="不绑定" :value="0" />
            <CsOption v-for="g in groups" :key="g.id" :label="g.name" :value="g.id" />
          </CsSelect>
        </CsFormItem>
        <CsFormItem v-if="editing">
          <div style="display: flex; align-items: center; gap: 6px">
            <CsCheckbox v-model="form.sync_users">同步存量用户</CsCheckbox>
            <TipIcon
              type="warn"
              content="默认关闭：本次修改仅影响新购买 / 续费，存量用户按购买时的快照额度与权限组继续使用，直到下次分配或续费。勾选后立即把新的额度 / 权限组应用到当前所有订阅用户并同步至服务器（超量用户会被即时踢下线）。"
            />
          </div>
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="formOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="saving" @click="save">保存</CsButton>
      </template>
    </CsModal>
  </CsPage>
</template>

<style scoped lang="scss">
.plan-table-wrap {
  width: 100%;
  overflow-x: auto;
}

.plan-table {
  width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  font-size: 13px;

  th {
    padding: 8px 10px;
    text-align: left;
    font-size: 12px;
    font-weight: 700;
    color: var(--color-text-label-g80qnu, #414d5c);
    border-bottom: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
    white-space: nowrap;
  }

  td {
    padding: 10px;
    border-bottom: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
    vertical-align: middle;
  }

  .col-sort {
    width: 1%;
    padding-inline: 2px 4px;
    text-align: center;
    white-space: nowrap;
  }

  .col-price,
  .col-quota,
  .col-status,
  .col-actions {
    width: 1%;
    white-space: nowrap;
  }
}

.plan-table--dragging {
  user-select: none;
  cursor: grabbing;

  .plan-row:not(.plan-row--dragging):hover {
    background: transparent;
  }
}

.plan-row {
  transition: background-color 0.15s ease;

  &:hover {
    background: var(--color-background-dropdown-item-hover-pvfsrg, rgba(0, 7, 22, 0.04));
  }

  &--dragging {
    position: relative;
    z-index: 10;
    background: var(--color-background-container-content-mjfil9, #ffffff);
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.14);
    will-change: transform;
    transition: none;
  }

  &--archived {
    opacity: 0.72;
    background: var(--color-background-cell-shaded-twxsbz, #f8fafc);
  }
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
  color: var(--x-tag-info-color, #006ce0);
  background: var(--x-tag-info-bg, #f0fbff);
  border-color: var(--x-tag-info-border, var(--color-border-status-info-e5c14y, #0972d3));
}

.soft-tag--success {
  color: var(--color-text-status-success-1i2jf8, #00802f);
  background: var(--x-success-soft, #ecfdf5);
  border-color: var(--color-border-status-success-zsy8d6, #037f0c);
}

.soft-tag--warn {
  color: var(--color-text-status-warning-fabq6h, #8d6605);
  background: var(--x-warning-soft, #fffbeb);
  border-color: var(--color-border-status-warning-zj1tu9, #8d6605);
}

.soft-tag--neutral {
  color: var(--color-text-body-secondary-66ygbb, #656871);
  background: var(--x-card-soft, #f8fafc);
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

.placeholder-chips {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-bottom: 6px;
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

.plan-status-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px 16px;
  width: 100%;

  @media (max-width: 640px) {
    grid-template-columns: 1fr;
  }
}

.plan-preview-box {
  margin-top: 8px;
  padding: 12px 14px;
  border: 1px solid var(--x-border);
  border-radius: var(--x-radius-sm);
  background: var(--x-card-soft);
}

.plan-preview-label {
  margin-bottom: 6px;
  font-size: 12px;
  color: var(--x-text-secondary);
}

.plan-preview-body {
  font-size: 13px;
  line-height: 1.65;
  color: var(--x-text);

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
</style>
