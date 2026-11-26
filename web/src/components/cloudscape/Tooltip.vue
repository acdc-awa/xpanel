<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { CS } from './classes'
import { pushOverlay } from './overlay-stack'
import { cx } from './utils'

type LegacyPlacement = 'top' | 'top-start' | 'top-end' | 'bottom' | 'left' | 'right'
type OfficialPosition = 'top' | 'right' | 'bottom' | 'left'
type InternalPosition =
  | 'top-center'
  | 'top-right'
  | 'top-left'
  | 'bottom-center'
  | 'bottom-right'
  | 'bottom-left'
  | 'right-top'
  | 'right-bottom'
  | 'left-top'
  | 'left-bottom'

const POPOVER_CSS = {
  container: 'awsui_container_xjuzf_19x1k_190',
  refresh: 'awsui_refresh_xjuzf_19x1k_385',
  containerArrow: 'awsui_container-arrow_xjuzf_19x1k_201',
  containerBody: 'awsui_container-body_xjuzf_19x1k_222',
  sizeMedium: 'awsui_container-body-size-medium_xjuzf_19x1k_274',
  body: 'awsui_body_xjuzf_19x1k_83',
  content: 'awsui_content_xjuzf_19x1k_173',
  arrow: 'awsui_arrow_xjuzf_19x1k_13',
  arrowOuter: 'awsui_arrow-outer_xjuzf_19x1k_17',
  arrowInner: 'awsui_arrow-inner_xjuzf_19x1k_17',
  containerArrowPos: {
    'top-center': 'awsui_container-arrow-position-top-center_xjuzf_19x1k_206',
    'top-right': 'awsui_container-arrow-position-top-right_xjuzf_19x1k_206',
    'top-left': 'awsui_container-arrow-position-top-left_xjuzf_19x1k_206',
    'bottom-center': 'awsui_container-arrow-position-bottom-center_xjuzf_19x1k_201',
    'bottom-right': 'awsui_container-arrow-position-bottom-right_xjuzf_19x1k_201',
    'bottom-left': 'awsui_container-arrow-position-bottom-left_xjuzf_19x1k_201',
    'right-top': 'awsui_container-arrow-position-right-top_xjuzf_19x1k_211',
    'right-bottom': 'awsui_container-arrow-position-right-bottom_xjuzf_19x1k_211',
    'left-top': 'awsui_container-arrow-position-left-top_xjuzf_19x1k_216',
    'left-bottom': 'awsui_container-arrow-position-left-bottom_xjuzf_19x1k_216',
  } as Record<InternalPosition, string>,
  arrowPos: {
    'top-center': 'awsui_arrow-position-top-center_xjuzf_19x1k_65',
    'top-right': 'awsui_arrow-position-top-right_xjuzf_19x1k_65',
    'top-left': 'awsui_arrow-position-top-left_xjuzf_19x1k_65',
    'bottom-center': 'awsui_arrow-position-bottom-center_xjuzf_19x1k_68',
    'bottom-right': 'awsui_arrow-position-bottom-right_xjuzf_19x1k_68',
    'bottom-left': 'awsui_arrow-position-bottom-left_xjuzf_19x1k_68',
    'right-top': 'awsui_arrow-position-right-top_xjuzf_19x1k_59',
    'right-bottom': 'awsui_arrow-position-right-bottom_xjuzf_19x1k_59',
    'left-top': 'awsui_arrow-position-left-top_xjuzf_19x1k_62',
    'left-bottom': 'awsui_arrow-position-left-bottom_xjuzf_19x1k_62',
  } as Record<InternalPosition, string>,
}
const TOOLTIP_PUBLIC_ROOT = 'awsui_root_1r4p6_1r38l_9'

const ARROW_OFFSET = 12
const ARROW_WIDTH = 20
const ARROW_HEIGHT = 10

const PRIORITY_MAPPING: Record<OfficialPosition, InternalPosition[]> = {
  top: [
    'top-center',
    'top-right',
    'top-left',
    'bottom-center',
    'bottom-right',
    'bottom-left',
    'right-top',
    'right-bottom',
    'left-top',
    'left-bottom',
  ],
  bottom: [
    'bottom-center',
    'bottom-right',
    'bottom-left',
    'top-center',
    'top-right',
    'top-left',
    'right-top',
    'right-bottom',
    'left-top',
    'left-bottom',
  ],
  left: [
    'left-top',
    'left-bottom',
    'right-top',
    'right-bottom',
    'bottom-center',
    'top-center',
    'bottom-left',
    'top-left',
    'bottom-right',
    'top-right',
  ],
  right: [
    'right-top',
    'right-bottom',
    'left-top',
    'left-bottom',
    'bottom-center',
    'top-center',
    'bottom-right',
    'top-right',
    'bottom-left',
    'top-left',
  ],
}

