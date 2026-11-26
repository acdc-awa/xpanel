import type { BoardItemDefinition, BoardItemsChangeDetail } from './board-types'

export const DEFAULT_MIN_COL_SPAN = 1
export const DEFAULT_MIN_ROW_SPAN = 2
export const DEFAULT_COL_SPAN = 2
export const DEFAULT_ROW_SPAN = 4

export interface PlacedBoardItem {
  id: string
  x: number
  y: number
  w: number
  h: number
}

export interface TransformItemsOptions {
  resizeTarget?: string | null
  moveTarget?: string | null
  removeTarget?: string | null
}

export function rectsOverlap(a: PlacedBoardItem, b: PlacedBoardItem): boolean {
  return a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y
}

function clamp(n: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, n))
}

export function getMinColumnSpan<T>(
  item: BoardItemDefinition<T>,
  cols: number,
  boardMinColSpan = DEFAULT_MIN_COL_SPAN
): number {
  const floor = Math.max(DEFAULT_MIN_COL_SPAN, boardMinColSpan)
  return Math.min(cols, Math.max(floor, item.definition?.minColumnSpan ?? 0))
}

export function getDefaultColumnSpan<T>(
  item: BoardItemDefinition<T>,
  cols: number,
  boardMinColSpan = DEFAULT_MIN_COL_SPAN
): number {
  const minSpan = getMinColumnSpan(item, cols, boardMinColSpan)
  return Math.min(cols, Math.max(minSpan, item.definition?.defaultColumnSpan ?? DEFAULT_COL_SPAN))
}

export function getMinRowSpan<T>(
  item: BoardItemDefinition<T>,
  boardMinRowSpan = DEFAULT_MIN_ROW_SPAN
): number {
  const floor = Math.max(DEFAULT_MIN_ROW_SPAN, boardMinRowSpan)
  return Math.max(floor, item.definition?.minRowSpan ?? 0)
}

export function getMaxRowSpan<T>(
  item: BoardItemDefinition<T>,
  boardMinRowSpan = DEFAULT_MIN_ROW_SPAN,
  boardMaxRowSpan?: number
): number {
  const minSpan = getMinRowSpan(item, boardMinRowSpan)
  if (typeof boardMaxRowSpan !== 'number' || !Number.isFinite(boardMaxRowSpan)) {
    return Infinity
  }
  return Math.max(minSpan, boardMaxRowSpan)
}

export function getDefaultRowSpan<T>(
  item: BoardItemDefinition<T>,
  boardMinRowSpan = DEFAULT_MIN_ROW_SPAN,
  boardMaxRowSpan?: number
): number {
  const minSpan = getMinRowSpan(item, boardMinRowSpan)
  const maxSpan = getMaxRowSpan(item, boardMinRowSpan, boardMaxRowSpan)
  return clamp(item.definition?.defaultRowSpan ?? DEFAULT_ROW_SPAN, minSpan, maxSpan)
}

function hasOverlapWithAny(rect: PlacedBoardItem, placed: PlacedBoardItem[]): boolean {
  for (const other of placed) {
    if (other.id !== rect.id && rectsOverlap(rect, other)) {
      return true
    }
  }
  return false
}

function compactUpward(items: PlacedBoardItem[], pinnedId?: string): PlacedBoardItem[] {
  const result = items.map((item) => ({ ...item }))
  const order = result
    .map((item, index) => ({ item, index }))
    .sort((a, b) => (a.item.y !== b.item.y ? a.item.y - b.item.y : a.item.x - b.item.x))

  for (const { index } of order) {
    const cur = result[index]
    if (cur.id === pinnedId) continue
    for (let y = 0; y < cur.y; y++) {
      const candidate: PlacedBoardItem = { ...cur, y }
      if (!hasOverlapWithAny(candidate, result)) {
        cur.y = y
        break
      }
    }
  }
  return result
}

function compactSingleUpward(item: PlacedBoardItem, others: PlacedBoardItem[]) {
  for (let y = 0; y < item.y; y++) {
    const candidate: PlacedBoardItem = { ...item, y }
    if (!hasOverlapWithAny(candidate, others)) {
      item.y = y
      break
    }
  }
}

