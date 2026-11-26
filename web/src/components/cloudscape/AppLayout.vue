<script setup lang="ts">
/**
 * Vue 移植的 Cloudscape AppLayout（visual-refresh）。
 *
 * 官方实现是单个 CSS grid：`main.layout` 平铺 navigation / breadcrumbs / header / main / drawers，
 * 各区域靠 `grid-area` 落位，尺寸全部来自 `--awsui-*` 变量，不依赖 JS 测量。
 *
 * 导航只有两态：展开（第一列固定宽度）与完全收起（`display:none` + 左侧 36px 圆形按钮）。
 * 右侧第 5 列通过 provide/inject 挂载停靠式抽屉宿主容器（位于 toolbar 下方、挤压正文、可拖拽调宽）。
 */
import { computed, onBeforeUnmount, onMounted, ref, useSlots } from 'vue'
import Button from './Button.vue'
import Icon from './Icon.vue'
import { CS } from './classes'
import { provideDrawerHost } from './drawer-host'
import { cx } from './utils'

defineOptions({ name: 'AppLayout' })

const props = withDefaults(
  defineProps<{
    /** 导航是否展开（受控） */
    navigationOpen?: boolean
    /** 导航列宽度 */
    navigationWidth?: number
    /** 全局顶栏高度：AppLayout 位于其下方，sticky 与内容高度都以此为偏移 */
    headerHeight?: number
    /** 不渲染导航（移动端走 Drawer 时传 true） */
    navigationHide?: boolean
    contentType?: 'default' | 'dashboard' | 'table' | 'cards'
    /**
     * 内容列最大宽度。传数字按像素限宽；传 `'full'` 用满剩余宽度
     * （等价官方 `content-type-table` / `cards` 的 100%，仍保留左右 gutter）。
     */
    maxContentWidth?: number | 'full'
    disableContentPaddings?: boolean
    /**
     * 导航开合按钮由谁提供：
     * - `panel`（默认）：官方语义，收起时在左侧留出 36px 圆形按钮；
     * - `external`：调用方在自己的顶栏里放了开合按钮（如 AWS 控制台的汉堡），
     *   这里不再渲染圆形按钮，也不预留左侧 gutter；
     * - `none`：常驻展开，不渲染任何开合或收起按钮。
     */
    navigationToggle?: 'panel' | 'external' | 'none'
    /**
     * 是否在导航内容顶部预留 44px 给悬浮的收起按钮。
     * 调用方若给 SideNavigation 传了 header（收起按钮会与 header 同行），传 false。
     */
    reserveNavigationToggleRow?: boolean
    navigationLabel?: string
    navigationCloseLabel?: string
    navigationToggleLabel?: string
    rightDrawerLabel?: string
  }>(),
  {
    navigationOpen: true,
    navigationWidth: 236,
    headerHeight: 56,
    navigationHide: false,
    contentType: 'default',
    maxContentWidth: undefined,
    disableContentPaddings: false,
    navigationToggle: 'panel',
    reserveNavigationToggleRow: true,
    navigationLabel: '主导航',
    navigationCloseLabel: '收起导航',
    navigationToggleLabel: '打开导航',
    rightDrawerLabel: '右侧工具栏',
  }
)

const emit = defineEmits<{
  (e: 'update:navigationOpen', value: boolean): void
}>()

const slots = useSlots()
const cs = CS['app-layout']
const drawerHost = provideDrawerHost()
const drawerHostRef = ref<HTMLElement | null>(null)
const isResizingDrawer = ref(false)
let dragStartX = 0
let dragStartWidth = 0

const hasNavigation = computed(() => !props.navigationHide && Boolean(slots.navigation))
const hasBreadcrumbs = computed(() => Boolean(slots.breadcrumbs))
const hasHeader = computed(() => Boolean(slots.header))
const hasNotifications = computed(() => Boolean(slots.notifications))
const hasActiveDrawer = computed(() => Boolean(drawerHost.activeDrawerId.value))

/** 官方 getContentFirstChild：决定内容区顶部间距该按谁对齐。 */
const contentFirstChild = computed(() => {
  if (hasNotifications.value) return 'notifications'
  if (hasBreadcrumbs.value) return 'breadcrumbs'
  if (hasHeader.value) return 'header'
  return 'main'
})

const hasRightTogglesGutter = computed(() => false)
/** 左侧 36px 圆形开合按钮只在「面板自管」且收起时出现。 */
const showPanelToggle = computed(() => props.navigationToggle === 'panel' && !props.navigationOpen)
const hasLeftTogglesGutter = computed(
  () => showPanelToggle.value && !props.navigationHide && Boolean(slots.navigation)
)

/**
 * 官方口径是 `navigationOpen || navigationHide`：导航收起时左间距由 36px 圆钮 gutter 承担。
 * 本项目用 external 开关（汉堡在应用栏）不再渲染圆钮，收起时若照搬官方口径就会 0 间距、
 * 正文贴到视口左边缘；因此没有圆钮 gutter 时始终保留内容间距。
 */
