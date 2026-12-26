import { Marked, Renderer } from 'marked'
import type { Tokens } from 'marked'
import DOMPurify from 'dompurify'

// 独立 marked 实例（遵循标准 GFM 规范，宽表格统一包一层横向滚动容器防溢出）
const defaultTableRenderer = Renderer.prototype.table
const markdownParser = new Marked({
  gfm: true,
  breaks: false,
  renderer: {
    table(this: Renderer, token: Tokens.Table): string {
      return `<div class="md-table-wrap">${defaultTableRenderer.call(this, token)}</div>`
    },
  },
})

let sanitizeHookRegistered = false
let eagerNextFirstImage = false

function ensureSanitizeHook(): void {
  if (sanitizeHookRegistered) return
  sanitizeHookRegistered = true
  DOMPurify.addHook('afterSanitizeAttributes', (node) => {
    if (!(node instanceof Element)) return
    const tag = node.tagName.toUpperCase()
    if (tag === 'IMG') {
      if (eagerNextFirstImage) {
        eagerNextFirstImage = false
        node.removeAttribute('loading')
        node.setAttribute('fetchpriority', 'high')
      } else {
        node.setAttribute('loading', 'lazy')
      }
      node.setAttribute('decoding', 'async')
      node.setAttribute('referrerpolicy', 'no-referrer')
    } else if (tag === 'A') {
      const href = (node.getAttribute('href') || '').trim()
      if (/^https?:\/\//i.test(href)) {
        node.setAttribute('target', '_blank')
        node.setAttribute('rel', 'noopener noreferrer')
      }
    }
  })
}

export interface RenderMarkdownOptions {
  /** 首屏正文（如订阅中心使用指南）首张图片不加 loading="lazy" 并标记 fetchpriority="high"，优化 LCP */
  eagerFirstImage?: boolean
}

/**
 * 将 Markdown 文本渲染为可直接交给 v-html 的 HTML。
 *
 * 返回值必须是消毒过的：公告由管理员撰写，但管理员账号一旦被盗/被越权，
 * 未消毒的 HTML 会直接在所有已登录用户（含客户端）的浏览器里执行。
 * 因此出口统一过 DOMPurify，解析失败也不回退成原始 HTML。
 */
export function renderMarkdown(
  content?: string | null,
  options?: RenderMarkdownOptions,
): string {
  if (!content) return ''
  ensureSanitizeHook()
  eagerNextFirstImage = Boolean(options?.eagerFirstImage)
  try {
    return DOMPurify.sanitize(markdownParser.parse(content) as string)
  } catch {
    return DOMPurify.sanitize(content)
  } finally {
    eagerNextFirstImage = false
  }
}

export interface PlanMarkdownVars {
  trafficGb: number
  priceCents: number
  durationDays: number
}

export const DEFAULT_PLAN_MARKDOWN = `### **{{traffic}}** / **{{price}}** / {{duration}}

- 包含 **{{traffic}}** 高速流量
- 有效期 **{{duration}}**
- 全量优质节点与中转链路授权
- 全面兼容 Mihomo / Clash 生态`

function formatPlanTraffic(gib: number): string {
  if (gib >= 1024) return `${+(gib / 1024).toFixed(2)} TiB`
  return `${gib} GiB`
}

/**
 * 解析套餐描述中的占位符（{{traffic}} / {{price}} / {{duration}}）并渲染为安全 HTML。
 * 描述为空时回退到默认 Markdown 模板；同时兼容历史 $TRAFFIC$ / $DURATION$ 占位符。
 */
export function renderPlanMarkdown(content: string | null | undefined, vars: PlanMarkdownVars): string {
  const raw = content && content.trim() ? content : DEFAULT_PLAN_MARKDOWN
  const trafficText = formatPlanTraffic(vars.trafficGb)
  const priceText = `¥${(vars.priceCents / 100).toFixed(2)}`
  const durationText = `${vars.durationDays} 天`

  const resolved = raw
    .replace(/\{\{\s*traffic\s*\}\}/g, trafficText)
    .replace(/\{\{\s*price\s*\}\}/g, priceText)
    .replace(/\{\{\s*duration\s*\}\}/g, durationText)
    .replace(/\$TRAFFIC\$/g, trafficText)
    .replace(/\$DURATION\$/g, String(vars.durationDays))

  return renderMarkdown(resolved)
}
