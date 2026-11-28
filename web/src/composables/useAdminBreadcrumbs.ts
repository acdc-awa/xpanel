import { inject, onUnmounted, provide, ref, toValue, watch, type InjectionKey, type MaybeRefOrGetter, type Ref } from 'vue'
import type { BreadcrumbItem } from '@acdc-awa/cloudscape-vue'

const ADMIN_BREADCRUMBS_KEY: InjectionKey<Ref<BreadcrumbItem[]>> = Symbol('admin-breadcrumbs')

/**
 * 在 AdminLayout 顶层调用：承接子路由（详情页 / 编辑页）注入的动态面包屑尾部项。
 */
export function provideAdminBreadcrumbs() {
  const extraBreadcrumbs = ref<BreadcrumbItem[]>([])
  provide(ADMIN_BREADCRUMBS_KEY, extraBreadcrumbs)
  return { extraBreadcrumbs }
}

/**
 * 在子路由页面（如 /admin/servers/:id、/admin/servers/:id/edit）调用：
 * 将资源名称与当前动作追加到面包屑尾部，卸载时自动清理。
 */
export function useAdminBreadcrumbs(items: MaybeRefOrGetter<BreadcrumbItem[]>) {
  const target = inject(ADMIN_BREADCRUMBS_KEY, null)
  if (!target) return

  watch(
    () => toValue(items),
    (next) => {
      target.value = next
    },
    { immediate: true, deep: true },
  )

  onUnmounted(() => {
    target.value = []
  })
}
