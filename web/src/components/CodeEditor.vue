<script setup lang="ts">
// 业务封装版 CodeEditor：底层复用 @acdc-awa/cloudscape-vue/code-editor（CsCodeEditor），
// 按需注入 json / yaml / markdown 语言扩展、YAML 占位符中性化校验、中文化诊断文案与 YAML 标量着色。
import { computed, ref } from 'vue'
import {
  CsCodeEditor,
  type CodeEditorDiagnostic,
  type CodeEditorMode,
} from '@acdc-awa/cloudscape-vue/code-editor'
import { json } from '@codemirror/lang-json'
import { markdown } from '@codemirror/lang-markdown'
import { yaml } from '@codemirror/lang-yaml'
import { syntaxTree } from '@codemirror/language'
import { EditorState, type Extension } from '@codemirror/state'
import { Decoration, EditorView, ViewPlugin, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import { parseDocument } from 'yaml'

const props = withDefaults(
  defineProps<{
    modelValue?: string
    language?: string
    height?: string | number
    minHeight?: number
    readonly?: boolean
    invalid?: boolean
    warning?: boolean
    placeholder?: string
    lint?: boolean
    resizable?: boolean
    lineNumbers?: boolean
    fontFamily?: 'mono' | 'sans'
    showStatusBar?: boolean
    previewable?: boolean
    mode?: CodeEditorMode
    editTabLabel?: string
    previewTabLabel?: string
    extensions?: Extension[]
  }>(),
  {
    modelValue: '',
    language: 'yaml',
    height: '360px',
    minHeight: 160,
    readonly: false,
    invalid: undefined,
    warning: undefined,
    placeholder: '',
    lint: true,
    resizable: true,
    lineNumbers: true,
    fontFamily: 'mono',
    showStatusBar: true,
    previewable: false,
    mode: undefined,
    editTabLabel: '编辑',
    previewTabLabel: '预览',
    extensions: () => [],
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', v: string): void
  (e: 'update:mode', mode: CodeEditorMode): void
  (e: 'lint', errors: number, warnings: number): void
}>()

// ==================== 按需语言扩展（不引入 @codemirror/language-data） ====================
const languageExtension = computed<Extension | undefined>(() => {
  const normalized = (props.language || '').trim().toLowerCase()
  if (normalized === 'json') return json()
  if (normalized === 'yaml' || normalized === 'yml') return yaml()
  if (normalized === 'markdown' || normalized === 'md') return markdown()
  return undefined
})

// ==================== YAML：占位符中性化 ====================
const INLINE_PLACEHOLDERS: RegExp[] = [
  /\$FILTER_PROXIES\([^)]*\)\$/g,
  /\{filter_proxies\([^)]*\)\}/g,
  /\$ALL_PROXIES\$/g,
  /\{all_proxies\}/g,
  /\$PROXIES\$/g,
  /\{proxies\}/g,
]
const SCALAR_PLACEHOLDERS: RegExp[] = [/\$PANEL_HOST\$/g, /\$PANEL_DOMAIN\$/g, /\$SUB_DOMAIN\$/g]
const ALL_PLACEHOLDERS = [...INLINE_PLACEHOLDERS, ...SCALAR_PLACEHOLDERS]

function neutralizePlaceholders(src: string): string {
  const out: string[] = []
  for (const line of src.split('\n')) {
    let stripped = line
    for (const re of ALL_PLACEHOLDERS) stripped = stripped.replace(re, '')
    if (line.trim() !== '' && stripped.trim() === '') {
      out.push((line.match(/^[ \t]*/) as RegExpMatchArray)[0] + '- {}')
      continue
    }
    let replaced = line
    for (const re of INLINE_PLACEHOLDERS) replaced = replaced.replace(re, '{}')
    for (const re of SCALAR_PLACEHOLDERS) replaced = replaced.replace(re, 'panel.local')
    out.push(replaced)
  }
  return out.join('\n')
}

