<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, useSlots, watch } from 'vue'
import Button from './Button.vue'
import { pushOverlay } from './overlay-stack'
import { cx } from './utils'

type LegacyPlacement =
  | 'top'
  | 'top-start'
  | 'top-end'
  | 'bottom'
  | 'bottom-start'
  | 'bottom-end'
  | 'left'
  | 'right'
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
  root: 'awsui_root_xjuzf_19x1k_412',
  noWrap: 'awsui_no-wrap_xjuzf_19x1k_444',
  trigger: 'awsui_trigger_xjuzf_19x1k_447',
  triggerTypeText: 'awsui_trigger-type-text_xjuzf_19x1k_447',
  triggerTypeTextInline: 'awsui_trigger-type-text-inline_xjuzf_19x1k_447',
  overflowEllipsis: 'awsui_overflow-ellipsis_xjuzf_19x1k_447',
  popoverInlineContent: 'awsui_popover-inline-content_xjuzf_19x1k_563',
  container: 'awsui_container_xjuzf_19x1k_190',
  refresh: 'awsui_refresh_xjuzf_19x1k_385',
  containerArrow: 'awsui_container-arrow_xjuzf_19x1k_201',
  containerBody: 'awsui_container-body_xjuzf_19x1k_222',
  fixedWidth: 'awsui_fixed-width_xjuzf_19x1k_270',
  sizeMap: {
    small: 'awsui_container-body-size-small_xjuzf_19x1k_267',
    medium: 'awsui_container-body-size-medium_xjuzf_19x1k_274',
    large: 'awsui_container-body-size-large_xjuzf_19x1k_281',
  },
  body: 'awsui_body_xjuzf_19x1k_83',
  bodyOverflowVisible: 'awsui_body-overflow-visible_xjuzf_19x1k_119',
  hasDismiss: 'awsui_has-dismiss_xjuzf_19x1k_127',
  dismiss: 'awsui_dismiss_xjuzf_19x1k_132',
  dismissControl: 'awsui_dismiss-control_xjuzf_19x1k_140',
  headerRow: 'awsui_header-row_xjuzf_19x1k_144',
  header: 'awsui_header_xjuzf_19x1k_144',
  content: 'awsui_content_xjuzf_19x1k_173',
  contentOverflowVisible: 'awsui_content-overflow-visible_xjuzf_19x1k_182',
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

function calcRect(pos: InternalPosition, trigger: DOMRect, bodyW: number, bodyH: number, arrowGap: number) {
  const cxTrigger = trigger.left + trigger.width / 2
  const cyTrigger = trigger.top + trigger.height / 2
  switch (pos) {
    case 'top-center':
      return { top: trigger.top - bodyH - arrowGap, left: cxTrigger - bodyW / 2 }
    case 'top-right':
      return { top: trigger.top - bodyH - arrowGap, left: cxTrigger - ARROW_OFFSET - ARROW_WIDTH / 2 }
    case 'top-left':
      return { top: trigger.top - bodyH - arrowGap, left: cxTrigger + ARROW_OFFSET + ARROW_WIDTH / 2 - bodyW }
    case 'bottom-center':
      return { top: trigger.bottom + arrowGap, left: cxTrigger - bodyW / 2 }
    case 'bottom-right':
      return { top: trigger.bottom + arrowGap, left: cxTrigger - ARROW_OFFSET - ARROW_WIDTH / 2 }
    case 'bottom-left':
      return { top: trigger.bottom + arrowGap, left: cxTrigger + ARROW_OFFSET + ARROW_WIDTH / 2 - bodyW }
    case 'right-top':
      return { top: cyTrigger - ARROW_OFFSET - arrowGap, left: trigger.right + arrowGap }
    case 'right-bottom':
      return { top: cyTrigger - bodyH + ARROW_OFFSET + arrowGap, left: trigger.right + arrowGap }
    case 'left-top':
      return { top: cyTrigger - ARROW_OFFSET - arrowGap, left: trigger.left - bodyW - arrowGap }
    case 'left-bottom':
      return { top: cyTrigger - bodyH + ARROW_OFFSET + arrowGap, left: trigger.left - bodyW - arrowGap }
  }
}

const props = withDefaults(
  defineProps<{
    /** 受控显隐；不传时按官方 Popover 语义内部自管。 */
    visible?: boolean
    position?: OfficialPosition
    /** 兼容旧版定位 prop。 */
    placement?: LegacyPlacement
    size?: 'small' | 'medium' | 'large'
    fixedWidth?: boolean
    width?: number | string
    triggerType?: 'text' | 'text-inline' | 'custom'
    triggerAriaLabel?: string
    wrapTriggerText?: boolean
    header?: string
    content?: string
    dismissButton?: boolean
    dismissAriaLabel?: string
    trigger?: 'click' | 'manual'
    offset?: number
    renderWithPortal?: boolean
    zIndex?: number
  }>(),
  {
    visible: undefined,
    position: undefined,
    placement: undefined,
    size: 'medium',
    fixedWidth: false,
    width: undefined,
    triggerType: undefined,
    triggerAriaLabel: undefined,
    wrapTriggerText: true,
    header: undefined,
    content: undefined,
    dismissButton: undefined,
    dismissAriaLabel: '关闭',
    trigger: 'click',
    offset: undefined,
    renderWithPortal: true,
    zIndex: 9000,
  }
)

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'open'): void
  (e: 'dismiss'): void
}>()

