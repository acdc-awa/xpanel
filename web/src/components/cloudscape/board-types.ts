import type { InjectionKey, Ref } from 'vue'

export type BoardColumns = 1 | 2 | 4 | 6
export type BoardDensity = 'comfortable' | 'compact'

export interface BoardItemSizeDefinition {
  minRowSpan?: number
  minColumnSpan?: number
  defaultRowSpan?: number
  defaultColumnSpan?: number
}

export interface BoardItemDefinition<T = Record<string, unknown>> {
  id: string
  columnSpan?: number
  rowSpan?: number
  columnOffset?: Record<number, number>
  rowOffset?: Record<number, number>
  definition?: BoardItemSizeDefinition
  data: T
}

export interface BoardItemActions {
  removeItem: () => void
}

export interface BoardItemsChangeDetail<T = Record<string, unknown>> {
  items: BoardItemDefinition<T>[]
  movedItem?: BoardItemDefinition<T>
  resizedItem?: BoardItemDefinition<T>
  addedItem?: BoardItemDefinition<T>
  removedItem?: BoardItemDefinition<T>
}

export interface BoardItemI18nStrings {
  dragHandleAriaLabel: string
  dragHandleAriaDescription?: string
  resizeHandleAriaLabel: string
  resizeHandleAriaDescription?: string
  dragHandleTooltipText?: string
  resizeHandleTooltipText?: string
}

export interface BoardContext {
  activeItemId: Ref<string | null>
  isDragActive: Ref<boolean>
  startDrag: (id: string, event: PointerEvent) => void
  startResize: (id: string, event: PointerEvent) => void
}

export interface BoardItemScopeContext {
  itemId: Ref<string>
  removeItem: () => void
}

export const BOARD_CONTEXT_KEY: InjectionKey<BoardContext> = Symbol('cs-board-context')
export const BOARD_ITEM_CONTEXT_KEY: InjectionKey<BoardItemScopeContext> = Symbol('cs-board-item-context')
