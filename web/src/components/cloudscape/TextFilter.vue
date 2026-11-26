<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import Input from './Input.vue'
import { CS } from './classes'
import { joinIds } from './form-field-context'
import { cx } from './utils'

const DEBOUNCE_DELAY_MS = 200

const props = withDefaults(
  defineProps<{
    modelValue?: string
    filteringText?: string
    filteringPlaceholder?: string
    filteringAriaLabel?: string
    filteringClearAriaLabel?: string
    countText?: string
    disabled?: boolean
    loading?: boolean
    disableBrowserAutocorrect?: boolean
    controlId?: string
    ariaLabelledby?: string
    ariaDescribedby?: string
  }>(),
  {
    modelValue: undefined,
    filteringText: undefined,
    filteringPlaceholder: 'Filter',
    filteringAriaLabel: 'Filter',
    filteringClearAriaLabel: '清除筛选',
    countText: undefined,
    disabled: false,
    loading: false,
    disableBrowserAutocorrect: false,
    controlId: undefined,
    ariaLabelledby: undefined,
    ariaDescribedby: undefined,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'change', detail: { filteringText: string }): void
  (e: 'delayed-change', detail: { filteringText: string }): void
}>()

const inputRef = ref<InstanceType<typeof Input> | null>(null)
const resultsId = `cs-text-filter-results-${useId()}`
let debounceTimer: ReturnType<typeof setTimeout> | undefined

const currentValue = computed(() => props.modelValue ?? props.filteringText ?? '')
const showResults = computed(() => Boolean(currentValue.value && props.countText && !props.disabled))
const effectiveDescribedby = computed(() =>
  joinIds(showResults.value ? resultsId : undefined, props.ariaDescribedby)
)

function onUpdate(value: string) {
  emit('update:modelValue', value)
  emit('change', { filteringText: value })

  if (debounceTimer !== undefined) clearTimeout(debounceTimer)
  debounceTimer = setTimeout(() => {
    debounceTimer = undefined
    emit('delayed-change', { filteringText: value })
  }, DEBOUNCE_DELAY_MS)
}

onBeforeUnmount(() => {
  if (debounceTimer !== undefined) {
    clearTimeout(debounceTimer)
    debounceTimer = undefined
  }
})

defineExpose({
  focus: () => inputRef.value?.focus(),
})
</script>

<template>
  <div :class="CS['text-filter'].root">
    <Input
      ref="inputRef"
      :model-value="currentValue"
      type="search"
      :class="cx(CS['text-filter'].input)"
      :placeholder="filteringPlaceholder"
      :aria-label="filteringAriaLabel"
      :clear-aria-label="filteringClearAriaLabel"
      :disabled="disabled"
      :autocomplete="false"
      :disable-browser-autocorrect="disableBrowserAutocorrect"
      :control-id="controlId"
      :aria-labelledby="ariaLabelledby"
      :aria-describedby="effectiveDescribedby"
      @update:model-value="onUpdate"
    />
    <div
      v-if="showResults"
      :id="resultsId"
      :class="CS['text-filter'].results"
      :aria-live="loading ? 'off' : 'polite'"
    >
      {{ countText }}
    </div>
  </div>
</template>
