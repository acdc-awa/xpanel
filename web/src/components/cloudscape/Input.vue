<script setup lang="ts">
import { computed, onMounted, ref, useSlots } from 'vue'
import Icon from './Icon.vue'
import IconButton from './IconButton.vue'
import { CS } from './classes'
import { useFormFieldContext } from './form-field-context'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    modelValue?: string | number
    value?: string | number
    type?: string
    name?: string
    placeholder?: string
    disabled?: boolean
    readOnly?: boolean
    invalid?: boolean
    warning?: boolean
    clearable?: boolean
    clearAriaLabel?: string
    showPassword?: boolean
    showWordLimit?: boolean
    rows?: number
    maxlength?: number
    prefixIcon?: string
    min?: string | number
    max?: string | number
    step?: string | number
    size?: string
    inputMode?: 'none' | 'text' | 'decimal' | 'numeric' | 'tel' | 'search' | 'email' | 'url'
    autoFocus?: boolean
    controlId?: string
    ariaLabel?: string
    ariaLabelledby?: string
    ariaDescribedby?: string
    ariaRequired?: boolean
    autocomplete?: boolean | string
    disableBrowserAutocorrect?: boolean
    spellcheck?: boolean
  }>(),
  {
    modelValue: undefined,
    value: undefined,
    type: 'text',
    name: undefined,
    placeholder: undefined,
    disabled: false,
    readOnly: false,
    invalid: undefined,
    warning: undefined,
    clearable: false,
    clearAriaLabel: '清除',
    showPassword: false,
    showWordLimit: false,
    rows: 3,
    maxlength: undefined,
    prefixIcon: undefined,
    min: undefined,
    max: undefined,
    step: undefined,
    size: undefined,
    inputMode: undefined,
    autoFocus: false,
    controlId: undefined,
    ariaLabel: undefined,
    ariaLabelledby: undefined,
    ariaDescribedby: undefined,
    ariaRequired: false,
    autocomplete: undefined,
    disableBrowserAutocorrect: false,
    spellcheck: undefined,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'change', detail: { value: string }): void
  (e: 'input', event: Event): void
  (e: 'keydown', event: KeyboardEvent): void
  (e: 'keyup', event: KeyboardEvent): void
  (e: 'clear'): void
  (e: 'blur', event: FocusEvent): void
  (e: 'focus', event: FocusEvent): void
}>()

const slots = useSlots()
const inputRef = ref<HTMLInputElement | HTMLTextAreaElement | null>(null)
const passwordVisible = ref(false)

const fieldContext = useFormFieldContext(() => ({
  controlId: props.controlId,
  invalid: props.invalid,
  warning: props.warning,
  ariaLabel: props.ariaLabel,
  ariaLabelledby: props.ariaLabelledby,
  ariaDescribedby: props.ariaDescribedby,
}))

const currentValue = computed(() => props.modelValue ?? props.value ?? '')
const isTextarea = computed(() => props.type === 'textarea')
const isSearch = computed(() => props.type === 'search' || props.type === 'visualSearch')
const hasValue = computed(
  () => currentValue.value !== '' && currentValue.value !== null && currentValue.value !== undefined
)
const showClear = computed(
  () => (props.clearable || isSearch.value) && hasValue.value && !props.disabled && !props.readOnly
)
const showPasswordToggle = computed(() => props.showPassword && !isTextarea.value)
const hasEndIcon = computed(() => showClear.value || showPasswordToggle.value)
const hasDualEndIcon = computed(() => Boolean(showClear.value && showPasswordToggle.value))
const hasWordLimit = computed(() => Boolean(props.showWordLimit && props.maxlength))
const startIconName = computed(() => props.prefixIcon || (isSearch.value ? 'search' : undefined))
const hasStartIcon = computed(() => Boolean(startIconName.value || slots.icon))
const hasPrefix = computed(() => !isSearch.value && Boolean(slots.prefix))
const hasSuffix = computed(() => !isSearch.value && Boolean(slots.suffix))
const hasAdornments = computed(() => hasPrefix.value || hasSuffix.value)
const charCount = computed(() => String(currentValue.value ?? '').length)

const resolvedAutocomplete = computed(() => {
  if (props.autocomplete === undefined) return undefined
  if (props.autocomplete === true) return 'on'
  if (props.autocomplete === false) return 'off'
  return props.autocomplete || 'off'
})

const effectiveType = computed(() => {
  if (props.type === 'visualSearch') return 'text'
  if (props.type === 'password' && props.showPassword) {
    return passwordVisible.value ? 'text' : 'password'
  }
  return props.type
})

