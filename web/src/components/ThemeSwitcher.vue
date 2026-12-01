<script setup lang="ts">
import { ref } from 'vue'
import { CsIcon, CsPopover, CsTooltip } from '@acdc-awa/cloudscape-vue'
import { useThemeStore, type ThemeMode } from '@/stores/theme'

const theme = useThemeStore()
const open = ref(false)

const options: { value: ThemeMode; label: string; icon: string }[] = [
  { value: 'light', label: '浅色', icon: 'sun' },
  { value: 'dark', label: '深色', icon: 'moon' },
  { value: 'system', label: '跟随系统', icon: 'light-dark' },
]

function selectMode(value: ThemeMode) {
  theme.setMode(value)
  open.value = false
}
</script>

<template>
  <CsPopover v-model:visible="open" placement="bottom-end" :width="156">
    <template #reference>
      <CsTooltip :content="theme.modeTooltip" placement="bottom" :disabled="open">
        <button
          type="button"
          class="theme-trigger"
          :class="{ 'is-active': open }"
          :aria-label="theme.modeTooltip"
          :aria-expanded="open"
          aria-haspopup="menu"
        >
          <CsIcon :name="theme.modeIcon" size="medium" />
        </button>
      </CsTooltip>
    </template>

    <ul class="theme-menu-list" role="menu" aria-label="切换主题模式">
      <li v-for="opt in options" :key="opt.value" role="none">
        <button
          type="button"
          class="theme-menu-item"
          :class="{ 'is-selected': theme.mode === opt.value }"
          role="menuitemradio"
          :aria-checked="theme.mode === opt.value"
          @click="selectMode(opt.value)"
        >
          <span class="theme-menu-left">
            <CsIcon :name="opt.icon" size="normal" />
            <span>{{ opt.label }}</span>
          </span>
          <CsIcon v-if="theme.mode === opt.value" name="check" size="small" class="theme-check" />
        </button>
      </li>
    </ul>
  </CsPopover>
</template>

<style scoped lang="scss">
.theme-trigger {
  position: relative;
  inline-size: 32px;
  block-size: 32px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  border-radius: var(--border-radius-input-k1q34z, 8px);
  background: transparent;
  color: var(--color-text-interactive-default-pauydh, #424650);
  cursor: pointer;
  padding: 0;
  transition: background 0.15s ease, color 0.15s ease;

  &:hover,
  &.is-active {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    color: var(--color-text-interactive-hover-zj1911, #0f141a);
  }

  &:focus-visible {
    outline: 2px solid var(--color-border-item-focused-sewkzn, #006ce0);
    outline-offset: 2px;
  }
}

.theme-menu-list {
  list-style: none;
  margin: -12px;
  padding: 6px;
}

.theme-menu-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-xs-m9b7jf, 8px);
  inline-size: 100%;
  padding-block: 7px;
  padding-inline: var(--space-xs-m9b7jf, 8px);
  border: 0;
  border-radius: var(--border-radius-input-k1q34z, 8px);
  background: transparent;
  color: var(--color-text-body-default-b2us04, #0f141a);
  font: inherit;
  font-size: var(--font-size-body-m-tq5a14, 14px);
  text-align: start;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f2f3f3);
    outline: none;
  }

  &:focus-visible {
    box-shadow: inset 0 0 0 2px var(--color-border-item-focused-sewkzn, #006ce0);
  }

  &.is-selected {
    color: var(--color-text-link-default-qabnuk, #006ce0);
    font-weight: 600;
  }
}

.theme-menu-left {
  display: inline-flex;
  align-items: center;
  gap: var(--space-xs-m9b7jf, 8px);
}

.theme-check {
  flex-shrink: 0;
}
</style>
