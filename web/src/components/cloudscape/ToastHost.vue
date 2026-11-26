<script setup lang="ts">
import { onBeforeUnmount, reactive, watch } from 'vue'
import FlashItem from './FlashItem.vue'
import { toasts, toast, type ToastItem } from './toast'
import { CS } from './classes'
import { cx } from './utils'

/*
 * 顶部提示栏的宿主：挂在布局里一次，所有页面通过 toast.success(...) 调用。
 * 进出场动画复用官方 flash-with-motion（enter/entering/entered/exiting，250ms/115ms），
 * 并将 toast.loading() 产生的 in-progress 条目透传 loading: true 给 FlashItem 渲染 Spinner。
 */
type Phase = 'enter' | 'entering' | 'entered' | 'exiting'

interface ToastRuntime {
  phase: Phase
  remaining: number
  startedAt: number
  paused: boolean
  enterTimer: ReturnType<typeof setTimeout> | null
  exitTimer: ReturnType<typeof setTimeout> | null
}

const ENTER_MS = 250
const EXIT_MS = 115

const runtimeMap = reactive<Record<string, ToastRuntime>>({})

function clearTimers(rt: ToastRuntime) {
  if (rt.enterTimer) {
    clearTimeout(rt.enterTimer)
    rt.enterTimer = null
  }
  if (rt.exitTimer) {
    clearTimeout(rt.exitTimer)
    rt.exitTimer = null
  }
}

function beginExit(id: string) {
  const rt = runtimeMap[id]
  if (!rt || rt.phase === 'exiting') return
  if (rt.exitTimer) {
    clearTimeout(rt.exitTimer)
    rt.exitTimer = null
  }
  rt.phase = 'exiting'
  rt.exitTimer = setTimeout(() => {
    toast.remove(id)
  }, EXIT_MS)
}

function startCountdown(item: ToastItem, rt: ToastRuntime) {
  if (item.duration <= 0) return
  rt.startedAt = Date.now()
  rt.exitTimer = setTimeout(() => beginExit(item.id), rt.remaining)
}

function pauseCountdown(item: ToastItem) {
  const rt = runtimeMap[item.id]
  if (!rt || rt.paused || item.duration <= 0 || rt.phase === 'exiting') return
  rt.paused = true
  if (rt.exitTimer) {
    clearTimeout(rt.exitTimer)
    rt.exitTimer = null
  }
  rt.remaining = Math.max(0, rt.remaining - (Date.now() - rt.startedAt))
}

function resumeCountdown(item: ToastItem) {
  const rt = runtimeMap[item.id]
  if (!rt || !rt.paused) return
  rt.paused = false
  startCountdown(item, rt)
}

function motionClass(id: string): string {
  const phase = runtimeMap[id]?.phase ?? 'entered'
  return cx(CS.flashbar['flash-with-motion'], CS.flashbar[phase])
}

watch(
  () => toasts.items.map((t) => t.id),
  (ids) => {
    const activeSet = new Set(ids)
    for (const existingId of Object.keys(runtimeMap)) {
      if (!activeSet.has(existingId)) {
        clearTimers(runtimeMap[existingId])
        delete runtimeMap[existingId]
      }
    }
    for (const item of toasts.items) {
      if (!runtimeMap[item.id]) {
        const rt: ToastRuntime = reactive({
          phase: 'enter',
          remaining: item.duration,
          startedAt: 0,
          paused: false,
          enterTimer: null,
          exitTimer: null,
        })
        runtimeMap[item.id] = rt
        if (typeof requestAnimationFrame !== 'undefined') {
          requestAnimationFrame(() => {
            if (!runtimeMap[item.id]) return
            rt.phase = 'entering'
            rt.enterTimer = setTimeout(() => {
              if (runtimeMap[item.id] && rt.phase === 'entering') {
                rt.phase = 'entered'
              }
            }, ENTER_MS)
          })
        } else {
          rt.phase = 'entered'
        }
        startCountdown(item, rt)
      }
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  for (const rt of Object.values(runtimeMap)) {
    clearTimers(rt)
  }
})
</script>

<template>
  <div class="cs-toast-host" role="region" aria-label="通知">
    <div
      v-for="item in toasts.items"
      :key="item.id"
      class="cs-toast-entry"
      @mouseenter="pauseCountdown(item)"
      @mouseleave="resumeCountdown(item)"
    >
      <FlashItem
        :class="motionClass(item.id)"
        :item="{
          id: item.id,
          type: item.type,
          header: item.header,
          content: item.content,
          dismissible: item.dismissible,
          loading: item.type === 'in-progress',
        }"
        aria-role="status"
        @dismiss="beginExit(item.id)"
      />
    </div>
  </div>
</template>

<style scoped>
/*
 * 官方 AppLayout 的 notifications 槽是「内容区顶部留白里的常驻区」；
 * 这里要的是浮在页面之上、滚走也不消失的 toast，所以用 fixed + 顶栏下方偏移。
 * 层级必须在 Modal(5000) / Drawer(6000) 之上：弹窗里的保存、复制、生成都会弹 toast，
 * 压在遮罩下面等于没有反馈（实测 elementFromPoint 命中遮罩而不是 toast）。
 * 仍低于 Select / ButtonDropdown 的 9000，避免下拉选项被 toast 盖住。
 */
.cs-toast-host {
  position: fixed;
  inset-block-start: calc(var(--x-topbar-h, 56px) + 12px);
  inset-inline: 0;
  z-index: 7000;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding-inline: 16px;
  pointer-events: none;
}

.cs-toast-host > * {
  inline-size: min(720px, 100%);
  pointer-events: auto;
}
</style>
