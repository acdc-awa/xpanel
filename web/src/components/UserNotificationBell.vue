<script setup lang="ts">
/**
 * 用户端顶栏消息中心铃铛。
 *
 * 聚合三类来源：
 * - system：套餐到期、自动续费余额不足/成功/失败、到期退订、充值/支付到账、管理员调账等；
 * - notice：已发布的系统公告（不含使用指南），点击直接弹窗阅读 Markdown 正文，并与首页公告共享已读状态。
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  CsButton,
  CsIcon,
  CsModal,
  CsPopover,
} from '@acdc-awa/cloudscape-vue'
import {
  USER_NOTIF_REFRESH_EVENT,
  clearReadUserNotifications,
  deleteUserNotification,
  getUserNotices,
  getUserNotifications,
  markAllUserNotificationsRead,
  markUserNotificationRead,
} from '@/api/user'
import type { NoticeItem, UserNotificationItem } from '@/api/types'
import { formatDate } from '@/utils/format'
import { renderMarkdown } from '@/utils/markdown'
import MarkdownContent from '@/components/MarkdownContent.vue'

const POLL_INTERVAL_MS = 60_000

const SEVERITY_RANK: Record<UserNotificationItem['severity'], number> = {
  critical: 0,
  high: 1,
  medium: 2,
  low: 3,
}

type FilterTab = 'all' | 'system' | 'notice'

const router = useRouter()
const open = ref(false)
const activeTab = ref<FilterTab>('all')
const items = ref<UserNotificationItem[]>([])
const loading = ref(false)
const busyKey = ref<string | null>(null)
const markingAll = ref(false)
const clearingRead = ref(false)

// 公告详情弹窗（点击 notice 条目直接弹出正文）
const noticeCache = ref<Map<number, NoticeItem>>(new Map())
const activeNotice = ref<NoticeItem | null>(null)
const noticeModalOpen = ref(false)

const unreadCount = computed(() => items.value.filter((it) => !it.read).length)
const systemUnreadCount = computed(() => items.value.filter((it) => !it.read && it.source !== 'notice').length)
const noticeUnreadCount = computed(() => items.value.filter((it) => !it.read && it.source === 'notice').length)

const filteredItems = computed(() => {
  if (activeTab.value === 'all') return items.value
  if (activeTab.value === 'notice') return items.value.filter((it) => it.source === 'notice')
  return items.value.filter((it) => it.source !== 'notice')
})

const filteredReadCount = computed(() => filteredItems.value.filter((it) => it.read).length)

const topSeverity = computed<UserNotificationItem['severity'] | null>(() => {
  let best: UserNotificationItem['severity'] | null = null
  for (const item of items.value) {
    if (item.read) continue
    if (!best || SEVERITY_RANK[item.severity] < SEVERITY_RANK[best]) best = item.severity
  }
  return best
})

const bellLabel = computed(() => {
  if (unreadCount.value > 0) return `${unreadCount.value} 条未读消息`
  return '消息中心'
})

/** 仅在高优先级（紧急/重要）或置顶公告时给出轻量文本标签，普通条目不堆砌 Badge。 */
function itemEmphasisTag(item: UserNotificationItem): { text: string; tone: 'critical' | 'high' | 'pinned' } | null {
  if (item.source === 'notice') {
    return item.severity === 'medium' ? { text: '置顶', tone: 'pinned' } : null
  }
  if (item.severity === 'critical') return { text: '紧急', tone: 'critical' }
  if (item.severity === 'high') return { text: '重要', tone: 'high' }
  return null
}

function sortItems(list: UserNotificationItem[]): UserNotificationItem[] {
  return [...list].sort((a, b) => {
    if (a.read !== b.read) return a.read ? 1 : -1
    const ra = SEVERITY_RANK[a.severity]
    const rb = SEVERITY_RANK[b.severity]
    if (ra !== rb) return ra - rb
    const ta = a.created_at ?? ''
    const tb = b.created_at ?? ''
    if (ta !== tb) return tb.localeCompare(ta)
    return a.key.localeCompare(b.key)
  })
}

let timer: number | undefined

async function load() {
  if (loading.value) return
  loading.value = true
  try {
    const { data } = await getUserNotifications()
    if (data.code === 0) items.value = data.data?.items ?? []
  } catch {
    // 轮询失败静默保留上一次结果
  } finally {
    loading.value = false
  }
}

