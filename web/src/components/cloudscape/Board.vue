<script setup lang="ts" generic="T = Record<string, unknown>">
import {
  computed,
  defineComponent,
  nextTick,
  onBeforeUnmount,
  onMounted,
  type PropType,
  provide,
  ref,
  watch,
} from 'vue'
import { CSB } from './board-classes'
import {
  computeInitialLayout,
  DEFAULT_MIN_ROW_SPAN,
  getMaxRowSpan,
  getMinColumnSpan,
  getMinRowSpan,
  layoutsEqual,
  type PlacedBoardItem,
  resolveBoardInteraction,
  resolveBoardRemoval,
  transformBoardItems,
} from './board-layout-engine'
import {
  BOARD_CONTEXT_KEY,
  BOARD_ITEM_CONTEXT_KEY,
  type BoardColumns,
  type BoardDensity,
  type BoardItemActions,
  type BoardItemDefinition,
  type BoardItemsChangeDetail,
} from './board-types'
import { cx } from './utils'

defineOptions({ name: 'Board' })

const TRANSITION_DURATION_MS = 200
const GRID_GAP: Record<BoardDensity, number> = { comfortable: 20, compact: 16 }
const ROWSPAN_HEIGHT: Record<BoardDensity, number> = { comfortable: 96, compact: 76 }

const BoardItemProvider = defineComponent({
  name: 'BoardItemProvider',
  props: {
    itemId: { type: String, required: true },
    removeItem: { type: Function as PropType<() => void>, required: true },
  },
  setup(p, { slots }) {
    provide(BOARD_ITEM_CONTEXT_KEY, {
      itemId: computed(() => p.itemId),
      removeItem: () => p.removeItem(),
    })
    return () => slots.default?.()
  },
})

const props = withDefaults(
  defineProps<{
    items: BoardItemDefinition<T>[]
    density?: BoardDensity
    rowHeight?: number
    gap?: number
    minRowSpan?: number
    maxRowSpan?: number
  }>(),
  {
    density: undefined,
    rowHeight: undefined,
    gap: undefined,
    minRowSpan: DEFAULT_MIN_ROW_SPAN,
    maxRowSpan: undefined,
  }
)

const emit = defineEmits<{
  (e: 'itemsChange', detail: BoardItemsChangeDetail<T>): void
}>()

const gridRef = ref<HTMLElement | null>(null)
const containerWidth = ref(1200)
const detectedCompact = ref(false)
const activeItemId = ref<string | null>(null)
const removingItemId = ref<string | null>(null)
const interactionMode = ref<'drag' | 'resize' | null>(null)
const enableTransitions = ref(false)

const baseLayout = ref<PlacedBoardItem[]>([])
const previewLayout = ref<PlacedBoardItem[] | null>(null)
const activeRect = ref<PlacedBoardItem | null>(null)

const floatingBox = ref<{ left: number; top: number; width: number; height: number } | null>(null)
const resizeBox = ref<{ left: number; top: number; width: number; height: number } | null>(null)

let resizeObserver: ResizeObserver | null = null
let transitionTimer: number | null = null
let removeTimer: number | null = null
let dragStartX = 0
let dragStartY = 0
let dragStartFixedLeft = 0
let dragStartFixedTop = 0
let dragStartRelLeft = 0
let dragStartRelTop = 0
let dragStartPixelW = 0
let dragStartPixelH = 0
let snapshotLayout: PlacedBoardItem[] = []
let snapshotActive: PlacedBoardItem | null = null

const effectiveDensity = computed<BoardDensity>(
  () => props.density ?? (detectedCompact.value ? 'compact' : 'comfortable')
)
const effectiveRowHeight = computed(() => props.rowHeight ?? ROWSPAN_HEIGHT[effectiveDensity.value])
const effectiveGap = computed(() => props.gap ?? GRID_GAP[effectiveDensity.value])

/** Official Cloudscape @cloudscape-design/board-components breakpoints (1 / 2 / 4 / 6 columns). */
const activeColumns = computed<BoardColumns>(() => {
  const w = containerWidth.value
  if (w < 688) return 1
  if (w < 912) return 2
  if (w < 2100) return 4
  return 6
})

