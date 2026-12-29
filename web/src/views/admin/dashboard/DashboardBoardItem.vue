<script setup lang="ts">
import { onMounted, onUnmounted, ref, useSlots } from 'vue'
import { CsButtonDropdown, CsHeader, type ButtonDropdownItem } from '@acdc-awa/cloudscape-vue'
import { CsBoardItem } from '@acdc-awa/cloudscape-vue/board'
import { BOARD_ITEM_I18N_STRINGS } from './board-layout'

const props = withDefaults(
  defineProps<{
    itemId: string
    title?: string
    badge?: string | number
    noPadding?: boolean
    fitContent?: boolean
    fillHeight?: boolean
  }>(),
  {
    title: '',
    badge: undefined,
    noPadding: false,
    fitContent: false,
    fillHeight: false,
  }
)

const emit = defineEmits<{
  (e: 'remove', id: string): void
  (e: 'refresh', id: string): void
}>()

const slots = useSlots()

/**
 * 卡片实际宽度决定是否进入窄卡片模式（标题单行省略、副标题计数让位）。
 * 窄卡片里操作区是否留在第一行，再由下面的实测宽度单独决定。
 */
const narrowHeader = ref(false)
const NARROW_HEADER_WIDTH = 500

const titleWrapRef = ref<HTMLElement | null>(null)
const actionsRef = ref<HTMLElement | null>(null)
const menuRef = ref<HTMLElement | null>(null)

/**
 * 窄卡片里操作区不一定都要落到第二行：只要按实测宽度扣除手柄、操作区、
 * 更多菜单与间距后，剩余空间还够放下标题最小宽度（>= 80px），就留在同一行；
 * 真正放不下（如极窄视口）时才把操作区落到第二行，避免把标题压成一两个字。
 */
const settingsInline = ref(true)
const TITLE_MIN_WIDTH = 80
/** handle→标题 4 + 标题→操作区 8 + 操作区→更多菜单 8 */
const HEADER_INLINE_GAPS = 20

let headerObserver: ResizeObserver | null = null
let observedHeader: HTMLElement | null = null
let observedHandle: Element | null = null
let headerBoxWidth = 0
let headerContentWidth = 0
const partWidths = new WeakMap<Element, number>()

function findHeaderRow(): HTMLElement | null {
  return (
    titleWrapRef.value?.closest<HTMLElement>("[class*='awsui_header_9ckv7']") ??
    titleWrapRef.value?.parentElement?.parentElement ??
    null
  )
}

// 仅消费 ResizeObserver 提供的异步几何数据，避免 clientWidth / offsetWidth / scrollWidth /
// getComputedStyle 及 rAF 轮询带来的强制同步重排（forced reflow）。
function recomputeHeaderLayout() {
  if (headerBoxWidth <= 0) return
  const nextNarrow = headerBoxWidth < NARROW_HEADER_WIDTH
  narrowHeader.value = nextNarrow
  if (!nextNarrow) {
    settingsInline.value = true
    return
  }
  const chromeWidth =
    (observedHandle ? (partWidths.get(observedHandle) ?? 0) : 0) +
    (actionsRef.value ? (partWidths.get(actionsRef.value) ?? 0) : 0) +
    (menuRef.value ? (partWidths.get(menuRef.value) ?? 0) : 0)
  settingsInline.value = headerContentWidth - chromeWidth >= TITLE_MIN_WIDTH + HEADER_INLINE_GAPS
}

function handleCommand(cmd: string | number) {
  if (cmd === 'remove') {
    emit('remove', props.itemId)
  } else if (cmd === 'refresh') {
    emit('refresh', props.itemId)
  }
}

const menuItems: ButtonDropdownItem[] = [
  { id: 'refresh', text: '刷新此卡片' },
  { id: 'remove', text: '移除小组件', dividerBefore: true },
]

onMounted(() => {
  if (typeof ResizeObserver === 'undefined') return
  observedHeader = findHeaderRow()
  if (!observedHeader) return
  observedHandle = observedHeader.firstElementChild
  headerObserver = new ResizeObserver((entries) => {
    for (const entry of entries) {
      const boxInline = entry.borderBoxSize?.[0]?.inlineSize
      const contentInline = entry.contentRect.width
      if (entry.target === observedHeader) {
        headerContentWidth = contentInline
        headerBoxWidth = boxInline ?? contentInline
      } else {
        partWidths.set(entry.target, boxInline ?? contentInline)
      }
    }
    recomputeHeaderLayout()
  })
  headerObserver.observe(observedHeader)
  if (observedHandle) headerObserver.observe(observedHandle)
  if (actionsRef.value) headerObserver.observe(actionsRef.value)
  if (menuRef.value) headerObserver.observe(menuRef.value)
})

