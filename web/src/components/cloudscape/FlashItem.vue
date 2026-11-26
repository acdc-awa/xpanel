<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import Icon from './Icon.vue'
import Button from './Button.vue'
import Spinner from './Spinner.vue'
import { CS } from './classes'
import { cx } from './utils'

export type FlashType = 'success' | 'error' | 'warning' | 'info' | 'in-progress'

export interface FlashbarI18nStrings {
  ariaLabel?: string
  errorIconAriaLabel?: string
  infoIconAriaLabel?: string
  inProgressIconAriaLabel?: string
  notificationBarAriaLabel?: string
  notificationBarText?: string
  successIconAriaLabel?: string
  warningIconAriaLabel?: string
}

export interface FlashItemModel {
  id: string
  type?: FlashType
  header?: string
  content?: string
  dismissible?: boolean
  dismissLabel?: string
  statusIconAriaLabel?: string
  /** 处理中：按官方规则把类型降级为 info 并把图标换成 spinner */
  loading?: boolean
  ariaRole?: 'alert' | 'status'
  buttonText?: string
  onButtonClick?: () => void
  onDismiss?: () => void
}

const props = withDefaults(
  defineProps<{
    item: FlashItemModel
    /** ariaRole="status" 时礼貌播报；"alert" 时强提示 */
    ariaRole?: 'alert' | 'status'
    dismissLabel?: string
    i18nStrings?: FlashbarI18nStrings
  }>(),
  {
    ariaRole: undefined,
    dismissLabel: undefined,
    i18nStrings: undefined,
  }
)

const emit = defineEmits<{
  (e: 'dismiss', id: string): void
  (e: 'buttonClick', id: string): void
}>()

const focusContainerRef = ref<HTMLElement | null>(null)
const dismissBtnRef = ref<InstanceType<typeof Button> | null>(null)

const effectiveType = computed<FlashType>(() => (props.item.loading ? 'info' : (props.item.type ?? 'info')))
const resolvedAriaRole = computed(() => props.ariaRole ?? props.item.ariaRole)

const contextClass = computed(() =>
  effectiveType.value === 'warning' ? 'awsui-context-flashbar-warning' : 'awsui-context-flashbar'
)

const iconName = computed(() => {
  switch (effectiveType.value) {
    case 'error':
      return 'status-negative'
    case 'warning':
      return 'status-warning'
    case 'success':
      return 'status-positive'
    case 'in-progress':
      return 'status-in-progress'
    default:
      return 'status-info'
  }
})

const resolvedStatusIconAriaLabel = computed(() => {
  if (props.item.statusIconAriaLabel) return props.item.statusIconAriaLabel
  const s = props.i18nStrings
  if (!s) return undefined
  if (props.item.loading || props.item.type === 'in-progress') return s.inProgressIconAriaLabel
  switch (props.item.type) {
    case 'error':
      return s.errorIconAriaLabel
    case 'warning':
      return s.warningIconAriaLabel
    case 'success':
      return s.successIconAriaLabel
    default:
      return s.infoIconAriaLabel
  }
})

const resolvedDismissLabel = computed(() => props.item.dismissLabel ?? props.dismissLabel ?? '关闭通知')

const iconId = useId()
const messageId = useId()
const labelledBy = `${iconId} ${messageId}`

function onDismiss() {
  props.item.onDismiss?.()
  emit('dismiss', props.item.id)
}

function onActionClick() {
  props.item.onButtonClick?.()
  emit('buttonClick', props.item.id)
}

function focus(target: 'container' | 'dismiss' = 'container') {
  if (target === 'dismiss' && dismissBtnRef.value) {
    dismissBtnRef.value.focus()
    return
  }
  focusContainerRef.value?.focus()
}

defineExpose({ focus })
</script>

<template>
  <div
    :data-itemid="item.id"
    :class="cx(CS.flashbar.flash, CS.flashbar[`flash-type-${effectiveType}`], contextClass)"
    :role="resolvedAriaRole"
    :aria-live="resolvedAriaRole === 'status' ? 'polite' : resolvedAriaRole === 'alert' ? 'assertive' : undefined"
  >
    <div :class="CS.flashbar['flash-body']">
      <div
        ref="focusContainerRef"
        :class="CS.flashbar['flash-focus-container']"
        tabindex="-1"
        role="group"
        :aria-labelledby="labelledBy"
      >
        <div :id="iconId" :class="cx(CS.flashbar['flash-icon'], CS.flashbar['flash-text'])">
          <Spinner v-if="item.loading" size="normal" variant="inverted" :aria-label="resolvedStatusIconAriaLabel" />
          <Icon v-else :name="iconName" size="normal" :aria-label="resolvedStatusIconAriaLabel" />
        </div>
        <div :id="messageId" :class="cx(CS.flashbar['flash-message'], CS.flashbar['flash-text'])">
          <div v-if="$slots.header || item.header" :class="CS.flashbar['flash-header']">
            <slot name="header" :item="item">{{ item.header }}</slot>
          </div>
          <div :class="CS.flashbar['flash-content']">
            <slot :item="item">{{ item.content }}</slot>
          </div>
        </div>
      </div>

      <div v-if="$slots.action || item.buttonText" :class="CS.flashbar['action-button-wrapper']">
        <slot name="action" :item="item">
          <Button
            v-if="item.buttonText"
            variant="normal"
            :class="CS.flashbar['action-button']"
            @click="onActionClick"
          >
            {{ item.buttonText }}
          </Button>
        </slot>
      </div>
    </div>

    <div v-if="item.dismissible" :class="CS.flashbar['dismiss-button-wrapper']">
      <Button
        ref="dismissBtnRef"
        variant="flashbar-icon"
        icon-name="close"
        :aria-label="resolvedDismissLabel"
        :class="CS.flashbar['dismiss-button']"
        @click="onDismiss"
      />
    </div>
  </div>
</template>