const hasContentGapLeft = computed(
  () => props.navigationOpen || props.navigationHide || !hasLeftTogglesGutter.value
)

const isFullContentWidth = computed(() => props.maxContentWidth === 'full')
const hasMaxContentWidth = computed(
  () =>
    isFullContentWidth.value ||
    (typeof props.maxContentWidth === 'number' && props.maxContentWidth > 0)
)

const layoutClasses = computed(() =>
  cx(
    cs.layout,
    cs[`content-first-child-${contentFirstChild.value}`],
    props.contentType !== 'default' && cs[`content-type-${props.contentType}`],
    hasBreadcrumbs.value && cs['has-breadcrumbs'],
    hasHeader.value && cs['has-header'],
    hasContentGapLeft.value && cs['has-content-gap-left'],
    cs['has-content-gap-right'],
    hasMaxContentWidth.value && cs['has-max-content-width'],
    hasLeftTogglesGutter.value && cs['has-left-toggles-gutter'],
    hasRightTogglesGutter.value && cs['has-right-toggles-gutter'],
    props.disableContentPaddings && cs['disable-content-paddings'],
    isFullContentWidth.value && 'cs-app-layout-full',
    isResizingDrawer.value && 'cs-app-layout-resizing'
  )
)

const layoutStyle = computed(() => ({
  '--awsui-header-height-ka4djm': `${props.headerHeight}px`,
  '--awsui-footer-height-ka4djm': '0px',
  '--awsui-notifications-height-ka4djm': '0px',
  '--awsui-layout-width-ka4djm': '0px',
  '--awsui-main-offset-left-ka4djm': '0px',
  ...(hasMaxContentWidth.value
    ? {
        '--awsui-max-content-width-ka4djm': isFullContentWidth.value
          ? '100%'
          : `${props.maxContentWidth}px`,
      }
    : {}),
}))

const navigationStyle = computed(() => ({
  '--awsui-navigation-width-ka4djm': `${props.navigationWidth}px`,
}))

const rightDrawerStyle = computed(() => ({
  inlineSize: `${drawerHost.activeDrawerWidth.value}px`,
}))

function openNavigation() {
  emit('update:navigationOpen', true)
}

function closeNavigation() {
  emit('update:navigationOpen', false)
}

function onResizerPointerDown(event: PointerEvent) {
  if (event.button !== 0) return
  event.preventDefault()
  const target = event.currentTarget as HTMLElement | null
  target?.setPointerCapture(event.pointerId)
  dragStartX = event.clientX
  dragStartWidth = drawerHost.activeDrawerWidth.value
  isResizingDrawer.value = true
}

function onResizerPointerMove(event: PointerEvent) {
  if (!isResizingDrawer.value) return
  const delta = dragStartX - event.clientX
  drawerHost.setDockedDrawerWidth(dragStartWidth + delta)
}

function onResizerPointerUp(event: PointerEvent) {
  if (!isResizingDrawer.value) return
  const target = event.currentTarget as HTMLElement | null
  if (target?.hasPointerCapture(event.pointerId)) {
    target.releasePointerCapture(event.pointerId)
  }
  isResizingDrawer.value = false
}

onMounted(() => {
  drawerHost.setDrawerHost(drawerHostRef.value)
  window.addEventListener('resize', drawerHost.reclampDockedDrawerWidth)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', drawerHost.reclampDockedDrawerWidth)
  drawerHost.setDrawerHost(null)
})
</script>

<template>
  <main :class="layoutClasses" :style="layoutStyle">
    <div :class="cs.background">
      <div :class="cs['scrolling-background']" />
    </div>

    <div v-if="hasNavigation" :class="[cs['navigation-container'], 'cs-app-nav-container']" :style="navigationStyle">
      <nav
        v-if="navigationToggle === 'panel'"
        :class="cx(cs['show-navigation'], navigationOpen && cs['is-navigation-open'])"
        :aria-hidden="navigationOpen"
      >
        <span :class="cs['trigger-wrapper']">
          <button
            type="button"
            :class="cx(cs['trigger-button-styles'], cs.trigger)"
            :aria-label="navigationToggleLabel"
            :title="navigationToggleLabel"
            @click="openNavigation"
          >
            <Icon name="menu" />
          </button>
        </span>
      </nav>

      <nav
        :class="
          cx(
            cs.navigation,
            cs['animated-content'],
            'cs-app-nav',
            navigationOpen && cs['is-navigation-open']
          )
        "
        :aria-label="navigationLabel"
        :aria-hidden="!navigationOpen"
      >
        <div
          :class="cx(cs['content-container'], cs['animated-content'], 'cs-nav-content')"
          :style="{ paddingBlockStart: reserveNavigationToggleRow && navigationToggle !== 'none' ? '44px' : '0px' }"
        >
          <div v-if="navigationToggle !== 'none'" :class="[cs['hide-navigation'], 'cs-nav-close']">
            <Button
              variant="icon"
              icon-name="angle-left"
              :aria-label="navigationCloseLabel"
              @click="closeNavigation"
            />
          </div>
          <slot name="navigation" />
        </div>
      </nav>
    </div>

    <div v-if="hasBreadcrumbs" :class="cs.breadcrumbs">
      <slot name="breadcrumbs" />
    </div>

    <header v-if="hasHeader" :class="cs.content">
      <slot name="header" />
    </header>

    <div v-if="hasNotifications" :class="cs.notifications">
      <slot name="notifications" />
    </div>

    <div :class="[cs.container, 'cs-app-main-container']">
      <slot />
    </div>

    <aside
      v-show="hasActiveDrawer"
      class="cs-app-right-drawer"
      :class="{ 'is-resizing': isResizingDrawer }"
      :style="rightDrawerStyle"
      :aria-label="rightDrawerLabel"
    >
      <div
        class="cs-right-drawer-resizer"
        role="separator"
        aria-orientation="vertical"
        aria-label="调整右侧栏宽度（双击恢复默认）"
        title="拖拽调整宽度，双击恢复默认"
        @pointerdown="onResizerPointerDown"
        @pointermove="onResizerPointerMove"
        @pointerup="onResizerPointerUp"
        @pointercancel="onResizerPointerUp"
        @dblclick="drawerHost.resetDockedDrawerWidth"
      />
      <div ref="drawerHostRef" class="cs-app-right-drawer-host" />
    </aside>
  </main>
