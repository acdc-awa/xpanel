<script setup lang="ts">
import { computed, ref, useAttrs, useId, useSlots } from 'vue'
import Icon from './Icon.vue'
import Spinner from './Spinner.vue'
import Tooltip from './Tooltip.vue'
import { CS } from './classes'
import { cx } from './utils'

type ButtonVariant =
  | 'normal'
  | 'primary'
  | 'link'
  | 'icon'
  | 'inline-icon'
  | 'inline-link'
  | 'modal-dismiss'
  | 'menu-trigger'
  /**
   * Flashbar 的关闭按钮：透明底 + 反色图标，颜色由外层闪条类型决定。
   * 官方的 flashbar 关闭按钮用的就是这个变体，CSS 早已随 flashbar 一起 vendor。
   */
  | 'flashbar-icon'
  /**
   * AWS 控制台破坏性操作的两态：
   * - danger-outline：红字红描边（对应确认框里的「No, cancel」）
   * - danger：红色实心（对应「Yes, delete」）
   * 官方 Cloudscape 没导出这两个变体，但按钮配色全部走 --awsui-style-* 变量，
   * 这里只覆盖颜色，不新增任何布局/尺寸规则。
   */
  | 'danger'
  | 'danger-outline'

const props = withDefaults(
  defineProps<{
    variant?: ButtonVariant
    disabled?: boolean
    disabledReason?: string
    loading?: boolean
    iconName?: string
    iconAlign?: 'left' | 'right'
    iconSize?: 'x-small' | 'small' | 'normal' | 'medium' | 'big' | 'large'
    fullWidth?: boolean
    wrapText?: boolean
    formAction?: 'none' | 'submit' | 'reset'
    form?: string
    download?: boolean | string
    external?: boolean
    externalIconAriaLabel?: string
    href?: string
    target?: string
    rel?: string
    ariaLabel?: string
    ariaDescribedby?: string
    ariaExpanded?: boolean
    ariaHaspopup?: boolean | 'true' | 'false' | 'menu' | 'listbox' | 'tree' | 'grid' | 'dialog'
    ariaControls?: string
    loadingText?: string
  }>(),
  {
    variant: 'normal',
    disabled: false,
    disabledReason: undefined,
    loading: false,
    iconAlign: 'left',
    iconSize: 'normal',
    fullWidth: false,
    wrapText: true,
    formAction: 'none',
    form: undefined,
    download: undefined,
    external: false,
    externalIconAriaLabel: undefined,
    href: undefined,
    target: undefined,
    rel: undefined,
    ariaLabel: undefined,
    ariaDescribedby: undefined,
    ariaExpanded: undefined,
    ariaHaspopup: undefined,
    ariaControls: undefined,
    loadingText: undefined,
  }
)

const emit = defineEmits<{
  (e: 'click', event: MouseEvent): void
  (e: 'follow', detail: { href?: string; external?: boolean; target?: string }, event: MouseEvent): void
}>()

defineOptions({ inheritAttrs: false })

const slots = useSlots()
const attrs = useAttrs()
const buttonEl = ref<HTMLElement | null>(null)
const reasonId = useId()

const isStandalone = computed(
  () => props.variant === 'icon' || props.variant === 'inline-icon' || props.variant === 'flashbar-icon'
)
const effectiveIconAlign = computed(() => (isStandalone.value ? 'left' : props.iconAlign))
const hasContent = computed(() => Boolean(slots.default))
const isNotInteractive = computed(() => props.loading || props.disabled)

const isDisabledWithReason = computed(
  () =>
    Boolean(props.disabledReason) &&
    props.disabled &&
    ['normal', 'primary', 'icon', 'inline-icon', 'inline-link', 'link', 'danger', 'danger-outline'].includes(
      props.variant
    )
)

const resolvedTarget = computed(() => props.target ?? (props.external ? '_blank' : undefined))
const resolvedRel = computed(
  () => props.rel ?? (resolvedTarget.value === '_blank' ? 'noopener noreferrer' : undefined)
)

