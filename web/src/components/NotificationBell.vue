<script setup lang="ts">
/**
 * 管理端顶栏提醒铃铛。
 *
 * 提醒由当前状态派生（服务器到期、证书到期、Agent/Xray/面板版本落后），不落库；
 * 已读状态落库（含条件指纹），已读条目保留并沉底，条件升级时自动恢复未读。
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { CsIcon, CsPopover } from '@acdc-awa/cloudscape-vue'
import {
  clearReadAdminNotifications,
  deleteAdminNotification,
  getNotifications,
  markAdminNotificationRead,
  markAllAdminNotificationsRead,
} from '@/api/admin'
import type { AdminNotificationItem } from '@/api/types'

// 与服务端版本探测同量级即可：提醒的最短变化粒度是「天」和版本号，不必高频。
const POLL_INTERVAL_MS = 60_000

const SEVERITY_RANK: Record<AdminNotificationItem['severity'], number> = {
  critical: 0,
  high: 1,
  medium: 2,
  low: 3,
}

const router = useRouter()
const open = ref(false)
const items = ref<AdminNotificationItem[]>([])
const loading = ref(false)
const busyKey = ref<string | null>(null)
const markingAll = ref(false)
const clearingRead = ref(false)

const unreadCount = computed(() => items.value.filter((it) => !it.read).length)
const readCount = computed(() => items.value.filter((it) => it.read).length)

const topSeverity = computed<AdminNotificationItem['severity'] | null>(() => {
  let best: AdminNotificationItem['severity'] | null = null
  for (const item of items.value) {
    if (item.read) continue
    if (!best || SEVERITY_RANK[item.severity] < SEVERITY_RANK[best]) best = item.severity
  }
  return best
})

const bellLabel = computed(() => {
  if (unreadCount.value > 0) return `${unreadCount.value} 条未读提醒`
  if (items.value.length > 0) return `暂无未读提醒（共 ${items.value.length} 条已读）`
  return '暂无提醒'
})

/** 仅在严重/重要告警时显示轻量文本前缀，常规提醒直接突出标题。 */
function itemEmphasisTag(item: AdminNotificationItem): { text: string; tone: 'critical' | 'high' } | null {
  if (item.severity === 'critical') return { text: '严重', tone: 'critical' }
  if (item.severity === 'high') return { text: '重要', tone: 'high' }
  return null
}

function sortItems(list: AdminNotificationItem[]): AdminNotificationItem[] {
  return [...list].sort((a, b) => {
    if (a.read !== b.read) return a.read ? 1 : -1
    const ra = SEVERITY_RANK[a.severity]
    const rb = SEVERITY_RANK[b.severity]
    if (ra !== rb) return ra - rb
    if ((a.due_at ?? '') !== (b.due_at ?? '')) {
      if (!a.due_at) return 1
      if (!b.due_at) return -1
      return a.due_at.localeCompare(b.due_at)
    }
    return a.key.localeCompare(b.key)
  })
}

let timer: number | undefined

async function load() {
  if (loading.value) return
  loading.value = true
  try {
    const { data } = await getNotifications()
    if (data.code === 0) items.value = data.data?.items ?? []
  } catch {
    // 轮询失败不打扰管理员：保留上一次结果，等下一轮
  } finally {
    loading.value = false
  }
}

async function markRead(item: AdminNotificationItem) {
  if (item.read || busyKey.value) return
  busyKey.value = item.key
  const previous = items.value
  items.value = sortItems(items.value.map((it) => (it.key === item.key ? { ...it, read: true } : it)))
  try {
    await markAdminNotificationRead(item.key)
  } catch {
    items.value = previous
  } finally {
    busyKey.value = null
  }
}

async function deleteItem(item: AdminNotificationItem) {
  if (!item.read || busyKey.value) return
  busyKey.value = item.key
  const previous = items.value
  items.value = items.value.filter((it) => it.key !== item.key)
  try {
    await deleteAdminNotification(item.key)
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
    await markAllAdminNotificationsRead()
  } catch {
    items.value = previous
  } finally {
    markingAll.value = false
  }
}

async function clearRead() {
  if (readCount.value === 0 || clearingRead.value) return
  clearingRead.value = true
  const previous = items.value
  items.value = items.value.filter((it) => !it.read)
  try {
    await clearReadAdminNotifications()
  } catch {
    items.value = previous
  } finally {
    clearingRead.value = false
  }
}

function go(item: AdminNotificationItem) {
  if (!item.read) void markRead(item)
  open.value = false
  if (item.action_path) void router.push(item.action_path)
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') void load()
}

onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void load()
  }, POLL_INTERVAL_MS)
  document.addEventListener('visibilitychange', onVisibilityChange)
})

onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibilityChange)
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
        <div class="notif-head-left">
          <strong>提醒</strong>
          <span v-if="unreadCount > 0" class="notif-unread-text">{{ unreadCount }} 条未读</span>
        </div>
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
            v-if="readCount > 0"
            type="button"
            class="notif-head-btn is-muted"
            :disabled="clearingRead"
            @click="clearRead"
          >
            清空已读
          </button>
        </div>
      </div>

      <p v-if="items.length === 0" class="notif-empty">暂无提醒</p>

      <ul v-else class="notif-list">
        <li
          v-for="item in items"
          :key="item.key"
          class="notif-item"
          :class="{ 'is-read': item.read }"
        >
          <button type="button" class="notif-main" @click="go(item)">
            <span class="notif-line">
              <span v-if="!item.read" class="notif-unread-dot" aria-hidden="true" />
              <span
                v-if="itemEmphasisTag(item)"
                class="notif-tag"
                :class="`is-${itemEmphasisTag(item)!.tone}`"
              >{{ itemEmphasisTag(item)!.text }}</span>
              <span class="notif-title" :title="item.title">{{ item.title }}</span>
            </span>
            <span class="notif-detail" :title="item.detail">{{ item.detail }}</span>
            <span class="notif-action">{{ item.action_label }} →</span>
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

/* 顶栏未读指示点：仅反映未读条目最高严重度，使用前景状态色确保亮/暗色均清晰可见。 */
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
    background: var(--color-text-status-inactive-fqjc97, #687078);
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
}

.notif-head-left {
  display: flex;
  align-items: center;
  gap: 8px;

  strong {
    font-size: 14px;
    font-weight: 700;
  }
}

.notif-unread-text {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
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

.notif-empty {
  margin: 4px 0 4px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  font-size: 13px;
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

.notif-action {
  font-size: 12px;
  color: var(--color-text-link-default-qabnuk, #006ce0);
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
</style>