onUnmounted(() => {
  headerObserver?.disconnect()
  headerObserver = null
  observedHeader = null
  observedHandle = null
})
</script>

<template>
  <CsBoardItem
    :item-id="itemId"
    :disable-content-paddings="noPadding"
    :i18n-strings="BOARD_ITEM_I18N_STRINGS"
    class="dashboard-board-item"
    :class="{
      'is-narrow-header': narrowHeader,
      'is-inline-settings': narrowHeader && settingsInline,
      'is-fit-content': fitContent,
      'is-fill-height': fillHeight,
    }"
  >
    <template #header>
      <div ref="titleWrapRef" class="dashboard-item-title">
        <CsHeader variant="h2" :counter="badge">
          {{ title }}
        </CsHeader>
      </div>
    </template>

    <template #settings>
      <div v-if="slots.actions" ref="actionsRef" class="dashboard-item-actions">
        <slot name="actions" />
      </div>
      <div ref="menuRef" class="dashboard-item-menu">
        <CsButtonDropdown
          icon-only
          icon-name="ellipsis"
          aria-label="小组件选项"
          :items="menuItems"
          @select="handleCommand"
        />
      </div>
    </template>

    <slot />
  </CsBoardItem>
</template>

<style scoped lang="scss">
.dashboard-item-title {
  min-inline-size: 0;
}

.dashboard-board-item :deep([class*='awsui_settings_9ckv7']) {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: nowrap;
}

.dashboard-item-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: nowrap;
  min-inline-size: 0;
}

.dashboard-item-menu {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
}

/* 官方 BoardItem 的 header 是单行 flex：操作区（筛选框/粒度选择器）的固有宽度
   会把标题压到只剩一两个字宽，中文于是逐字竖排。窄卡片（< 500px）时把标题放第一行、
   更多菜单放右上角、宽操作区落到第二行。vendor 规则带 :not(#\9)，需用 !important 覆盖。 */
.dashboard-board-item.is-narrow-header :deep([class*='awsui_header_9ckv7']) {
  flex-wrap: wrap !important;
  row-gap: 4px !important;
  align-items: center;
}

.dashboard-board-item.is-narrow-header :deep([class*='awsui_handle_9ckv7']) {
  order: 0;
}

.dashboard-board-item.is-narrow-header :deep([class*='awsui_header-content_9ckv7']) {
  order: 1;
  flex: 1 1 calc(100% - 84px) !important;
  min-inline-size: 0;
}