const slots = useSlots()
const headerId = useId()
const triggerRef = ref<HTMLElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
const dismissBtnRef = ref<InstanceType<typeof Button> | null>(null)

const innerVisible = ref(false)
const isControlled = computed(() => props.visible !== undefined)
const isVisible = computed(() => (isControlled.value ? Boolean(props.visible) : innerVisible.value))

const hasReferenceSlot = computed(() => Boolean(slots.reference))
const hasContentSlot = computed(() => Boolean(slots.content))
const effectiveTriggerType = computed<'text' | 'text-inline' | 'custom'>(() => {
  if (props.triggerType) return props.triggerType
  if (hasReferenceSlot.value) return 'custom'
  if (hasContentSlot.value || props.content !== undefined) return 'text'
  return 'custom'
})

const showDismissButton = computed(() => {
  if (props.dismissButton !== undefined) return props.dismissButton
  return !isControlled.value && !hasReferenceSlot.value
})

const panelWidth = computed(() =>
  props.width === undefined ? undefined : typeof props.width === 'number' ? `${props.width}px` : props.width
)

const internalPosition = ref<InternalPosition>('bottom-center')
const panelStyle = ref<Record<string, string>>({})

const preferredCandidates = computed<InternalPosition[]>(() => {
  if (props.position) return PRIORITY_MAPPING[props.position]
  if (props.placement) {
    if (props.placement === 'bottom-start') {
      return ['bottom-right', ...PRIORITY_MAPPING.bottom.filter((p) => p !== 'bottom-right')]
    }
    if (props.placement === 'bottom-end') {
      return ['bottom-left', ...PRIORITY_MAPPING.bottom.filter((p) => p !== 'bottom-left')]
    }
    if (props.placement === 'top-start') {
      return ['top-right', ...PRIORITY_MAPPING.top.filter((p) => p !== 'top-right')]
    }
    if (props.placement === 'top-end') {
      return ['top-left', ...PRIORITY_MAPPING.top.filter((p) => p !== 'top-left')]
    }
    return PRIORITY_MAPPING[props.placement] ?? PRIORITY_MAPPING.bottom
  }
  return PRIORITY_MAPPING.right
})

