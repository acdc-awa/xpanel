import { Comment, Fragment, Text, defineComponent, h, onBeforeUnmount, onMounted, ref, type PropType, type VNode } from 'vue'
import { CS } from './classes'
import { cx } from './utils'

function flattenVNodes(nodes: VNode[]): VNode[] {
  const out: VNode[] = []
  for (const node of nodes) {
    if (node.type === Comment) continue
    if (node.type === Text && typeof node.children === 'string' && !node.children.trim()) continue
    if (node.type === Fragment) {
      out.push(...flattenVNodes((node.children as VNode[]) ?? []))
    } else {
      out.push(node)
    }
  }
  return out
}

export type GridBreakpoint = 'default' | 'xxs' | 'xs' | 's' | 'm' | 'l' | 'xl'
export type GridBreakpointMapping = Partial<Record<GridBreakpoint, number>>

export interface GridDefinition {
  colspan?: number | GridBreakpointMapping
  offset?: number | GridBreakpointMapping
  pull?: number | GridBreakpointMapping
  push?: number | GridBreakpointMapping
}

/** 官方 internal/breakpoints.ts 降序阈值表。 */
const BREAKPOINT_MAPPING: Array<[GridBreakpoint, number]> = [
  ['xl', 1840],
  ['l', 1320],
  ['m', 1120],
  ['s', 912],
  ['xs', 688],
  ['xxs', 465],
  ['default', -1],
]

const BREAKPOINTS_DESCENDING = BREAKPOINT_MAPPING.map(([bp]) => bp)

function getMatchingBreakpoint(width: number): GridBreakpoint {
  for (const [bp, minWidth] of BREAKPOINT_MAPPING) {
    if (width > minWidth) return bp
  }
  return 'default'
}

function resolveMapping(
  mapping: number | GridBreakpointMapping | undefined,
  actual: GridBreakpoint
): number | undefined {
  if (mapping === undefined) return undefined
  if (typeof mapping === 'number') return mapping
  const startIndex = BREAKPOINTS_DESCENDING.indexOf(actual)
  for (let i = Math.max(0, startIndex); i < BREAKPOINT_MAPPING.length; i++) {
    const bp = BREAKPOINT_MAPPING[i][0]
    const value = mapping[bp]
    if (value !== undefined) return value
  }
  return undefined
}

export default defineComponent({
  name: 'Grid',
  props: {
    gridDefinition: {
      type: Array as PropType<Array<GridDefinition | number>>,
      default: () => [],
    },
    disableGutters: { type: Boolean, default: false },
    tag: { type: String, default: 'div' },
  },
  setup(props, { slots }) {
    const rootRef = ref<HTMLElement | null>(null)
    const breakpoint = ref<GridBreakpoint>('default')
    let observer: ResizeObserver | null = null

    function measure(width: number) {
      const next = getMatchingBreakpoint(width)
      if (next !== breakpoint.value) breakpoint.value = next
    }

    onMounted(() => {
      const el = rootRef.value
      if (!el) return
      measure(el.getBoundingClientRect().width)
      if (typeof ResizeObserver === 'undefined') return
      observer = new ResizeObserver((entries) => {
        const width = entries[0]?.contentRect.width
        if (typeof width === 'number') measure(width)
      })
      observer.observe(el)
    })

    onBeforeUnmount(() => {
      observer?.disconnect()
      observer = null
    })

    return () => {
      const children: VNode[] = flattenVNodes(slots.default?.() ?? [])
      const bp = breakpoint.value
      return h(
        props.tag,
        { ref: rootRef, class: cx(CS.grid.grid, props.disableGutters && CS.grid['no-gutters']) },
        children.map((child, index) => {
          const raw = props.gridDefinition[index]
          const def: GridDefinition = typeof raw === 'number' ? { colspan: raw } : raw ?? {}
          const colspan = resolveMapping(def.colspan, bp)
          const offset = resolveMapping(def.offset, bp)
          const pull = resolveMapping(def.pull, bp)
          const push = resolveMapping(def.push, bp)
          const classes = cx(
            CS.grid['grid-column'],
            colspan !== undefined ? CS.grid[`colspan-${colspan}`] : undefined,
            offset !== undefined ? CS.grid[`offset-${offset}`] : undefined,
            pull !== undefined ? CS.grid[`pull-${pull}`] : undefined,
            push !== undefined ? CS.grid[`push-${push}`] : undefined
          )
          return h('div', { key: child.key ?? index, class: classes }, [
            h('div', { class: CS.grid['restore-pointer-events'] }, [child]),
          ])
        })
      )
    }
  },
})
