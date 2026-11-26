<script setup lang="ts">
import { computed, inject, useSlots } from 'vue'
import Container from './Container.vue'
import Icon from './Icon.vue'
import { CSB } from './board-classes'
import {
  BOARD_CONTEXT_KEY,
  BOARD_ITEM_CONTEXT_KEY,
  type BoardItemI18nStrings,
} from './board-types'
import { cx } from './utils'

defineOptions({ name: 'BoardItem' })

const props = withDefaults(
  defineProps<{
    itemId?: string
    disableContentPaddings?: boolean
    dragAriaLabel?: string
    resizeAriaLabel?: string
    i18nStrings?: BoardItemI18nStrings
  }>(),
  {
    itemId: undefined,
    disableContentPaddings: false,
    dragAriaLabel: undefined,
    resizeAriaLabel: undefined,
    i18nStrings: undefined,
  }
)

const slots = useSlots()
const boardCtx = inject(BOARD_CONTEXT_KEY, null)
const itemScopeCtx = inject(BOARD_ITEM_CONTEXT_KEY, null)

const uid = Math.random().toString(36).slice(2)
const dragDescId = `cs-board-drag-desc-${uid}`
const resizeDescId = `cs-board-resize-desc-${uid}`

const resolvedItemId = computed(() => props.itemId ?? itemScopeCtx?.itemId.value ?? '')
const isActive = computed(
  () => resolvedItemId.value !== '' && boardCtx?.activeItemId.value === resolvedItemId.value
)
const isDragActive = computed(() => boardCtx?.isDragActive.value ?? false)

const resolvedDragAriaLabel = computed(
  () => props.i18nStrings?.dragHandleAriaLabel ?? props.dragAriaLabel ?? 'Move item'
)
const resolvedResizeAriaLabel = computed(
  () => props.i18nStrings?.resizeHandleAriaLabel ?? props.resizeAriaLabel ?? 'Resize item'
)
const dragAriaDescription = computed(() => props.i18nStrings?.dragHandleAriaDescription)
const resizeAriaDescription = computed(() => props.i18nStrings?.resizeHandleAriaDescription)
const dragTooltipText = computed(() =>
  isDragActive.value ? undefined : props.i18nStrings?.dragHandleTooltipText
)
const resizeTooltipText = computed(() =>
  isDragActive.value ? undefined : props.i18nStrings?.resizeHandleTooltipText
)

const containerClass = computed(() =>
  cx(
    CSB['board-item']['container-override'],
    isActive.value && CSB['board-item'].active,
    'cs-board-item-container'
  )
)

function onDragPointerDown(event: PointerEvent) {
  if (event.button !== 0 || !resolvedItemId.value) return
  event.preventDefault()
  boardCtx?.startDrag(resolvedItemId.value, event)
}

function onResizePointerDown(event: PointerEvent) {
  if (event.button !== 0 || !resolvedItemId.value) return
  event.preventDefault()
  boardCtx?.startResize(resolvedItemId.value, event)
}
</script>

<template>
  <div :class="CSB['board-item'].root">
    <Container
      :class="containerClass"
      fit-height
      disable-header-paddings
      :disable-content-paddings="disableContentPaddings"
    >
      <template #header>
        <div :class="cx(CSB['board-item'].header, CSB['board-item'].refresh, 'cs-board-item-header')">
          <div :class="cx(CSB['board-item'].handle, CSB['board-item'].fixed)">
            <button
              type="button"
              data-board-drag-handle
              :class="cx(CSB['internal/drag-handle'].handle, isActive && CSB['internal/drag-handle'].active)"
              :aria-label="resolvedDragAriaLabel"
              :aria-describedby="dragAriaDescription ? dragDescId : undefined"
              :title="dragTooltipText"
              @pointerdown="onDragPointerDown"
            >
              <Icon name="drag-indicator" />
            </button>
          </div>

          <div :class="cx(CSB['board-item']['header-content'], CSB['board-item'].flexible, 'cs-board-item-title')">
            <slot name="header" />
          </div>

          <div
            v-if="slots.settings"
            :class="cx(CSB['board-item'].settings, CSB['board-item'].fixed)"
          >
            <slot name="settings" />
          </div>
        </div>
      </template>

      <div class="cs-board-item-body">
        <slot />
      </div>

      <template v-if="slots.footer" #footer>
        <slot name="footer" />
      </template>

      <div :class="cx(CSB['board-item'].resizer, 'cs-board-item-resizer')">
        <button
          type="button"
          :class="cx(CSB['internal/resize-handle'].handle, isActive && CSB['internal/resize-handle'].active)"
          :aria-label="resolvedResizeAriaLabel"
          :aria-describedby="resizeAriaDescription ? resizeDescId : undefined"
          :title="resizeTooltipText"
          @pointerdown="onResizePointerDown"
        >
          <Icon name="resize-area" />
        </button>
      </div>
    </Container>

    <span v-if="dragAriaDescription" :id="dragDescId" :class="CSB['internal/screenreader-only'].root">
      {{ dragAriaDescription }}
    </span>
    <span v-if="resizeAriaDescription" :id="resizeDescId" :class="CSB['internal/screenreader-only'].root">
      {{ resizeAriaDescription }}
    </span>
  </div>
</template>

<style scoped lang="scss">
.cs-board-item-container {
  position: relative;
  height: 100%;
}

.cs-board-item-header {
  align-items: flex-start;
  gap: 4px;
}

.cs-board-item-title {
  min-width: 0;
}

.cs-board-item-body {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.cs-board-item-resizer {
  z-index: 3;
}
</style>
