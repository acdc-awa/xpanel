/**
 * 仪表盘 ECharts 图表主题工具：统一读取 Cloudscape CSS token 与分类调色板，
 * 确保明暗主题切换时饼图与柱状图保持同色系。
 */
export const CHART_PALETTE_TOKENS: Array<[string, string]> = [
  ['--color-text-link-default-qabnuk', '#006ce0'],
  ['--color-charts-palette-categorical-3-2qk36g', '#2ea597'],
  ['--color-charts-palette-categorical-5-5cbtgt', '#e07941'],
  ['--color-charts-palette-categorical-1-r41m2k', '#688ae8'],
  ['--color-text-status-success-1i2jf8', '#1d8102'],
  ['--color-charts-palette-categorical-2-37jc27', '#c33d69'],
  ['--color-text-body-secondary-66ygbb', '#656871'],
  ['--color-text-status-info-55w81a', '#00a1c9'],
]

export const CHART_FONT_FAMILY =
  "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"

export function readChartToken(el: HTMLElement, token: string, fallbackTokenOrColor: string): string {
  const style = getComputedStyle(el)
  const val = style.getPropertyValue(token).trim()
  if (val) return val
  if (fallbackTokenOrColor.startsWith('--')) {
    return style.getPropertyValue(fallbackTokenOrColor).trim()
  }
  return fallbackTokenOrColor
}

export function getChartPalette(el: HTMLElement): string[] {
  return CHART_PALETTE_TOKENS.map(([token, fallback]) => readChartToken(el, token, fallback))
}

export function escapeChartHtml(raw: string): string {
  return String(raw)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}
