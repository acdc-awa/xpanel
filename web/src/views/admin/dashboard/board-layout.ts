import type {
  BoardI18nStrings,
  BoardItemColumnOffset,
  BoardItemColumnSpan,
  BoardItemDefinition,
  BoardItemI18nStrings,
  BoardItemSizeDefinition,
  ItemsPaletteI18nStrings,
  ItemsPaletteItem,
} from '@acdc-awa/cloudscape-vue/board'

export type DashboardWidgetId =
  | 'kpi-summary'
  | 'traffic-trend'
  | 'traffic-share'
  | 'server-matrix'
  | 'analytics-ranking'

export interface DashboardWidgetData {
  title: string
  description: string
}

export type DashboardBoardItemData = BoardItemDefinition<DashboardWidgetData>

interface WidgetMeta {
  id: DashboardWidgetId
  data: DashboardWidgetData
  definition: Required<Omit<BoardItemSizeDefinition, 'defaultColumnSpanByColumns'>> &
    Pick<BoardItemSizeDefinition, 'defaultColumnSpanByColumns'>
  defaultColumnOffset4: number
}

const WIDGET_LIST: WidgetMeta[] = [
  {
    id: 'kpi-summary',
    data: {
      title: '核心业务与运行指标',
      description: '展示今日与月度营收、流量消耗、实时网络速率、服务器在线率及有效用户与订单',
    },
    definition: {
      defaultColumnSpan: 4,
      defaultRowSpan: 2,
      minColumnSpan: 2,
      minRowSpan: 2,
    },
    defaultColumnOffset4: 0,
  },
  {
    id: 'traffic-trend',
    data: {
      title: '吞吐趋势',
      description: '每日上行与下行流量历史用量堆叠柱形图，支持 3/7/30 天颗粒度切换',
    },
    definition: {
      defaultColumnSpan: 2,
      defaultRowSpan: 3,
      minColumnSpan: 2,
      minRowSpan: 3,
    },
    defaultColumnOffset4: 0,
  },
  {
    id: 'traffic-share',
    data: {
      title: '服务器流量分布',
      description: '统计各服务器承载流量比例环形图，支持多时段分析',
    },
    definition: {
      defaultColumnSpan: 2,
      defaultRowSpan: 3,
      minColumnSpan: 2,
      minRowSpan: 3,
    },
    defaultColumnOffset4: 2,
  },
  {
    id: 'server-matrix',
    data: {
      title: '服务器监控矩阵',
      description: '各服务器探活心跳、CPU / 内存负载与实时双向速率表格监控',
    },
    definition: {
      defaultColumnSpan: 2,
      defaultRowSpan: 5,
      minColumnSpan: 2,
      minRowSpan: 4,
    },
    defaultColumnOffset4: 0,
  },
  {
    id: 'analytics-ranking',
    data: {
      title: '数据洞察与营收分析',
      description: '多标签页聚合：用户流量排行、服务器用量排行与按支付渠道拆色的收入趋势图表',
    },
    definition: {
      defaultColumnSpan: 2,
      defaultRowSpan: 5,
      minColumnSpan: 2,
      minRowSpan: 4,
    },
    defaultColumnOffset4: 2,
  },
]

const WIDGET_META_MAP = new Map<string, WidgetMeta>(WIDGET_LIST.map((item) => [item.id, item]))

export const DASHBOARD_BOARD_STORAGE_KEY = 'xpanel_admin_dashboard_layout_v5'

function buildDefaultBoardItem(meta: WidgetMeta): DashboardBoardItemData {
  return {
    id: meta.id,
    columnSpan: meta.definition.defaultColumnSpan,
    rowSpan: meta.definition.defaultRowSpan,
    columnOffset: { 4: meta.defaultColumnOffset4 },
    definition: { ...meta.definition },
    data: { ...meta.data },
  }
}

export const DEFAULT_BOARD_ITEMS: DashboardBoardItemData[] = WIDGET_LIST.map(buildDefaultBoardItem)