const resolvedDescribedby = computed(() => {
  const parts: string[] = []
  if (props.ariaDescribedby) parts.push(props.ariaDescribedby)
  if (isDisabledWithReason.value) parts.push(reasonId)
  return parts.length ? parts.join(' ') : undefined
})

const classes = computed(() =>
  cx(
    CS.button.button,
    CS.button[`variant-${props.variant}`] ?? CS.button['variant-normal'],
    isNotInteractive.value && CS.button.disabled,
    isDisabledWithReason.value && CS.button['disabled-with-reason'],
    !props.wrapText && CS.button['button-no-wrap'],
    !hasContent.value && CS.button['button-no-text'],
    props.fullWidth && hasContent.value && CS.button['full-width'],
    Boolean(props.href) && CS.button.link,
    props.variant === 'danger' && 'cs-btn-danger',
    props.variant === 'danger-outline' && 'cs-btn-danger-outline'
  )
)

const buttonType = computed(() => (props.formAction === 'none' ? 'button' : props.formAction))

function onClick(event: MouseEvent) {
  if (isNotInteractive.value) {
    event.preventDefault()
    return
  }
  if (
    props.href &&
    event.button === 0 &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey
  ) {
    emit('follow', { href: props.href, external: props.external, target: resolvedTarget.value }, event)
  }
  emit('click', event)
}

function focus(options?: FocusOptions) {
  buttonEl.value?.focus(options)
}

defineExpose({ focus })
</script>

<template>
  <Tooltip
    v-if="isDisabledWithReason"
    :content="disabledReason"
    :show-delay="0"
    :class="fullWidth && hasContent ? 'cs-btn-tooltip-full' : undefined"
  >
    <component
      :is="href ? 'a' : 'button'"
      ref="buttonEl"
      v-bind="attrs"
      :class="classes"
      :type="href ? undefined : buttonType"
      :form="href ? undefined : form"
      :href="undefined"
      :role="href ? 'link' : undefined"
      :tabindex="0"
      :target="resolvedTarget"
      :rel="resolvedRel"
      :download="href ? download : undefined"
      :aria-disabled="true"
      :aria-label="ariaLabel"
      :aria-describedby="resolvedDescribedby"
      :aria-expanded="ariaExpanded"
      :aria-haspopup="ariaHaspopup"
      :aria-controls="ariaControls"
      :title="ariaLabel ?? (attrs.title as string | undefined)"
      @click="onClick"
    >
      <span
        v-if="$slots.icon && effectiveIconAlign === 'left'"
        :class="cx(CS.button.icon, CS.button['icon-left'])"
      >
        <slot name="icon" />
      </span>
      <Spinner
        v-else-if="loading && effectiveIconAlign === 'left'"
        size="normal"
        :class="cx(CS.button.icon, CS.button['icon-left'])"
      />
      <Icon
        v-else-if="iconName && effectiveIconAlign === 'left'"
        :name="iconName"
        :size="iconSize"
        :class="cx(CS.button.icon, CS.button['icon-left'])"
      />

      <span v-if="hasContent" :class="CS.button.content">
        <slot />
        <template v-if="external">
          &nbsp;<Icon name="external" :aria-label="externalIconAriaLabel" />
        </template>
      </span>

      <span
        v-if="$slots.icon && effectiveIconAlign === 'right'"
        :class="cx(CS.button.icon, CS.button['icon-right'])"
      >
        <slot name="icon" />
      </span>
      <Icon
        v-else-if="iconName && effectiveIconAlign === 'right' && !loading"
        :name="iconName"
        :size="iconSize"
        :class="cx(CS.button.icon, CS.button['icon-right'])"
      />
      <span :id="reasonId" :class="CS['form-field']['visually-hidden']">{{ disabledReason }}</span>
    </component>
  </Tooltip>

  <component
    :is="href ? 'a' : 'button'"
    v-else
    ref="buttonEl"
    v-bind="attrs"
    :class="classes"
    :type="href ? undefined : buttonType"
    :form="href ? undefined : form"
    :href="href && !isNotInteractive ? href : undefined"
    :target="resolvedTarget"
    :rel="resolvedRel"
    :download="href ? download : undefined"
    :disabled="href ? undefined : disabled"
    :aria-disabled="loading || (href && isNotInteractive) ? true : undefined"
    :aria-label="ariaLabel"
    :aria-describedby="resolvedDescribedby"
    :aria-expanded="ariaExpanded"
    :aria-haspopup="ariaHaspopup"
    :aria-controls="ariaControls"
    :title="ariaLabel ?? (attrs.title as string | undefined)"
    @click="onClick"
  >
    <span
      v-if="$slots.icon && effectiveIconAlign === 'left'"
      :class="cx(CS.button.icon, CS.button['icon-left'])"
    >
      <slot name="icon" />
    </span>
    <Spinner
      v-else-if="loading && effectiveIconAlign === 'left'"
      size="normal"
      :class="cx(CS.button.icon, CS.button['icon-left'])"
    />
    <Icon
      v-else-if="iconName && effectiveIconAlign === 'left'"
      :name="iconName"
      :size="iconSize"
      :class="cx(CS.button.icon, CS.button['icon-left'])"
    />

    <span v-if="hasContent" :class="CS.button.content">
      <slot />
      <template v-if="external">
        &nbsp;<Icon name="external" :aria-label="externalIconAriaLabel" />
      </template>
    </span>

    <span
      v-if="$slots.icon && effectiveIconAlign === 'right'"
      :class="cx(CS.button.icon, CS.button['icon-right'])"
    >
      <slot name="icon" />
    </span>
    <Icon
      v-else-if="iconName && effectiveIconAlign === 'right' && !loading"
      :name="iconName"
      :size="iconSize"
      :class="cx(CS.button.icon, CS.button['icon-right'])"
    />
    <span v-if="loading && loadingText" :class="CS['form-field']['visually-hidden']" role="status" aria-live="polite">
      {{ loadingText }}
    </span>
  </component>
