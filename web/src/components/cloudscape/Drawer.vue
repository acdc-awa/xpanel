<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import Button from './Button.vue'
import Spinner from './Spinner.vue'
import { CS } from './classes'
import { useDrawerHost } from './drawer-host'
import { cx } from './utils'
import { lockBodyScroll, unlockBodyScroll } from './modal-scroll-lock'
import { pushOverlay } from './overlay-stack'

const props = withDefaults(
  defineProps<{
    visible?: boolean
    /** 官方 Drawer 属性别名（与 visible 等价，优先读取 open）。 */
    open?: boolean
    header?: string
    /** 抽屉宽度；数字按 px 处理，字符串原样使用。 */
    size?: number | string
    placement?: 'start' | 'end'
    /**
     * `docked`（默认）：在 `AppLayout` 存在右侧停靠宿主且 `placement === 'end'` 时，
     * 停靠在 toolbar 下方的正文右侧栏（无遮罩、挤压正文、可拖拽调宽）；
     * `overlay`：始终使用悬浮覆盖式抽屉。
     */
    mode?: 'docked' | 'overlay'
    hideCloseAction?: boolean
    disableContentPaddings?: boolean
    loading?: boolean
    loadingText?: string
    closeAriaLabel?: string
    /**
     * 仅 overlay 模式生效：距视口顶部的偏移（px），用于不遮挡站点顶栏。
     */
    topOffset?: number
    /**
     * 仅 overlay 模式生效：不渲染整行标题栏（标题 + 关闭按钮）。
     */
    hideHeader?: boolean
  }>(),
  {
    visible: undefined,
    open: undefined,
    header: undefined,
    size: 460,
    placement: 'end',
    mode: 'docked',
    hideCloseAction: false,
    disableContentPaddings: false,
    loading: false,
    loadingText: undefined,
    closeAriaLabel: '关闭抽屉',
    topOffset: 0,
    hideHeader: false,
  }
)

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'update:open', value: boolean): void
  (e: 'close', detail?: { method: 'close-action' | 'backdrop-click' | 'escape' }): void
}>()

const drawerHost = useDrawerHost()
const drawerId = useId()
const headerId = useId()
const drawerRef = ref<HTMLElement | null>(null)
let previousActive: HTMLElement | null = null
let scrollLocked = false
let popOverlay: (() => void) | null = null

const isVisible = computed(() => Boolean(props.open ?? props.visible))

const numericSize = computed(() => {
  if (typeof props.size === 'number' && Number.isFinite(props.size) && props.size > 0) {
    return props.size
  }
  const parsed = parseInt(String(props.size), 10)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 460
})

const useDocked = computed(
  () => props.mode !== 'overlay' && props.placement === 'end' && Boolean(drawerHost?.hostEl.value)
)

const isActiveDocked = computed(
  () =>
    isVisible.value &&
    useDocked.value &&
    Boolean(drawerHost?.hostEl.value) &&
    drawerHost?.activeDrawerId.value === drawerId
)

const width = computed(() => (typeof props.size === 'number' ? `${props.size}px` : props.size))
const offsetTop = computed(() => `${props.topOffset}px`)

const rootClasses = computed(() => CS.drawer.root)
const drawerClasses = computed(() =>
  cx(
    CS.drawer.drawer,
    CS.drawer['position-fixed'],
    CS.drawer[`placement-${props.placement}`],
    props.hideCloseAction ? CS.drawer['hide-close-action'] : CS.drawer['has-close-action'],
    'cs-drawer'
  )
)
const contentClasses = computed(() =>
  cx(CS.drawer.content, !props.disableContentPaddings && CS.drawer['content-with-paddings'])
)

function close(method: 'close-action' | 'backdrop-click' | 'escape' = 'close-action') {
  emit('update:visible', false)
  emit('update:open', false)
  emit('close', { method })
}

function onKeydown(event: KeyboardEvent) {
  if (!isVisible.value || useDocked.value) return
  if (event.key !== 'Tab' || !drawerRef.value) return
  const focusables = drawerRef.value.querySelectorAll<HTMLElement>(
    'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])'
  )
  if (!focusables.length) return
  const first = focusables[0]
  const last = focusables[focusables.length - 1]
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

function lockScroll() {
  if (scrollLocked) return
  scrollLocked = true
  previousActive = document.activeElement as HTMLElement | null
  lockBodyScroll()
  document.addEventListener('keydown', onKeydown, true)
  popOverlay = pushOverlay(() => close('escape'))
}

function unlockScroll() {
  if (!scrollLocked) return
  scrollLocked = false
  unlockBodyScroll()
  document.removeEventListener('keydown', onKeydown, true)
  popOverlay?.()
  popOverlay = null
  previousActive?.focus?.()
  previousActive = null
}

watch(
  [isVisible, useDocked],
  async ([visible, docked]) => {
    if (visible && docked && drawerHost) {
      unlockScroll()
      drawerHost.openDockedDrawer(drawerId, numericSize.value, () => {
        close('close-action')
      })
    } else if (visible && !docked) {
      drawerHost?.closeDockedDrawer(drawerId)
      lockScroll()
      await nextTick()
      const focusables = drawerRef.value?.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])'
      )
      focusables?.[0]?.focus()
    } else {
      drawerHost?.closeDockedDrawer(drawerId)
      unlockScroll()
    }
  },
  { immediate: true }
)

watch(numericSize, (sz) => {
  if (isVisible.value && useDocked.value) {
    drawerHost?.updateDockedDrawerSize(drawerId, sz)
  }
})

onBeforeUnmount(() => {
  drawerHost?.closeDockedDrawer(drawerId)
  unlockScroll()
})
</script>