// ==================== 错误文案 ====================
const YAML_ERROR_HINTS: Record<string, string> = {
  TAB_AS_INDENT: '缩进不能使用 Tab，请改用空格',
  BAD_INDENT: '缩进不一致（同级条目必须对齐，子级需比父级更深）',
  MULTILINE_IMPLICIT_KEY: '键不能跨行，冒号前的键名需写在同一行',
  BLOCK_AS_IMPLICIT_KEY: '这里的键名写法不合法，请检查冒号与缩进',
  MISSING_CHAR: '缺少闭合字符（引号或括号没有成对）',
  DUPLICATE_KEY: '同一层级出现重复的键，后面的会覆盖前面的',
  KEY_OVER_1024_CHARS: '键名过长（超过 1024 字符）',
  UNEXPECTED_TOKEN: '存在无法解析的字符或结构',
  FLOW_MAP_KEY_INDICATOR: '流式映射 {..} 里的键写法有误',
}

function describeYamlError(code: string, fallback: string): string {
  const hint = YAML_ERROR_HINTS[code]
  return hint ? `${hint}（${code}）` : fallback
}

const JSON_ERROR_HINTS: [RegExp, string][] = [
  [/Unexpected end of JSON input/, 'JSON 不完整：缺少结尾的括号或引号'],
  [/Expected double-quoted property name/, '属性名必须用双引号包裹'],
  [/Expected property name or/, '这里应填写属性名（用双引号包裹）'],
  [/Expected ',' or '}' after property value/, '属性值之后缺少逗号或右花括号'],
  [/Expected ',' or ']' after array element/, '数组元素之后缺少逗号或右方括号'],
  [/Unterminated string/, '字符串缺少结尾的双引号'],
  [/Bad escaped character/, '字符串里的反斜杠转义不合法'],
  [/Bad control character/, '字符串里有未转义的控制字符（换行需写成 \\n）'],
  [/Unexpected non-whitespace character after JSON/, 'JSON 结束之后还有多余内容'],
  [/Unexpected token/, '存在无法解析的字符（常见原因是多写了一个逗号）'],
]

function describeJsonError(raw: string): string {
  for (const [re, hint] of JSON_ERROR_HINTS) if (re.test(raw)) return `${hint}（${raw}）`
  return `JSON 语法错误（${raw}）`
}

function lineAt(text: string, offset: number): number {
  let line = 1
  const end = Math.min(Math.max(offset, 0), text.length)
  for (let i = 0; i < end; i++) if (text.charCodeAt(i) === 10) line++
  return line
}

function resolveLine(lines: string[], line: number): number {
  let ln = line
  while (ln > 1 && (lines[ln - 1] ?? '').trim() === '') ln--
  return Math.min(Math.max(ln, 1), Math.max(1, lines.length))
}

function jsonErrorLine(src: string, raw: string): number {
  const lc = raw.match(/\(line (\d+) column (\d+)\)/)
  if (lc) return Number(lc[1])
  const at = raw.match(/at position (\d+)/)
  if (at) return lineAt(src, Number(at[1]))
  try {
    const doc = parseDocument(src, { prettyErrors: false })
    const pos = doc.errors[0]?.pos?.[0]
    if (typeof pos === 'number') return lineAt(src, pos)
  } catch {
    // fallback
  }
  return 1
}

function buildYamlDiags(src: string): CodeEditorDiagnostic[] {
  const neutral = neutralizePlaceholders(src)
  let doc
  try {
    doc = parseDocument(neutral, { prettyErrors: false })
  } catch {
    return []
  }
  const out: CodeEditorDiagnostic[] = []
  for (const err of doc.errors) {
    out.push({
      line: lineAt(neutral, err.pos[0] ?? 0),
      severity: 'error',
      message: describeYamlError(err.code, err.message.split('\n')[0]),
    })
  }
  for (const warn of doc.warnings) {
    out.push({
      line: lineAt(neutral, warn.pos[0] ?? 0),
      severity: 'warning',
      message: describeYamlError(warn.code, warn.message.split('\n')[0]),
    })
  }
  return out
}

function buildJsonDiags(src: string): CodeEditorDiagnostic[] {
  try {
    JSON.parse(src)
    return []
  } catch (e) {
    const raw = e instanceof Error ? e.message : String(e)
    return [{ line: jsonErrorLine(src, raw), severity: 'error', message: describeJsonError(raw) }]
  }
}