const inputClasses = computed(() =>
  cx(
    CS.input.input,
    props.type && CS.input[`input-type-${props.type}`],
    hasAdornments.value && CS.input['input-adorned'],
    props.readOnly && CS.input['input-readonly'],
    fieldContext.value.invalid && !hasAdornments.value && CS.input['input-invalid'],
    fieldContext.value.warning && !fieldContext.value.invalid && !hasAdornments.value && CS.input['input-warning'],
    hasStartIcon.value && CS.input['input-has-icon-start'],
    hasEndIcon.value && CS.input['input-has-icon-end'],
    hasDualEndIcon.value && 'cs-input-dual-icon-end'
  )
)

const adornedContainerClasses = computed(() =>
  cx(
    CS.input['input-adorned-container'],
    props.disabled && CS.input['input-adorned-container-disabled'],
    props.readOnly && !props.disabled && CS.input['input-adorned-container-readonly'],
    fieldContext.value.invalid && CS.input['input-adorned-container-invalid'],
    fieldContext.value.warning && !fieldContext.value.invalid && CS.input['input-adorned-container-warning']
  )
)

function onInput(event: Event) {
  const value = (event.target as HTMLInputElement | HTMLTextAreaElement).value
  emit('update:modelValue', value)
  emit('change', { value })
  emit('input', event)
}

function onWheel(event: WheelEvent) {
  if (effectiveType.value === 'number') {
    ;(event.currentTarget as HTMLInputElement).blur()
  }
}

function clear() {
  inputRef.value?.focus()
  emit('update:modelValue', '')
  emit('change', { value: '' })
  emit('clear')
}

onMounted(() => {
  if (props.autoFocus) {
    inputRef.value?.focus()
  }
})

defineExpose({
  focus: () => inputRef.value?.focus(),
  select: () => inputRef.value?.select(),
  blur: () => inputRef.value?.blur(),
})
</script>

