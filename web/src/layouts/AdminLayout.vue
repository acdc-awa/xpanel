<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, nextTick, watch, type ComponentPublicInstance } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MQ } from '@/utils/media'
import { adminMenuGroups, type MenuGroup } from '@/config/menu'
import { useSiteStore } from '@/stores/site'
import { getSystemStatus } from '@/api/admin'
import { provideAdminDrawers } from '@/composables/useAdminDrawers'
import { provideAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import ThemeSwitcher from '@/components/ThemeSwitcher.vue'
import UserAvatarDropdown from '@/components/UserAvatarDropdown.vue'
import NotificationBell from '@/components/NotificationBell.vue'
import {
  CsAppLayout,
  CsBreadcrumbGroup,
  CsButtonGroup,
  CsInput,
  CsSideNavigation,
  CsTopNavigation,
  type AppLayoutContentType,
  type BreadcrumbItem,
  type ButtonGroupItem,
  type ButtonGroupItemClickDetail,
  type SideNavigationChangeDetail,
  type SideNavigationFollowDetail,
  type SideNavigationItem,
  type TopNavigationIdentity,
} from '@acdc-awa/cloudscape-vue'

const site = useSiteStore()
const router = useRouter()
const route = useRoute()

const {
  drawers: registeredDrawers,
  activeDrawerId,
  drawerPortalEl,
  onDrawerChange,
} = provideAdminDrawers()
const { extraBreadcrumbs } = provideAdminBreadcrumbs()

// 响应式分级：<= 688px 对齐 CsAppLayout 内部 MOBILE_MAX_WIDTH；689px~1024px (Pad端) 默认收起导航
const mobileMq = typeof window !== 'undefined' ? window.matchMedia('(max-width: 688px)') : null
const tabletMq = typeof window !== 'undefined' ? window.matchMedia(MQ.content) : null

const isMobile = ref(mobileMq?.matches ?? false)

// 导航开合（官方 AppLayout 语义：开 = 固定列，关 = 完全收起 + 左侧圆钮）。
// 移动端初始收起避免挡住页面；桌面端持久化沿用旧 key，值为 '1' 表示收起。
const storedCollapsed = localStorage.getItem('admin_sidebar_collapsed')
const navigationOpen = ref(isMobile.value ? false : storedCollapsed !== '1')

function setNavigationOpen(value: boolean) {
  navigationOpen.value = value
  if (!isMobile.value) {
    localStorage.setItem('admin_sidebar_collapsed', value ? '0' : '1')
  }
}

function toggleNavigation() {
  setNavigationOpen(!navigationOpen.value)
}

// 侧边栏搜索过滤
const searchQuery = ref('')
type SearchInputHandle = { focus: () => void; select: () => void; blur: () => void }
const searchInputRef = ref<SearchInputHandle | null>(null)
const mobileSearchInputRef = ref<SearchInputHandle | null>(null)

function activeSearchInput(): SearchInputHandle | null {
  return isMobile.value ? mobileSearchInputRef.value : searchInputRef.value
}

const filteredMenuGroups = computed(() => {
  const query = searchQuery.value.trim().toLowerCase()
  if (!query) return adminMenuGroups

  return adminMenuGroups
    .map((group) => {
      const groupTitleMatch = group.title.toLowerCase().includes(query)
      if (!group.children || group.children.length === 0) {
        return groupTitleMatch ? group : null
      }
      const filteredChildren = group.children.filter(
        (child) => child.title.toLowerCase().includes(query) || groupTitleMatch
      )
      if (filteredChildren.length > 0) {
        return {
          ...group,
          children: filteredChildren,
        }
      }
      return null
    })
    .filter(Boolean) as typeof adminMenuGroups
})

function matchMenuForPath(path: string): { group?: MenuGroup; child?: { title: string; path: string } } {
  for (const group of adminMenuGroups) {
    if (group.path && (path === group.path || path.startsWith(`${group.path}/`))) {
      return { group }
    }
    const child = group.children?.find((item) => path === item.path || path.startsWith(`${item.path}/`))
    if (child) return { group, child }
  }
  return {}
}

function groupForPath(path: string): MenuGroup | undefined {
  return matchMenuForPath(path).group
}

const activeNavHref = computed(() => {
  const { group, child } = matchMenuForPath(route.path)
  return child?.path ?? group?.path ?? route.path
})

const initialGroup = groupForPath(route.path)
const expandedGroups = ref<Set<string>>(new Set(initialGroup ? [initialGroup.title] : []))
let preSearchExpanded: Set<string> | null = null

watch(searchQuery, (query) => {
  if (query.trim()) {
    if (!preSearchExpanded) preSearchExpanded = new Set(expandedGroups.value)
    expandedGroups.value = new Set([
      ...expandedGroups.value,
      ...adminMenuGroups.filter((group) => group.children?.length).map((group) => group.title),
    ])
  } else if (preSearchExpanded) {
    expandedGroups.value = preSearchExpanded
    preSearchExpanded = null
  }
})

// 分组用官方 section：表头是纯文本折叠节，不再把组头当成链接。
// 与官方控制台一致，导航项不带图标——SideNavigation 的 `list--with-icons`
// 会按「图标在行首」重算内边距，和 section 表头的负边距叠加后会撑出容器。
function toNavItems(groups: MenuGroup[]): SideNavigationItem[] {
  return groups.map((group) => {
    if (!group.children || group.children.length === 0) {
      return {
        type: 'link',
        text: group.title,
        href: group.path ?? '/admin/dashboard',
      }
    }
    return {
      type: 'section',
      text: group.title,
      expanded: expandedGroups.value.has(group.title),
      items: group.children.map((child) => ({
        type: 'link' as const,
        text: child.title,
        href: child.path,
      })),
    }
  })
}

const navItems = computed(() => toNavItems(filteredMenuGroups.value))

function onNavChange(detail: SideNavigationChangeDetail) {
  if (detail.item.type !== 'section') return
  const next = new Set(expandedGroups.value)
  if (detail.expanded) next.add(detail.item.text)
  else next.delete(detail.item.text)
  expandedGroups.value = next
}

function onNavFollow(detail: SideNavigationFollowDetail, event: MouseEvent) {
  event.preventDefault()
  if (!detail.href || detail.href === '#') return
  void router.push(detail.href)
  if (isMobile.value) navigationOpen.value = false
}

function handleSearchKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter') {
    const firstGroup = filteredMenuGroups.value[0]
    if (!firstGroup) return
    if (!firstGroup.children || !firstGroup.children.length) {
      if (firstGroup.path) {
        router.push(firstGroup.path)
        searchQuery.value = ''
        activeSearchInput()?.blur()
        if (isMobile.value) navigationOpen.value = false
      }
    } else if (firstGroup.children[0]?.path) {
      router.push(firstGroup.children[0].path)
      searchQuery.value = ''
      activeSearchInput()?.blur()
      if (isMobile.value) navigationOpen.value = false
    }
  } else if (e.key === 'Escape') {
    searchQuery.value = ''
    activeSearchInput()?.blur()
  }
}