</template>

<style>
.cs-btn-tooltip-full {
  display: block !important;
  inline-size: 100%;
}

/*
 * 破坏性操作配色（AWS 控制台 ConfirmDialog 口径）。
 * 官方按钮的颜色/描边全部通过 --awsui-style-* 变量注入，所以只覆盖这些变量，
 * 尺寸、圆角、焦点环、禁用态仍走官方规则。用非 scoped 样式是为了盖过
 * 官方 scoped.css 里 :not(#\9) 的高特异性选择器。
 */
.awsui_button_vjswe_1ig09_70.cs-btn-danger:not(#\9) {
  --awsui-style-background-default-ka4djm: var(--color-error-600-tub94v, #db0000);
  --awsui-style-background-hover-ka4djm: var(--color-error-700-jl0s0z, #c20000);
  --awsui-style-background-active-ka4djm: var(--color-error-800-n1566o, #990000);
  --awsui-style-border-color-default-ka4djm: var(--color-error-600-tub94v, #db0000);
  --awsui-style-border-color-hover-ka4djm: var(--color-error-700-jl0s0z, #c20000);
  --awsui-style-border-color-active-ka4djm: var(--color-error-800-n1566o, #990000);
  --awsui-style-color-default-ka4djm: #fff;
  --awsui-style-color-hover-ka4djm: #fff;
  --awsui-style-color-active-ka4djm: #fff;
}

.awsui_button_vjswe_1ig09_70.cs-btn-danger-outline:not(#\9) {
  --awsui-style-background-default-ka4djm: transparent;
  --awsui-style-background-hover-ka4djm: var(--color-background-status-error-edh6bo, #fff4f4);
  --awsui-style-background-active-ka4djm: var(--color-background-status-error-edh6bo, #fce8e8);
  --awsui-style-border-color-default-ka4djm: var(--color-border-status-error-nczvil, #db0000);
  --awsui-style-border-color-hover-ka4djm: var(--color-error-700-jl0s0z, #c20000);
  --awsui-style-border-color-active-ka4djm: var(--color-error-800-n1566o, #990000);
  --awsui-style-color-default-ka4djm: var(--color-text-status-error-ri38gt, #db0000);
  --awsui-style-color-hover-ka4djm: var(--color-text-status-error-ri38gt, #db0000);
  --awsui-style-color-active-ka4djm: var(--color-text-status-error-ri38gt, #db0000);
}
</style>
