<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, useSlots } from 'vue'
import { CsButtonDropdown, CsHeader, type ButtonDropdownItem } from '@acdc-awa/cloudscape-vue'
import { CsBoardItem } from '@acdc-awa/cloudscape-vue/board'
import { useSettleMeasure } from '@/composables/useSettleMeasure'
import { BOARD_ITEM_I18N_STRINGS } from './board-layout'

const props = withDefaults(
  defineProps<{
    itemId: string
    title?: string
    badge?: string | number
    noPadding?: boolean
    fitContent?: boolean
  }>(),
  {
    title: '',
    badge: undefined,
    noPadding: false,
    fitContent: false,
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
 * 窄卡片里操作区不一定都要落到第二行：粒度选择器降级成的下拉只有 90px 左右，
 * 和标题、更多菜单排一行完全放得下。只有操作区本身很宽（服务器筛选框、
 * 未降级的分段控件）时才换行——把标题压到不足 80px 还不如让操作区独占一行。
 */
const settingsInline = ref(true)
const TITLE_MIN_WIDTH = 80
/** 超过这个宽度的操作区视为「宽控件」，窄卡片里始终独占一行。 */
const COMPACT_ACTIONS_WIDTH = 160
/** handle→标题 4 + 标题→操作区 8 + 操作区→更多菜单 8 */
const HEADER_INLINE_GAPS = 20

let headerObserver: ResizeObserver | null = null

function findHeaderRow(): HTMLElement | null {
  return (
    titleWrapRef.value?.closest<HTMLElement>("[class*='awsui_header_9ckv7']") ??
    titleWrapRef.value?.parentElement?.parentElement ??
    null
  )
}

function syncNarrowHeader() {
  const header = findHeaderRow()
  if (!header) return
  const width = header.clientWidth
  if (width <= 0) return
  const nextNarrow = width < NARROW_HEADER_WIDTH
  const narrowChanged = nextNarrow !== narrowHeader.value
  narrowHeader.value = nextNarrow
  if (!narrowHeader.value) {
    settingsInline.value = true
    return
  }
  if (narrowChanged) {
    void nextTick(syncNarrowHeader)
  }
  const style = getComputedStyle(header)
  const contentWidth =
    header.clientWidth -
    (Number.parseFloat(style.paddingLeft) || 0) -
    (Number.parseFloat(style.paddingRight) || 0)
  const handleEl = header.firstElementChild as HTMLElement | null
  const actionsWidth = actionsRef.value?.offsetWidth ?? 0
  const chromeWidth =
    (handleEl?.offsetWidth ?? 0) +
    actionsWidth +
    (menuRef.value?.offsetWidth ?? 0)
  settingsInline.value =
    actionsWidth <= COMPACT_ACTIONS_WIDTH &&
    contentWidth - chromeWidth >= TITLE_MIN_WIDTH + HEADER_INLINE_GAPS
}

const settle = useSettleMeasure(syncNarrowHeader)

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
  const header = findHeaderRow()
  syncNarrowHeader()
  if (header && typeof ResizeObserver !== 'undefined') {
    headerObserver = new ResizeObserver(syncNarrowHeader)
    headerObserver.observe(header)
  }
  settle.start()
  window.addEventListener('resize', settle.start)
})

onUnmounted(() => {
  headerObserver?.disconnect()
  headerObserver = null
  window.removeEventListener('resize', settle.start)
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
   min-height: auto 在图例挂载或窗口缩窄时顶住内层高度导致外层溢出）。 */
.dashboard-board-item.is-fit-content :deep([class*='content-fit-height']) {
  overflow: hidden !important;
  min-block-size: 0;
}

.dashboard-board-item.is-fit-content :deep([class*='content-inner']) {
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
</style>