async function markRead(item: UserNotificationItem) {
  if (item.read || busyKey.value) return
  busyKey.value = item.key
  const previous = items.value
  items.value = sortItems(items.value.map((it) => (it.key === item.key ? { ...it, read: true } : it)))
  try {
    await markUserNotificationRead(item.key)
  } catch {
    items.value = previous
  } finally {
    busyKey.value = null
  }
}

async function deleteItem(item: UserNotificationItem) {
  if (!item.read || busyKey.value) return
  busyKey.value = item.key
  const previous = items.value
  items.value = items.value.filter((it) => it.key !== item.key)
  try {
    await deleteUserNotification(item.key)
  } catch {
    items.value = previous
  } finally {
    busyKey.value = null
  }
}

async function markAllRead() {
  if (unreadCount.value === 0 || markingAll.value) return
  markingAll.value = true
  const previous = items.value
  items.value = sortItems(items.value.map((it) => ({ ...it, read: true })))
  try {
    await markAllUserNotificationsRead()
  } catch {
    items.value = previous
  } finally {
    markingAll.value = false
  }
}

async function clearRead() {
  if (filteredReadCount.value === 0 || clearingRead.value) return
  clearingRead.value = true
  const scope = activeTab.value
  const previous = items.value
  items.value = items.value.filter((it) => {
    if (!it.read) return true
    if (scope === 'notice') return it.source !== 'notice'
    if (scope === 'system') return it.source === 'notice'
    return false
  })
  try {
    await clearReadUserNotifications(scope)
  } catch {
    items.value = previous
  } finally {
    clearingRead.value = false
  }
}

async function openNoticeDetail(item: UserNotificationItem) {
  if (!item.notice_id) return
  let target = noticeCache.value.get(item.notice_id)
  if (!target) {
    try {
      const { data } = await getUserNotices()
      if (data.code === 0 && Array.isArray(data.data)) {
        const next = new Map<number, NoticeItem>()
        for (const n of data.data) next.set(n.id, n)
        noticeCache.value = next
        target = next.get(item.notice_id)
      }
    } catch {
      // 忽略拉取异常，退化展示摘要
    }
  }
  activeNotice.value = target ?? {
    id: item.notice_id,
    title: item.title,
    content: item.detail,
    category: 'notice',
    is_pinned: item.severity === 'medium',
    is_popup: false,
    status: 1,
    sort_order: 0,
    created_at: item.created_at ?? '',
    updated_at: item.created_at ?? '',
  }
  noticeModalOpen.value = true
}

async function handleItemClick(item: UserNotificationItem) {
  if (!item.read) void markRead(item)
  open.value = false
  if (item.source === 'notice' && item.notice_id) {
    await openNoticeDetail(item)
    return
  }
  if (item.action_path) {
    void router.push(item.action_path)
  }
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') void load()
}

function onExternalRefresh() {
  void load()
}

onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void load()
  }, POLL_INTERVAL_MS)
  document.addEventListener('visibilitychange', onVisibilityChange)
  window.addEventListener(USER_NOTIF_REFRESH_EVENT, onExternalRefresh)
})

onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  window.removeEventListener(USER_NOTIF_REFRESH_EVENT, onExternalRefresh)
})
</script>