const colWidthPx = computed(() => {
  const cols = activeColumns.value
  return Math.max(1, (containerWidth.value - effectiveGap.value * (cols - 1)) / cols)
})

function recomputeBaseLayout() {
  if (removingItemId.value !== null) return
  baseLayout.value = computeInitialLayout(
    props.items,
    activeColumns.value,
    props.minRowSpan,
    props.maxRowSpan
  )
}

watch(
  [() => props.items, activeColumns, () => props.minRowSpan, () => props.maxRowSpan],
  recomputeBaseLayout,
  { immediate: true, deep: true }
)

const currentLayout = computed(() => previewLayout.value ?? baseLayout.value)
const layoutMap = computed(() => new Map(currentLayout.value.map((p) => [p.id, p])))
const itemById = computed(() => new Map(props.items.map((item) => [item.id, item])))

const totalRows = computed(() => {
  let maxRow = 1
  for (const p of currentLayout.value) {
    maxRow = Math.max(maxRow, p.y + p.h)
  }
  return maxRow
})

const placeholderRows = computed(() => {
  if (!interactionMode.value) return 0
  const activeBottom = activeRect.value ? activeRect.value.y + activeRect.value.h : 0
  return Math.max(totalRows.value + 1, activeBottom + 1)
})

const placeholderCells = computed(() => {
  const rows = placeholderRows.value
  const cols = activeColumns.value
  if (rows <= 0) return []
  const ar = activeRect.value
  const cells: Array<{ key: string; isHover: boolean }> = []
  for (let r = 0; r < rows; r++) {
    for (let c = 0; c < cols; c++) {
      const isHover =
        ar !== null &&
        c >= ar.x &&
        c < ar.x + ar.w &&
        r >= ar.y &&
        r < ar.y + ar.h
      cells.push({ key: `${r}-${c}`, isHover })
    }
  }
  return cells
})

const canvasHeightPx = computed(() => {
  const rows = interactionMode.value ? placeholderRows.value : totalRows.value
  return rows * effectiveRowHeight.value + Math.max(0, rows - 1) * effectiveGap.value
})

const boardRootClass = computed(() =>
  cx(
    CSB.board.root,
    'cs-board-canvas',
    interactionMode.value === 'drag' && CSB['internal/global-drag-state-styles']['show-grab-cursor'],
    interactionMode.value === 'resize' && CSB['internal/global-drag-state-styles']['show-resize-cursor'],
    interactionMode.value !== null && CSB['internal/global-drag-state-styles']['disable-selection']
  )
)

const placeholdersClass = computed(() =>
  cx(
    CSB['internal/grid'].grid,
    effectiveDensity.value === 'compact' && CSB['internal/grid']['grid-compact'],
    CSB['internal/grid'][`columns-${activeColumns.value}`],
    'cs-board-placeholders'
  )
)

const placeholdersStyle = computed(() => {
  if (props.rowHeight === undefined && props.gap === undefined) return undefined
  return {
    gridAutoRows: `${effectiveRowHeight.value}px`,
    gap: `${effectiveGap.value}px`,
  }
})

function rectToPixels(rect: PlacedBoardItem) {
  const cw = colWidthPx.value
  const g = effectiveGap.value
  const rh = effectiveRowHeight.value
  return {
    left: rect.x * (cw + g),
    top: rect.y * (rh + g),
    width: rect.w * cw + Math.max(0, rect.w - 1) * g,
    height: rect.h * rh + Math.max(0, rect.h - 1) * g,
  }
}

function itemContainerClass(id: string) {
  const isActive = activeItemId.value === id
  const isDrag = isActive && interactionMode.value === 'drag'
  const isResize = isActive && interactionMode.value === 'resize'
  const isRemoved = removingItemId.value === id
  return cx(
    CSB['internal/item-container'].root,
    CSB['internal/item-container'].transformed,
    enableTransitions.value && !isActive && 'cs-board-in-transition',
    isDrag && 'cs-board-item-dragging',
    isResize && CSB['internal/item-container'].resized,
    isRemoved && CSB['internal/item-container'].removed,
    'cs-board-item-slot'
  )
}

