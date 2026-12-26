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
  CsInput,
  CsPage,
  CsTable,
  CsToggle,
  CsToolbar,
  CsTooltip,
  type BadgeColor,
  type TableColumn,
  type TableReorderDetail,
} from '@acdc-awa/cloudscape-vue'
import {
  getAdminNotices,
  toggleAdminNotice,
  reorderNotices,
} from '@/api/admin'
import type { NoticeAlertType, NoticeItem } from '@/api/types'
import { errMsg } from '@/api/http'
import { formatDateTimeMinute } from '@/utils/timezone'
import HighlightText from '@/components/base/HighlightText.vue'

const router = useRouter()
const isMobile = useMediaQuery(MQ.tablet)

const list = ref<NoticeItem[]>([])
const alertList = ref<NoticeItem[]>([])
const noticeList = ref<NoticeItem[]>([])
const guideList = ref<NoticeItem[]>([])
const loading = ref(false)
const keyword = ref('')

function alertTypeMeta(t?: NoticeAlertType): { label: string; color: BadgeColor } {
  switch (t) {
    case 'error':
      return { label: '错误', color: 'red' }
    case 'warning':
      return { label: '警告', color: 'severity-medium' }
    default:
      return { label: '信息', color: 'blue' }
  }
}

function plainPreview(md: string): string {
  return md
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[#>*_~\-]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

async function load() {
  loading.value = true
  try {
    const params: { keyword?: string } = {}
    if (keyword.value.trim()) params.keyword = keyword.value.trim()

    const { data } = await getAdminNotices(params)
    if (data.code === 0) {
      list.value = data.data
      alertList.value = data.data.filter((n) => n.category === 'alert')
      noticeList.value = data.data.filter((n) => !n.category || n.category === 'notice')
      guideList.value = data.data.filter((n) => n.category === 'guide')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载公告列表失败'))
  } finally {
    loading.value = false
  }
}

onMounted(load)

function openCreate() {
  void router.push({ name: 'admin.notice-create' })
}

function openEdit(row: NoticeItem) {
  void router.push({ name: 'admin.notice-edit', params: { id: row.id } })
}

async function handleToggle(row: NoticeItem, field: 'status' | 'is_pinned' | 'is_popup') {
  try {
    const { data } = await toggleAdminNotice(row.id, field)
    if (data.code === 0) {
      toast.success('状态已更新')
      // 置顶会改变分组顺序（置顶始终排在最前），必须重新取列表
      if (field === 'is_pinned') {
        load()
        return
      }
      Object.assign(row, data.data)
    } else {
      toast.error(data.message)
      load()
    }
  } catch (e) {
    toast.error(errMsg(e, '切换状态失败'))
    load()
  }
}

// ---- 排序（拖拽）----
// 唯一写入点：拖完一次性提交全量顺序（数组下标即 sort_order）。
// 搜索/筛选时禁用——那时「插到哪」没有确定语义。
const reorderEnabled = computed(() => !keyword.value.trim())

const alertColumns: TableColumn[] = [
  { id: 'title', header: '标题与内容', minWidth: 220 },
  { id: 'status', header: '发布', width: 68, align: 'center' },
  { id: 'updated', header: '更新时间', width: 148 },
  { id: 'actions', header: '操作', width: 120 },
]

const noticeColumns: TableColumn[] = [
  { id: 'title', header: '标题与内容', minWidth: 220 },
  { id: 'status', header: '发布', width: 68, align: 'center' },
  { id: 'pinned', header: '置顶', width: 68, align: 'center' },
  { id: 'popup', header: '弹窗', width: 68, align: 'center' },
  { id: 'updated', header: '更新时间', width: 148 },
  { id: 'actions', header: '操作', width: 120 },
]

const guideColumns: TableColumn[] = [
  { id: 'title', header: '标题与内容', minWidth: 220 },
  { id: 'status', header: '发布', width: 68, align: 'center' },
  { id: 'pinned', header: '置顶', width: 68, align: 'center' },
  { id: 'updated', header: '更新时间', width: 148 },
  { id: 'actions', header: '操作', width: 120 },
]

let noticeReorderSaving = false
async function onSectionReorder(sectionKey: 'alert' | 'notice' | 'guide', detail: TableReorderDetail<NoticeItem>) {
  if (noticeReorderSaving) return
  const target = sectionKey === 'alert' ? alertList : sectionKey === 'notice' ? noticeList : guideList
  const snapshot = [...target.value]
  target.value = detail.items
  noticeReorderSaving = true
  try {
    const ids = [...alertList.value, ...noticeList.value, ...guideList.value].map((n) => n.id)
    const { data } = await reorderNotices(ids)
    if (data.code === 0) {
      // 由后端按 is_pinned DESC, sort_order ASC 自动重排并回写
      await load()
    } else {
      target.value = snapshot
      toast.error(data.message || '保存排序失败，已恢复原顺序')
    }
  } catch (err) {
    target.value = snapshot
    toast.error(errMsg(err, '保存排序失败，已恢复原顺序'))
  } finally {
    noticeReorderSaving = false
  }
}

const sections = computed(() => [
  {
    key: 'alert' as const,
    header: '主页提示',
    emptyText: '暂无主页提示，点击右上角「新建公告」并选择类型「主页提示」',
    items: alertList.value,
    columns: alertColumns,
  },
  {
    key: 'notice' as const,
    header: '系统公告',
    emptyText: '暂无系统公告，点击右上角「新建公告」',
    items: noticeList.value,
    columns: noticeColumns,
  },
  {
    key: 'guide' as const,
    header: '使用指南',
    emptyText: '暂无使用指南，点击右上角「新建公告」并选择类型「使用指南」',
    items: guideList.value,
    columns: guideColumns,
  },
])
</script>

<template>
  <CsPage>
    <CsToolbar>
      <CsInput
        v-model="keyword"
        placeholder="搜索公告标题或内容..."
        clearable
        prefix-icon="search"
        class="notice-search"
        @keyup.enter="load"
        @clear="load"
      />
      <CsButton
        v-if="isMobile"
        class="notice-refresh-inline"
        variant="icon"
        icon-name="refresh"
        :loading="loading"
        aria-label="刷新"
        @click="load"
      />
      <CsButton
        v-if="isMobile"
        class="notice-add-inline"
        variant="primary"
        icon-name="add-plus"
        aria-label="新建公告"
        @click="openCreate"
      />
      <template #actions>
        <template v-if="!isMobile">
          <CsButton icon-name="refresh" :loading="loading" @click="load">刷新</CsButton>
          <CsButton variant="primary" icon-name="add-plus" @click="openCreate">新建公告</CsButton>
        </template>
      </template>
    </CsToolbar>

    <!-- 紧凑列表：分「主页提示」「系统公告」「使用指南」三栏 -->
    <CsContainer
      v-for="section in sections"
      :key="section.key"
      :header="section.header"
    >
      <CsEmpty v-if="!loading && section.items.length === 0" icon-name="announcement" :description="section.emptyText" />

      <CsTable
        v-else
        class="notice-cs-table"
        :items="section.items"
        :columns="section.columns"
        track-by="id"
        fixed-layout
        :draggable-rows="reorderEnabled"
        drag-handle-label="拖拽调整顺序"
        :aria-label="section.header"
        :row-class="(item: NoticeItem) => ({ 'notice-row--off': item.status !== 1 })"
        @reorder="(detail) => onSectionReorder(section.key, detail)"
      >
        <template #cell-title="{ item }">
          <div class="notice-title-cell">
            <CsBadge
              v-if="section.key === 'alert'"
              :color="alertTypeMeta(item.alert_type).color"
            >
              {{ alertTypeMeta(item.alert_type).label }}
            </CsBadge>
            <button type="button" class="notice-name" title="点击编辑" @click="openEdit(item)">
              <HighlightText :text="item.title" :keyword="keyword" />
            </button>
            <span v-if="plainPreview(item.content)" class="notice-snippet">
              <HighlightText :text="plainPreview(item.content)" :keyword="keyword" />
            </span>
          </div>
        </template>

        <template #cell-status="{ item }">
          <CsTooltip
            :content="item.status === 1 ? '已发布（用户可见），点击转为草稿' : '草稿（仅管理员可见），点击发布'"
            placement="top"
          >
            <CsToggle
              :model-value="item.status === 1"
              :aria-label="`切换 ${item.title} 的发布状态`"
              @change="() => handleToggle(item, 'status')"
            />
          </CsTooltip>
        </template>

        <template #cell-pinned="{ item }">
          <CsToggle
            :model-value="item.is_pinned"
            aria-label="切换置顶显示"
            @change="() => handleToggle(item, 'is_pinned')"
          />
        </template>

        <template #cell-popup="{ item }">
          <CsToggle
            :model-value="item.is_popup"
            aria-label="切换登录强制弹窗"
            @change="() => handleToggle(item, 'is_popup')"
          />
        </template>

        <template #cell-updated="{ item }">
          <span class="notice-updated-cell">{{ formatDateTimeMinute(item.updated_at) }}</span>
        </template>

        <template #cell-actions="{ item }">
          <CsButton icon-name="edit" :wrap-text="false" @click="openEdit(item)">编辑</CsButton>
        </template>
      </CsTable>
    </CsContainer>
  </CsPage>
</template>

<style scoped lang="scss">
.notice-cs-table :deep(tr.notice-row--off) {
  opacity: 0.65;
}

.notice-title-cell {
  display: flex;
  align-items: baseline;
  gap: 10px;
  min-width: 0;
}

.notice-name {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  flex-shrink: 0;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font: inherit;
  font-size: 14px;
  line-height: 20px;
  font-weight: 600;
  color: inherit;
  text-align: start;
  cursor: pointer;

  &:hover {
    color: var(--color-text-link-default-qabnuk, #006ce0);
  }
}

.notice-snippet {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
}

.notice-updated-cell {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
}

.notice-search {
  flex: 1 1 200px;
  max-inline-size: 280px;
  min-inline-size: 0;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .notice-search {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .notice-search :deep(input) {
    min-inline-size: 0;
  }

  .notice-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }

  .notice-add-inline {
    flex: 0 0 auto;
  }
}
</style>
