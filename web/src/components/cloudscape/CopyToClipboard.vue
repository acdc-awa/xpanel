<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import Button from './Button.vue'
import Popover from './Popover.vue'
import StatusIndicator from './StatusIndicator.vue'
import { CS } from './classes'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    variant?: 'button' | 'icon' | 'inline'
    copyButtonText?: string
    copyButtonAriaLabel?: string
    textToCopy: string
    textToDisplay?: string
    wrapText?: boolean
    copySuccessText?: string
    copyErrorText?: string
    popoverRenderWithPortal?: boolean
    disabled?: boolean
    disabledReason?: string
  }>(),
  {
    variant: 'button',
    copyButtonText: '复制',
    copyButtonAriaLabel: undefined,
    textToDisplay: undefined,
    wrapText: true,
    copySuccessText: '已复制',
    copyErrorText: '复制失败',
    popoverRenderWithPortal: true,
    disabled: false,
    disabledReason: undefined,
  }
)

const emit = defineEmits<{
  (e: 'copySuccess', detail: { text: string }): void
  (e: 'copyFailure', detail: { text: string }): void
}>()

const cs = CS['copy-to-clipboard']
const popoverVisible = ref(false)
const copyStatus = ref<'success' | 'error'>('success')
const statusText = ref(props.copySuccessText)
let closeTimer: ReturnType<typeof setTimeout> | null = null

const isInline = computed(() => props.variant === 'inline')
const triggerVariant = computed(() => {
  if (props.variant === 'icon') return 'icon'
  if (props.variant === 'inline') return 'inline-icon'
  return 'normal'
})

function reportResult(nextStatus: 'success' | 'error') {
  copyStatus.value = nextStatus
  statusText.value = nextStatus === 'success' ? props.copySuccessText : props.copyErrorText
  popoverVisible.value = true
  if (closeTimer) clearTimeout(closeTimer)
  closeTimer = setTimeout(() => {
    popoverVisible.value = false
  }, 2000)
  if (nextStatus === 'success') {
    emit('copySuccess', { text: props.textToCopy })
  } else {
    emit('copyFailure', { text: props.textToCopy })
  }
}

function fallbackCopy(text: string): boolean {
  if (typeof document === 'undefined') return false
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.insetBlockStart = '-9999px'
  textarea.style.opacity = '0'
  document.body.appendChild(textarea)
  textarea.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  document.body.removeChild(textarea)
  return ok
}

async function onCopy() {
  if (props.disabled) return
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(props.textToCopy)
      reportResult('success')
      return
    } catch {
      if (fallbackCopy(props.textToCopy)) {
        reportResult('success')
      } else {
        reportResult('error')
      }
      return
    }
  }
  reportResult(fallbackCopy(props.textToCopy) ? 'success' : 'error')
}

onBeforeUnmount(() => {
  if (closeTimer) clearTimeout(closeTimer)
})
</script>

<template>
  <span :class="cs.root">
    <span v-if="isInline" :class="cx(cs['inline-container'], !wrapText && cs['inline-container-no-wrap'])">
      <span :class="cs['inline-container-trigger']">
        <Button
          v-if="disabled"
          :variant="triggerVariant"
          icon-name="copy"
          :wrap-text="false"
          form-action="none"
          :disabled="disabled"
          :disabled-reason="disabledReason"
          :aria-label="copyButtonAriaLabel ?? copyButtonText"
        />
        <Popover
          v-else
          v-model:visible="popoverVisible"
          position="top"
          size="medium"
          trigger-type="custom"
          trigger="manual"
          :dismiss-button="false"
          :render-with-portal="popoverRenderWithPortal"
        >
          <template #reference>
            <Button
              :variant="triggerVariant"
              icon-name="copy"
              :wrap-text="false"
              form-action="none"
              :aria-label="copyButtonAriaLabel ?? copyButtonText"
              @click="onCopy"
            />
          </template>
          <StatusIndicator :type="copyStatus">{{ statusText }}</StatusIndicator>
        </Popover>
      </span>
      <span :class="cs['text-to-display']">
        <slot>{{ textToDisplay !== undefined ? textToDisplay : textToCopy }}</slot>
      </span>
    </span>

    <template v-else>
      <Button
        v-if="disabled"
        :variant="triggerVariant"
        icon-name="copy"
        :wrap-text="false"
        form-action="none"
        :disabled="disabled"
        :disabled-reason="disabledReason"
        :aria-label="copyButtonAriaLabel ?? copyButtonText"
      >
        <template v-if="variant === 'button'">{{ copyButtonText }}</template>
      </Button>
      <Popover
        v-else
        v-model:visible="popoverVisible"
        position="top"
        size="medium"
        trigger-type="custom"
        trigger="manual"
        :dismiss-button="false"
        :render-with-portal="popoverRenderWithPortal"
      >
        <template #reference>
          <Button
            :variant="triggerVariant"
            icon-name="copy"
            :wrap-text="false"
            form-action="none"
            :aria-label="copyButtonAriaLabel ?? copyButtonText"
            @click="onCopy"
          >
            <template v-if="variant === 'button'">{{ copyButtonText }}</template>
          </Button>
        </template>
        <StatusIndicator :type="copyStatus">{{ statusText }}</StatusIndicator>
      </Popover>
    </template>
  </span>
</template>