function updatePosition() {
  const trigger = triggerRef.value
  const body = bodyRef.value
  if (!trigger || !body) return

  const trackEl =
    effectiveTriggerType.value === 'custom'
      ? ((trigger.firstElementChild as HTMLElement | null) ?? trigger)
      : trigger
  const triggerRect = trackEl.getBoundingClientRect()
  const bodyW = body.offsetWidth
  const bodyH = body.offsetHeight
  const arrowGap = props.offset ?? ARROW_HEIGHT
  const margin = 8
  const vw = window.innerWidth
  const vh = window.innerHeight

  let chosen: InternalPosition = preferredCandidates.value[0]
  let chosenCoords = calcRect(chosen, triggerRect, bodyW, bodyH, arrowGap)
  let bestArea = -1

  for (const candidate of preferredCandidates.value) {
    const coords = calcRect(candidate, triggerRect, bodyW, bodyH, arrowGap)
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
  panelStyle.value = {
    position: 'fixed',
    insetInlineStart: `${clampedLeft}px`,
    insetBlockStart: `${clampedTop}px`,
    zIndex: String(props.zIndex),
  }
}

function bindPositionListeners() {
  window.addEventListener('scroll', updatePosition, true)
  window.addEventListener('resize', updatePosition)
}

function unbindPositionListeners() {
  window.removeEventListener('scroll', updatePosition, true)
  window.removeEventListener('resize', updatePosition)
}

function setVisible(value: boolean) {
  if (!isControlled.value) innerVisible.value = value
  emit('update:visible', value)
  if (value) emit('open')
  else emit('dismiss')
}

function focusTrigger() {
  const trigger = triggerRef.value
  if (!trigger) return
  if (effectiveTriggerType.value !== 'custom') {
    trigger.focus()
    return
  }
  const focusable = trigger.querySelector<HTMLElement>(
    'button:not([disabled]), a[href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
  )
  ;(focusable ?? trigger).focus()
}

function toggle() {
  if (props.trigger !== 'click') return
  setVisible(!isVisible.value)
}

function dismiss(restoreFocus = false) {
  setVisible(false)
  if (restoreFocus) {
    nextTick(() => focusTrigger())
  }
}

function onTriggerKeydown(event: KeyboardEvent) {
  if (event.key === 'Tab' && isVisible.value) {
    setVisible(false)
  }
}

function onBodyKeydown(event: KeyboardEvent) {
  if (event.key === 'Tab' && showDismissButton.value && bodyRef.value) {
    const focusables = bodyRef.value.querySelectorAll<HTMLElement>(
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
}

function onPointerDown(event: PointerEvent) {
  const target = event.target as Node
  if (triggerRef.value?.contains(target) || panelRef.value?.contains(target)) return
  setVisible(false)
}

let popOverlay: (() => void) | null = null

function unbindOverlay() {
  document.removeEventListener('pointerdown', onPointerDown, true)
  popOverlay?.()
  popOverlay = null
}

watch(
  isVisible,
  async (value) => {
    if (value) {
      document.addEventListener('pointerdown', onPointerDown, true)
      if (!popOverlay) popOverlay = pushOverlay(() => dismiss(true))
      await nextTick()
      updatePosition()
      bindPositionListeners()
      if (showDismissButton.value) {
        dismissBtnRef.value?.focus?.({ preventScroll: true })
      }
    } else {
      unbindOverlay()
      unbindPositionListeners()
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  unbindOverlay()
  unbindPositionListeners()
})

defineExpose({
  focus: () => {
    setVisible(false)
    focusTrigger()
  },
  dismiss: () => setVisible(false),
})
</script>

<template>
  <span :class="cx(POPOVER_CSS.root)">
    <button
      v-if="effectiveTriggerType !== 'custom'"
      ref="triggerRef"
      type="button"
      :class="
        cx(
          POPOVER_CSS.trigger,
          effectiveTriggerType === 'text-inline' ? POPOVER_CSS.triggerTypeTextInline : POPOVER_CSS.triggerTypeText,
          !wrapTriggerText && POPOVER_CSS.overflowEllipsis
        )
      "
      aria-haspopup="dialog"
      :aria-expanded="isVisible"
      :aria-label="triggerAriaLabel"
      @click="toggle"
      @keydown="onTriggerKeydown"
    >
      <slot name="reference">
        <slot v-if="hasContentSlot || content !== undefined" />
      </slot>
    </button>
    <span
      v-else
      ref="triggerRef"
      :class="cx(POPOVER_CSS.trigger, 'cs-popover-trigger-custom')"
      @click="toggle"
      @keydown="onTriggerKeydown"
    >
      <slot name="reference">
        <slot v-if="hasContentSlot || content !== undefined" />
      </slot>
    </span>

    <Teleport to="body" :disabled="!renderWithPortal">
      <div
        v-if="isVisible"
        ref="panelRef"
        :class="cx(POPOVER_CSS.container, POPOVER_CSS.refresh, !renderWithPortal && POPOVER_CSS.popoverInlineContent)"
        :style="panelStyle"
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
          :class="
            cx(
              POPOVER_CSS.containerBody,
              POPOVER_CSS.sizeMap[size],
              fixedWidth && POPOVER_CSS.fixedWidth,
              width !== undefined && 'cs-popover-custom-width'
            )
          "
          :style="panelWidth ? { inlineSize: panelWidth, maxInlineSize: panelWidth } : undefined"
          @keydown="onBodyKeydown"
        >
          <div
            :class="cx(POPOVER_CSS.body, POPOVER_CSS.bodyOverflowVisible, width !== undefined && 'cs-popover-compact-pad')"
            :role="showDismissButton || hasReferenceSlot ? 'dialog' : undefined"
            :aria-labelledby="header ? headerId : undefined"
          >
            <div v-if="header" :class="cx(POPOVER_CSS.headerRow, showDismissButton && POPOVER_CSS.hasDismiss)">
              <div v-if="showDismissButton" :class="POPOVER_CSS.dismiss">
                <Button
                  ref="dismissBtnRef"
                  variant="icon"
                  icon-name="close"
                  :aria-label="dismissAriaLabel"
                  :class="POPOVER_CSS.dismissControl"
                  @click="dismiss(true)"
                />
              </div>
              <div :id="headerId" :class="POPOVER_CSS.header">
                <h2>{{ header }}</h2>
              </div>
            </div>

            <div :class="!header && showDismissButton ? POPOVER_CSS.hasDismiss : undefined">
              <div v-if="!header && showDismissButton" :class="POPOVER_CSS.dismiss">
                <Button
                  ref="dismissBtnRef"
                  variant="icon"
                  icon-name="close"
                  :aria-label="dismissAriaLabel"
                  :class="POPOVER_CSS.dismissControl"
                  @click="dismiss(true)"
                />
              </div>
              <div :class="cx(POPOVER_CSS.content, POPOVER_CSS.contentOverflowVisible)">
                <slot name="content">
                  <slot v-if="hasReferenceSlot || slots.trigger">{{ content }}</slot>
                  <template v-else>{{ content }}</template>
                </slot>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </span>
</template>

<style scoped>
.cs-popover-trigger-custom {
  display: inline-flex;
  align-items: center;
}

.cs-popover-compact-pad {
  padding: 12px;
}
</style>
