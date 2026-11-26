import {
  computed,
  inject,
  provide,
  ref,
  shallowRef,
  type ComputedRef,
  type InjectionKey,
  type Ref,
} from 'vue'
import type { AppLayoutDrawer } from '@acdc-awa/cloudscape-vue'

export interface AdminDrawersContext {
  registerDrawers: (drawers: Ref<AppLayoutDrawer[]> | ComputedRef<AppLayoutDrawer[]>) => () => void
  activeDrawerId: Ref<string | null>
  openDrawer: (id: string) => void
  closeDrawer: () => void
  toggleDrawer: (id: string) => void
  drawerPortalEl: Ref<HTMLElement | null>
}

export const ADMIN_DRAWERS_KEY: InjectionKey<AdminDrawersContext> = Symbol('admin-drawers')

/**
 * 为管理端布局提供页面级右侧抽屉注册上下文。
 *
 * 子页面通过 `useAdminDrawers()` 注册 `drawers` 并用 `Teleport` 挂载内容到 `drawerPortalEl`，
 * 由 `AdminLayout` 统一接入 `CsAppLayout` 原生右侧抽屉与工具栏触发按钮。
 */
export function provideAdminDrawers(): {
  drawers: ComputedRef<AppLayoutDrawer[]>
  activeDrawerId: Ref<string | null>
  drawerPortalEl: Ref<HTMLElement | null>
  onDrawerChange: (detail: { activeDrawerId: string | null }) => void
} {
  // 包一层对象放进 shallowRef，避免 Vue ShallowRef 类型推断把 Ref/ComputedRef 解包
  const registeredSource = shallowRef<{
    current: Ref<AppLayoutDrawer[]> | ComputedRef<AppLayoutDrawer[]>
  } | null>(null)
  const activeDrawerId = ref<string | null>(null)
  const drawerPortalEl = ref<HTMLElement | null>(null)
  let activeRegistrationToken: symbol | null = null

  const drawers = computed<AppLayoutDrawer[]>(() => registeredSource.value?.current.value ?? [])

  function registerDrawers(drawersRef: Ref<AppLayoutDrawer[]> | ComputedRef<AppLayoutDrawer[]>): () => void {
    const token = Symbol('admin-drawers-registration')
    activeRegistrationToken = token
    registeredSource.value = { current: drawersRef }
    activeDrawerId.value = null

    let unregistered = false
    return () => {
      if (unregistered) return
      unregistered = true
      if (activeRegistrationToken === token) {
        activeRegistrationToken = null
        registeredSource.value = null
        activeDrawerId.value = null
      }
    }
  }

  function openDrawer(id: string) {
    activeDrawerId.value = id
  }

  function closeDrawer() {
    activeDrawerId.value = null
  }

  function toggleDrawer(id: string) {
    activeDrawerId.value = activeDrawerId.value === id ? null : id
  }

  function onDrawerChange(detail: { activeDrawerId: string | null }) {
    activeDrawerId.value = detail.activeDrawerId
  }

  provide(ADMIN_DRAWERS_KEY, {
    registerDrawers,
    activeDrawerId,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    drawerPortalEl,
  })

  return {
    drawers,
    activeDrawerId,
    drawerPortalEl,
    onDrawerChange,
  }
}

/** 获取管理端页面级右侧抽屉上下文；在 AdminLayout 之外调用返回 null。 */
export function useAdminDrawers(): AdminDrawersContext | null {
  return inject(ADMIN_DRAWERS_KEY, null)
}
