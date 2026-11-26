<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import Button from './Button.vue'
import Icon from './Icon.vue'
import { CS } from './classes'
import { pushOverlay } from './overlay-stack'
import { cx } from './utils'

export interface ButtonDropdownMainAction {
  text: string
  disabled?: boolean
  disabledReason?: string
  loading?: boolean
  loadingText?: string
  href?: string
  target?: string
  rel?: string
  download?: boolean | string
  external?: boolean
  externalIconAriaLabel?: string
  iconName?: string
  ariaLabel?: string
  onClick?: (event: MouseEvent) => void
}

export interface ButtonDropdownItem {
  id: string | number
  text: string
  type?: 'action' | 'checkbox' | 'group'
  disabled?: boolean
  disabledReason?: string
  iconName?: string
  checked?: boolean
  href?: string
  target?: string
  rel?: string
  download?: boolean | string
  external?: boolean
  externalIconAriaLabel?: string
  secondaryText?: string
  labelTag?: string
  dividerBefore?: boolean
  /** 破坏性操作（如删除）用错误色呈现。 */
  danger?: boolean
  /** 分组子项（当 type === 'group' 或存在 items 时作为分组渲染） */
  items?: ButtonDropdownItem[]
  expandable?: boolean
}

export interface ButtonDropdownItemClickDetail {
  id: string | number
  checked?: boolean
  href?: string
  external?: boolean
  target?: string
}

const CATEGORY_CSS = {
  category: 'awsui_category_16mm3_1e2ra_79',
  disabled: 'awsui_disabled_16mm3_1e2ra_25',
  expandIcon: 'awsui_expand-icon_16mm3_1e2ra_101',
  expandIconUp: 'awsui_expand-icon-up_16mm3_1e2ra_119',
  expandable: 'awsui_expandable_16mm3_1e2ra_35',
  expandableHeader: 'awsui_expandable-header_16mm3_1e2ra_35',
  header: 'awsui_header_16mm3_1e2ra_9',
  headerContent: 'awsui_header-content_16mm3_1e2ra_147',
  highlighted: 'awsui_highlighted_16mm3_1e2ra_49',
  iconWrapper: 'awsui_icon-wrapper_16mm3_1e2ra_143',
  itemsListContainer: 'awsui_items-list-container_16mm3_1e2ra_130',
  rolledDown: 'awsui_rolled-down_16mm3_1e2ra_46',
  visualRefresh: 'awsui_visual-refresh_16mm3_1e2ra_75',
}

const props = withDefaults(
  defineProps<{
    items: ButtonDropdownItem[]
    /** 非图标模式下显示在按钮上的文字。 */
    text?: string
    /** 兼容旧版：只渲染图标按钮（等价 variant="icon"）。 */
    iconOnly?: boolean
    /** 图标模式下的图标名。 */
    iconName?: string
    ariaLabel?: string
    variant?: 'normal' | 'primary' | 'icon' | 'inline-icon'
    size?: 'default' | 'small'
    disabled?: boolean
    disabledReason?: string
    loading?: boolean
    loadingText?: string
    fullWidth?: boolean
    emptyText?: string
    align?: 'left' | 'right'
    expandableGroups?: boolean
    mainAction?: ButtonDropdownMainAction
  }>(),
  {
    text: '',
    iconOnly: false,
    iconName: 'ellipsis',
    ariaLabel: undefined,
    variant: 'normal',
    size: 'default',
    disabled: false,
    disabledReason: undefined,
    loading: false,
    loadingText: undefined,
    fullWidth: false,
    emptyText: '暂无选项',
    align: 'left',
    expandableGroups: false,
    mainAction: undefined,
  }
)

const emit = defineEmits<{
  (e: 'select', id: string | number): void
  (e: 'command', id: string | number): void
  (e: 'item-click', id: string | number): void
  (e: 'itemClick', detail: ButtonDropdownItemClickDetail, event: MouseEvent): void
  (e: 'itemFollow', detail: ButtonDropdownItemClickDetail, event: MouseEvent): void
  (e: 'mainActionClick', event: MouseEvent): void
  (e: 'mainActionFollow', detail: { href?: string; external?: boolean; target?: string }, event: MouseEvent): void
}>()