function calcRect(pos: InternalPosition, trigger: DOMRect, bodyW: number, bodyH: number) {
  const cxTrigger = trigger.left + trigger.width / 2
  const cyTrigger = trigger.top + trigger.height / 2
  switch (pos) {
    case 'top-center':
      return { top: trigger.top - bodyH - ARROW_HEIGHT, left: cxTrigger - bodyW / 2 }
    case 'top-right':
      return { top: trigger.top - bodyH - ARROW_HEIGHT, left: cxTrigger - ARROW_OFFSET - ARROW_WIDTH / 2 }
    case 'top-left':
      return { top: trigger.top - bodyH - ARROW_HEIGHT, left: cxTrigger + ARROW_OFFSET + ARROW_WIDTH / 2 - bodyW }
    case 'bottom-center':
      return { top: trigger.bottom + ARROW_HEIGHT, left: cxTrigger - bodyW / 2 }
    case 'bottom-right':
      return { top: trigger.bottom + ARROW_HEIGHT, left: cxTrigger - ARROW_OFFSET - ARROW_WIDTH / 2 }
    case 'bottom-left':
      return { top: trigger.bottom + ARROW_HEIGHT, left: cxTrigger + ARROW_OFFSET + ARROW_WIDTH / 2 - bodyW }
    case 'right-top':
      return { top: cyTrigger - ARROW_OFFSET - ARROW_HEIGHT, left: trigger.right + ARROW_HEIGHT }
    case 'right-bottom':
      return { top: cyTrigger - bodyH + ARROW_OFFSET + ARROW_HEIGHT, left: trigger.right + ARROW_HEIGHT }
    case 'left-top':
      return { top: cyTrigger - ARROW_OFFSET - ARROW_HEIGHT, left: trigger.left - bodyW - ARROW_HEIGHT }
    case 'left-bottom':
      return { top: cyTrigger - bodyH + ARROW_OFFSET + ARROW_HEIGHT, left: trigger.left - bodyW - ARROW_HEIGHT }
  }
}

const props = withDefaults(
  defineProps<{
    content?: string
    position?: OfficialPosition
    placement?: LegacyPlacement
    showDelay?: number
    hideDelay?: number
    disabled?: boolean
  }>(),
  {
    content: '',
    position: undefined,
    placement: 'top',
    showDelay: 150,
    hideDelay: 0,
    disabled: false,
  }
)

const emit = defineEmits<{
  (e: 'escape'): void
}>()

defineOptions({ inheritAttrs: false })

const tooltipId = useId()
const triggerRef = ref<HTMLElement | null>(null)
const containerRef = ref<HTMLElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
const open = ref(false)
const internalPosition = ref<InternalPosition>('top-center')
const tooltipStyle = ref<Record<string, string>>({})
let showTimer: ReturnType<typeof setTimeout> | undefined
let hideTimer: ReturnType<typeof setTimeout> | undefined
let describedTarget: HTMLElement | null = null

const preferredCandidates = computed<InternalPosition[]>(() => {
  if (props.position) return PRIORITY_MAPPING[props.position]
  if (props.placement === 'top-start') {
    return ['top-right', ...PRIORITY_MAPPING.top.filter((p) => p !== 'top-right')]
  }
  if (props.placement === 'top-end') {
    return ['top-left', ...PRIORITY_MAPPING.top.filter((p) => p !== 'top-left')]
  }
  return PRIORITY_MAPPING[props.placement] ?? PRIORITY_MAPPING.top
})

function updatePosition() {
  const trigger = triggerRef.value
  const body = bodyRef.value
  if (!trigger || !body) return

  const trackEl = (trigger.firstElementChild as HTMLElement | null) ?? trigger
  const triggerRect = trackEl.getBoundingClientRect()
  const bodyW = body.offsetWidth
  const bodyH = body.offsetHeight
  const margin = 8
  const vw = window.innerWidth
  const vh = window.innerHeight

  let chosen: InternalPosition = preferredCandidates.value[0]
  let chosenCoords = calcRect(chosen, triggerRect, bodyW, bodyH)
  let bestArea = -1

  for (const candidate of preferredCandidates.value) {
    const coords = calcRect(candidate, triggerRect, bodyW, bodyH)
    const fitsFully =
      coords.left >= margin &&
      coords.left + bodyW <= vw - margin &&
      coords.top >= margin &&
      coords.top + bodyH <= vh - margin
    if (fitsFully) {
      chosen = candidate
      chosenCoords = coords
      break
    }
    const ix1 = Math.max(margin, coords.left)
    const iy1 = Math.max(margin, coords.top)
    const ix2 = Math.min(vw - margin, coords.left + bodyW)
    const iy2 = Math.min(vh - margin, coords.top + bodyH)
    const area = ix2 > ix1 && iy2 > iy1 ? (ix2 - ix1) * (iy2 - iy1) : 0
    if (area > bestArea) {
      bestArea = area
      chosen = candidate
      chosenCoords = coords
    }
  }

  const clampedLeft = Math.min(Math.max(margin, chosenCoords.left), Math.max(margin, vw - bodyW - margin))
  const clampedTop = Math.min(Math.max(margin, chosenCoords.top), Math.max(margin, vh - bodyH - margin))

  internalPosition.value = chosen
  tooltipStyle.value = {
    position: 'fixed',
    insetInlineStart: `${clampedLeft}px`,
    insetBlockStart: `${clampedTop}px`,
    zIndex: '9000',
  }
}