function itemSlotStyle(id: string): Record<string, string> {
  if (removingItemId.value === id) return {}

  if (activeItemId.value === id && interactionMode.value === 'drag' && floatingBox.value) {
    const b = floatingBox.value
    return {
      position: 'absolute',
      left: '0px',
      top: '0px',
      width: `${b.width}px`,
      height: `${b.height}px`,
      transform: `translate3d(${b.left}px, ${b.top}px, 0)`,
      zIndex: '2000',
      pointerEvents: 'none',
      transition: 'none',
    }
  }

  if (activeItemId.value === id && interactionMode.value === 'resize' && resizeBox.value) {
    const b = resizeBox.value
    return {
      width: `${b.width}px`,
      height: `${b.height}px`,
      transform: `translate3d(${b.left}px, ${b.top}px, 0)`,
      zIndex: '2000',
      transition: 'none',
    }
  }

  const rect = layoutMap.value.get(id)
  if (!rect) return {}
  const px = rectToPixels(rect)
  return {
    width: `${px.width}px`,
    height: `${px.height}px`,
    transform: `translate3d(${px.left}px, ${px.top}px, 0)`,
  }
}

function clamp(n: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, n))
}

function onPointerMove(event: PointerEvent) {
  if (!interactionMode.value || !activeItemId.value || !snapshotActive) return

  const cols = activeColumns.value
  const cw = colWidthPx.value
  const g = effectiveGap.value
  const rh = effectiveRowHeight.value
  const dx = event.clientX - dragStartX
  const dy = event.clientY - dragStartY

  if (interactionMode.value === 'drag') {
    const fFixedLeft = dragStartFixedLeft + dx
    const fFixedTop = dragStartFixedTop + dy
    const gridRect = gridRef.value?.getBoundingClientRect()
    const relX = gridRect ? fFixedLeft - gridRect.left : dragStartRelLeft + dx
    const relY = gridRect ? fFixedTop - gridRect.top : dragStartRelTop + dy

    floatingBox.value = {
      left: relX,
      top: relY,
      width: dragStartPixelW,
      height: dragStartPixelH,
    }

    const targetX = clamp(Math.round(relX / (cw + g)), 0, cols - snapshotActive.w)
    const targetY = Math.max(0, Math.round(relY / (rh + g)))

    const res = resolveBoardInteraction(
      snapshotLayout,
      activeItemId.value,
      targetX,
      targetY,
      snapshotActive.w,
      snapshotActive.h,
      cols,
      'drag'
    )
    previewLayout.value = res.layout
    activeRect.value = res.activeRect
    return
  }

  if (interactionMode.value === 'resize') {
    const activeItem = itemById.value.get(activeItemId.value)
    const itemMinCols = activeItem ? getMinColumnSpan(activeItem, cols) : 1
    const itemMinRows = activeItem ? getMinRowSpan(activeItem, props.minRowSpan) : props.minRowSpan
    const itemMaxRows = activeItem
      ? getMaxRowSpan(activeItem, props.minRowSpan, props.maxRowSpan)
      : (props.maxRowSpan ?? Infinity)

    const minW = itemMinCols * cw + Math.max(0, itemMinCols - 1) * g
    const maxW = Math.max(minW, containerWidth.value - dragStartRelLeft)
    const minH = itemMinRows * rh + Math.max(0, itemMinRows - 1) * g
    const maxH = Number.isFinite(itemMaxRows)
      ? itemMaxRows * rh + Math.max(0, itemMaxRows - 1) * g
      : Infinity

    const liveW = clamp(dragStartPixelW + dx, minW, maxW)
    const liveH = clamp(dragStartPixelH + dy, minH, maxH)

    resizeBox.value = {
      left: dragStartRelLeft,
      top: dragStartRelTop,
      width: liveW,
      height: liveH,
    }

    const targetW = clamp(Math.round((liveW + g) / (cw + g)), itemMinCols, cols - snapshotActive.x)
    const targetH = clamp(Math.round((liveH + g) / (rh + g)), itemMinRows, itemMaxRows)

    const res = resolveBoardInteraction(
      snapshotLayout,
      activeItemId.value,
      snapshotActive.x,
      snapshotActive.y,
      targetW,
      targetH,
      cols,
      'resize'
    )
    previewLayout.value = res.layout
    activeRect.value = res.activeRect
  }
}