<template>
  <div v-if="isTextarea" :class="[CS.textarea.root, 'cs-input-root', hasWordLimit && 'cs-input-with-word-limit']">
    <textarea
      :id="fieldContext.controlId"
      ref="inputRef"
      :class="
        cx(
          CS.textarea.textarea,
          readOnly && CS.textarea['textarea-readonly'],
          fieldContext.invalid && CS.textarea['textarea-invalid'],
          fieldContext.warning && !fieldContext.invalid && CS.textarea['textarea-warning']
        )
      "
      :name="name"
      :value="currentValue"
      :rows="rows"
      :placeholder="placeholder"
      :disabled="disabled"
      :readonly="readOnly || undefined"
      :autofocus="autoFocus || undefined"
      :maxlength="maxlength"
      :autocomplete="resolvedAutocomplete"
      :spellcheck="spellcheck"
      :autocorrect="disableBrowserAutocorrect ? 'off' : undefined"
      :autocapitalize="disableBrowserAutocorrect ? 'off' : undefined"
      :aria-label="ariaLabel"
      :aria-labelledby="fieldContext.ariaLabelledby"
      :aria-describedby="fieldContext.ariaDescribedby"
      :aria-required="ariaRequired ? 'true' : undefined"
      :aria-invalid="fieldContext.invalid ? 'true' : undefined"
      @input="onInput"
      @blur="emit('blur', $event)"
      @focus="emit('focus', $event)"
      @keydown="emit('keydown', $event)"
      @keyup="emit('keyup', $event)"
    />
    <span v-if="showWordLimit && maxlength" class="cs-input-word-count">{{ charCount }} / {{ maxlength }}</span>
  </div>
  <div v-else :class="[CS.input['input-container'], CS.input.root, 'cs-input-root', hasWordLimit && 'cs-input-with-word-limit']">
    <span v-if="hasStartIcon" :class="CS.input['input-icon-start']">
      <slot name="icon"><Icon v-if="startIconName" :name="startIconName" /></slot>
    </span>

    <div v-if="hasAdornments" :class="adornedContainerClasses" :aria-disabled="disabled || undefined">
      <template v-if="hasPrefix">
        <span :class="CS.input['input-prefix']" aria-hidden="true">
          <span :class="CS.input['input-adornment-content']"><slot name="prefix" /></span>
        </span>
        <span :class="CS.input['input-adornment-divider']" />
      </template>

      <input
        :id="fieldContext.controlId"
        ref="inputRef"
        :class="inputClasses"
        :name="name"
        :type="effectiveType"
        :inputmode="inputMode"
        :value="currentValue"
        :placeholder="placeholder"
        :disabled="disabled"
        :readonly="readOnly || undefined"
        :autofocus="autoFocus || undefined"
        :aria-label="ariaLabel"
        :aria-labelledby="fieldContext.ariaLabelledby"
        :aria-describedby="fieldContext.ariaDescribedby"
        :aria-required="ariaRequired ? 'true' : undefined"
        :aria-invalid="fieldContext.invalid ? 'true' : undefined"
        :autocomplete="resolvedAutocomplete"
        :spellcheck="spellcheck"
        :autocorrect="disableBrowserAutocorrect ? 'off' : undefined"
        :autocapitalize="disableBrowserAutocorrect ? 'off' : undefined"
        :maxlength="maxlength"
        :min="min"
        :max="max"
        :step="step"
        @input="onInput"
        @wheel="onWheel"
        @keydown="emit('keydown', $event)"
        @keyup="emit('keyup', $event)"
        @blur="emit('blur', $event)"
        @focus="emit('focus', $event)"
      />

      <template v-if="hasSuffix">
        <span :class="CS.input['input-adornment-divider']" />
        <span :class="CS.input['input-suffix']" aria-hidden="true">
          <span :class="CS.input['input-adornment-content']"><slot name="suffix" /></span>
        </span>
      </template>
    </div>

    <input
      v-else
      :id="fieldContext.controlId"
      ref="inputRef"
      :class="inputClasses"
      :name="name"
      :type="effectiveType"
      :inputmode="inputMode"
      :value="currentValue"
      :placeholder="placeholder"
      :disabled="disabled"
      :readonly="readOnly || undefined"
      :autofocus="autoFocus || undefined"
      :aria-label="ariaLabel"
      :aria-labelledby="fieldContext.ariaLabelledby"
      :aria-describedby="fieldContext.ariaDescribedby"
      :aria-required="ariaRequired ? 'true' : undefined"
      :aria-invalid="fieldContext.invalid ? 'true' : undefined"
      :autocomplete="resolvedAutocomplete"
      :spellcheck="spellcheck"
      :autocorrect="disableBrowserAutocorrect ? 'off' : undefined"
      :autocapitalize="disableBrowserAutocorrect ? 'off' : undefined"
      :maxlength="maxlength"
      :min="min"
      :max="max"
      :step="step"
      @input="onInput"
      @wheel="onWheel"
      @keydown="emit('keydown', $event)"
      @keyup="emit('keyup', $event)"
      @blur="emit('blur', $event)"
      @focus="emit('focus', $event)"
    />

    <span v-if="hasEndIcon" :class="CS.input['input-icon-end']">
      <IconButton
        v-if="showClear"
        :class="CS.input['input-button-right']"
        icon-name="close"
        :label="clearAriaLabel"
        @click="clear"
      />
      <IconButton
        v-if="showPasswordToggle"
        :label="passwordVisible ? '隐藏密码' : '显示密码'"
        :pressed="passwordVisible"
        @click="passwordVisible = !passwordVisible"
      >
        <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round">
          <path d="M1.5 8s2.4-4.2 6.5-4.2S14.5 8 14.5 8 12.1 12.2 8 12.2 1.5 8 1.5 8Z" />
          <circle cx="8" cy="8" r="2.1" />
          <!-- 明文态才画斜线：图标表示「再点一下就隐藏」 -->
          <path v-if="passwordVisible" d="M2.5 13.5 13.5 2.5" />
        </svg>
      </IconButton>
    </span>
    <span v-if="showWordLimit && maxlength" class="cs-input-word-count">{{ charCount }} / {{ maxlength }}</span>
  </div>
</template>

<style scoped lang="scss">
.cs-input-root {
  position: relative;
}

.cs-input-with-word-limit {
  margin-block-end: 18px;
}

.cs-input-dual-icon-end {
  padding-inline-end: 64px !important;
}

/* 两个辅助按钮同时出现时（可清除 + 可显隐）横向排布，避免叠在一起 */
:deep([class*='input-icon-end']) {
  display: flex;
  align-items: center;
  gap: 2px;
}

/* 关闭浏览器自带的密码显隐按钮（Edge/IE 会通过 ::-ms-reveal 叠加原生控件，
   否则会和上面这组按钮并排出现两个眼睛）。 */
input[type='password']::-ms-reveal,
input[type='password']::-ms-clear {
  display: none;
}

.cs-input-word-count {
  position: absolute;
  inset-inline-end: 0;
  top: 100%;
  margin-top: 2px;
  font-size: 12px;
  line-height: 14px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  pointer-events: none;
}
</style>
