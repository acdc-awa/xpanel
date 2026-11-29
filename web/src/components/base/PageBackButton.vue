<script setup lang="ts">
import { computed } from 'vue'
import { CsIcon } from '@acdc-awa/cloudscape-vue'
import { usePageBack, type PageBackFallback } from '@/composables/usePageBack'

const props = withDefaults(
  defineProps<{
    fallback: PageBackFallback
    fallbackLabel?: string
  }>(),
  {
    fallbackLabel: '返回列表',
  },
)

const { canGoBack, backTitle, goBack } = usePageBack(() =>
  typeof props.fallback === 'function' ? props.fallback() : props.fallback,
)

const buttonLabel = computed(() => {
  if (canGoBack.value) {
    return backTitle.value ? `返回${backTitle.value}` : '返回上一页'
  }
  return props.fallbackLabel
})
</script>

<template>
  <div class="page-back-row">
    <button type="button" class="page-back-link" @click="goBack">
      <CsIcon name="arrow-left" size="small" />
      <span>{{ buttonLabel }}</span>
    </button>
  </div>
</template>

<style scoped lang="scss">
.page-back-row {
  display: flex;
  align-items: center;
  margin-block-end: 4px;
}

.page-back-link {
  appearance: none;
  border: 0;
  background: transparent;
  padding: 2px 4px 2px 0;
  margin: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  line-height: 20px;
  font-weight: 500;
  color: var(--color-text-body-secondary-66ygbb);
  cursor: pointer;
  transition: color 0.15s ease;

  &:hover {
    color: var(--color-text-link-default-qabnuk);
  }

  &:focus-visible {
    outline: 2px solid var(--color-border-item-focused-sewkzn);
    outline-offset: 2px;
    border-radius: 4px;
  }
}
</style>