// 全局快捷键：Ctrl/Cmd+B 开合导航；Ctrl/Cmd+K 聚焦菜单搜索
function handleGlobalKeydown(e: KeyboardEvent) {
  // 事件已被子组件消费，或当前焦点位于代码/Markdown 编辑器内时，屏蔽全局快捷键（失焦后自动恢复）
  if (e.defaultPrevented) return
  const target = e.target instanceof Element ? e.target : document.activeElement
  if (target?.closest('.cm-editor')) return

  const isMac = navigator.platform.toUpperCase().indexOf('MAC') >= 0
  const isCtrlOrCmd = isMac ? e.metaKey : e.ctrlKey

  if (isCtrlOrCmd && e.key.toLowerCase() === 'b') {
    e.preventDefault()
    toggleNavigation()
  } else if (isCtrlOrCmd && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    // 桌面端搜索框常驻顶栏；移动端搜索在导航抽屉里，需要先打开抽屉
    if (isMobile.value) {
      if (activeDrawerId.value) activeDrawerId.value = null
      navigationOpen.value = true
    }
    nextTick(() => {
      activeSearchInput()?.focus()
      activeSearchInput()?.select()
    })
  }
}

// 路由切换：上报页面变化后展开所在分组
watch(
  () => route.path,
  (path) => {
    if (isMobile.value) navigationOpen.value = false
    const group = groupForPath(path)
    if (group) expandedGroups.value = new Set([...expandedGroups.value, group.title])
  }
)

const breadcrumbs = computed<BreadcrumbItem[]>(() => {
  const path = route.path
  const extra = extraBreadcrumbs.value
  // 根级直接从业务域分组开始（如「服务器与接入点」「订阅与财务」「用户与运营」），仪表盘单独显示「仪表盘」。
  const { group, child } = matchMenuForPath(path)
  if (group && !child) {
    return [{ text: group.title, href: extra.length ? group.path : undefined }, ...extra]
  }
  if (group && child) {
    return [
      { text: group.title },
      { text: child.title, href: extra.length ? child.path : undefined },
      ...extra,
    ]
  }
  return extra.length ? extra : [{ text: '仪表盘', href: '/admin/dashboard' }]
})

function onBreadcrumbFollow(detail: { href?: string }) {
  if (detail.href) void router.push(detail.href)
}