const cs = CS['button-dropdown']
const itemEl = CS['button-dropdown/item-element']

const rootRef = ref<HTMLElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)
const triggerBtnRef = ref<InstanceType<typeof Button> | null>(null)
const open = ref(false)
const highlightedKey = ref<string | null>(null)
const expandedGroupsMap = reactive<Record<string, boolean>>({})
const panelStyle = ref<Record<string, string>>({})
let popOverlay: (() => void) | null = null

const isIconMode = computed(() => props.iconOnly || props.variant === 'icon' || props.variant === 'inline-icon')
const hasMainAction = computed(
  () => Boolean(props.mainAction) && (props.variant === 'primary' || props.variant === 'normal') && !props.iconOnly
)
const resolvedTriggerVariant = computed<'normal' | 'primary' | 'icon' | 'inline-icon'>(() => {
  if (props.iconOnly) return 'icon'
  return props.variant
})

function isGroup(item: ButtonDropdownItem): boolean {
  return item.type === 'group' || Array.isArray(item.items)
}

function isGroupExpandable(item: ButtonDropdownItem): boolean {
  return item.expandable ?? props.expandableGroups
}

function groupKey(item: ButtonDropdownItem, index: number): string {
  return `g:${String(item.id ?? index)}`
}

function isGroupExpanded(item: ButtonDropdownItem, index: number): boolean {
  if (!isGroupExpandable(item)) return true
  return Boolean(expandedGroupsMap[groupKey(item, index)])
}

function toggleGroup(item: ButtonDropdownItem, index: number) {
  if (item.disabled || !isGroupExpandable(item)) return
  const key = groupKey(item, index)
  expandedGroupsMap[key] = !expandedGroupsMap[key]
}

function itemKey(item: ButtonDropdownItem, parentIdx?: number, childIdx?: number): string {
  return parentIdx !== undefined ? `${parentIdx}:${childIdx}:${String(item.id)}` : `r:${String(item.id)}`
}

interface FlatNavItem {
  key: string
  item: ButtonDropdownItem
  groupIndex?: number
  isGroupHeader?: boolean
}

const navigableItems = computed<FlatNavItem[]>(() => {
  const list: FlatNavItem[] = []
  props.items.forEach((entry, idx) => {
    if (isGroup(entry)) {
      if (isGroupExpandable(entry) && entry.text && !entry.disabled) {
        list.push({ key: groupKey(entry, idx), item: entry, groupIndex: idx, isGroupHeader: true })
      }
      if (!entry.disabled && isGroupExpanded(entry, idx) && entry.items) {
        entry.items.forEach((sub, subIdx) => {
          if (!sub.disabled) {
            list.push({ key: itemKey(sub, idx, subIdx), item: sub })
          }
        })
      }
    } else if (!entry.disabled) {
      list.push({ key: itemKey(entry), item: entry })
    }
  })
  return list
})

function updatePosition() {
  const trigger = rootRef.value
  const panel = panelRef.value
  if (!trigger || !panel) return
  const rect = trigger.getBoundingClientRect()
  const height = panel.offsetHeight
  const width = Math.max(rect.width, 180)
  const gap = 4
  let top = rect.bottom + gap
  if (top + height > window.innerHeight && rect.top - height - gap > 0) {
    top = rect.top - height - gap
  }
  // 图标按钮通常贴在卡片右缘，面板需要对右对齐并夹在视口内。
  const maxLeft = Math.max(8, window.innerWidth - width - 8)
  const alignRight = isIconMode.value || props.align === 'right'
  const left = alignRight
    ? Math.min(Math.max(8, rect.right - width), maxLeft)
    : Math.min(Math.max(8, rect.left), maxLeft)
  panelStyle.value = {
    position: 'fixed',
    left: `${left}px`,
    top: `${top}px`,
    minWidth: `${width}px`,
    maxWidth: 'min(360px, calc(100vw - 16px))',
    zIndex: '9000',
  }
}

