<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { CS } from './classes'
import { useFormFieldContext } from './form-field-context'
import { cx } from './utils'

export type TextareaResize = 'both' | 'horizontal' | 'vertical' | 'none'

const props = withDefaults(
  defineProps<{
    modelValue?: string
    value?: string
    rows?: number
    resize?: TextareaResize
    placeholder?: string
    disabled?: boolean
    readOnly?: boolean
    invalid?: boolean
    warning?: boolean
    autoFocus?: boolean
    name?: string
    spellcheck?: boolean
    disableBrowserSpellcheck?: boolean
    disableBrowserAutocorrect?: boolean
    autocomplete?: boolean | string
    maxlength?: number
    controlId?: string
    ariaLabel?: string
    ariaLabelledby?: string
    ariaDescribedby?: string
    ariaRequired?: boolean
  }>(),
  {
    modelValue: undefined,
    value: undefined,
    rows: 3,
    resize: 'both',
    placeholder: undefined,
    disabled: false,
    readOnly: false,
    invalid: undefined,
    warning: undefined,
    autoFocus: false,
    name: undefined,
    spellcheck: undefined,
    disableBrowserSpellcheck: false,
    disableBrowserAutocorrect: false,
    autocomplete: true,
    maxlength: undefined,
    controlId: undefined,
    ariaLabel: undefined,
    ariaLabelledby: undefined,
    ariaDescribedby: undefined,
    ariaRequired: false,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'change', detail: { value: string }): void
  (e: 'input', event: Event): void
  (e: 'focus', event: FocusEvent): void
  (e: 'blur', event: FocusEvent): void
  (e: 'keydown', event: KeyboardEvent): void
  (e: 'keyup', event: KeyboardEvent): void
}>()

const textareaRef = ref<HTMLTextAreaElement | null>(null)

const fieldContext = useFormFieldContext(() => ({
  controlId: props.controlId,
  invalid: props.invalid,
  warning: props.warning,
  ariaLabel: props.ariaLabel,
  ariaLabelledby: props.ariaLabelledby,
  ariaDescribedby: props.ariaDescribedby,
}))

const currentValue = computed(() => props.modelValue ?? props.value ?? '')

const resolvedAutocomplete = computed(() => {
  if (props.autocomplete === true) return 'on'
  if (props.autocomplete === false) return 'off'
  return props.autocomplete || 'off'
})

const resolvedSpellcheck = computed(() => {
  if (props.disableBrowserSpellcheck) return false
  return props.spellcheck
})

const textareaClasses = computed(() =>
  cx(
    CS.textarea.textarea,
    CS.textarea[`textarea-resize-${props.resize}`],
    props.readOnly && CS.textarea['textarea-readonly'],
    fieldContext.value.invalid && CS.textarea['textarea-invalid'],
    fieldContext.value.warning && !fieldContext.value.invalid && CS.textarea['textarea-warning']
  )
)

function onInput(event: Event) {
  const value = (event.target as HTMLTextAreaElement).value
  emit('update:modelValue', value)
  emit('change', { value })
  emit('input', event)
}

onMounted(() => {
  if (props.autoFocus) {
    textareaRef.value?.focus()
  }
})

defineExpose({
  focus: () => textareaRef.value?.focus(),
  select: () => textareaRef.value?.select(),
  blur: () => textareaRef.value?.blur(),
})
</script>

<template>
  <span :class="CS.textarea.root">
    <textarea
      :id="fieldContext.controlId"
      ref="textareaRef"
      :class="textareaClasses"
      :name="name"
      :value="currentValue"
      :rows="rows"
      :placeholder="placeholder"
      :disabled="disabled"
      :readonly="readOnly || undefined"
      :autofocus="autoFocus || undefined"
      :maxlength="maxlength"
      :autocomplete="resolvedAutocomplete"
      :spellcheck="resolvedSpellcheck"
      :autocorrect="disableBrowserAutocorrect ? 'off' : undefined"
      :autocapitalize="disableBrowserAutocorrect ? 'off' : undefined"
      :aria-label="ariaLabel"
      :aria-labelledby="fieldContext.ariaLabelledby"
      :aria-describedby="fieldContext.ariaDescribedby"
      :aria-required="ariaRequired ? 'true' : undefined"
      :aria-invalid="fieldContext.invalid ? 'true' : undefined"
      @input="onInput"
      @focus="emit('focus', $event)"
      @blur="emit('blur', $event)"
      @keydown="emit('keydown', $event)"
      @keyup="emit('keyup', $event)"
    />
  </span>
</template>