function cloneDefaultBoardItems(): DashboardBoardItemData[] {
  return DEFAULT_BOARD_ITEMS.map((item) => ({
    ...item,
    columnOffset: item.columnOffset ? { ...item.columnOffset } : undefined,
    columnSpanByColumns: item.columnSpanByColumns ? { ...item.columnSpanByColumns } : undefined,
    definition: item.definition ? { ...item.definition } : undefined,
    data: { ...item.data },
  }))
}

interface StoredBoardItem {
  id: string
  columnSpan?: number
  columnSpanByColumns?: BoardItemColumnSpan
  rowSpan?: number
  columnOffset?: BoardItemColumnOffset
}

function sanitizeColumnOffset(raw: unknown): BoardItemColumnOffset | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const out: BoardItemColumnOffset = {}
  let hasAny = false
  for (const [k, v] of Object.entries(raw)) {
    const cols = Number(k)
    const offset = Number(v)
    if (Number.isInteger(cols) && cols > 0 && Number.isInteger(offset) && offset >= 0 && offset < cols) {
      out[cols] = offset
      hasAny = true
    }
  }
  return hasAny ? out : undefined
}

function sanitizeColumnSpanByColumns(raw: unknown, minColumnSpan: number): BoardItemColumnSpan | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const out: BoardItemColumnSpan = {}
  let hasAny = false
  for (const [k, v] of Object.entries(raw)) {
    const cols = Number(k)
    const rawSpan = Number(v)
    if (Number.isInteger(cols) && cols > 1 && Number.isFinite(rawSpan)) {
      const minForCols = Math.min(cols, minColumnSpan)
      out[cols] = Math.min(cols, Math.max(minForCols, Math.round(rawSpan)))
      hasAny = true
    }
  }
  return hasAny ? out : undefined
}

export function loadSavedBoardItems(): DashboardBoardItemData[] {
  try {
    const raw = localStorage.getItem(DASHBOARD_BOARD_STORAGE_KEY)
    if (!raw) return cloneDefaultBoardItems()
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return cloneDefaultBoardItems()
    if (parsed.length === 0) return []

    const seen = new Set<string>()
    const restored: DashboardBoardItemData[] = []

    for (const entry of parsed as StoredBoardItem[]) {
      if (!entry || typeof entry.id !== 'string' || seen.has(entry.id)) continue
      const meta = WIDGET_META_MAP.get(entry.id)
      if (!meta) continue
      seen.add(entry.id)

      const rawColSpan = Number(entry.columnSpan)
      const rawRowSpan = Number(entry.rowSpan)
      const columnSpan = Number.isFinite(rawColSpan)
        ? Math.max(meta.definition.minColumnSpan, Math.round(rawColSpan))
        : meta.definition.defaultColumnSpan
      const rowSpan = Number.isFinite(rawRowSpan)
        ? Math.max(meta.definition.minRowSpan, Math.round(rawRowSpan))
        : meta.definition.defaultRowSpan
      const columnOffset = sanitizeColumnOffset(entry.columnOffset)
      const columnSpanByColumns = sanitizeColumnSpanByColumns(entry.columnSpanByColumns, meta.definition.minColumnSpan)

      restored.push({
        id: meta.id,
        columnSpan,
        rowSpan,
        ...(columnSpanByColumns ? { columnSpanByColumns } : {}),
        ...(columnOffset ? { columnOffset } : {}),
        definition: { ...meta.definition },
        data: { ...meta.data },
      })
    }

    if (restored.length === 0) return cloneDefaultBoardItems()
    return restored
  } catch {
    return cloneDefaultBoardItems()
  }
}

export function saveBoardItems(items: readonly DashboardBoardItemData[]): void {
  try {
    const payload: StoredBoardItem[] = items.map((item) => ({
      id: item.id,
      columnSpan: item.columnSpan,
      rowSpan: item.rowSpan,
      ...(item.columnSpanByColumns ? { columnSpanByColumns: item.columnSpanByColumns } : {}),
      ...(item.columnOffset ? { columnOffset: item.columnOffset } : {}),
    }))
    localStorage.setItem(DASHBOARD_BOARD_STORAGE_KEY, JSON.stringify(payload))
  } catch (e) {
    console.error('Failed to save dashboard board layout', e)
  }
}

