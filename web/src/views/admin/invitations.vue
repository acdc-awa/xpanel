<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsButton,
  CsContainer,
  CsDatePicker,
  CsForm,
  CsFormItem,
  CsHeader,
  CsInputNumber,
  CsModal,
  CsOption,
  CsPage,
  CsPaginationBar,
  CsSelect,
  CsTable,
  CsToolbar,
  toast,
  messageBox,
} from '@acdc-awa/cloudscape-vue'
import type { TableColumn } from '@acdc-awa/cloudscape-vue'
import { createInvitations, getInvitations, revokeInvitation, type Invitation } from '@/api/admin'
import { errMsg } from '@/api/http'
import { formatDateTimeMinute } from '@/utils/timezone'

const isMobile = useMediaQuery(MQ.tablet)
const list = ref<Invitation[]>([])
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    const { data } = await getInvitations()
    if (data.code === 0) list.value = data.data.items
    else toast.error(data.message)
  } catch (e) {
    toast.error(errMsg(e, '加载邀请码失败'))
  } finally {
    loading.value = false
  }
}
onMounted(load)

// ---- 状态筛选（含隐性「已过期」：status=0 且已过有效期，过期不落库注册时才拒）----
type InvStatusFilter = '' | 'unused' | 'used' | 'disabled' | 'expired'
const statusFilter = ref<InvStatusFilter>('')
const hasFilters = computed(() => Boolean(statusFilter.value))

function resetFilters() {
  statusFilter.value = ''
}

function isExpired(row: Invitation): boolean {
  return row.status === 0 && !!row.expires_at && new Date(row.expires_at).getTime() < Date.now()
}

const filtered = computed(() => {
  switch (statusFilter.value) {
    case 'unused':
      return list.value.filter((r) => r.status === 0 && !isExpired(r))
    case 'used':
      return list.value.filter((r) => r.status === 1)
    case 'disabled':
      return list.value.filter((r) => r.status === 2)
    case 'expired':
      return list.value.filter(isExpired)
    default:
      return list.value
  }
})

const emptyText = computed(() =>
  list.value.length === 0
    ? '暂无邀请码，点击右上角「生成邀请码」'
    : '未找到匹配当前筛选的邀请码',
)

const invColumns: TableColumn[] = [
  { id: 'code', header: '邀请码（点击复制）' },
  { id: 'status', header: '状态' },
  { id: 'created_by', header: '创建人' },
  { id: 'expires_at', header: '有效期' },
  { id: 'created_at', header: '创建时间' },
  { id: 'used_at', header: '使用时间' },
  { id: 'actions', header: '操作', width: '1%' },
]

function statusOf(row: Invitation): { className: string; text: string } {
  if (row.status === 1) return { className: 'inv-status-used', text: '已使用' }
  if (row.status === 2) return { className: 'inv-status-danger', text: '已禁用' }
  if (isExpired(row)) return { className: 'inv-status-danger', text: '已过期' }
  return { className: 'inv-status-unused', text: '未使用' }
}

function isMutedRow(row: Invitation): boolean {
  return row.status !== 0 || isExpired(row)
}

// ---- 本地分页（列表后端 Limit(200) 全量返回）----
const page = ref(1)
const pageSize = ref(10)
const paged = computed(() =>
  filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
)

watch(statusFilter, () => {
  page.value = 1
})

// 条目减少后页码回夹：停在被清空的页时列表空白
watch(
  [() => filtered.value.length, pageSize],
  ([len, size]) => {
    const max = Math.max(1, Math.ceil(len / size))
    if (page.value > max) page.value = max
  },
)

const genOpen = ref(false)
const invForm = reactive({ count: 5, expires: '' })
const creating = ref(false)
const generated = ref<string[]>([])

function openGen() {
  generated.value = []
  invForm.expires = ''
  invForm.count = 5
  genOpen.value = true
}

async function create() {
  creating.value = true
  try {
    const { data } = await createInvitations(invForm.count, invForm.expires)
    if (data.code === 0) {
      generated.value = data.data.codes
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '生成失败'))
  } finally {
    creating.value = false
  }
}