<template>
  <CsPopover
    v-model:visible="open"
    placement="bottom-end"
    width="min(390px, calc(100vw - 16px))"
  >
    <template #reference>
      <button
        type="button"
        class="notif-bell"
        :class="{ 'is-active': open }"
        :aria-label="bellLabel"
        :aria-expanded="open"
        :title="bellLabel"
      >
        <CsIcon name="notification" size="normal" />
        <span v-if="topSeverity" class="notif-dot" :class="`is-${topSeverity}`" aria-hidden="true" />
      </button>
    </template>

    <div class="notif-panel">
      <div class="notif-head">
        <strong>消息中心</strong>
        <div class="notif-head-actions">
          <button
            v-if="unreadCount > 0"
            type="button"
            class="notif-head-btn"
            :disabled="markingAll"
            @click="markAllRead"
          >
            全部已读
          </button>
          <button
            v-if="filteredReadCount > 0"
            type="button"
            class="notif-head-btn is-muted"
            :disabled="clearingRead"
            @click="clearRead"
          >
            清空已读
          </button>
        </div>
      </div>

      <div class="notif-tabs" role="tablist" aria-label="消息分类">
        <button
          type="button"
          role="tab"
          class="notif-tab"
          :class="{ 'is-active': activeTab === 'all' }"
          :aria-selected="activeTab === 'all'"
          @click="activeTab = 'all'"
        >
          全部
        </button>
        <button
          type="button"
          role="tab"
          class="notif-tab"
          :class="{ 'is-active': activeTab === 'system' }"
          :aria-selected="activeTab === 'system'"
          @click="activeTab = 'system'"
        >
          系统消息
          <span v-if="systemUnreadCount > 0" class="notif-tab-count">{{ systemUnreadCount }}</span>
        </button>
        <button
          type="button"
          role="tab"
          class="notif-tab"
          :class="{ 'is-active': activeTab === 'notice' }"
          :aria-selected="activeTab === 'notice'"
          @click="activeTab = 'notice'"
        >
          公告
          <span v-if="noticeUnreadCount > 0" class="notif-tab-count">{{ noticeUnreadCount }}</span>
        </button>
      </div>

      <p v-if="filteredItems.length === 0" class="notif-empty">暂无消息</p>

      <ul v-else class="notif-list">
        <li
          v-for="item in filteredItems"
          :key="item.key"
          class="notif-item"
          :class="{ 'is-read': item.read }"
        >
          <button type="button" class="notif-main" @click="handleItemClick(item)">
            <span class="notif-line">
              <span v-if="!item.read" class="notif-unread-dot" aria-hidden="true" />
              <span
                v-if="itemEmphasisTag(item)"
                class="notif-tag"
                :class="`is-${itemEmphasisTag(item)!.tone}`"
              >{{ itemEmphasisTag(item)!.text }}</span>
              <span class="notif-title" :title="item.title">{{ item.title }}</span>
            </span>
            <span v-if="item.detail" class="notif-detail" :title="item.detail">{{ item.detail }}</span>
            <span class="notif-meta">
              <span v-if="item.action_label" class="notif-action">{{ item.action_label }} →</span>
              <span v-if="item.created_at" class="notif-time">{{ formatDate(item.created_at) }}</span>
            </span>
          </button>
          <button
            v-if="item.read"
            type="button"
            class="notif-row-btn is-delete"
            :disabled="busyKey === item.key"
            title="删除"
            aria-label="删除"
            @click.stop="deleteItem(item)"
          >
            <CsIcon name="close" size="small" />
          </button>
        </li>
      </ul>
    </div>
  </CsPopover>

  <CsModal
    v-model:visible="noticeModalOpen"
    :header="activeNotice?.title || '系统公告'"
    size="medium"
  >
    <div v-if="activeNotice" class="notice-modal-body">
      <div v-if="activeNotice.updated_at" class="notice-modal-meta">
        更新于 {{ formatDate(activeNotice.updated_at) }}
      </div>
      <MarkdownContent :html="renderMarkdown(activeNotice.content || '')" />
    </div>
    <template #footer>
      <div class="notice-modal-footer">
        <CsButton variant="primary" @click="noticeModalOpen = false">我知道了</CsButton>
      </div>
    </template>
  </CsModal>
</template>

