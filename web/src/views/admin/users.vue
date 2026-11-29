<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import { toast, messageBox } from '@acdc-awa/cloudscape-vue'
import {
  CsBadge,
  CsButton,
  CsCheckbox,
  CsContainer,
  CsInput,
  CsPage,
  CsPaginationBar,
  CsProgressRing,
  CsSelect,
  CsTable,
  CsToolbar,
} from '@acdc-awa/cloudscape-vue'
import type { TableColumn } from '@acdc-awa/cloudscape-vue'
import {
  getUsers,
  toggleUser,
  getPlans,
  getPermissionGroups,
  type PermissionGroup,
  type Plan,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import type { AdminUser } from '@/api/types'
import { formatBytes, formatMoney } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'
import { useAuthStore } from '@/stores/auth'
import UserDrawer from './users/UserDrawer.vue'

const list = ref<AdminUser[]>([])
const total = ref(0)
const loading = ref(false)
const page = ref(1)
const size = ref(10)
const keyword = ref('')
const statusFilter = ref<'' | '0' | '1'>('')
const planFilter = ref<'' | number>('')
const groupFilter = ref<'' | number>('')
const roleFilter = ref<'' | 'user' | 'admin'>('')

const isMobile = useMediaQuery(MQ.tablet)
onUnmounted(() => {
  window.clearTimeout(searchTimer)
})

const plans = ref<Plan[]>([])
const permissionGroups = ref<PermissionGroup[]>([])

async function loadAuxData() {
  try {
    const [pRes, gRes] = await Promise.all([getPlans(), getPermissionGroups()])
    if (pRes.data.code === 0) plans.value = pRes.data.data.items
    if (gRes.data.code === 0) permissionGroups.value = gRes.data.data.items
  } catch {
    /* 忽略 */
  }
}

function planName(id: number) {
  return plans.value.find((p) => p.id === id)?.name ?? (id ? `#${id}` : '无套餐')
}

const statusFilterOptions = [
  { label: '全部状态', value: '' },
  { label: '正常', value: '1' },
  { label: '已封禁', value: '0' },
]

const planFilterOptions = computed(() => [
  { label: '全部套餐', value: '' },
  { label: '无套餐', value: 0 },
  ...plans.value.map((p) => ({ label: p.name, value: p.id })),
])

const groupFilterOptions = computed(() => [
  { label: '全部权限组', value: '' },
  { label: '未分配权限组', value: 0 },
  ...permissionGroups.value.map((g) => ({ label: g.name, value: g.id })),
])

const roleFilterOptions = [
  { label: '全部角色', value: '' },
  { label: '普通用户', value: 'user' },
  { label: '管理员', value: 'admin' },
]

const hasActiveFilters = computed(
  () =>
    keyword.value.trim() !== '' ||
    statusFilter.value !== '' ||
    planFilter.value !== '' ||
    groupFilter.value !== '' ||
    roleFilter.value !== '',
)

function groupName(id?: number) {
  if (!id) return '无'
  return permissionGroups.value.find((g) => g.id === id)?.name ?? `组#${id}`
}

function userGroupDisplay(u: any) {
  if (u.permission_group_id && u.permission_group_id > 0) {
    return { name: `${groupName(u.permission_group_id)}（自定义）`, type: 'primary', custom: true }
  }
  // 套餐继承读用户行快照推导的 effective_group_id（后端已下发），不读实时套餐——
  // 「改套餐权限组未勾同步」时存量用户实际生效组不变，显示不得漂移
  if (u.effective_group_id && u.effective_group_id > 0) {
    return { name: `${groupName(u.effective_group_id)}（套餐继承）`, type: 'success', custom: false }
  }
  return { name: '无', type: 'info', custom: false }
}

// 「未分配权限组」是告警态而不是健康态：绿色只留给「已继承套餐权限组」
function userGroupBadgeColor(u: any): 'blue' | 'green' | 'grey' {
  const d = userGroupDisplay(u)
  if (d.custom) return 'blue'
  return d.type === 'success' ? 'green' : 'grey'
}

let searchTimer: number | undefined
function onSearchInput() {
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(onSearch, 300)
}

function onSearch() {
  page.value = 1
  load()
}

function onFilterChange() {
  page.value = 1
  load()
}

function resetFilters() {
  window.clearTimeout(searchTimer)
  keyword.value = ''
  statusFilter.value = ''
  planFilter.value = ''
  groupFilter.value = ''
  roleFilter.value = ''
  page.value = 1
  load()
}

async function load() {
  loading.value = true
  try {
    const { data } = await getUsers(page.value, size.value, keyword.value.trim(), {
      status: statusFilter.value,
      plan_id: planFilter.value,
      group_id: groupFilter.value,
      role: roleFilter.value,
    })
    if (data.code === 0) {
      list.value = data.data.items
      total.value = data.data.total
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载用户失败'))
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await Promise.all([load(), loadAuxData()])
})

function usagePercent(u: any) {
  if (!u.total_bytes) return 0
  return Math.min(100, Math.round((u.used_bytes / u.total_bytes) * 100))
}

// 时间展示统一走展示时区：后端存 UTC，直接截断字符串会把 UTC 墙钟当本地时间显示
function fmtTime(t: string | null) {
  return formatDateTime(t, '—')
}

// ---- 抽屉：新建 / 编辑用户 ----
const drawerVisible = ref(false)
const drawerMode = ref<'create' | 'edit'>('edit')
const drawerUserId = ref<number | null>(null)

function openDetail(row: AdminUser) {
  drawerMode.value = 'edit'
  drawerUserId.value = row.id
  drawerVisible.value = true
}

function openCreate() {
  drawerMode.value = 'create'
  drawerUserId.value = null
  drawerVisible.value = true
}

// ---- 自我守卫（2026-09-04）：管理员不能封禁自己，前端直接禁用封禁触点 ----
const authStore = useAuthStore()
const currentUserId = computed(() => authStore.user?.id ?? 0)
function isSelf(row: { id: number }) {
  return row.id === currentUserId.value
}

// ---- 批量操作与 CSV 导出（显式进入多选模式） ----
const selectMode = ref(false)
const selected = ref<AdminUser[]>([])
const batchBusy = ref(false)

function enterSelectMode() {
  selectMode.value = true
}

function exitSelectMode() {
  selectMode.value = false
  selected.value = []
}

function csvCell(v: any) {
  const s = String(v ?? '')
  return `"${s.split('"').join('""')}"`
}

function exportCSV() {
  const rows = selectMode.value ? selected.value : list.value
  if (!rows.length) {
    toast.warning('没有可导出的用户')
    return
  }
  const header = ['ID', '邮箱', 'UUID', '角色', '状态', '套餐', '权限组', '余额(分)', '已用流量', '总流量', '到期时间', '注册时间', '备注']
  const lines = rows.map((u: any) =>
    [
      u.id,
      u.email,
      u.uuid,
      u.role,
      u.status === 1 ? '正常' : '禁用',
      planName(u.plan_id),
      userGroupDisplay(u).name,
      u.balance_cents || 0,
      u.used_bytes || 0,
      u.total_bytes || 0,
      formatDateTime(u.expire_at, ''),
      formatDateTime(u.created_at, ''),
      u.remark || '',
    ].map(csvCell).join(','),
  )
  const csv = '\ufeff' + [header.map(csvCell).join(','), ...lines].join('\n')
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `users-${new Date().toISOString().slice(0, 10)}.csv`
  a.click()
  URL.revokeObjectURL(url)
  toast.success(`已导出 ${rows.length} 位用户`)
}

async function batchToggle(targetStatus: 0 | 1) {
  let rows = selected.value.filter((u) => u.status !== targetStatus)
  // 自我守卫：批量封禁自动剔除当前登录账号（后端同样拒绝，前端提前跳过并提示）
  const skippedSelf = targetStatus === 0 ? rows.filter((u) => isSelf(u)).length : 0
  rows = rows.filter((u) => !isSelf(u))
  if (!rows.length) {
    toast.warning(skippedSelf > 0 ? '所选用户中仅剩当前登录账号，不能封禁自己' : targetStatus === 1 ? '所选用户均已启用' : '所选用户均已禁用')
    return
  }
  try {
    await messageBox.confirm(
      targetStatus === 1
        ? `确认启用所选 ${rows.length} 位用户？`
        : `确认封禁所选 ${rows.length} 位用户？封禁后其会话与订阅立即失效。${skippedSelf > 0 ? '（当前登录账号已自动跳过）' : ''}`,
      targetStatus === 1 ? '批量启用' : '批量封禁',
      { type: 'warning' },
    )
  } catch {
    return
  }
  batchBusy.value = true
  try {
    let ok = 0
    for (const u of rows) {
      const { data } = await toggleUser(u.id)
      if (data.code === 0) ok++
    }
    toast.success(`已完成 ${ok}/${rows.length}`)
    if (ok > 0) {
      selected.value = []
      selectMode.value = false
      load()
    }
  } catch (e) {
    toast.error(errMsg(e, '批量操作失败'))
  } finally {
    batchBusy.value = false
  }
}

// 表格多选辅助
function isRowSelected(row: AdminUser): boolean {
  return selected.value.some((u) => u.id === row.id)
}

function toggleSelectRow(row: AdminUser, checked: boolean) {
  if (checked) {
    if (!isRowSelected(row)) {
      selected.value = [...selected.value, row]
    }
  } else {
    selected.value = selected.value.filter((u) => u.id !== row.id)
  }
}

const isAllSelected = computed(() => {
  if (!list.value.length) return false
  return list.value.every((u) => isRowSelected(u))
})

const isIndeterminate = computed(() => {
  const count = list.value.filter((u) => isRowSelected(u)).length
  return count > 0 && count < list.value.length
})

function toggleSelectAll(checked: boolean) {
  if (checked) {
    const map = new Map<number, AdminUser>()
    for (const u of selected.value) map.set(u.id, u)
    for (const u of list.value) map.set(u.id, u)
    selected.value = Array.from(map.values())
  } else {
    const set = new Set(list.value.map((u) => u.id))
    selected.value = selected.value.filter((u) => !set.has(u.id))
  }
}

const tableColumns = computed<TableColumn[]>(() => {
  const cols: TableColumn[] = [
    { id: 'id', header: '编号' },
    { id: 'user', header: '用户' },
    { id: 'status', header: '状态' },
    { id: 'plan', header: '套餐' },
    { id: 'group', header: '权限组' },
    { id: 'traffic', header: '流量' },
    { id: 'expire_at', header: '到期时间' },
    { id: 'balance', header: '余额' },
    { id: 'actions', header: '操作', width: '1%' },
  ]
  if (selectMode.value) {
    cols.unshift({ id: 'select', width: 42, align: 'center' })
  }
  return cols
})
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsInput
        v-model="keyword"
        placeholder="搜索邮箱 / UUID / 备注"
        clearable
        prefix-icon="search"
        class="filter-search"
        @keyup.enter="onSearch"
        @clear="onSearch"
        @input="onSearchInput"
      />
      <CsSelect
        v-model="statusFilter"
        :options="statusFilterOptions"
        placeholder="全部状态"
        aria-label="按状态筛选"
        class="filter-select filter-select--sm"
        @change="onFilterChange"
      />
      <CsSelect
        v-model="planFilter"
        :options="planFilterOptions"
        placeholder="全部套餐"
        aria-label="按套餐筛选"
        class="filter-select filter-select--md"
        @change="onFilterChange"
      />
      <CsSelect
        v-model="groupFilter"
        :options="groupFilterOptions"
        placeholder="全部权限组"
        aria-label="按权限组筛选"
        class="filter-select filter-select--md"
        @change="onFilterChange"
      />
      <CsSelect
        v-model="roleFilter"
        :options="roleFilterOptions"
        placeholder="全部角色"
        aria-label="按角色筛选"
        class="filter-select filter-select--sm"
        @change="onFilterChange"
      />
      <CsButton v-if="hasActiveFilters" @click="resetFilters">重置</CsButton>
      <CsButton icon-name="refresh" @click="load">刷新</CsButton>
      <template #actions>
        <template v-if="!selectMode">
          <CsButton icon-name="check" @click="enterSelectMode">批量操作</CsButton>
          <CsButton icon-name="download" @click="exportCSV">导出 CSV</CsButton>
          <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新增用户</CsButton>
        </template>
        <template v-else>
          <span class="select-count">已选 {{ selected.length }} 项</span>
          <CsButton :loading="batchBusy" :disabled="selected.length === 0" @click="batchToggle(0)">批量封禁</CsButton>
          <CsButton :loading="batchBusy" :disabled="selected.length === 0" @click="batchToggle(1)">批量启用</CsButton>
          <CsButton icon-name="download" :disabled="selected.length === 0" @click="exportCSV">导出所选</CsButton>
          <CsButton @click="exitSelectMode">退出多选</CsButton>
        </template>
      </template>
    </CsToolbar>

    <CsContainer header="用户列表">
      <CsTable
        :wrap-lines="false"
        :items="list"
        :columns="tableColumns"
        :loading="loading"
        loading-text="加载中…"
        track-by="id"
        :empty-text="hasActiveFilters ? '没有符合筛选条件的用户' : '暂无用户'"
      >
        <template #header-select>
          <CsCheckbox
            :model-value="isAllSelected"
            :indeterminate="isIndeterminate"
            aria-label="全选当前页"
            @change="(v: boolean) => toggleSelectAll(!!v)"
          />
        </template>

        <template #cell-select="{ row }">
          <CsCheckbox
            :model-value="isRowSelected(row)"
            :aria-label="`选择 ${row.email}`"
            @change="(val: boolean) => toggleSelectRow(row, !!val)"
          />
        </template>

        <template #cell-id="{ row }">
          <span class="user-id">#{{ row.id }}</span>
        </template>

        <template #cell-user="{ row }">
          <div class="user-cell">
            <div class="user-cell-main">
              <button
                type="button"
                class="user-email-btn"
                :class="{ 'is-muted': row.status !== 1 }"
                title="点击查看与编辑详情"
                @click="openDetail(row)"
              >
                {{ row.email }}
              </button>
              <CsBadge v-if="row.role === 'admin'" class="nowrap-badge" color="severity-medium">管理员</CsBadge>
            </div>
            <div v-if="row.remark" class="user-remark" :title="row.remark">备注：{{ row.remark }}</div>
          </div>
        </template>

        <template #cell-status="{ row }">
          <CsBadge class="nowrap-badge" :color="row.status === 1 ? 'green' : 'red'">
            {{ row.status === 1 ? '正常' : '已封禁' }}
          </CsBadge>
        </template>

        <template #cell-plan="{ row }">
          <span :class="{ 'cell-muted': !row.plan_id || row.status !== 1 }">
            {{ planName(row.plan_id) }}
          </span>
        </template>

        <template #cell-group="{ row }">
          <CsBadge class="nowrap-badge" :color="userGroupBadgeColor(row)">
            {{ userGroupDisplay(row).name }}
          </CsBadge>
        </template>

        <template #cell-traffic="{ row }">
          <div
            class="traffic-cell"
            :title="row.total_bytes ? `已用 ${usagePercent(row)}%` : '不限流量'"
          >
            <CsProgressRing
              v-if="row.total_bytes"
              :value="row.used_bytes > 0 ? usagePercent(row) : 0"
              :status="usagePercent(row) > 90 ? 'error' : 'normal'"
            />
            <span class="traffic-text cell-mono" :class="{ 'cell-muted': row.status !== 1 }">
              <strong>{{ formatBytes(row.used_bytes) }}</strong> / {{ row.total_bytes ? formatBytes(row.total_bytes) : '不限' }}
            </span>
          </div>
        </template>

        <template #cell-expire_at="{ row }">
          <span v-if="row.expire_at" class="cell-mono" :class="{ 'cell-muted': row.status !== 1 }">
            {{ fmtTime(row.expire_at) }}
          </span>
          <span v-else class="cell-muted">长期有效</span>
        </template>

        <template #cell-balance="{ row }">
          <span class="cell-mono balance-cell" :class="{ 'cell-muted': row.status !== 1 }">
            {{ formatMoney((row as any).balance_cents || 0) }}
          </span>
        </template>

        <template #cell-actions="{ row }">
          <CsButton :wrap-text="false" @click="openDetail(row)">编辑</CsButton>
        </template>
      </CsTable>

      <template #footer>
        <CsPaginationBar
          v-if="total > 0"
          v-model:current-page="page"
          v-model:page-size="size"
          :total="total"
          :page-sizes="[10, 20, 50, 100]"
          :show-total="!isMobile"
          :show-page-sizes="!isMobile"
          @current-change="load"
          @size-change="() => { page = 1; load() }"
        />
      </template>
    </CsContainer>

    <!-- 新建 / 编辑用户抽屉 -->
    <UserDrawer
      v-model:visible="drawerVisible"
      :mode="drawerMode"
      :user-id="drawerUserId"
      :plans="plans"
      :permission-groups="permissionGroups"
      @saved="load"
      @deleted="load"
      @updated="load"
    />
  </CsPage>
</template>

<style scoped lang="scss">
/* ================= 用户表格与工具栏 ================= */
.filter-search {
  width: 220px;
}

.filter-select--sm {
  width: 115px;
}

.filter-select--md {
  width: 145px;
}

.select-count {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  margin-inline-end: 4px;
}

.user-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.user-cell-main {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.user-email-btn {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  font-family: inherit;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
  text-align: start;
  cursor: pointer;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
    text-decoration: underline;
  }

  &.is-muted {
    color: var(--color-text-status-inactive-fqjc97, #656871);
  }
}

.user-id {
  flex: none;
  font-family: var(--font-family-monospace, ui-monospace, Menlo, Consolas, monospace);
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.user-remark {
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  max-width: 280px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.traffic-cell {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  vertical-align: middle;
}





.traffic-text {
  font-variant-numeric: tabular-nums;
}

.balance-cell {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

@media (max-width: $bp-tablet-max) {
  .cs-toolbar {
    flex-direction: column;
    align-items: stretch;
    gap: var(--space-xs-m9b7jf, 8px);
  }

  :deep(.cs-toolbar-main) {
    inline-size: 100%;

    .filter-search {
      inline-size: 100% !important;
    }

    .filter-select {
      flex: 1 1 calc(50% - 4px);
      min-inline-size: 120px;
      inline-size: auto;
    }
  }

  :deep(.cs-toolbar-actions) {
    display: flex;
    flex-wrap: wrap;
    inline-size: 100%;
    gap: 6px;
  }
}
</style>