function getRegisterUrl(code: string) {
  return `${location.origin}/register?code=${encodeURIComponent(code)}`
}

async function copyCode(code: string) {
  try {
    await navigator.clipboard.writeText(code)
    toast.success(`邀请码 ${code} 已复制`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

async function copyRegisterLink(code: string) {
  const url = getRegisterUrl(code)
  try {
    await navigator.clipboard.writeText(url)
    toast.success('注册链接已复制到剪贴板')
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

async function copyAll() {
  try {
    await navigator.clipboard.writeText(generated.value.join('\n'))
    toast.success('已复制全部邀请码')
  } catch {
    toast.warning('复制失败，请手动选择')
  }
}

async function copyAllLinks() {
  const links = generated.value.map(c => getRegisterUrl(c))
  try {
    await navigator.clipboard.writeText(links.join('\n'))
    toast.success('已复制全部注册链接')
  } catch {
    toast.warning('复制失败，请手动选择')
  }
}

async function revoke(row: any) {
  try {
    await messageBox.confirm(`确认作废邀请码 ${row.code}？作废后该邀请码将无法用于注册。`, '作废邀请码', {
      type: 'warning',
      confirmButtonText: '作废',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  try {
    const { data } = await revokeInvitation(row.id)
    if (data.code === 0) {
      toast.success('已作废')
      load()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '作废失败'))
  }
}

function fmtTime(t: string | null) {
  return t ? formatDateTimeMinute(t) : '—'
}
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsSelect v-model="statusFilter" placeholder="全部状态" clearable class="inv-status-select">
        <CsOption label="全部状态" value="" />
        <CsOption label="未使用" value="unused" />
        <CsOption label="已使用" value="used" />
        <CsOption label="已过期" value="expired" />
        <CsOption label="已禁用" value="disabled" />
      </CsSelect>
      <CsButton v-if="hasFilters" @click="resetFilters">重置</CsButton>
      <CsButton
        v-if="isMobile"
        class="inv-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="load"
      />
      <CsButton
        v-if="isMobile"
        class="inv-add-inline"
        variant="primary"
        icon-name="add-plus"
        aria-label="生成邀请码"
        @click="openGen"
      />
      <template #actions>
        <template v-if="!isMobile">
          <CsButton icon-name="refresh" @click="load">刷新</CsButton>
          <CsButton variant="primary" icon-name="add-plus" @click="openGen">生成邀请码</CsButton>
        </template>
      </template>
    </CsToolbar>

    <CsContainer>
      <template #header>
        <div class="inv-list-head">
          <span class="inv-list-title"><CsHeader variant="h2">邀请码列表</CsHeader></span>
          <span class="inv-list-count">共 {{ list.length }} 个</span>
        </div>
      </template>
      <CsTable
        :wrap-lines="false"
        :items="paged"
        :columns="invColumns"
        :loading="loading"
        loading-text="加载中…"
        track-by="id"
        :empty-text="emptyText"
      >
        <template #cell-code="{ row }">
          <button
            type="button"
            class="inv-code-btn cell-mono"
            :class="{ 'is-muted': isMutedRow(row) }"
            title="点击复制邀请码"
            @click="copyCode(row.code)"
          >
            {{ row.code }}
          </button>
        </template>
        <template #cell-status="{ row }">
          <span :class="statusOf(row).className">{{ statusOf(row).text }}</span>
        </template>
        <template #cell-created_by="{ row }">
          <span :class="{ 'cell-muted': isMutedRow(row) }">{{ row.created_by || '系统生成' }}</span>
        </template>
        <template #cell-expires_at="{ row }">
          <span v-if="row.expires_at" class="cell-mono" :class="{ 'cell-muted': isMutedRow(row) }">
            {{ fmtTime(row.expires_at) }}
          </span>
          <span v-else class="cell-muted">永不过期</span>
        </template>
        <template #cell-created_at="{ row }">
          <span class="cell-mono" :class="{ 'cell-muted': isMutedRow(row) }">{{ fmtTime(row.created_at) }}</span>
        </template>
        <template #cell-used_at="{ row }">
          <span v-if="row.used_at" class="cell-mono" :class="{ 'cell-muted': isMutedRow(row) }">
            {{ fmtTime(row.used_at) }}
          </span>
          <span v-else class="cell-muted">未使用</span>
        </template>
        <template #cell-actions="{ row }">
          <div v-if="row.status === 0 && !isExpired(row)" class="inv-actions">
            <CsButton variant="normal" :wrap-text="false" @click="copyRegisterLink(row.code)">
              复制链接
            </CsButton>
            <CsButton variant="danger-outline" :wrap-text="false" @click="revoke(row)">
              作废
            </CsButton>
          </div>
          <span v-else class="cell-muted">—</span>
        </template>
      </CsTable>

      <!-- 分页放容器 footer：官方容器 footer 自带分隔线与内边距 -->
      <template v-if="filtered.length > 0" #footer>
        <CsPaginationBar
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="filtered.length"
          :page-sizes="[10, 20, 50, 100]"
          show-total
          show-page-sizes
          @size-change="page = 1"
        />
      </template>
    </CsContainer>

    <CsModal v-model:visible="genOpen" header="生成邀请码" size="small" scrollable :close-on-click-overlay="false">
      <template v-if="!generated.length">
        <CsForm label-position="top">
          <CsFormItem label="生成数量">
            <CsInputNumber v-model="invForm.count" :min="1" :max="100" style="width: 100%" />
          </CsFormItem>
          <CsFormItem label="过期时间">
            <CsDatePicker
              v-model="invForm.expires"
              type="datetime"
              placeholder="留空表示永不过期"
              value-format="YYYY-MM-DDTHH:mm:ssZ"
              style="width: 100%"
            />
          </CsFormItem>
        </CsForm>
      </template>
      <template v-else>
        <p class="cs-text-secondary" style="margin: 0 0 8px">已生成 {{ generated.length }} 个（一次性使用）：</p>
        <div class="inv-codes">
          <div v-for="c in generated" :key="c" class="inv-code-row">
            <code class="inv-code">{{ c }}</code>
            <CsButton variant="link" :wrap-text="false" @click="copyRegisterLink(c)">复制链接</CsButton>
          </div>
        </div>
      </template>
      <template #footer>
        <template v-if="!generated.length">
          <CsButton @click="genOpen = false">取消</CsButton>
          <CsButton variant="primary" :loading="creating" @click="create">生成</CsButton>
        </template>
        <template v-else>
          <CsButton @click="genOpen = false; generated = []">完成</CsButton>
          <CsButton icon-name="copy" @click="copyAll">复制全部邀请码</CsButton>
          <CsButton variant="primary" icon-name="copy" @click="copyAllLinks">复制全部链接</CsButton>
        </template>
      </template>
    </CsModal>
  </CsPage>
</template>

<style scoped lang="scss">

.inv-codes { display: grid; gap: 8px; max-height: 260px; overflow: auto; }
.inv-code-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: var(--color-background-item-selected-dotkup);
  border-radius: 8px;
  padding: 6px 12px;
}
.cell-muted {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.inv-status-unused {
  color: var(--color-text-status-success-1i2jf8, #00802f);
}

.inv-status-used {
  color: var(--color-text-status-inactive-fqjc97, #656871);
}

.inv-status-danger {
  color: var(--color-text-status-error-ri38gt, #d91515);
}

.inv-code-btn {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  font: inherit;
  font-weight: 600;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  cursor: pointer;
  text-align: start;

  &:hover {
    text-decoration: underline;
  }

  &.is-muted {
    color: var(--color-text-status-inactive-fqjc97, #656871);
  }
}

.inv-actions {
  display: inline-flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}

.inv-status-select {
  inline-size: 160px;
  min-inline-size: 0;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .inv-status-select {
    flex: 1 1 120px;
    inline-size: auto;
  }

  .inv-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }

  .inv-add-inline {
    flex: 0 0 auto;
  }
}

.inv-list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  min-inline-size: 0;

  .inv-list-title {
    display: inline-flex;
    flex: 0 0 auto;
    min-inline-size: 0;
  }
}

.inv-list-count {
  margin-inline-start: auto;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.inv-code {
  font-family: var(--x-font-mono);
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04, #0f141a);
  overflow-wrap: anywhere;
}
</style>