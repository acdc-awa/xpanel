<script setup lang="ts">
import { computed, ref } from 'vue'
import { CsPopover } from '@acdc-awa/cloudscape-vue'
import { keymap } from '@codemirror/view'
import CodeEditor from '@/components/CodeEditor.vue'
import { renderMarkdown } from '@/utils/markdown'

const props = withDefaults(
  defineProps<{
    modelValue?: string
    height?: string | number
    minHeight?: number
    placeholder?: string
    emptyPreviewText?: string
    renderer?: (src: string) => string
    showTablePicker?: boolean
    readonly?: boolean
  }>(),
  {
    modelValue: '',
    height: 360,
    minHeight: 180,
    placeholder: '在此输入 Markdown 内容...',
    emptyPreviewText: '暂无可预览的内容，请切回「编辑」输入 Markdown。',
    renderer: undefined,
    showTablePicker: true,
    readonly: false,
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
}>()

const editorRef = ref<InstanceType<typeof CodeEditor> | null>(null)
const tablePopoverOpen = ref(false)
const hoverRows = ref(2)
const hoverCols = ref(2)

function onGridHover(r: number, c: number) {
  hoverRows.value = r
  hoverCols.value = c
}

function wrap(prefix: string, suffix: string, placeholder: string) {
  editorRef.value?.wrapSelection(prefix, suffix, placeholder)
}

function prefixLine(prefix: string) {
  editorRef.value?.insertLinePrefix(prefix)
}

function insertAtCursor(text: string) {
  editorRef.value?.insertAtCursor(text)
}

function insertTable(rows: number, cols: number) {
  const header = '| ' + Array.from({ length: cols }, (_, i) => `列 ${i + 1}`).join(' | ') + ' |'
  const divider = '| ' + Array.from({ length: cols }, () => '---').join(' | ') + ' |'
  const bodyRows = Array.from(
    { length: rows },
    () => '| ' + Array.from({ length: cols }, () => '内容').join(' | ') + ' |'
  ).join('\n')

  const cur = props.modelValue ?? ''
  const leading = cur && !cur.endsWith('\n') ? '\n\n' : cur ? '\n' : ''
  insertAtCursor(`${leading}${header}\n${divider}\n${bodyRows}\n`)
  tablePopoverOpen.value = false
}

// Ctrl/Cmd + B / I / K 快捷键
const markdownKeymap = keymap.of([
  {
    key: 'Mod-b',
    run: () => {
      wrap('**', '**', '粗体')
      return true
    },
  },
  {
    key: 'Mod-i',
    run: () => {
      wrap('*', '*', '斜体')
      return true
    },
  },
  {
    key: 'Mod-k',
    run: () => {
      wrap('[', '](https://)', '链接文字')
      return true
    },
  },
])

const renderedHtml = computed(() => {
  const src = props.modelValue ?? ''
  if (props.renderer) return props.renderer(src)
  return renderMarkdown(src)
})

defineExpose({
  insertAtCursor,
  wrapSelection: wrap,
  insertLinePrefix: prefixLine,
  focus: () => editorRef.value?.focus(),
})
</script>

<template>
  <CodeEditor
    ref="editorRef"
    :model-value="modelValue"
    language="markdown"
    :height="height"
    :min-height="minHeight"
    :readonly="readonly"
    :placeholder="placeholder"
    :lint="false"
    :line-numbers="false"
    font-family="sans"
    :show-status-bar="false"
    :extensions="[markdownKeymap]"
    previewable
    resizable
    @update:model-value="(v) => emit('update:modelValue', v)"
  >
    <template v-if="!readonly" #toolbar>
      <div class="md-toolbar">
        <div class="md-tool-group">
          <button type="button" class="md-tool-btn" title="标题 (##)" @click="prefixLine('## ')">H</button>
          <button
            type="button"
            class="md-tool-btn is-bold"
            title="粗体 (Ctrl+B)"
            @click="wrap('**', '**', '粗体')"
          >
            B
          </button>
          <button
            type="button"
            class="md-tool-btn is-italic"
            title="斜体 (Ctrl+I)"
            @click="wrap('*', '*', '斜体')"
          >
            I
          </button>
          <button type="button" class="md-tool-btn" title="引用块 (>)" @click="prefixLine('> ')">“</button>
          <button
            type="button"
            class="md-tool-btn is-mono"
            title="行内代码"
            @click="wrap('`', '`', 'code')"
          >
            &lt;/&gt;
          </button>
          <button
            type="button"
            class="md-tool-btn"
            title="插入链接 (Ctrl+K)"
            @click="wrap('[', '](https://)', '链接文字')"
          >
            链接
          </button>
          <button
            type="button"
            class="md-tool-btn"
            title="插入图片语法"
            @click="wrap('![', '](/media/)', '图片描述')"
          >
            图片
          </button>
        </div>

        <span class="md-tool-sep" aria-hidden="true" />

        <div class="md-tool-group">
          <button type="button" class="md-tool-btn" title="无序列表" @click="prefixLine('- ')">• 列表</button>
          <button type="button" class="md-tool-btn" title="有序列表" @click="prefixLine('1. ')">1. 列表</button>

          <CsPopover v-if="showTablePicker" v-model:visible="tablePopoverOpen" placement="bottom-end" :width="170">
            <template #reference>
              <button type="button" class="md-tool-btn" title="插入表格 (最大 4×4)">⊞ 表格</button>
            </template>

            <div class="md-table-picker">
              <div class="md-table-picker-label">
                <span>插入表格：</span>
                <strong class="md-table-picker-size">{{ hoverRows }} × {{ hoverCols }}</strong>
              </div>
              <div class="md-table-grid">
                <div v-for="r in 4" :key="'r-' + r" class="md-table-row">
                  <div
                    v-for="c in 4"
                    :key="'c-' + c"
                    class="md-table-cell"
                    :class="{ 'is-active': r <= hoverRows && c <= hoverCols }"
                    @mouseenter="onGridHover(r, c)"
                    @click="insertTable(r, c)"
                  />
                </div>
              </div>
            </div>
          </CsPopover>
        </div>

        <template v-if="$slots['toolbar-extra']">
          <span class="md-tool-sep" aria-hidden="true" />
          <div class="md-tool-group">
            <slot name="toolbar-extra" :insert="insertAtCursor" />
          </div>
        </template>
      </div>
    </template>

    <template #preview>
      <div v-if="renderedHtml" class="md-preview-content markdown-content" v-html="renderedHtml" />
      <div v-else class="md-preview-empty">{{ emptyPreviewText }}</div>
    </template>
  </CodeEditor>
</template>

<style scoped lang="scss">
.md-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.md-tool-group {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.md-tool-sep {
  inline-size: 1px;
  block-size: 16px;
  margin: 0 4px;
  background: var(--color-border-divider-default-diwd4w, #d5dbdb);
}

.md-tool-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 26px;
  min-width: 26px;
  padding: 0 7px;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--color-text-interactive-default-pauydh, #424650);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;

  &:hover {
    background: var(--color-background-dropdown-item-hover-pvfsrg, #f0f1f4);
    color: var(--color-text-interactive-hover-zj1911, #0f141a);
  }

  &:focus-visible {
    outline: 2px solid var(--color-border-item-focused-sewkzn, #006ce0);
    outline-offset: -2px;
    color: var(--color-text-interactive-hover-zj1911, #0f141a);
  }

  &.is-bold {
    font-weight: 700;
  }

  &.is-italic {
    font-style: italic;
    font-family: Georgia, serif;
  }

  &.is-mono {
    font-family: var(--x-font-mono);
    font-size: 12px;
  }
}

.md-table-picker {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.md-table-picker-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
}

.md-table-picker-size {
  color: var(--color-text-link-default-qabnuk, #006ce0);
}

.md-table-grid {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.md-table-row {
  display: flex;
  gap: 4px;
}

.md-table-cell {
  width: 28px;
  height: 22px;
  border: 1px solid var(--color-border-input-default-jtkw9d, #8c8c94);
  border-radius: 4px;
  background: var(--color-background-container-content-mjfil9, #ffffff);
  cursor: pointer;
  transition: background-color 0.1s ease, border-color 0.1s ease;

  &.is-active {
    background: var(--color-background-item-selected-dotkup, rgba(9, 114, 211, 0.15));
    border-color: var(--color-border-item-selected-7104rh, #006ce0);
  }
}

.md-preview-content {
  font-size: 14px;
  line-height: 1.7;
  word-break: break-word;

  :deep(> :first-child) {
    margin-top: 0;
  }

  :deep(> :last-child) {
    margin-bottom: 0;
  }
}

.md-preview-empty {
  color: var(--color-text-body-secondary-66ygbb, #5f6b7a);
  font-size: 13px;
  padding: 24px 0;
  text-align: center;
}
</style>