function attachAriaDescribedby() {
  const root = triggerRef.value
  if (!root) return
  const target =
    root.querySelector<HTMLElement>(
      'button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])'
    ) ?? root
  const existing = target.getAttribute('aria-describedby')
  const ids = existing ? existing.split(/\s+/).filter(Boolean) : []
  if (!ids.includes(tooltipId)) {
    ids.push(tooltipId)
    target.setAttribute('aria-describedby', ids.join(' '))
  }
  describedTarget = target
}

function detachAriaDescribedby() {
  if (!describedTarget) return
  const existing = describedTarget.getAttribute('aria-describedby')
  if (existing) {
    const remaining = existing
      .split(/\s+/)
      .filter((id) => id && id !== tooltipId)
    if (remaining.length) {
      describedTarget.setAttribute('aria-describedby', remaining.join(' '))
    } else {
      describedTarget.removeAttribute('aria-describedby')
    }
  }
  describedTarget = null
}

function bindPositionListeners() {
  window.addEventListener('scroll', updatePosition, true)
  window.addEventListener('resize', updatePosition)
}

function unbindPositionListeners() {
  window.removeEventListener('scroll', updatePosition, true)
  window.removeEventListener('resize', updatePosition)
}

function show() {
  if (props.disabled || (!props.content && !$slots.content)) return
  clearTimeout(hideTimer)
  clearTimeout(showTimer)
  showTimer = setTimeout(async () => {
    open.value = true
    await nextTick()
    attachAriaDescribedby()
    updatePosition()
    bindPositionListeners()
  }, props.showDelay)
}

function hideImmediate() {
  clearTimeout(showTimer)
  clearTimeout(hideTimer)
  open.value = false
}

function hide() {
  clearTimeout(showTimer)
  clearTimeout(hideTimer)
  hideTimer = setTimeout(() => {
    open.value = false
  }, props.hideDelay)
}

const $slots = defineSlots<{
  default?: () => unknown
  content?: () => unknown
}>()

let popOverlay: (() => void) | null = null

watch(open, (value) => {
  if (value) {
    if (!popOverlay) {
      popOverlay = pushOverlay(() => {
        emit('escape')
        hideImmediate()
      })
    }
  } else {
    popOverlay?.()
    popOverlay = null
    unbindPositionListeners()
    detachAriaDescribedby()
  }
})

onBeforeUnmount(() => {
  clearTimeout(showTimer)
  clearTimeout(hideTimer)
  popOverlay?.()
  popOverlay = null
  unbindPositionListeners()
  detachAriaDescribedby()
})
</script>

<template>
  <span
    ref="triggerRef"
    class="cs-tooltip-trigger"
    v-bind="$attrs"
    @mouseenter="show"
    @mouseleave="hide"
    @focusin="show"
    @focusout="hide"
  >
    <slot />
    <!-- Teleport 留在 trigger 内部，保持单根组件属性/作用域样式透传 -->
    <Teleport to="body">
      <div
        v-if="open"
        :id="tooltipId"
        :class="cx(TOOLTIP_PUBLIC_ROOT, CS['internal/components/tooltip'].root)"
        role="tooltip"
      >
        <div
          ref="containerRef"
          :class="cx(POPOVER_CSS.container, POPOVER_CSS.refresh, 'cs-tooltip-container')"
          :style="tooltipStyle"
        >
          <div
            :class="cx(POPOVER_CSS.containerArrow, POPOVER_CSS.containerArrowPos[internalPosition])"
            aria-hidden="true"
          >
            <div :class="cx(POPOVER_CSS.arrow, POPOVER_CSS.arrowPos[internalPosition])">
              <div :class="POPOVER_CSS.arrowOuter" />
              <div :class="cx(POPOVER_CSS.arrowInner, POPOVER_CSS.refresh)" />
            </div>
          </div>
          <div
            ref="bodyRef"
            :class="cx(POPOVER_CSS.containerBody, POPOVER_CSS.sizeMedium, 'cs-tooltip-body')"
          >
            <div :class="cx(POPOVER_CSS.body, 'cs-tooltip-inner')">
              <div :class="POPOVER_CSS.content">
                <slot name="content">{{ content }}</slot>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </span>
</template>

<style scoped>
.cs-tooltip-trigger {
  display: inline-flex;
  align-items: center;
}

.cs-tooltip-container {
  pointer-events: none;
}

.cs-tooltip-body {
  max-inline-size: min(310px, calc(100vw - 16px));
}

.cs-tooltip-inner {
  padding-block: 8px;
  padding-inline: 12px;
}
</style>
