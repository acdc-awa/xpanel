import { computed } from 'vue'
import { useRoute, useRouter, type RouteLocationRaw } from 'vue-router'

export type PageBackFallback = RouteLocationRaw | (() => RouteLocationRaw)

function readHistoryBack(): string | null {
  if (typeof window === 'undefined') return null
  const back = (window.history.state as { back?: unknown } | null)?.back
  return typeof back === 'string' && back.length > 0 ? back : null
}

/**
 * 统一独立详情页 / 表单页的「返回上一页」导航逻辑：
 * - 有站内 /admin 来源历史且与当前路由不同时，优先 router.back()（保留来源页查询参数与画布状态）；
 * - 直接深链或刷新进入（无站内上一页）时，回退到所属资源列表/详情页 fallback；
 * - 保存成功后走 goAfterSave(target)：若上一页正好就是 target，则用 router.back() 避免历史栈重复压入。
 */
export function usePageBack(fallback: PageBackFallback) {
  const router = useRouter()
  const route = useRoute()

  function resolveFallback(): RouteLocationRaw {
    return typeof fallback === 'function' ? fallback() : fallback
  }

  const canGoBack = computed(() => {
    const back = readHistoryBack()
    if (!back || !back.startsWith('/admin')) return false
    return back !== route.fullPath
  })

  const backTitle = computed(() => {
    if (!canGoBack.value) return null
    const back = readHistoryBack()
    if (!back) return null
    const resolved = router.resolve(back)
    const title = resolved.meta?.title
    return typeof title === 'string' && title.trim() ? title.trim() : null
  })

  function goBack() {
    if (canGoBack.value) {
      router.back()
      return
    }
    void router.push(resolveFallback())
  }

  function goAfterSave(target?: RouteLocationRaw) {
    const dest = target ?? resolveFallback()
    const resolved = router.resolve(dest)
    const back = readHistoryBack()
    if (back && back.startsWith('/admin') && back !== route.fullPath) {
      const backPath = back.split('?')[0]
      if (back === resolved.fullPath || backPath === resolved.path) {
        router.back()
        return
      }
    }
    void router.replace(dest)
  }

  return {
    canGoBack,
    backTitle,
    goBack,
    goAfterSave,
  }
}
