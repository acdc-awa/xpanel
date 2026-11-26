<script setup lang="ts">
import { computed, defineComponent, inject, useId, useSlots } from 'vue'
import Icon from './Icon.vue'
import { CS } from './classes'
import {
  FORM_FIELD_CONTEXT_KEY,
  joinIds,
  provideFormFieldContext,
  type FormFieldContextValue,
} from './form-field-context'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    label?: string
    description?: string
    errorText?: string
    warningText?: string
    constraintText?: string
    characterCountText?: string
    required?: boolean
    controlId?: string
    stretch?: boolean
    labelHidden?: boolean
    i18nStrings?: {
      errorIconAriaLabel?: string
      warningIconAriaLabel?: string
    }
  }>(),
  {
    label: undefined,
    description: undefined,
    errorText: undefined,
    warningText: undefined,
    constraintText: undefined,
    characterCountText: undefined,
    required: false,
    controlId: undefined,
    stretch: false,
    labelHidden: false,
    i18nStrings: undefined,
  }
)

const slots = useSlots()
const generatedId = useId()
const parentContext = inject(FORM_FIELD_CONTEXT_KEY, undefined)

const effectiveControlId = computed(() => props.controlId || `cs-form-field-${generatedId}`)

const hasLabel = computed(() => Boolean(props.label || slots.label))
const hasDescription = computed(() => Boolean(props.description || slots.description))
const hasError = computed(() => Boolean(props.errorText || slots.errorText))
const showWarning = computed(() => Boolean((props.warningText || slots.warningText) && !hasError.value))
const hasConstraint = computed(() => Boolean(props.constraintText || slots.constraintText))
const hasCharacterCount = computed(() => Boolean(props.characterCountText))
const hasHints = computed(() =>
  Boolean(hasConstraint.value || hasCharacterCount.value || hasError.value || showWarning.value)
)

const slotIds = computed(() => ({
  label: hasLabel.value ? `${effectiveControlId.value}-label` : undefined,
  description: hasDescription.value ? `${effectiveControlId.value}-description` : undefined,
  constraint: hasConstraint.value ? `${effectiveControlId.value}-constraint` : undefined,
  characterCount: hasCharacterCount.value ? `${effectiveControlId.value}-character-count` : undefined,
  error: hasError.value ? `${effectiveControlId.value}-error` : undefined,
  warning: showWarning.value ? `${effectiveControlId.value}-warning` : undefined,
}))

const sharedContext = computed<Omit<FormFieldContextValue, 'controlId'>>(() => {
  const parent = parentContext?.value
  const describedBy = joinIds(
    slotIds.value.error,
    slotIds.value.warning,
    slotIds.value.description,
    slotIds.value.constraint,
    slotIds.value.characterCount
  )
  return {
    ariaLabelledby: joinIds(parent?.ariaLabelledby, slotIds.value.label),
    ariaDescribedby: joinIds(parent?.ariaDescribedby, describedBy),
    invalid: Boolean(hasError.value || parent?.invalid),
    warning: Boolean((showWarning.value && !hasError.value) || (parent?.warning && !parent?.invalid)),
  }
})

const primaryContext = computed<FormFieldContextValue>(() => ({
  controlId: effectiveControlId.value,
  ...sharedContext.value,
}))

provideFormFieldContext(primaryContext)

// secondaryControl 不继承主控件的 controlId，避免 <label for> 错绑到辅助控件上。
const SecondaryControlProvider = defineComponent({
  name: 'CsFormFieldSecondaryProvider',
  setup(_, { slots: innerSlots }) {
    const secondaryCtx = computed<FormFieldContextValue>(() => ({
      controlId: undefined,
      ...sharedContext.value,
    }))
    provideFormFieldContext(secondaryCtx)
    return () => innerSlots.default?.()
  },
})
</script>

<template>
  <div :class="cx(CS['form-field'].root, stretch && CS['form-field'].stretch)">
    <div
      :class="
        cx(
          CS['form-field']['label-wrapper'],
          labelHidden && CS['form-field']['visually-hidden']
        )
      "
    >
      <label
        v-if="hasLabel"
        :id="slotIds.label"
        :class="CS['form-field'].label"
        :for="effectiveControlId"
      >
        <slot name="label">{{ label }}</slot>
        <span v-if="required" class="cs-form-field-required" aria-hidden="true"> *</span>
      </label>
      <span v-if="slots.info && !labelHidden" :class="CS['form-field'].info"><slot name="info" /></span>
    </div>
    <div
      v-if="hasDescription"
      :id="slotIds.description"
      :class="CS['form-field'].description"
    >
      <slot name="description">{{ description }}</slot>
    </div>
    <div :class="cx(CS['form-field'].controls, labelHidden && CS['form-field']['label-hidden'])">
      <div :class="CS['form-field'].control"><slot /></div>
      <div v-if="slots.secondaryControl" :class="CS['form-field']['secondary-control']">
        <SecondaryControlProvider>
          <slot name="secondaryControl" />
        </SecondaryControlProvider>
      </div>
    </div>
    <div v-if="hasHints" :class="CS['form-field'].hints">
      <div v-if="hasError" :id="slotIds.error" :class="[CS['form-field'].error, 'cs-form-field-validation']">
        <div :class="CS['form-field']['error-icon-shake-wrapper']">
          <div :class="CS['form-field']['error-icon-scale-wrapper']">
            <Icon
              name="status-negative"
              size="small"
              :aria-label="i18nStrings?.errorIconAriaLabel"
            />
          </div>
        </div>
        <span :class="CS['form-field']['error__message']">
          <slot name="errorText">{{ errorText }}</slot>
        </span>
      </div>
      <div v-else-if="showWarning" :id="slotIds.warning" :class="[CS['form-field'].warning, 'cs-form-field-validation']">
        <div :class="CS['form-field']['warning-icon-shake-wrapper']">
          <div :class="CS['form-field']['warning-icon-scale-wrapper']">
            <Icon
              name="status-warning"
              size="small"
              :aria-label="i18nStrings?.warningIconAriaLabel"
            />
          </div>
        </div>
        <span :class="CS['form-field']['warning__message']">
          <slot name="warningText">{{ warningText }}</slot>
        </span>
      </div>
      <div
        v-if="hasConstraint || hasCharacterCount"
        :class="
          cx(
            CS['form-field'].constraint,
            (hasError || showWarning) && CS['form-field']['constraint-has-validation-text']
          )
        "
      >
        <span v-if="hasConstraint" :id="slotIds.constraint">
          <slot name="constraintText">{{ constraintText }}</slot>
        </span>
        <template v-if="hasCharacterCount">
          <template v-if="hasConstraint">{{ ' ' }}</template>
          <span :id="slotIds.characterCount">{{ characterCountText }}</span>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.cs-form-field-required {
  color: var(--color-text-status-error-ri38gt, #d91515);
}
</style>