const topbarIdentity = computed<TopNavigationIdentity>(() => ({
  href: '/admin/dashboard',
  title: site.appName || 'XPanel',
  logo: site.logo ? { src: site.logo, alt: site.appName || '' } : undefined,
  mark: site.logo ? undefined : 'X',
}))

const topbarGroups = computed<ButtonGroupItem[]>(() => [
  {
    type: 'group',
    text: '全局工具',
    items: [
      {
        type: 'custom',
        id: 'theme',
      },
      {
        type: 'icon-button',
        id: 'portal',
        iconName: 'user-profile',
        text: '切换至用户端视图',
      },
      {
        type: 'custom',
        id: 'notification',
      },
    ],
  },
  {
    type: 'group',
    text: '账户',
    items: [
      {
        type: 'custom',
        id: 'avatar',
      },
    ],
  },
])

function onTopbarAction(detail: ButtonGroupItemClickDetail) {
  if (detail.id === 'portal') void router.push('/dashboard')
}

function goDashboard() {
  void router.push('/admin/dashboard')
}

const contentType = computed<AppLayoutContentType>(() => {
  const metaType = route.meta.contentType as AppLayoutContentType | undefined
  if (metaType) return metaType
  return route.path === '/admin/dashboard' ? 'dashboard' : 'default'
})

const CONTENT_WIDTH_PRESETS = {
  narrow: 1040,
  default: 1280,
  full: 'full',
} as const

type ContentWidthPreset = keyof typeof CONTENT_WIDTH_PRESETS

/**
 * 路由级内容区宽度模板：
 * - `narrow` (1040px)：详情页、独立表单页、系统设置（对齐 AWS Lightsail 居中阅读流）
 * - `default` (1280px)：列表、表格、仪表盘
 * - `full` (100%)：画布类页面（如路由拓扑）
 * - 也支持直接传具体数字 px；未显式指定时，`contentType === 'form'` 自动走 `narrow`，其余走 `default`。
 */
const contentMaxWidth = computed<number | 'full'>(() => {
  const raw = route.meta.contentWidth as ContentWidthPreset | number | undefined
  if (typeof raw === 'number' && raw > 0) return raw
  if (typeof raw === 'string' && raw in CONTENT_WIDTH_PRESETS) {
    return CONTENT_WIDTH_PRESETS[raw as ContentWidthPreset]
  }
  if (route.meta.contentType === 'form') return CONTENT_WIDTH_PRESETS.narrow
  return CONTENT_WIDTH_PRESETS.default
})

// 顶栏已全尺寸固定为 56px（外加 1px 底边共 57px）；仍保留 ResizeObserver
// 同步实际渲染高度（向下取整，避免高分屏/缩放下 1px 边框取整导致 toolbar 被推下露缝）。
// 工具栏已内建于 CsAppLayout，此处只传 topbarHeight（内置 toolbar 自行测量）。
const topbarRef = ref<ComponentPublicInstance | null>(null)
const topbarHeight = ref(57)
let topbarObserver: ResizeObserver | null = null

function syncTopbarHeight() {
  const el = topbarRef.value?.$el as HTMLElement | undefined
  if (!el) return
  const height = Math.floor(el.getBoundingClientRect().height)
  if (height > 0) topbarHeight.value = height
}

const onMobileMq = (e: MediaQueryListEvent | MediaQueryList) => {
  isMobile.value = e.matches
  if (e.matches) {
    navigationOpen.value = false
  } else {
    const stored = localStorage.getItem('admin_sidebar_collapsed')
    navigationOpen.value = stored !== null ? stored !== '1' : !(tabletMq?.matches ?? false)
  }
}

const onTabletMq = (e: MediaQueryListEvent | MediaQueryList) => {
  if (!isMobile.value && e.matches && localStorage.getItem('admin_sidebar_collapsed') === null) {
    navigationOpen.value = false
  }
}

// 页脚版本号：取后端 ldflags 注入的真实 panel_version
const panelVersion = ref('')
// 菜单头部已经显示账号，脚注只补版本号，避免同一行重复账号
const accountFootnote = computed(() => panelVersion.value)

onMounted(async () => {
  if (tabletMq) onTabletMq(tabletMq)
  mobileMq?.addEventListener('change', onMobileMq)
  tabletMq?.addEventListener('change', onTabletMq)
  window.addEventListener('keydown', handleGlobalKeydown)
  syncTopbarHeight()
  const topbarEl = topbarRef.value?.$el as HTMLElement | undefined
  if (topbarEl && typeof ResizeObserver !== 'undefined') {
    topbarObserver = new ResizeObserver(syncTopbarHeight)
    topbarObserver.observe(topbarEl)
  }
  try {
    const { data } = await getSystemStatus()
    if (data.code === 0) panelVersion.value = data.data.panel_version
  } catch {
    /* 版本获取失败静默，菜单只显示邮箱 */
  }
})
onUnmounted(() => {
  mobileMq?.removeEventListener('change', onMobileMq)
  tabletMq?.removeEventListener('change', onTabletMq)
  window.removeEventListener('keydown', handleGlobalKeydown)
  topbarObserver?.disconnect()
  topbarObserver = null
})
</script>

