<script setup lang="ts">
import { computed, ref, useId, useSlots } from 'vue'
import { CS } from './classes'
import { joinIds, useFormFieldContext } from './form-field-context'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    modelValue?: boolean
    checked?: boolean
    name?: string
    label?: string
    description?: string
    disabled?: boolean
    readOnly?: boolean
    controlId?: string
    ariaLabel?: string
    ariaLabelledby?: string
    ariaDescribedby?: string
    ariaControls?: string
  }>(),
  {
    modelValue: undefined,
    checked: undefined,
    name: undefined,
    label: undefined,
    description: undefined,
    disabled: false,
    readOnly: false,
    controlId: undefined,
    ariaLabel: undefined,
    ariaLabelledby: undefined,
    ariaDescribedby: undefined,
    ariaControls: undefined,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'change', detail: { checked: boolean }): void
  (e: 'focus', event: FocusEvent): void
  (e: 'blur', event: FocusEvent): void
}>()

const slots = useSlots()
const inputRef = ref<HTMLInputElement | null>(null)
const fallbackId = `cs-toggle-${useId()}`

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

function onClick(event: MouseEvent) {
  if (props.disabled || props.readOnly) {
    event.preventDefault()
  }
}

function onChange(event: Event) {
  const input = event.target as HTMLInputElement
  if (props.disabled || props.readOnly) {
    input.checked = isChecked.value
    return
  }
  const next = input.checked
  emit('update:modelValue', next)
  emit('change', { checked: next })
}

const abstract = computed(() => CS['internal/components/abstract-switch'])
const controlClasses = computed(() =>
  cx(
    abstract.value.control,
    CS.toggle['toggle-control'],
    isChecked.value && CS.toggle['toggle-control-checked'],
    props.disabled && CS.toggle['toggle-control-disabled'],
    props.readOnly && CS.toggle['toggle-control-readonly']
  )
)
const handleClasses = computed(() =>
  cx(
    CS.toggle['toggle-handle'],
    isChecked.value && CS.toggle['toggle-handle-checked'],
    props.disabled && CS.toggle['toggle-handle-disabled'],
    props.readOnly && CS.toggle['toggle-handle-readonly']
  )
)

defineExpose({
  focus: () => inputRef.value?.focus(),
})
</script>

<template>
  <label :class="cx(abstract.wrapper, CS.toggle.root)">
    <span :class="abstract['label-wrapper']" :aria-disabled="disabled ? 'true' : undefined">
      <span :class="controlClasses">
        <input
          :id="inputId"
          ref="inputRef"
          type="checkbox"
          :class="abstract['native-input']"
          :name="name"
          :checked="isChecked"
          :disabled="disabled"
          :aria-disabled="readOnly && !disabled ? 'true' : undefined"
          :aria-label="ariaLabel"
          :aria-labelledby="effectiveAriaLabelledby"
          :aria-describedby="effectiveAriaDescribedby"
          :aria-controls="ariaControls"
          @click="onClick"
          @change="onChange"
          @focus="emit('focus', $event)"
          @blur="emit('blur', $event)"
        />
        <span :class="handleClasses"></span>
        <span :class="cx(abstract.outline, CS.toggle.outline)"></span>
      </span>
      <span :class="cx(abstract.content, !label && !description && !slots.default && abstract['empty-content'])">
        <span
          v-if="label || slots.default"
          :id="labelId"
          :class="cx(abstract.label, disabled && abstract['label-disabled'])"
        >
          <slot>{{ label }}</slot>
        </span>
        <span
          v-if="description"
          :id="descriptionId"
          :class="cx(abstract.description, disabled && abstract['description-disabled'], abstract['description-bottom-padding'])"
        >
          {{ description }}
        </span>
      </span>
    </span>
  </label>
</template>
