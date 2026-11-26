import { inject, provide, ref, type InjectionKey, type Ref } from 'vue'

export const MIN_DRAWER_WIDTH = 320

interface ActiveDrawerEntry {
  id: string
  forceClose: () => void
}

export interface DrawerHostContext {
  hostEl: Ref<HTMLElement | null>
  activeDrawerId: Ref<string | null>
  activeDrawerWidth: Ref<number>
  defaultDrawerWidth: Ref<number>
  setDrawerHost: (el: HTMLElement | null) => void
  openDockedDrawer: (id: string, requestedSize: number, onForceClose: () => void) => void
  updateDockedDrawerSize: (id: string, requestedSize: number) => void
  closeDockedDrawer: (id: string) => void
  setDockedDrawerWidth: (px: number) => void
  resetDockedDrawerWidth: () => void
  reclampDockedDrawerWidth: () => void
}

export const DRAWER_HOST_KEY: InjectionKey<DrawerHostContext> = Symbol('cs-drawer-host')

function getViewportWidth(): number {
  return typeof window !== 'undefined' ? window.innerWidth : 1440
}

export function clampDrawerWidth(px: number, initial = false): number {
  const vw = getViewportWidth()
  const maxAllowed = Math.max(360, vw - 280)
  const target = initial ? Math.min(px, Math.max(420, Math.floor(vw * 0.58))) : px
  return Math.max(MIN_DRAWER_WIDTH, Math.min(Math.round(target), maxAllowed))
}

export function createDrawerHost(): DrawerHostContext {
  const hostEl = ref<HTMLElement | null>(null)
  const activeDrawerId = ref<string | null>(null)
  const activeDrawerWidth = ref(460)
  const defaultDrawerWidth = ref(460)
  let activeEntry: ActiveDrawerEntry | null = null

  function setDrawerHost(el: HTMLElement | null) {
    hostEl.value = el
    if (!el && activeEntry) {
      const prev = activeEntry
      activeEntry = null
      activeDrawerId.value = null
      prev.forceClose()
    }
  }

  function openDockedDrawer(id: string, requestedSize: number, onForceClose: () => void) {
    if (activeEntry && activeEntry.id !== id) {
      const prev = activeEntry
      activeEntry = null
      activeDrawerId.value = null
      prev.forceClose()
    }
    const initialClamped = clampDrawerWidth(requestedSize, true)
    defaultDrawerWidth.value = initialClamped
    activeDrawerWidth.value = initialClamped
    activeDrawerId.value = id
    activeEntry = { id, forceClose: onForceClose }
  }

  function updateDockedDrawerSize(id: string, requestedSize: number) {
    if (activeDrawerId.value !== id) return
    const initialClamped = clampDrawerWidth(requestedSize, true)
    defaultDrawerWidth.value = initialClamped
    activeDrawerWidth.value = initialClamped
  }

  function closeDockedDrawer(id: string) {
    if (activeDrawerId.value !== id) return
    activeDrawerId.value = null
    activeEntry = null
  }

  function setDockedDrawerWidth(px: number) {
    activeDrawerWidth.value = clampDrawerWidth(px, false)
  }

  function resetDockedDrawerWidth() {
    activeDrawerWidth.value = clampDrawerWidth(defaultDrawerWidth.value, false)
  }

  function reclampDockedDrawerWidth() {
    if (!activeDrawerId.value) return
    activeDrawerWidth.value = clampDrawerWidth(activeDrawerWidth.value, false)
  }

  return {
    hostEl,
    activeDrawerId,
    activeDrawerWidth,
    defaultDrawerWidth,
    setDrawerHost,
    openDockedDrawer,
    updateDockedDrawerSize,
    closeDockedDrawer,
    setDockedDrawerWidth,
    resetDockedDrawerWidth,
    reclampDockedDrawerWidth,
  }
}

export function provideDrawerHost(): DrawerHostContext {
  const ctx = createDrawerHost()
  provide(DRAWER_HOST_KEY, ctx)
  return ctx
}

export function useDrawerHost(): DrawerHostContext | null {
  return inject(DRAWER_HOST_KEY, null)
}