<style scoped lang="scss">
.notif-bell {
  position: relative;
  inline-size: 32px;
  block-size: 32px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  border-radius: var(--border-radius-input-k1q34z, 8px);
  background: transparent;
  color: var(--color-text-interactive-default-pauydh, #424650);
  cursor: pointer;
  padding: 0;
  transition: background 0.15s ease, color 0.15s ease;

  &:hover,
  &.is-active {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    color: var(--color-text-interactive-hover-zj1911, #0f141a);
  }

  &:focus-visible {
    outline: 2px solid var(--color-border-item-focused-sewkzn, #006ce0);
    outline-offset: 2px;
  }
}

.notif-dot {
  position: absolute;
  inset-block-start: 5px;
  inset-inline-end: 5px;
  inline-size: 8px;
  block-size: 8px;
  box-sizing: border-box;
  border-radius: 50%;
  border: 1.5px solid var(--color-background-container-content-mjfil9, #ffffff);

  &.is-critical {
    background: var(--color-text-status-error-ri38gt, #db0000);
  }

  &.is-high {
    background: var(--color-text-status-warning-fabq6h, #eb6f0f);
  }

  &.is-medium {
    background: var(--color-text-status-info-su6k9n, #006ce0);
  }

  &.is-low {
    background: var(--color-text-status-info-su6k9n, #006ce0);
  }
}

.notif-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.notif-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-block-end: 8px;
  border-block-end: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);

  strong {
    font-size: 14px;
    font-weight: 700;
  }
}

.notif-head-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.notif-head-btn {
  border: 0;
  background: transparent;
  padding: 2px 4px;
  border-radius: 4px;
  font-size: 12px;
  color: var(--color-text-link-default-qabnuk, #006ce0);
  cursor: pointer;

  &.is-muted {
    color: var(--color-text-body-secondary-66ygbb, #5f6b7a);

    &:hover {
      color: var(--color-text-body-default-b2us04, #0f141a);
    }
  }

  &:hover {
    text-decoration: underline;
  }

  &:disabled {
    opacity: 0.5;
    cursor: default;
  }
}

.notif-tabs {
  display: flex;
  align-items: center;
  gap: 6px;
}

.notif-tab {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: 1px solid var(--color-border-divider-default-diwd4w, #e9ebed);
  border-radius: 14px;
  background: transparent;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  font-size: 12px;
  line-height: 18px;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;

  &:hover {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    color: var(--color-text-body-default-b2us04, #0f141a);
  }

  &.is-active {
    background: var(--color-background-item-selected-dotkup, #f0fbff);
    border-color: var(--color-border-item-selected-7104rh, #006ce0);
    color: var(--color-text-link-default-qabnuk, #006ce0);
    font-weight: 600;
  }
}

.notif-tab-count {
  font-size: 11px;
  font-weight: 600;
  opacity: 0.85;
}

.notif-empty {
  margin: 8px 0;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  font-size: 13px;
  text-align: center;
}

.notif-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-block-size: min(60vh, 420px);
  overflow-y: auto;
  margin: 0;
  padding: 0;
  list-style: none;
}

.notif-item {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  border-radius: 8px;
  transition: opacity 0.15s ease;

  &.is-read {
    opacity: 0.6;
  }

  &:hover {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    opacity: 1;
  }
}

.notif-main {
  flex: 1 1 auto;
  min-inline-size: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 8px;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  border-radius: 8px;

  &:focus-visible {
    outline: 2px solid var(--color-border-item-focused-sewkzn, #006ce0);
    outline-offset: -2px;
  }
}

.notif-line {
  display: flex;
  align-items: center;
  gap: 6px;
  min-inline-size: 0;
}

.notif-unread-dot {
  flex: none;
  inline-size: 6px;
  block-size: 6px;
  border-radius: 50%;
  background: var(--color-text-status-info-su6k9n, #006ce0);
}

.notif-tag {
  flex: none;
  font-size: 12px;
  font-weight: 600;
  line-height: 16px;
  white-space: nowrap;

  &.is-critical {
    color: var(--color-text-status-error-ri38gt, #db0000);
  }

  &.is-high {
    color: var(--color-text-status-warning-fabq6h, #eb6f0f);
  }

  &.is-pinned {
    color: var(--color-text-status-info-su6k9n, #006ce0);
  }
}

.notif-title {
  font-size: 13px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.notif-detail {
  font-size: 12px;
  line-height: 18px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.notif-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.notif-action {
  font-size: 12px;
  color: var(--color-text-link-default-qabnuk, #006ce0);
}

.notif-time {
  font-size: 11px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
}

.notif-row-btn {
  flex: none;
  inline-size: 30px;
  block-size: 30px;
  margin-block-start: 4px;
  margin-inline-end: 2px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  cursor: pointer;
  transition: opacity 0.15s ease, background 0.15s ease, color 0.15s ease;

  &.is-delete {
    opacity: 0;
    pointer-events: none;
  }

  &:hover {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    color: var(--color-text-body-default-b2us04, #0f141a);
  }

  &:disabled {
    opacity: 0.5;
    cursor: default;
  }
}

.notif-item:hover .notif-row-btn.is-delete,
.notif-item:focus-within .notif-row-btn.is-delete {
  opacity: 1;
  pointer-events: auto;
}

@media (hover: none) {
  .notif-row-btn.is-delete {
    opacity: 0.7;
    pointer-events: auto;
  }
}

.notice-modal-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.notice-modal-meta {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
}

.notice-modal-footer {
  display: flex;
  justify-content: flex-end;
}
</style>