function stopInteraction(commit: boolean) {
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', onPointerUp)
  window.removeEventListener('pointercancel', onPointerCancel)

  if (commit && previewLayout.value && activeItemId.value && !layoutsEqual(snapshotLayout, previewLayout.value)) {
    const detail = transformBoardItems(props.items, previewLayout.value, activeColumns.value, {
      resizeTarget: interactionMode.value === 'resize' ? activeItemId.value : null,
      moveTarget: interactionMode.value === 'drag' ? activeItemId.value : null,
    })
    baseLayout.value = previewLayout.value
    emit('itemsChange', detail)
  }

  activeItemId.value = null
  interactionMode.value = null
  previewLayout.value = null
  activeRect.value = null
  floatingBox.value = null
  resizeBox.value = null
  snapshotLayout = []
  snapshotActive = null

  if (transitionTimer !== null) window.clearTimeout(transitionTimer)
  transitionTimer = window.setTimeout(() => {
    enableTransitions.value = false
    transitionTimer = null
  }, TRANSITION_DURATION_MS + 40)
}

function onPointerUp() {
  stopInteraction(true)
}

function onPointerCancel() {
  stopInteraction(false)
}

function beginInteraction(id: string, mode: 'drag' | 'resize', event: PointerEvent) {
  if (removingItemId.value !== null) return
  const placed = baseLayout.value.find((p) => p.id === id)
  if (!placed) return

  if (transitionTimer !== null) {
    window.clearTimeout(transitionTimer)
    transitionTimer = null
  }

  const slotEl = gridRef.value?.querySelector<HTMLElement>(`[data-board-item-id="${id}"]`)
  const px = rectToPixels(placed)
  const slotRect = slotEl?.getBoundingClientRect()

  snapshotLayout = baseLayout.value.map((p) => ({ ...p }))
  snapshotActive = { ...placed }

  dragStartX = event.clientX
  dragStartY = event.clientY
  dragStartRelLeft = px.left
  dragStartRelTop = px.top
  dragStartPixelW = slotRect?.width ?? px.width
  dragStartPixelH = slotRect?.height ?? px.height
  dragStartFixedLeft = slotRect?.left ?? 0
  dragStartFixedTop = slotRect?.top ?? 0

  activeItemId.value = id
  interactionMode.value = mode
  enableTransitions.value = true
  previewLayout.value = snapshotLayout
  activeRect.value = { ...placed }

  if (mode === 'drag') {
    floatingBox.value = {
      left: dragStartRelLeft,
      top: dragStartRelTop,
      width: dragStartPixelW,
      height: dragStartPixelH,
    }
  } else {
    resizeBox.value = {
      left: dragStartRelLeft,
      top: dragStartRelTop,
      width: dragStartPixelW,
      height: dragStartPixelH,
    }
  }

  window.addEventListener('pointermove', onPointerMove)
  window.addEventListener('pointerup', onPointerUp)
  window.addEventListener('pointercancel', onPointerCancel)
}

function startDrag(id: string, event: PointerEvent) {
  beginInteraction(id, 'drag', event)
}

function startResize(id: string, event: PointerEvent) {
  beginInteraction(id, 'resize', event)
}