export function resetBoardItems(): DashboardBoardItemData[] {
  try {
    localStorage.removeItem(DASHBOARD_BOARD_STORAGE_KEY)
  } catch {}
  return cloneDefaultBoardItems()
}

export function createBoardItemById(id: string): DashboardBoardItemData | null {
  const meta = WIDGET_META_MAP.get(id)
  if (!meta) return null
  return {
    id: meta.id,
    columnSpan: meta.definition.defaultColumnSpan,
    rowSpan: meta.definition.defaultRowSpan,
    definition: { ...meta.definition },
    data: { ...meta.data },
  }
}

export function getPaletteItems(
  activeItems: readonly DashboardBoardItemData[]
): ItemsPaletteItem<DashboardWidgetData>[] {
  const activeIds = new Set(activeItems.map((item) => item.id))
  return WIDGET_LIST.filter((meta) => !activeIds.has(meta.id)).map((meta) => ({
    id: meta.id,
    definition: { ...meta.definition },
    data: { ...meta.data },
  }))
}

export const BOARD_I18N_STRINGS: BoardI18nStrings<DashboardWidgetData> = {
  liveAnnouncementDndStarted: (operationType) =>
    operationType === 'reorder'
      ? '开始拖拽调整小组件位置'
      : operationType === 'resize'
        ? '开始调整小组件大小'
        : '开始向大盘插入小组件',
  liveAnnouncementDndItemReordered: ({ item, placement }) =>
    `已将「${item.data.title}」移动到第 ${placement.x + 1} 列、第 ${placement.y + 1} 行`,
  liveAnnouncementDndItemResized: ({ item, placement, isMinimalColumnsReached, isMinimalRowsReached }) => {
    const limits: string[] = []
    if (isMinimalColumnsReached) limits.push('已达最小列宽')
    if (isMinimalRowsReached) limits.push('已达最小行高')
    const suffix = limits.length ? `（${limits.join('，')}）` : ''
    return `已将「${item.data.title}」调整为 ${placement.width} 列 × ${placement.height} 行${suffix}`
  },
  liveAnnouncementDndItemInserted: ({ item, placement }) =>
    `已将「${item.data.title}」插入第 ${placement.x + 1} 列、第 ${placement.y + 1} 行`,
  liveAnnouncementDndCommitted: () => '大盘布局已保存',
  liveAnnouncementDndDiscarded: () => '已取消布局调整',
  liveAnnouncementItemRemoved: ({ item }) => `已从大盘移除「${item.data.title}」`,
  navigationAriaLabel: '运维大盘看板导航',
  navigationAriaDescription: '聚焦组件手柄后按空格或回车可调整位置或大小',
  navigationItemAriaLabel: (item) => (item ? item.data.title : ''),
}

export const BOARD_ITEM_I18N_STRINGS: Required<BoardItemI18nStrings> = {
  dragHandleAriaLabel: '拖拽手柄',
  dragHandleAriaDescription: '按空格键或回车键激活键盘拖拽，按方向键移动，再次按空格键确认或按 Esc 取消',
  dragHandleTooltipText: '拖拽或按方向键移动',
  resizeHandleAriaLabel: '调整大小手柄',
  resizeHandleAriaDescription: '按空格键或回车键激活键盘缩放，按方向键调整大小，再次按空格键确认或按 Esc 取消',
  resizeHandleTooltipText: '拖拽调整大小',
}

export const ITEMS_PALETTE_I18N_STRINGS: ItemsPaletteI18nStrings<DashboardWidgetData> = {
  liveAnnouncementDndStarted: '开始从组件调色板拖入小组件',
  liveAnnouncementDndDiscarded: '已取消添加小组件',
  navigationAriaLabel: '组件调色板导航',
  navigationAriaDescription: '可拖拽小组件到大盘，或点击右上角添加按钮快速放入',
  navigationItemAriaLabel: (item) => `可添加小组件：${item.data.title}`,
}