<template>
  <div class="admin-shell">
    <!-- 全宽顶栏：品牌 + 菜单搜索 + 全局工具。官方 top-navigation 上下文会把 token
         钉成深色（AWS 控制台顶栏恒深），这里不套上下文，改用页面 token 跟着亮/暗主题走。 -->
    <CsTopNavigation
      ref="topbarRef"
      class="admin-topbar"
      sticky
      :identity="topbarIdentity"
      @identity-follow="goDashboard"
    >
      <template #search>
        <!-- 窄屏顶栏放不下搜索框，改用导航抽屉内的搜索（Ctrl+K 会打开导航抽屉） -->
        <div v-if="!isMobile" class="admin-nav-search admin-topbar-search">
          <CsInput
            ref="searchInputRef"
            v-model="searchQuery"
            type="search"
            prefix-icon="search"
            clearable
            placeholder="搜索管理菜单..."
            aria-label="搜索管理菜单"
            @keydown="handleSearchKeydown"
          />
          <kbd v-if="!searchQuery" class="shortcut-badge">Ctrl K</kbd>
        </div>
      </template>
      <template #utility-extra>
        <CsButtonGroup
          aria-label="顶栏工具"
          :items="topbarGroups"
          @item-click="onTopbarAction"
        >
          <template #item-theme>
            <ThemeSwitcher />
          </template>
          <template #item-notification>
            <NotificationBell />
          </template>
          <template #item-avatar>
            <UserAvatarDropdown current-portal="admin" :footnote="accountFootnote" />
          </template>
        </CsButtonGroup>
      </template>
    </CsTopNavigation>

    <CsAppLayout
      :navigation-open="navigationOpen"
      :navigation-width="236"
      :header-height="topbarHeight"
      :content-type="contentType"
      :max-content-width="contentMaxWidth"
      :drawers="registeredDrawers"
      :active-drawer-id="activeDrawerId"
      @update:navigation-open="setNavigationOpen"
      @drawer-change="onDrawerChange"
    >
      <template #breadcrumbs>
        <CsBreadcrumbGroup v-if="breadcrumbs.length" :items="breadcrumbs" @follow="onBreadcrumbFollow" />
      </template>

      <template #navigation>
        <div v-if="isMobile" class="admin-nav-search admin-drawer-search">
          <CsInput
            ref="mobileSearchInputRef"
            v-model="searchQuery"
            type="search"
            prefix-icon="search"
            clearable
            placeholder="搜索管理菜单..."
            aria-label="搜索管理菜单"
            @keydown="handleSearchKeydown"
          />
        </div>
        <CsSideNavigation
          :items="navItems"
          :active-href="activeNavHref"
          @follow="onNavFollow"
          @change="onNavChange"
        />
      </template>

      <template #drawer>
        <div ref="drawerPortalEl" class="admin-drawer-portal" />
      </template>

      <router-view />
    </CsAppLayout>
  </div>
</template>

<style scoped lang="scss">
.admin-shell {
  display: flex;
  flex-direction: column;
  min-block-size: 100vh;
  background: var(--color-background-layout-main-y4565g, #ffffff);
}

/* 顶栏横跨全宽并常驻；z-index 高于内置 toolbar(1000) 与移动端抽屉(1001) */
.admin-topbar {
  position: sticky;
  inset-block-start: 0;
  z-index: 1100;
  flex: none;
}

.admin-nav-search {
  position: relative;
  inline-size: 100%;
}

.shortcut-badge {
  position: absolute;
  inset-inline-end: 8px;
  inset-block-start: 50%;
  transform: translateY(-50%);
  font-size: var(--font-size-body-s-89y7qg, 12px);
  font-family: var(--x-font-mono);
  color: var(--color-text-body-secondary-66ygbb, #424650);
  background: var(--color-background-container-content-mjfil9, #ffffff);
  border: 1px solid var(--color-border-divider-default-diwd4w, #c6c6cd);
  border-radius: 4px;
  padding: 1px 4px;
  line-height: 1.2;
  user-select: none;
  pointer-events: none;
}

/* 右侧预留 56px 避让 CsAppLayout 移动端内置关闭按钮（top: 14px, right: 16px） */
.admin-drawer-search {
  padding-block: 14px var(--space-xs-m9b7jf, 8px);
  padding-inline: var(--space-m-n8iq8o, 16px) 56px;
}

.admin-drawer-portal {
  height: 100%;
  display: flex;
  flex-direction: column;
  min-height: 0;
}
</style>