.dashboard-board-item.is-narrow-header .dashboard-item-title :deep(h2) {
  display: block !important;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dashboard-board-item.is-narrow-header .dashboard-item-title :deep([class*='awsui_counter_']) {
  display: none;
}

.dashboard-board-item.is-narrow-header :deep([class*='awsui_settings_9ckv7']) {
  display: contents !important;
}

.dashboard-board-item.is-narrow-header .dashboard-item-menu {
  order: 2;
  margin-inline-start: 8px;
}

.dashboard-board-item.is-narrow-header .dashboard-item-actions {
  order: 3;
  flex: 0 0 auto;
  max-inline-size: 100%;
  margin-inline-start: auto;
  margin-block-start: 2px;
}

/* 操作区足够窄（下拉/粒度选择器）时留在标题同一行：标题让出宽度并省略，
   更多菜单仍固定在最右。只有放不下（筛选框）才走上面的第二行。 */
.dashboard-board-item.is-narrow-header.is-inline-settings :deep([class*='awsui_header_9ckv7']) {
  flex-wrap: nowrap !important;
}

.dashboard-board-item.is-narrow-header.is-inline-settings :deep([class*='awsui_header-content_9ckv7']) {
  flex: 1 1 0 !important;
}

.dashboard-board-item.is-narrow-header.is-inline-settings :deep([class*='awsui_settings_9ckv7']) {
  order: 2;
  display: flex !important;
  margin-inline-start: 8px !important;
}

.dashboard-board-item.is-narrow-header.is-inline-settings .dashboard-item-actions {
  order: 0;
  margin-inline-start: 0;
  margin-block-start: 0;
}

.dashboard-board-item.is-narrow-header.is-inline-settings .dashboard-item-menu {
  order: 0;
  margin-inline-start: 0;
}

/* 筛选框按可用宽度收缩，否则它会带着输入框的固有宽度把操作区撑到卡片外；
   窄卡片（< 500px）固定为紧凑宽度，使筛选框与标题、更多菜单留在同一行。 */
.dashboard-item-actions :deep([class*='compact-filter']) {
  flex: 1 1 auto;
  min-inline-size: 0;
  max-inline-size: 220px;
}

.dashboard-board-item.is-narrow-header .dashboard-item-actions :deep([class*='compact-filter']) {
  flex: 0 0 auto;
  inline-size: 144px;
  max-inline-size: 144px;
}

.dashboard-item-actions :deep([class*='compact-filter'] input) {
  inline-size: 100% !important;
  min-inline-size: 0;
}

/* 内层 flex 撑满布局，确保图表类子项能按卡片可视高度 100% 拉伸，
   同时不压死最小块高以便表格/列表内容交给原生 content-fit-height 单层滚动。 */
.dashboard-board-item :deep([class*='content-inner']) {
  display: flex;
  flex-direction: column;
  min-inline-size: 0;
}

/* 纯图表卡片按可视区高度等比缩放，不出现纵向滚动条（防止 flex: 1 默认
   min-height: auto 在图例挂载或窗口缩窄时顶住内层高度导致外层溢出）。
   is-fill-height 供内嵌自滚动列表/表格使用：桌面端同样撑满卡片高度，但单列移动端不压成 240px。 */
.dashboard-board-item.is-fit-content :deep([class*='content-fit-height']),
.dashboard-board-item.is-fill-height :deep([class*='content-fit-height']) {
  overflow: hidden !important;
  min-block-size: 0;
}

.dashboard-board-item.is-fit-content :deep([class*='content-inner']),
.dashboard-board-item.is-fill-height :deep([class*='content-inner']) {
  flex: 1 1 0 !important;
  min-block-size: 0;
  overflow: hidden;
}

/* 保留 CsBoardItem 原生 content-fit-height 的滚动与右下角手柄留白（margin-block: 4px 22px），
   只统一滚动条视觉样式，不设 overscroll-behavior: contain 以免阻断页面滚轮传递。 */
.dashboard-board-item :deep([class*='content-fit-height'])::-webkit-scrollbar {
  width: 10px;
  height: 10px;
}

.dashboard-board-item :deep([class*='content-fit-height'])::-webkit-scrollbar-track {
  background: transparent;
}

.dashboard-board-item :deep([class*='content-fit-height'])::-webkit-scrollbar-button {
  display: none;
}

.dashboard-board-item :deep([class*='content-fit-height'])::-webkit-scrollbar-thumb {
  background-color: var(--color-text-status-inactive-fqjc97, #879596);
  background-clip: content-box;
  border: 2px solid transparent;
  border-radius: 8px;

  &:hover {
    background-color: var(--color-text-body-secondary-66ygbb, #656871);
  }
}
</style>

<style>
/* 单列移动端模式下禁用并隐藏拖拽手柄，标题与卡片正文左侧对齐。 */
.cs-board-single-col .dashboard-board-item [class*='awsui_handle_9ckv7'] {
  display: none;
}

.cs-board-single-col .dashboard-board-item [class*='awsui_header_9ckv7'] {
  padding-inline-start: var(--space-container-horizontal-quy5ai, 20px) !important;
}

.cs-board-single-col .dashboard-board-item [class*='awsui_header-content_9ckv7'] {
  margin-inline-start: 0 !important;
}

/* 单列移动端模式下，fit-content 图表卡片不能被 flex: 1 (basis: 0%) + min-block-size: 0 压成 0px */
.cs-board-single-col .dashboard-board-item.is-fit-content [class*='content-fit-height'] {
  flex: 0 0 auto !important;
  block-size: 240px !important;
  min-block-size: 240px !important;
}

.cs-board-single-col .dashboard-board-item.is-fit-content [class*='content-inner'] {
  flex: 1 1 auto !important;
  block-size: 100% !important;
}

.cs-board-single-col .dashboard-board-item.is-fit-content .chart-container {
  height: 240px;
  flex: none;
}

/* 单列移动端模式下，内滚表格卡片恢复自然高度，避免被 overflow: hidden 裁切 */
.cs-board-single-col .dashboard-board-item.is-fill-height [class*='content-fit-height'] {
  overflow: visible !important;
}

.cs-board-single-col .dashboard-board-item.is-fill-height [class*='content-inner'] {
  flex: 0 0 auto !important;
  overflow: visible !important;
}
</style>