<template>
  <!-- Docked right-hand Cloudscape drawer inside AppLayout -->
  <Teleport v-if="isActiveDocked && drawerHost?.hostEl.value" :to="drawerHost.hostEl.value">
    <section
      class="cs-docked-drawer"
      role="complementary"
      :aria-labelledby="headerId"
    >
      <div class="cs-docked-drawer-header">
        <span :id="headerId" class="cs-docked-drawer-title">{{ header }}</span>
        <div class="cs-docked-drawer-actions">
          <slot name="actions" />
          <Button
            v-if="!hideCloseAction"
            variant="icon"
            icon-name="angle-right"
            :aria-label="closeAriaLabel"
            @click="close('close-action')"
          />
        </div>
      </div>

      <div
        class="cs-docked-drawer-content"
        :class="{ 'with-paddings': !disableContentPaddings }"
      >
        <div v-if="loading" class="cs-drawer-loading">
          <Spinner size="normal" :aria-label="loadingText" />
          <span v-if="loadingText" class="cs-drawer-loading-text">{{ loadingText }}</span>
        </div>
        <slot v-else />
      </div>

      <div v-if="$slots.footer" class="cs-docked-drawer-footer">
        <slot name="footer" />
      </div>
    </section>
  </Teleport>

  <!-- Fallback overlay drawer (mobile navigation / non-layout contexts / mode="overlay") -->
  <Teleport v-else-if="isVisible && !useDocked" to="body">
    <div :class="rootClasses" :style="{ '--cs-drawer-top-offset': offsetTop }">
      <div
        :class="cx(CS.drawer.backdrop, CS.drawer['backdrop-fixed'], 'cs-drawer-backdrop')"
        @click="close('backdrop-click')"
      />
      <div
        ref="drawerRef"
        :class="drawerClasses"
        role="dialog"
        aria-modal="true"
        :aria-labelledby="hideHeader ? undefined : headerId"
        :aria-label="hideHeader ? header || '抽屉' : undefined"
        tabindex="-1"
        :style="{ inlineSize: width, maxInlineSize: '100vw' }"
      >
        <div v-if="!hideHeader" :class="CS.drawer.header">
          <span :id="headerId">{{ header }}</span>
          <div :class="CS.drawer['header-actions']">
            <slot name="actions" />
            <Button
              v-if="!hideCloseAction"
              variant="icon"
              icon-name="close"
              :aria-label="closeAriaLabel"
              @click="close('close-action')"
            />
          </div>
        </div>
        <div :class="contentClasses">
          <div v-if="loading" class="cs-drawer-loading">
            <Spinner size="normal" :aria-label="loadingText" />
            <span v-if="loadingText" class="cs-drawer-loading-text">{{ loadingText }}</span>
          </div>
          <slot v-else />
        </div>
        <div v-if="$slots.footer" :class="cx(CS.drawer.footer, CS.drawer['is-sticky'])">
          <slot name="footer" />
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped lang="scss">
.cs-docked-drawer {
  display: flex;
  flex-direction: column;
  block-size: 100%;
  min-block-size: 0;
  background: var(--color-background-layout-panel-content-lmvj28, #ffffff);
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.cs-docked-drawer-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px 12px 20px;
  border-block-end: 1px solid var(--color-border-divider-default-diwd4w, #c6c6cd);
  flex-shrink: 0;
}

.cs-docked-drawer-title {
  font-size: var(--font-size-heading-s-hm1hv8, 16px);
  font-weight: var(--font-weight-heading-s-mu75ca, 700);
  line-height: var(--line-height-heading-s-3z7qjv, 20px);
  color: var(--color-text-heading-default-e3tuze, #0f141a);
  min-inline-size: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cs-docked-drawer-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.cs-docked-drawer-content {
  flex: 1;
  min-block-size: 0;
  overflow-y: auto;
  overscroll-behavior-y: contain;
}

.cs-docked-drawer-content.with-paddings {
  padding: 16px 20px 24px;
}

.cs-docked-drawer-footer {
  padding: 12px 20px;
  border-block-start: 1px solid var(--color-border-divider-default-diwd4w, #c6c6cd);
  background: var(--color-background-layout-panel-content-lmvj28, #ffffff);
  flex-shrink: 0;
}

.cs-drawer-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-block: 8px;
  color: var(--color-text-body-secondary-66ygbb, #424650);
}

.cs-drawer-loading-text {
  font-size: var(--font-size-body-m-tq5a14, 14px);
}

/* 官方 Drawer 的几何由 React 组件内联给出，CSS 只声明边框方向；
   而 has-close-action 规则会强制 position:relative（带 :not(#\9) 的 id 级特异性），
   所以这里的定位必须 !important 才能压住。 */
.cs-drawer {
  position: fixed !important;
  /* 顶部偏移来自 topOffset（默认 0）：抽屉从应用栏下沿开始，不遮站点顶栏 */
  inset-block: var(--cs-drawer-top-offset, 0px) 0 !important;
  display: flex;
  flex-direction: column;
  z-index: 4500 !important;
  overflow: hidden auto;
  box-shadow: var(--shadow-panel-toggle-a81wj1, 0 1px 8px 1px rgba(0, 28, 36, 0.15));
}

/* 遮罩同样从顶栏下沿开始，否则顶栏虽可见却点不到（被遮罩吃掉点击） */
.cs-drawer-backdrop {
  z-index: 4499 !important;
  inset-block-start: var(--cs-drawer-top-offset, 0px) !important;
}

.cs-drawer[class*='placement-end'] {
  inset-inline: auto 0 !important;
}

.cs-drawer[class*='placement-start'] {
  inset-inline: 0 auto !important;
}
</style>