export function computeInitialLayout<T>(
  items: readonly BoardItemDefinition<T>[],
  cols: number,
  minRowSpan = DEFAULT_MIN_ROW_SPAN,
  maxRowSpan?: number
): PlacedBoardItem[] {
  const placed: PlacedBoardItem[] = []

  for (const item of items) {
    const minW = getMinColumnSpan(item, cols)
    const defaultW = getDefaultColumnSpan(item, cols)
    const w = clamp(item.columnSpan ?? defaultW, minW, cols)

    const minH = getMinRowSpan(item, minRowSpan)
    const maxH = getMaxRowSpan(item, minRowSpan, maxRowSpan)
    const defaultH = getDefaultRowSpan(item, minRowSpan, maxRowSpan)
    const h = clamp(item.rowSpan ?? defaultH, minH, maxH)

    const savedX = item.columnOffset?.[cols]
    const savedY = item.rowOffset?.[cols]

    if (typeof savedX === 'number' && Number.isFinite(savedX)) {
      const candidate: PlacedBoardItem = {
        id: item.id,
        x: clamp(Math.round(savedX), 0, cols - w),
        y: typeof savedY === 'number' && Number.isFinite(savedY) ? Math.max(0, Math.round(savedY)) : 0,
        w,
        h,
      }
      let guard = 0
      while (hasOverlapWithAny(candidate, placed) && guard < 500) {
        candidate.y += 1
        guard++
      }
      placed.push(candidate)
      continue
    }

    let found: PlacedBoardItem | null = null
    for (let y = 0; y < 500 && !found; y++) {
      for (let x = 0; x <= cols - w; x++) {
        const candidate: PlacedBoardItem = { id: item.id, x, y, w, h }
        if (!hasOverlapWithAny(candidate, placed)) {
          found = candidate
          break
        }
      }
    }
    placed.push(found ?? { id: item.id, x: 0, y: placed.length * h, w, h })
  }

  return compactUpward(placed)
}

function placeWithCollision(
  cur: PlacedBoardItem,
  placed: PlacedBoardItem[],
  cols: number,
  allowHorizontalSlide: boolean,
  preferX: number
) {
  if (hasOverlapWithAny(cur, placed)) {
    if (allowHorizontalSlide) {
      let bestX: number | null = null
      let bestDist = Infinity
      for (let cx = 0; cx <= cols - cur.w; cx++) {
        const candidate: PlacedBoardItem = { ...cur, x: cx }
        if (!hasOverlapWithAny(candidate, placed)) {
          const dist = Math.abs(cx - preferX)
          if (dist < bestDist) {
            bestDist = dist
            bestX = cx
          }
        }
      }
      if (bestX !== null) {
        cur.x = bestX
        placed.push(cur)
        return
      }
    }

    let guard = 0
    while (hasOverlapWithAny(cur, placed) && guard < 500) {
      let maxBottom = cur.y + 1
      for (const p of placed) {
        if (rectsOverlap(cur, p)) {
          maxBottom = Math.max(maxBottom, p.y + p.h)
        }
      }
      cur.y = maxBottom
      guard++
    }
  }
  placed.push(cur)
}

export function resolveBoardInteraction(
  baseLayout: readonly PlacedBoardItem[],
  activeId: string,
  targetX: number,
  targetY: number,
  targetW: number,
  targetH: number,
  cols: number,
  mode: 'drag' | 'resize' = 'drag'
): { layout: PlacedBoardItem[]; activeRect: PlacedBoardItem; totalRows: number } {
  const origActive = baseLayout.find((i) => i.id === activeId)
  const w = clamp(targetW, 1, cols)
  const h = Math.max(1, targetH)
  const activeRect: PlacedBoardItem = {
    id: activeId,
    x: clamp(targetX, 0, cols - w),
    y: Math.max(0, targetY),
    w,
    h,
  }

  const others = baseLayout
    .filter((i) => i.id !== activeId)
    .map((i) => ({ ...i }))
    .sort((a, b) => (a.y !== b.y ? a.y - b.y : a.x - b.x))

  const preferX = origActive ? origActive.x : activeRect.x
  let compacted: PlacedBoardItem[]

  if (mode === 'drag' && origActive && activeRect.y > origActive.y) {
    // Dragging downward: let items whose midpoint we crossed float up above us first.
    const activeMidY = activeRect.y + activeRect.h / 2
    const aboveCandidates: PlacedBoardItem[] = []
    const belowCandidates: PlacedBoardItem[] = []

    for (const item of others) {
      const itemMidY = item.y + item.h / 2
      if (itemMidY <= activeMidY || item.y + item.h <= activeRect.y) {
        aboveCandidates.push({ ...item })
      } else {
        belowCandidates.push({ ...item })
      }
    }

    const placed: PlacedBoardItem[] = []
    for (const item of aboveCandidates) {
      for (let y = 0; y < 500; y++) {
        const candidate: PlacedBoardItem = { ...item, y }
        if (!hasOverlapWithAny(candidate, placed)) {
          item.y = y
          break
        }
      }
      placed.push(item)
    }

    let guard = 0
    while (hasOverlapWithAny(activeRect, placed) && guard < 500) {
      let maxBottom = activeRect.y + 1
      for (const p of placed) {
        if (rectsOverlap(activeRect, p)) {
          maxBottom = Math.max(maxBottom, p.y + p.h)
        }
      }
      activeRect.y = maxBottom
      guard++
    }
    compactSingleUpward(activeRect, placed)
    placed.push(activeRect)

    for (const item of belowCandidates) {
      placeWithCollision(item, placed, cols, true, preferX)
    }

    compacted = compactUpward(placed, activeId)
    const activePlaced = compacted.find((i) => i.id === activeId)!
    compactSingleUpward(activePlaced, compacted)
  } else {
    const placed: PlacedBoardItem[] = [activeRect]
    for (const item of others) {
      placeWithCollision(item, placed, cols, mode === 'drag', preferX)
    }
    compacted = compactUpward(placed, activeId)
    if (mode === 'drag') {
      const activePlaced = compacted.find((i) => i.id === activeId)!
      compactSingleUpward(activePlaced, compacted)
    }
  }

  const activeFinal = compacted.find((i) => i.id === activeId)!
  let totalRows = 1
  for (const p of compacted) {
    totalRows = Math.max(totalRows, p.y + p.h)
  }

  return {
    layout: compacted,
    activeRect: { ...activeFinal },
    totalRows,
  }
}