function bindPositionListeners() {
  window.addEventListener('scroll', updatePosition, true)
  window.addEventListener('resize', updatePosition)
}

function unbindPositionListeners() {
  window.removeEventListener('scroll', updatePosition, true)
  window.removeEventListener('resize', updatePosition)
}

function openPanel() {
  if (props.disabled || props.loading || open.value) return
  open.value = true
  highlightedKey.value = navigableItems.value[0]?.key ?? null
  nextTick(() => {
    updatePosition()
    panelRef.value?.focus({ preventScroll: true })
    bindPositionListeners()
  })
}

function closePanel(restoreFocus = false) {
  if (!open.value) return
  open.value = false
  unbindPositionListeners()
  if (restoreFocus) {
    nextTick(() => {
      triggerBtnRef.value?.focus?.({ preventScroll: true })
    })
  }
}

function togglePanel() {
  if (open.value) closePanel(false)
  else openPanel()
}

function choose(item: ButtonDropdownItem, event: MouseEvent) {
  if (item.disabled) {
    event.preventDefault()
    return
  }
  const target = item.target ?? (item.external ? '_blank' : undefined)
  const isCheckbox = item.type === 'checkbox'
  const nextChecked = isCheckbox ? !item.checked : undefined
  const detail: ButtonDropdownItemClickDetail = {
    id: item.id,
    ...(isCheckbox ? { checked: nextChecked } : {}),
    ...(item.href ? { href: item.href, external: Boolean(item.external), target } : {}),
  }
  const plainLeft =
    event.button === 0 && !event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey
  if (item.href && plainLeft) {
    emit('itemFollow', detail, event)
  }
  emit('itemClick', detail, event)
  emit('select', item.id)
  emit('command', item.id)
  emit('item-click', item.id)
  closePanel(false)
}

function moveHighlight(delta: number) {
  const list = navigableItems.value
  if (!list.length) return
  const current = list.findIndex((x) => x.key === highlightedKey.value)
  const next = current === -1 ? (delta > 0 ? 0 : list.length - 1) : (current + delta + list.length) % list.length
  highlightedKey.value = list[next].key
}

function onTriggerKeydown(event: KeyboardEvent) {
  if (props.disabled || props.loading) return
  if (event.key === 'ArrowDown' || event.key === 'Enter' || event.key === ' ') {
    event.preventDefault()
    openPanel()
  } else if (event.key === 'Escape' && open.value) {
    event.preventDefault()
    event.stopPropagation()
    closePanel(true)
  }
}

function onPanelKeydown(event: KeyboardEvent) {
  switch (event.key) {
    case 'ArrowDown':
      event.preventDefault()
      moveHighlight(1)
      break
    case 'ArrowUp':
      event.preventDefault()
      moveHighlight(-1)
      break
    case 'Home':
      event.preventDefault()
      if (navigableItems.value.length) highlightedKey.value = navigableItems.value[0].key
      break
    case 'End':
      event.preventDefault()
      if (navigableItems.value.length) {
        highlightedKey.value = navigableItems.value[navigableItems.value.length - 1].key
      }
      break
    case 'Enter':
    case ' ': {
      event.preventDefault()
      const current = navigableItems.value.find((x) => x.key === highlightedKey.value)
      if (!current) break
      if (current.isGroupHeader && current.groupIndex !== undefined) {
        toggleGroup(current.item, current.groupIndex)
      } else {
        choose(current.item, new MouseEvent('click'))
      }
      break
    }
    case 'Escape':
      event.preventDefault()
      event.stopPropagation()
      closePanel(true)
      break
    case 'Tab':
      closePanel(false)
      break
  }
}

function onPointerDown(event: PointerEvent) {
  const target = event.target as Node
  if (rootRef.value?.contains(target) || panelRef.value?.contains(target)) return
  closePanel(false)
}