function businessLinter(src: string, lang: string): CodeEditorDiagnostic[] {
  if (src.trim() === '') return []
  const normalized = lang.toLowerCase()
  const raw =
    normalized === 'json'
      ? buildJsonDiags(src)
      : normalized === 'yaml' || normalized === 'yml'
      ? buildYamlDiags(src)
      : []
  const lines = src.split('\n')
  const seen = new Set<string>()
  const out: CodeEditorDiagnostic[] = []
  for (const d of raw) {
    const ln = resolveLine(lines, d.line)
    const key = `${d.severity}:${ln}:${d.message}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ ...d, line: ln })
  }
  return out
}

// ==================== YAML 字面量着色 ====================
const NUMBER_RE = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/
const BOOL_NULL_RE = /^(?:true|false|null|~)$/i
const scalarMark = Decoration.mark({ class: 'cm-lit-number' })
const boolMark = Decoration.mark({ class: 'cm-lit-bool' })

function buildScalarDecorations(v: EditorView): DecorationSet {
  const marks: { from: number; to: number; deco: Decoration }[] = []
  for (const { from, to } of v.visibleRanges) {
    syntaxTree(v.state).iterate({
      from,
      to,
      enter: (node) => {
        if (node.name !== 'Literal' || node.node.parent?.name === 'Key') return
        const text = v.state.doc.sliceString(node.from, node.to)
        if (NUMBER_RE.test(text)) marks.push({ from: node.from, to: node.to, deco: scalarMark })
        else if (BOOL_NULL_RE.test(text)) marks.push({ from: node.from, to: node.to, deco: boolMark })
      },
    })
  }
  return marks.length ? Decoration.set(marks.map((m) => m.deco.range(m.from, m.to))) : Decoration.none
}

const scalarTypeHighlighter = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet
    constructor(v: EditorView) {
      this.decorations = buildScalarDecorations(v)
    }
    update(u: ViewUpdate) {
      if (u.docChanged || u.viewportChanged) this.decorations = buildScalarDecorations(u.view)
    }
  },
  { decorations: (plugin) => plugin.decorations }
)

// CodeMirror 内置 UI 词条中文映射（搜索/替换面板、行跳转、折叠等）。
// TODO: 后续全站接入多语言（i18n）时，按当前 locale 动态切换词典。
const CM_ZH_CN_PHRASES: Record<string, string> = {
  // @codemirror/search
  Find: '查找',
  Replace: '替换',
  next: '下一个',
  previous: '上一个',
  all: '全部选中',
  'match case': '区分大小写',
  'by word': '全字匹配',
  regexp: '正则表达式',
  replace: '替换',
  'replace all': '全部替换',
  close: '关闭',
  'Go to line': '跳转到行',
  go: '跳转',
  'current match': '当前匹配',
  'on line': '位于第',
  'replaced match on line $': '已替换第 $ 行的匹配项',
  'replaced $ matches': '已替换 $ 处匹配',
  // @codemirror/view & @codemirror/language
  'Control character': '控制字符',
  'Selection deleted': '已删除选中内容',
  'Folded lines': '已折叠行',
  'Unfolded lines': '已展开行',
  'Fold line': '折叠行',
  'Unfold line': '展开行',
}

const cmZhPhrasesExtension = EditorState.phrases.of(CM_ZH_CN_PHRASES)

const extraExtensions = computed<Extension[]>(() => {
  const base: Extension[] = [cmZhPhrasesExtension]
  const lang = props.language.toLowerCase()
  if (lang === 'yaml' || lang === 'yml') {
    base.push(scalarTypeHighlighter)
  }
  return props.extensions.length ? [...base, ...props.extensions] : base
})

const innerRef = ref<InstanceType<typeof CsCodeEditor> | null>(null)

function insertAtCursor(text: string) {
  const view = innerRef.value?.getView()
  if (!view) {
    emit('update:modelValue', (props.modelValue ?? '') + text)
    return
  }
  const { from, to } = view.state.selection.main
  view.dispatch({
    changes: { from, to, insert: text },
    selection: { anchor: from + text.length },
  })
  view.focus()
}

function wrapSelection(prefix: string, suffix: string, fallbackText = '') {
  const view = innerRef.value?.getView()
  if (!view) {
    emit('update:modelValue', (props.modelValue ?? '') + `${prefix}${fallbackText}${suffix}`)
    return
  }
  const { from, to } = view.state.selection.main
  const selected = view.state.doc.sliceString(from, to)
  const inner = selected || fallbackText
  const insert = `${prefix}${inner}${suffix}`
  view.dispatch({
    changes: { from, to, insert },
    selection: {
      anchor: from + prefix.length,
      head: from + prefix.length + inner.length,
    },
  })
  view.focus()
}

function insertLinePrefix(prefix: string) {
  const view = innerRef.value?.getView()
  if (!view) {
    const cur = props.modelValue ?? ''
    const sep = cur && !cur.endsWith('\n') ? '\n' : ''
    emit('update:modelValue', cur + sep + prefix)
    return
  }
  const { from, to } = view.state.selection.main
  const startLine = view.state.doc.lineAt(from)
  const endLine = view.state.doc.lineAt(to)
  const changes: { from: number; to: number; insert: string }[] = []
  for (let ln = startLine.number; ln <= endLine.number; ln++) {
    const line = view.state.doc.line(ln)
    changes.push({ from: line.from, to: line.from, insert: prefix })
  }
  view.dispatch({
    changes,
    selection: { anchor: to + prefix.length * (endLine.number - startLine.number + 1) },
  })
  view.focus()
}

function validate(): { errors: number; warnings: number; messages: string[] } {
  const view = innerRef.value?.getView()
  const src = view ? view.state.doc.toString() : (props.modelValue ?? '')
  const diags = props.lint ? businessLinter(src, props.language) : []
  const errors = diags.filter((d) => d.severity === 'error').length
  const warnings = diags.filter((d) => d.severity === 'warning').length
  return {
    errors,
    warnings,
    messages: diags.map((d) => `第 ${d.line} 行：${d.message}`),
  }
}

defineExpose({
  insertAtCursor,
  wrapSelection,
  insertLinePrefix,
  validate,
  focus: () => innerRef.value?.focus(),
  openSearch: () => innerRef.value?.openSearch(),
  setMode: (m: CodeEditorMode) => innerRef.value?.setMode(m),
  getView: () => innerRef.value?.getView() ?? null,
})
</script>

<template>
  <div class="x-code-editor-wrap">
    <CsCodeEditor
      ref="innerRef"
      :model-value="modelValue"
      :language="language"
      :language-extension="languageExtension"
      :height="height"
      :min-height="minHeight"
      :readonly="readonly"
      :invalid="invalid"
      :warning="warning"
      :placeholder="placeholder"
      :lint="lint"
      :linter="businessLinter"
      :extensions="extraExtensions"
      :resizable="resizable"
      :line-numbers="lineNumbers"
      :font-family="fontFamily"
      :show-status-bar="showStatusBar"
      :previewable="previewable"
      :mode="mode"
      :edit-tab-label="editTabLabel"
      :preview-tab-label="previewTabLabel"
      @update:model-value="(v) => emit('update:modelValue', v)"
      @update:mode="(m) => emit('update:mode', m)"
      @lint="(e, w) => emit('lint', e, w)"
    >
      <template v-if="$slots.toolbar" #toolbar="slotProps">
        <slot name="toolbar" v-bind="slotProps" />
      </template>
      <template v-if="$slots.preview" #preview>
        <slot name="preview" />
      </template>
    </CsCodeEditor>
  </div>
</template>

<style scoped>
.x-code-editor-wrap :deep(.cm-lit-number) {
  color: #b45309;
}

.x-code-editor-wrap :deep(.cm-lit-bool) {
  color: #7c3aed;
  font-weight: 600;
}

:global(html.dark) .x-code-editor-wrap :deep(.cm-lit-number) {
  color: #f5b971;
}

:global(html.dark) .x-code-editor-wrap :deep(.cm-lit-bool) {
  color: #d7a8ff;
}
</style>