function removeItem(id: string) {
  if (removingItemId.value !== null || interactionMode.value !== null) return
  const exists = props.items.some((it) => it.id === id)
  if (!exists) return

  const snapshotItems = props.items.slice()
  const cols = activeColumns.value
  const visualOrder = baseLayout.value
    .slice()
    .sort((a, b) => (a.y !== b.y ? a.y - b.y : a.x - b.x))
  const removedIndex = visualOrder.findIndex((p) => p.id === id)
  const removedSlot = gridRef.value?.querySelector<HTMLElement>(`[data-board-item-id="${id}"]`)
  const shouldRestoreFocus = Boolean(
    removedSlot && document.activeElement && removedSlot.contains(document.activeElement)
  )

  const removal = resolveBoardRemoval(baseLayout.value, id)
  removingItemId.value = id
  enableTransitions.value = true
  previewLayout.value = removal.layout

  if (removeTimer !== null) window.clearTimeout(removeTimer)
  removeTimer = window.setTimeout(async () => {
    removeTimer = null
    const detail = transformBoardItems(snapshotItems, removal.layout, cols, { removeTarget: id })
    removingItemId.value = null
    previewLayout.value = null
    enableTransitions.value = false
    baseLayout.value = computeInitialLayout(detail.items, activeColumns.value, props.minRowSpan, props.maxRowSpan)
    emit('itemsChange', detail)

    if (shouldRestoreFocus && detail.items.length > 0) {
      await nextTick()
      const nextIndex = removedIndex < detail.items.length ? removedIndex : detail.items.length - 1
      const targetId = detail.items[nextIndex]?.id
      if (targetId) {
        const handle = gridRef.value?.querySelector<HTMLElement>(
          `[data-board-item-id="${targetId}"] [data-board-drag-handle]`
        )
        handle?.focus()
      }
    }
  }, TRANSITION_DURATION_MS)
}

function getItemActions(id: string): BoardItemActions {
  return {
    removeItem: () => removeItem(id),
  }
}

provide(BOARD_CONTEXT_KEY, {
  activeItemId,
  isDragActive: computed(() => interactionMode.value !== null),
  startDrag,
  startResize,
})

onMounted(() => {
  const el = gridRef.value
  if (!el) return
  detectedCompact.value = el.closest('.awsui-compact-mode') !== null
  containerWidth.value = el.getBoundingClientRect().width || 1200
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect.width
      if (typeof w !== 'number' || w <= 0) return
      if (Math.abs(w - containerWidth.value) < 0.5) return
      if (interactionMode.value === null && removingItemId.value === null) {
        enableTransitions.value = false
      }
      containerWidth.value = w
    })
    resizeObserver.observe(el)
  }
})

onBeforeUnmount(() => {
  stopInteraction(false)
  if (transitionTimer !== null) {
    window.clearTimeout(transitionTimer)
    transitionTimer = null
  }
  if (removeTimer !== null) {
    window.clearTimeout(removeTimer)
    removeTimer = null
  }
  resizeObserver?.disconnect()
  resizeObserver = null
})
</script>

<template>
  <div v-if="items.length === 0" :class="CSB.board.empty">
    <slot name="empty" />
  </div>

  <div
    v-else
    ref="gridRef"
    :class="boardRootClass"
    :style="{ minHeight: `${canvasHeightPx}px` }"
  >
    <div
      v-if="interactionMode !== null"
      :class="placeholdersClass"
      :style="placeholdersStyle"
      aria-hidden="true"
    >
      <div
        v-for="cell in placeholderCells"
        :key="cell.key"
        :class="[
          CSB.board.placeholder,
          CSB.board['placeholder--active'],
          cell.isHover && CSB.board['placeholder--hover'],
          'cs-board-placeholder-cell',
        ]"
      />
    </div>

    <div
      v-for="(item, index) in items"
      :key="item.id"
      :data-board-item-id="item.id"
      :class="itemContainerClass(item.id)"
      :style="itemSlotStyle(item.id)"
    >
      <BoardItemProvider :item-id="item.id" :remove-item="() => removeItem(item.id)">
        <slot name="item" :item="item" :index="index" :actions="getItemActions(item.id)" />
      </BoardItemProvider>
    </div>
  </div>
</template>

<style scoped lang="scss">
.cs-board-canvas {
  position: relative;
  width: 100%;
  transition: min-height 200ms ease;
}

.cs-board-placeholders {
  position: relative;
  width: 100%;
  z-index: 0;
  pointer-events: none;
}

.cs-board-placeholder-cell {
  transition: background-color 120ms ease;
}

.cs-board-item-slot {
  left: 0;
  top: 0;
  will-change: transform;
  touch-action: auto;
}

.cs-board-item-slot.cs-board-in-transition {
  transition:
    transform 200ms cubic-bezier(0.2, 0, 0, 1),
    width 200ms cubic-bezier(0.2, 0, 0, 1),
    height 200ms cubic-bezier(0.2, 0, 0, 1) !important;
}

.cs-board-item-slot.cs-board-item-dragging {
  transition: none !important;
}
</style>
