<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

defineOptions({ inheritAttrs: false })

const props = withDefaults(
  defineProps<{
    html: string
    zoomable?: boolean
  }>(),
  {
    zoomable: false,
  },
)

const previewSrc = ref('')
const previewAlt = ref('')

function closePreview() {
  previewSrc.value = ''
  previewAlt.value = ''
}

function handleClick(event: MouseEvent) {
  if (!props.zoomable) return
  const target = event.target
  if (!(target instanceof HTMLImageElement)) return
  // 图片包在超链接内时保留原链接跳转，不劫持点击
  if (target.closest('a')) return
  const src = target.currentSrc || target.getAttribute('src') || ''
  if (!src) return
  previewSrc.value = src
  previewAlt.value = target.getAttribute('alt') || ''
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !previewSrc.value) return
  // 捕获阶段先关闭大图灯箱，避免同时把下层的公告 CsModal 关掉
  event.preventDefault()
  event.stopImmediatePropagation()
  closePreview()
}

watch(
  () => Boolean(previewSrc.value),
  (open) => {
    if (open) {
      window.addEventListener('keydown', handleKeydown, true)
    } else {
      window.removeEventListener('keydown', handleKeydown, true)
    }
  },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown, true)
})
</script>

<template>
  <div
    v-bind="$attrs"
    class="markdown-content"
    :class="{ 'is-zoomable': zoomable }"
    v-html="html"
    @click="handleClick"
  />

  <Teleport to="body">
    <div
      v-if="previewSrc"
      class="md-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label="图片放大预览"
      @click="closePreview"
    >
      <button
        type="button"
        class="md-lightbox-close"
        aria-label="关闭图片预览"
        @click.stop="closePreview"
      >
        ×
      </button>
      <img
        class="md-lightbox-img"
        :src="previewSrc"
        :alt="previewAlt"
        referrerpolicy="no-referrer"
        @click.stop
      />
      <div v-if="previewAlt" class="md-lightbox-caption" @click.stop>
        {{ previewAlt }}
      </div>
    </div>
  </Teleport>
</template>

<style scoped lang="scss">
.md-lightbox {
  position: fixed;
  inset: 0;
  z-index: var(--x-z-lightbox, 6000);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 24px;
  background: rgba(0, 0, 0, 0.82);
  cursor: zoom-out;
}

.md-lightbox-close {
  position: fixed;
  top: 20px;
  right: 20px;
  width: 36px;
  height: 36px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid rgba(255, 255, 255, 0.24);
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.72);
  color: #ffffff;
  font-size: 20px;
  line-height: 1;
  cursor: pointer;
  transition: background-color 0.15s ease;

  &:hover {
    background: rgba(15, 23, 42, 0.92);
  }
}

.md-lightbox-img {
  max-width: 92vw;
  max-height: 85vh;
  width: auto;
  height: auto;
  object-fit: contain;
  border-radius: 4px;
  cursor: default;
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
}

.md-lightbox-caption {
  max-width: 80vw;
  color: rgba(255, 255, 255, 0.9);
  font-size: 13px;
  line-height: 1.5;
  text-align: center;
  word-break: break-word;
}
</style>
