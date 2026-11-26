<script setup lang="ts">
import { computed, ref, useId, useSlots, watch } from 'vue'
import { CS } from './classes'
import { joinIds, useFormFieldContext } from './form-field-context'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    modelValue?: boolean
    checked?: boolean
    indeterminate?: boolean
    name?: string
    label?: string
    description?: string
    disabled?: boolean
    readOnly?: boolean
    value?: string | number
    controlId?: string
    ariaLabel?: string
    ariaLabelledby?: string
    ariaDescribedby?: string
    ariaControls?: string
    ariaRequired?: boolean
  }>(),
  {
    modelValue: undefined,
    checked: undefined,
    indeterminate: false,
    name: undefined,
    label: undefined,
    description: undefined,
    disabled: false,
    readOnly: false,
    value: undefined,
    controlId: undefined,
    ariaLabel: undefined,
    ariaLabelledby: undefined,
    ariaDescribedby: undefined,
    ariaControls: undefined,
    ariaRequired: false,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'change', value: boolean): void
  (e: 'focus', event: FocusEvent): void
  (e: 'blur', event: FocusEvent): void
}>()

const slots = useSlots()
const inputRef = ref<HTMLInputElement | null>(null)
const fallbackId = `cs-checkbox-${useId()}`

const fieldContext = useFormFieldContext(() => ({
  controlId: props.controlId,
  ariaLabel: props.ariaLabel,
  ariaLabelledby: props.ariaLabelledby,
  ariaDescribedby: props.ariaDescribedby,
}))

const inputId = computed(() => fieldContext.value.controlId || fallbackId)
const hasInlineLabel = computed(() => Boolean(props.label || slots.default))
const labelId = computed(() => (hasInlineLabel.value ? `${inputId.value}-label` : undefined))
const descriptionId = computed(() => (props.description ? `${inputId.value}-description` : undefined))

const effectiveAriaLabelledby = computed(() =>
  joinIds(
    hasInlineLabel.value && !props.ariaLabel ? labelId.value : undefined,
    fieldContext.value.ariaLabelledby
  )
)

const effectiveAriaDescribedby = computed(() =>
  joinIds(fieldContext.value.ariaDescribedby, descriptionId.value)
)

const isChecked = computed(() => props.checked ?? props.modelValue ?? false)

watch(
  () => props.indeterminate,
  (value) => {
    if (inputRef.value) inputRef.value.indeterminate = Boolean(value)
  },
  { immediate: true }
)

function onClick(event: MouseEvent) {
  if (props.disabled || props.readOnly) {
    event.preventDefault()
  }
}

function onChange(event: Event) {
  const input = event.target as HTMLInputElement
  if (props.disabled || props.readOnly) {
    input.checked = isChecked.value
    input.indeterminate = Boolean(props.indeterminate)
    return
  }
  const next = input.checked
  emit('update:modelValue', next)
  emit('change', next)
}

const abstract = computed(() => CS['internal/components/abstract-switch'])
const icon = computed(() => CS['internal/components/checkbox-icon'])

defineExpose({
  focus: () => inputRef.value?.focus(),
})
</script>

<template>
  <label
    :class="
      cx(
        abstract.wrapper,
        CS.checkbox.root,
        disabled && abstract['label-disabled']
      )
    "
  >
    <span :class="abstract['label-wrapper']" :aria-disabled="disabled ? 'true' : undefined">
      <span :class="cx(abstract.control, CS.checkbox['checkbox-control'])">
        <input
          :id="inputId"
          ref="inputRef"
          type="checkbox"
          :class="abstract['native-input']"
          :name="name"
          :checked="isChecked"
          :disabled="disabled"
          :value="value"
          :aria-disabled="readOnly && !disabled ? 'true' : undefined"
          :aria-required="ariaRequired ? 'true' : undefined"
          :aria-label="ariaLabel"
          :aria-labelledby="effectiveAriaLabelledby"
          :aria-describedby="effectiveAriaDescribedby"
          :aria-controls="ariaControls"
          @click="onClick"
          @change="onChange"
          @focus="emit('focus', $event)"
          @blur="emit('blur', $event)"
        />
        <svg :class="icon.root" viewBox="0 0 16 16" aria-hidden="true" focusable="false">
          <rect
            :class="
              cx(
                icon['styled-box'],
                isChecked && icon['styled-box-checked'],
                indeterminate && icon['styled-box-indeterminate'],
                disabled && icon['styled-box-disabled'],
                readOnly && !disabled && icon['styled-box-readonly']
              )
            "
            x="0.5"
            y="0.5"
            rx="3"
            ry="3"
            width="15"
            height="15"
          />
          <polyline
            v-if="isChecked || indeterminate"
            :class="
              cx(
                icon['styled-line'],
                disabled && icon['styled-line-disabled'],
                readOnly && !disabled && icon['styled-line-readonly']
              )
            "
            :points="indeterminate ? '3.5,8 12.5,8' : '3.5,8 7,11 12,4'"
          />
        </svg>
        <span :class="cx(abstract.outline, CS.checkbox.outline)"></span>
      </span>
      <span :class="abstract.content">
        <span v-if="label || $slots.default" :id="labelId" :class="abstract.label">
          <slot>{{ label }}</slot>
        </span>
        <span v-if="description" :id="descriptionId" :class="abstract.description">{{ description }}</span>
      </span>
    </span>
  </label>
</template>