function onMainActionClick(event: MouseEvent) {
  props.mainAction?.onClick?.(event)
  emit('mainActionClick', event)
}

function onMainActionFollow(detail: { href?: string; external?: boolean; target?: string }, event: MouseEvent) {
  emit('mainActionFollow', detail, event)
}

watch(open, (value) => {
  if (value) {
    document.addEventListener('pointerdown', onPointerDown, true)
    if (!popOverlay) popOverlay = pushOverlay(() => closePanel(true))
  } else {
    document.removeEventListener('pointerdown', onPointerDown, true)
    popOverlay?.()
    popOverlay = null
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown, true)
  popOverlay?.()
  popOverlay = null
  unbindPositionListeners()
})

defineExpose({
  focus: (options?: FocusOptions) => triggerBtnRef.value?.focus(options),
  close: () => closePanel(false),
})
</script>

<template>
  <div
    ref="rootRef"
    :class="[cs['button-dropdown'], fullWidth && cs['full-width']]"
  >
    <div v-if="hasMainAction && mainAction" :class="cx(cs['split-trigger-wrapper'], cs['visual-refresh'])">
      <div
        :class="
          cx(
            cs['trigger-item'],
            cs[`variant-${variant}`],
            cs['visual-refresh'],
            fullWidth && cs['main-action-full-width']
          )
        "
      >
        <Button
          :variant="variant"
          :class="cx(cs['trigger-button'], !mainAction.text && cs['has-no-text'], cs['visual-refresh'])"
          :disabled="mainAction.disabled"
          :disabled-reason="mainAction.disabledReason"
          :loading="mainAction.loading"
          :loading-text="mainAction.loadingText"
          :icon-name="mainAction.iconName"
          :href="mainAction.href"
          :target="mainAction.target"
          :rel="mainAction.rel"
          :download="mainAction.download"
          :external="mainAction.external"
          :external-icon-aria-label="mainAction.externalIconAriaLabel"
          :aria-label="mainAction.ariaLabel"
          :full-width="fullWidth"
          @click="onMainActionClick"
          @follow="onMainActionFollow"
        >
          {{ mainAction.text }}
        </Button>
      </div>
      <div
        :class="
          cx(
            cs['trigger-item'],
            cs[`variant-${variant}`],
            cs['visual-refresh'],
            fullWidth && cs['main-action-trigger-full-width']
          )
        "
      >
        <Button
          ref="triggerBtnRef"
          :variant="variant"
          :class="cs['trigger-button']"
          :disabled="disabled"
          :disabled-reason="disabledReason"
          :loading="loading"
          :loading-text="loadingText"
          icon-name="angle-down"
          :aria-label="ariaLabel || text || '更多操作'"
          aria-haspopup="menu"
          :aria-expanded="open"
          @click="togglePanel"
          @keydown="onTriggerKeydown"
        />
      </div>
    </div>

    <Button
      v-else-if="isIconMode"
      ref="triggerBtnRef"
      :variant="resolvedTriggerVariant"
      :disabled="disabled"
      :disabled-reason="disabledReason"
      :loading="loading"
      :loading-text="loadingText"
      :icon-name="iconName"
      :aria-label="ariaLabel || text"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="togglePanel"
      @keydown="onTriggerKeydown"
    />
    <Button
      v-else
      ref="triggerBtnRef"
      :variant="variant"
      :size="size"
      :wrap-text="false"
      :disabled="disabled"
      :disabled-reason="disabledReason"
      :loading="loading"
      :loading-text="loadingText"
      :full-width="fullWidth"
      :aria-label="ariaLabel"
      icon-name="angle-down"
      icon-align="right"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="togglePanel"
      @keydown="onTriggerKeydown"
    >
      <slot>{{ text }}</slot>
    </Button>

    <Teleport to="body">
      <div
        v-if="open"
        ref="panelRef"
        :class="[
          CS.dropdown.dropdown,
          CS.dropdown.refresh,
          CS.dropdown.open,
          CS.dropdown['use-portal'],
          'cs-button-dropdown-panel',
        ]"
        :style="panelStyle"
        role="menu"
        tabindex="-1"
        @keydown="onPanelKeydown"
      >
        <div :class="[CS.dropdown['dropdown-content-wrapper'], CS.dropdown.refresh]">
          <div :class="CS.dropdown['dropdown-content']">
            <ul :class="cx(CS['internal/components/options-list']['options-list'], cs['items-list-container'])">
              <template v-for="(entry, index) in items" :key="entry.id ?? index">
                <li
                  v-if="isGroup(entry)"
                  role="presentation"
                  :class="cx(CATEGORY_CSS.category, entry.disabled && CATEGORY_CSS.disabled)"
                >
                  <button
                    v-if="entry.text && isGroupExpandable(entry)"
                    type="button"
                    role="menuitem"
                    :aria-expanded="isGroupExpanded(entry, index)"
                    :aria-disabled="entry.disabled || undefined"
                    :class="
                      cx(
                        CATEGORY_CSS.header,
                        CATEGORY_CSS.expandableHeader,
                        CATEGORY_CSS.visualRefresh,
                        entry.disabled && CATEGORY_CSS.disabled,
                        groupKey(entry, index) === highlightedKey && CATEGORY_CSS.highlighted,
                        isGroupExpanded(entry, index) && CATEGORY_CSS.rolledDown,
                        'cs-button-dropdown-group-btn'
                      )
                    "
                    @mouseenter="!entry.disabled && (highlightedKey = groupKey(entry, index))"
                    @click="toggleGroup(entry, index)"
                  >
                    <span :class="CATEGORY_CSS.headerContent">
                      <span v-if="entry.iconName" :class="CATEGORY_CSS.iconWrapper">
                        <Icon :name="entry.iconName" size="x-small" />
                      </span>
                      <span>{{ entry.text }}</span>
                    </span>
                    <span
                      :class="
                        cx(
                          CATEGORY_CSS.expandIcon,
                          isGroupExpanded(entry, index) && CATEGORY_CSS.expandIconUp
                        )
                      "
                    >
                      <Icon name="angle-down" size="x-small" />
                    </span>
                  </button>
                  <p
                    v-else-if="entry.text"
                    :class="cx(CATEGORY_CSS.header, entry.disabled && CATEGORY_CSS.disabled)"
                    aria-hidden="true"
                  >
                    <span :class="CATEGORY_CSS.headerContent">
                      <span v-if="entry.iconName" :class="CATEGORY_CSS.iconWrapper">
                        <Icon :name="entry.iconName" size="x-small" />
                      </span>
                      <span>{{ entry.text }}</span>
                    </span>
                  </p>
                  <ul
                    v-if="isGroupExpanded(entry, index) && entry.items?.length"
                    :class="CATEGORY_CSS.itemsListContainer"
                    role="group"
                    :aria-label="entry.text"
                  >
                    <li
                      v-for="(sub, subIdx) in entry.items"
                      :key="sub.id ?? subIdx"
                      role="none"
                      :class="[
                        itemEl['item-element'],
                        itemEl['visual-refresh'],
                        entry.text && itemEl['has-category-header'],
                        sub.type === 'checkbox' && itemEl['has-checkmark'],
                        (sub.disabled || entry.disabled) && itemEl.disabled,
                        itemKey(sub, index, subIdx) === highlightedKey && itemEl.highlighted,
                        sub.dividerBefore && itemEl['show-divider'],
                      ]"
                      @mouseenter="!(sub.disabled || entry.disabled) && (highlightedKey = itemKey(sub, index, subIdx))"
                    >
                      <a
                        v-if="sub.href"
                        :role="sub.type === 'checkbox' ? 'menuitemcheckbox' : 'menuitem'"
                        :href="sub.disabled || entry.disabled ? undefined : sub.href"
                        :target="sub.target ?? (sub.external ? '_blank' : undefined)"
                        :rel="sub.rel ?? ((sub.target ?? (sub.external ? '_blank' : undefined)) === '_blank' ? 'noopener noreferrer' : undefined)"
                        :download="sub.download"
                        :aria-disabled="sub.disabled || entry.disabled || undefined"
                        class="cs-button-dropdown-item"
                        :class="
                          cx(
                            itemEl['menu-item'],
                            (sub.disabled || entry.disabled) && itemEl.disabled,
                            sub.danger && 'cs-button-dropdown-item--danger'
                          )
                        "
                        @click="choose(sub, $event)"
                      >
                        <Icon
                          v-if="sub.iconName"
                          :name="sub.iconName"
                          size="x-small"
                          :class="cx(itemEl.icon, 'cs-button-dropdown-item-icon')"
                        />
                        <span :class="itemEl['content-wrapper']">
                          <span :class="itemEl['main-row']">
                            <span class="cs-button-dropdown-item-text">{{ sub.text }}</span>
                            <span v-if="sub.labelTag" :class="itemEl['label-tag']">{{ sub.labelTag }}</span>
                            <span v-if="sub.external" :class="itemEl['external-icon']">
                              <Icon name="external" size="x-small" :aria-label="sub.externalIconAriaLabel" />
                            </span>
                          </span>
                          <span v-if="sub.secondaryText" :class="itemEl['secondary-text']">{{ sub.secondaryText }}</span>
                        </span>
                      </a>
                      <button
                        v-else
                        type="button"
                        :role="sub.type === 'checkbox' ? 'menuitemcheckbox' : 'menuitem'"
                        :aria-checked="sub.type === 'checkbox' ? Boolean(sub.checked) : undefined"
                        class="cs-button-dropdown-item"
                        :class="
                          cx(
                            itemEl['menu-item'],
                            (sub.disabled || entry.disabled) && itemEl.disabled,
                            sub.danger && 'cs-button-dropdown-item--danger'
                          )
                        "
                        :disabled="sub.disabled || entry.disabled"
                        @click="choose(sub, $event)"
                      >
                        <span v-if="sub.type === 'checkbox'" :class="itemEl.checkmark">
                          <Icon v-if="sub.checked" name="check" size="x-small" />
                        </span>
                        <Icon
                          v-if="sub.iconName"
                          :name="sub.iconName"
                          size="x-small"
                          :class="cx(itemEl.icon, 'cs-button-dropdown-item-icon')"
                        />
                        <span :class="itemEl['content-wrapper']">
                          <span :class="itemEl['main-row']">
                            <span class="cs-button-dropdown-item-text">{{ sub.text }}</span>
                            <span v-if="sub.labelTag" :class="itemEl['label-tag']">{{ sub.labelTag }}</span>
                          </span>
                          <span v-if="sub.secondaryText" :class="itemEl['secondary-text']">{{ sub.secondaryText }}</span>
                        </span>
                      </button>
                    </li>
                  </ul>
                </li>

                <li
                  v-else
                  role="none"
                  :class="[
                    itemEl['item-element'],
                    itemEl['visual-refresh'],
                    entry.type === 'checkbox' && itemEl['has-checkmark'],
                    entry.disabled && itemEl.disabled,
                    itemKey(entry) === highlightedKey && itemEl.highlighted,
                    entry.dividerBefore && itemEl['show-divider'],
                  ]"
                  @mouseenter="!entry.disabled && (highlightedKey = itemKey(entry))"
                >
                  <a
                    v-if="entry.href"
                    :role="entry.type === 'checkbox' ? 'menuitemcheckbox' : 'menuitem'"
                    :href="entry.disabled ? undefined : entry.href"
                    :target="entry.target ?? (entry.external ? '_blank' : undefined)"
                    :rel="entry.rel ?? ((entry.target ?? (entry.external ? '_blank' : undefined)) === '_blank' ? 'noopener noreferrer' : undefined)"
                    :download="entry.download"
                    :aria-disabled="entry.disabled || undefined"
                    class="cs-button-dropdown-item"
                    :class="
                      cx(
                        itemEl['menu-item'],
                        entry.disabled && itemEl.disabled,
                        entry.danger && 'cs-button-dropdown-item--danger'
                      )
                    "
                    @click="choose(entry, $event)"
                  >
                    <Icon
                      v-if="entry.iconName"
                      :name="entry.iconName"
                      size="x-small"
                      :class="cx(itemEl.icon, 'cs-button-dropdown-item-icon')"
                    />
                    <span :class="itemEl['content-wrapper']">
                      <span :class="itemEl['main-row']">
                        <span class="cs-button-dropdown-item-text">{{ entry.text }}</span>
                        <span v-if="entry.labelTag" :class="itemEl['label-tag']">{{ entry.labelTag }}</span>
                        <span v-if="entry.external" :class="itemEl['external-icon']">
                          <Icon name="external" size="x-small" :aria-label="entry.externalIconAriaLabel" />
                        </span>
                      </span>
                      <span v-if="entry.secondaryText" :class="itemEl['secondary-text']">{{ entry.secondaryText }}</span>
                    </span>
                  </a>
                  <button
                    v-else
                    type="button"
                    :role="entry.type === 'checkbox' ? 'menuitemcheckbox' : 'menuitem'"
                    :aria-checked="entry.type === 'checkbox' ? Boolean(entry.checked) : undefined"
                    class="cs-button-dropdown-item"
                    :class="
                      cx(
                        itemEl['menu-item'],
                        entry.disabled && itemEl.disabled,
                        entry.danger && 'cs-button-dropdown-item--danger'
                      )
                    "
                    :disabled="entry.disabled"
                    @click="choose(entry, $event)"
                  >
                    <span v-if="entry.type === 'checkbox'" :class="itemEl.checkmark">
                      <Icon v-if="entry.checked" name="check" size="x-small" />
                    </span>
                    <Icon
                      v-if="entry.iconName"
                      :name="entry.iconName"
                      size="x-small"
                      :class="cx(itemEl.icon, 'cs-button-dropdown-item-icon')"
                    />
                    <span :class="itemEl['content-wrapper']">
                      <span :class="itemEl['main-row']">
                        <span class="cs-button-dropdown-item-text">{{ entry.text }}</span>
                        <span v-if="entry.labelTag" :class="itemEl['label-tag']">{{ entry.labelTag }}</span>
                      </span>
                      <span v-if="entry.secondaryText" :class="itemEl['secondary-text']">{{ entry.secondaryText }}</span>
                    </span>
                  </button>
                </li>
              </template>
              <li v-if="!items.length" :class="itemEl['item-element']">
                <span :class="itemEl['menu-item']">{{ emptyText }}</span>
              </li>
            </ul>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped lang="scss">
.cs-button-dropdown-panel {
  z-index: 9000;
  background: var(--color-background-container-content-mjfil9, #ffffff);
  border: 1px solid var(--color-border-dropdown-container-zmsfa8, #c6c6cd);
  border-radius: 8px;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.16);
  overflow: hidden;
  outline: none;
  padding-block: 4px;
}

.cs-button-dropdown-group-btn {
  inline-size: 100%;
  background: transparent;
  font: inherit;
  text-align: start;
}

.cs-button-dropdown-item-icon {
  margin-inline-end: 6px;
  flex: none;
}

.cs-button-dropdown-item-text {
  min-inline-size: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cs-button-dropdown-item {
  inline-size: 100%;
  border: 0;
  background: transparent;
  font: inherit;
  text-align: start;
  text-decoration: none;
}

/* 官方 menu-item 规则带 ID 级 :not(#\9) 特异度，普通选择器压不过，只能显式提升优先级 */
.cs-button-dropdown-item.cs-button-dropdown-item--danger {
  color: var(--color-text-status-error-ri38gt, #d91515) !important;
}
</style>