</template>

<style scoped>
/* 官方 grid 第一列是 min-content，展开时由 --awsui-navigation-width 决定。
   AppLayout 的 inline-size 动画由官方 JS 触发，这里补上纯 CSS 的过渡。 */
.cs-app-nav {
  transition: inline-size 0.24s cubic-bezier(0.2, 0, 0, 1);
  scrollbar-width: thin;
  scrollbar-color: var(--color-border-divider-default-diwd4w, #c6c6cd) transparent;
}

.cs-app-nav::-webkit-scrollbar {
  inline-size: 8px;
}

.cs-app-nav::-webkit-scrollbar-thumb {
  background: var(--color-border-divider-default-diwd4w, #c6c6cd);
  border-radius: 4px;
}

/* 收起按钮是绝对定位（官方 top 15px / right 16px），导航内容若从面板顶部开始，
   z-index 为 auto 时会被后出现的定位元素压住（搜索框的 relative 容器）。
   这里把按钮抬到内容之上；顶部留白由 reserveNavigationToggleRow 决定。 */
.cs-nav-close {
  z-index: 2;
}

/* 当 maxContentWidth === 'full' 时，主列保持 minmax(0, 1fr)，确保右侧停靠抽屉展开时
   正文平滑收窄而不触发横向溢出。 */
.cs-app-layout-full {
  grid-template-columns:
    min-content
    var(--awsui-content-gap-left-ka4djm, 24px)
    minmax(0, 1fr)
    var(--awsui-content-gap-right-ka4djm, 24px)
    min-content !important;
}

.cs-app-main-container {
  min-inline-size: 0;
}

.cs-app-layout-resizing {
  user-select: none;
}

.cs-app-right-drawer {
  grid-column: 5;
  grid-row: 1 / span 9;
  position: sticky;
  inset-block-start: var(--awsui-header-height-ka4djm, 101px);
  block-size: calc(100vh - var(--awsui-header-height-ka4djm, 101px));
  background: var(--color-background-layout-panel-content-lmvj28, #ffffff);
  border-inline-start: 1px solid var(--color-border-layout-h5yp20, #c6c6cd);
  z-index: 830;
  display: flex;
  flex-direction: column;
  min-inline-size: 320px;
  overflow: hidden;
  transition: inline-size 0.16s ease;
}

.cs-app-right-drawer.is-resizing {
  transition: none;
}

.cs-app-right-drawer-host {
  flex: 1;
  min-block-size: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.cs-right-drawer-resizer {
  position: absolute;
  inset-block: 0;
  inset-inline-start: 0;
  inline-size: 6px;
  cursor: col-resize;
  z-index: 5;
  touch-action: none;
}

.cs-right-drawer-resizer::after {
  content: '';
  position: absolute;
  inset-block: 0;
  inset-inline-start: 0;
  inline-size: 2px;
  background: transparent;
  transition: background-color 0.15s ease;
}

.cs-right-drawer-resizer:hover::after,
.cs-app-right-drawer.is-resizing .cs-right-drawer-resizer::after {
  background: var(--color-border-item-focused-sewkzn, #006ce0);
}

@media (max-width: 688px) {
  .cs-app-right-drawer {
    position: fixed;
    inset-block: var(--awsui-header-height-ka4djm, 101px) 0;
    inset-inline: 0;
    inline-size: 100% !important;
    block-size: auto;
    z-index: 1001;
    border-inline-start: none;
  }

  .cs-right-drawer-resizer {
    display: none;
  }
}
</style>