export function resolveBoardRemoval(
  baseLayout: readonly PlacedBoardItem[],
  removedId: string
): { layout: PlacedBoardItem[]; totalRows: number } {
  const remaining = baseLayout.filter((i) => i.id !== removedId).map((i) => ({ ...i }))
  const compacted = compactUpward(remaining)
  let totalRows = 0
  for (const p of compacted) {
    totalRows = Math.max(totalRows, p.y + p.h)
  }
  return { layout: compacted, totalRows }
}

export function layoutsEqual(a: readonly PlacedBoardItem[], b: readonly PlacedBoardItem[]): boolean {
  if (a.length !== b.length) return false
  const mapB = new Map(b.map((item) => [item.id, item]))
  for (const itemA of a) {
    const itemB = mapB.get(itemA.id)
    if (!itemB) return false
    if (itemA.x !== itemB.x || itemA.y !== itemB.y || itemA.w !== itemB.w || itemA.h !== itemB.h) {
      return false
    }
  }
  return true
}

/**
 * Produces updated items following official Cloudscape `transformItems` semantics:
 * - Never overwrites `columnSpan` / `rowSpan` on reorder or for non-resized items.
 * - Updates `columnSpan` / `rowSpan` only for `resizeTarget`.
 * - Invalidates other-column `columnOffset` / `rowOffset` from the first changed index onward.
 */
export function transformBoardItems<T>(
  sourceItems: readonly BoardItemDefinition<T>[],
  layout: readonly PlacedBoardItem[],
  cols: number,
  options: TransformItemsOptions = {}
): BoardItemsChangeDetail<T> {
  const { resizeTarget = null, moveTarget = null, removeTarget = null } = options
  const removedItem = removeTarget ? sourceItems.find((it) => it.id === removeTarget) : undefined
  const remainingSource = removeTarget ? sourceItems.filter((it) => it.id !== removeTarget) : sourceItems
  const itemById = new Map(remainingSource.map((item) => [item.id, item]))

  const sortedLayout = layout
    .filter((p) => p.id !== removeTarget && itemById.has(p.id))
    .slice()
    .sort((a, b) => (a.y !== b.y ? a.y - b.y : a.x - b.x))

  let changeFromIndex = sortedLayout.findIndex(
    ({ id }, index) => id !== remainingSource[index]?.id || id === resizeTarget
  )
  if (changeFromIndex === -1) {
    changeFromIndex = sortedLayout.length
  }

  const items: BoardItemDefinition<T>[] = []
  for (let index = 0; index < sortedLayout.length; index++) {
    const p = sortedLayout[index]
    const orig = itemById.get(p.id)
    if (!orig) continue

    const item: BoardItemDefinition<T> = { ...orig }
    if (index >= changeFromIndex) {
      item.columnOffset = undefined
      item.rowOffset = undefined
    }
    item.columnOffset = { ...(item.columnOffset ?? {}), [cols]: p.x }
    item.rowOffset = { ...(item.rowOffset ?? {}), [cols]: p.y }

    if (item.id === resizeTarget) {
      item.columnSpan = p.w
      item.rowSpan = p.h
    }

    items.push(item)
  }

  return {
    items,
    removedItem,
    resizedItem: resizeTarget ? items.find((it) => it.id === resizeTarget) : undefined,
    movedItem: moveTarget ? items.find((it) => it.id === moveTarget) : undefined,
  }
}

export function applyLayoutToItems<T>(
  items: readonly BoardItemDefinition<T>[],
  layout: readonly PlacedBoardItem[],
  cols: number,
  resizeTarget: string | null = null
): BoardItemDefinition<T>[] {
  return transformBoardItems(items, layout, cols, { resizeTarget }).items
}
