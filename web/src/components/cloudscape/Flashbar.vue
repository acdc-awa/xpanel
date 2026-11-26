<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import FlashItem, { type FlashItemModel, type FlashType, type FlashbarI18nStrings } from './FlashItem.vue'
import Icon from './Icon.vue'
import { CS } from './classes'
import { cx } from './utils'

const props = withDefaults(
  defineProps<{
    items: FlashItemModel[]
    stackItems?: boolean
    i18nStrings?: FlashbarI18nStrings
  }>(),
  {
    stackItems: false,
    i18nStrings: undefined,
  }
)

const emit = defineEmits<{
  (e: 'dismiss', id: string): void
}>()

const cs = CS.flashbar
const flashbarId = useId()
const itemCountId = useId()
const rootRef = ref<HTMLElement | null>(null)
const isExpanded = ref(false)

const isCollapsible = computed(() => props.stackItems && props.items.length > 1)
const isShortList = computed(() => props.items.length === 2)

watch(
  () => props.items.length,
  (len) => {
    if (len <= 1 && isExpanded.value) {
      isExpanded.value = false
    }
  }
)

function itemColorKey(item: FlashItemModel): FlashType {
  return item.loading ? 'info' : (item.type ?? 'info')
}

const stackDepth = computed(() => {
  const distinctColors = new Set(props.items.map(itemColorKey)).size
  return Math.min(Math.max(distinctColors, 3), props.items.length)
})

const collapsedItems = computed(() => {
  if (!isCollapsible.value || isExpanded.value) return props.items
  const seenColors = new Set<FlashType>()
  const picked: FlashItemModel[] = []
  for (const item of props.items) {
    if (picked.length === 0) {
      picked.push(item)
      seenColors.add(itemColorKey(item))
      continue
    }
    const color = itemColorKey(item)
    if (!seenColors.has(color) && picked.length < stackDepth.value) {
      picked.push(item)
      seenColors.add(color)
    }
  }
  for (const item of props.items) {
    if (picked.length >= stackDepth.value) break
    if (!picked.includes(item)) picked.push(item)
  }
  return picked
})

const visibleList = computed(() => (isCollapsible.value && !isExpanded.value ? collapsedItems.value : props.items))

const countByType = computed(() => {
  const counts: Record<'error' | 'warning' | 'success' | 'info' | 'in-progress', number> = {
    error: 0,
    warning: 0,
    info: 0,
    success: 0,
    'in-progress': 0,
  }
  for (const item of props.items) {
    if (item.loading || item.type === 'in-progress') counts['in-progress'] += 1
    else if (item.type === 'error') counts.error += 1
    else if (item.type === 'warning') counts.warning += 1
    else if (item.type === 'success') counts.success += 1
    else counts.info += 1
  }
  return counts
})

const counterTypes: Array<{
  type: 'error' | 'warning' | 'info' | 'success' | 'in-progress'
  iconName: string
  labelKey: keyof FlashbarI18nStrings
}> = [
  { type: 'error', iconName: 'status-negative', labelKey: 'errorIconAriaLabel' },
  { type: 'warning', iconName: 'status-warning', labelKey: 'warningIconAriaLabel' },
  { type: 'info', iconName: 'status-info', labelKey: 'infoIconAriaLabel' },
  { type: 'success', iconName: 'status-positive', labelKey: 'successIconAriaLabel' },
  { type: 'in-progress', iconName: 'status-in-progress', labelKey: 'inProgressIconAriaLabel' },
]

function toggleExpand() {
  isExpanded.value = !isExpanded.value
}

function onDismiss(id: string) {
  emit('dismiss', id)
}

watch(
  () => props.items.map((it) => `${it.id}:${it.ariaRole ?? ''}`),
  (_nextKeys, prevKeys) => {
    const prevSet = new Set(prevKeys ?? [])
    const addedAlert = props.items.find(
      (it) => it.ariaRole === 'alert' && !prevSet.has(`${it.id}:${it.ariaRole ?? ''}`)
    )
    if (addedAlert) {
      nextTick(() => {
        const el = rootRef.value?.querySelector<HTMLElement>(
          `[data-itemid="${CSS.escape(addedAlert.id)}"] .${cs['flash-focus-container']}`
        )
        el?.focus()
      })
    }
  }
)
</script>

<template>
  <div
    v-if="items.length > 0"
    ref="rootRef"
    :class="
      cx(
        cs.flashbar,
        stackItems && cs.stack,
        isCollapsible && cs.collapsible,
        isCollapsible && isShortList && cs['short-list'],
        isCollapsible && isExpanded && cs.expanded,
        cs['visual-refresh']
      )
    "
  >
    <ul
      v-if="!isCollapsible"
      :id="flashbarId"
      :class="cs['flash-list']"
      :aria-label="i18nStrings?.ariaLabel"
    >
      <li v-for="(item, index) in items" :key="item.id ?? index" :class="cs['flash-list-item']">
        <FlashItem :item="item" :i18n-strings="i18nStrings" @dismiss="onDismiss">
          <template v-if="$slots.header" #header="slotProps">
            <slot name="header" v-bind="slotProps" />
          </template>
          <template v-if="$slots.default" #default="slotProps">
            <slot v-bind="slotProps" />
          </template>
          <template v-if="$slots.action" #action="slotProps">
            <slot name="action" v-bind="slotProps" />
          </template>
        </FlashItem>
      </li>
    </ul>

    <template v-else>
      <ul
        v-if="isExpanded"
        :id="flashbarId"
        :class="cx(cs['flash-list'], cs.expanded, cs['visual-refresh'])"
        :aria-label="i18nStrings?.ariaLabel"
        :aria-describedby="itemCountId"
      >
        <li
          v-for="(item, index) in visibleList"
          :key="item.id ?? index"
          :class="cx(cs['flash-list-item'])"
          :style="{ '--awsui-flashbar-stack-index-ka4djm': index }"
        >
          <FlashItem :item="item" :i18n-strings="i18nStrings" @dismiss="onDismiss">
            <template v-if="$slots.header" #header="slotProps">
              <slot name="header" v-bind="slotProps" />
            </template>
            <template v-if="$slots.default" #default="slotProps">
              <slot v-bind="slotProps" />
            </template>
            <template v-if="$slots.action" #action="slotProps">
              <slot name="action" v-bind="slotProps" />
            </template>
          </FlashItem>
        </li>
      </ul>

      <div
        :class="
          cx(
            cs['notification-bar'],
            cs['visual-refresh'],
            isExpanded ? cs.expanded : cs.collapsed,
            isShortList && cs['short-list'],
            'awsui-context-flashbar'
          )
        "
        @click="toggleExpand"
      >
        <span :id="itemCountId" :class="cs.status" role="status" aria-live="off">
          <h2 v-if="i18nStrings?.notificationBarText" :class="cs.header">
            {{ i18nStrings.notificationBarText }}
          </h2>
          <span :class="cs['item-count']">
            <span v-for="entry in counterTypes" :key="entry.type" :class="cs['type-count']">
              <span :title="i18nStrings?.[entry.labelKey]">
                <Icon :name="entry.iconName" :aria-label="i18nStrings?.[entry.labelKey]" />
              </span>
              <span :class="cs['count-number']">{{ countByType[entry.type] }}</span>
            </span>
          </span>
        </span>
        <button
          type="button"
          :aria-controls="flashbarId"
          :aria-describedby="itemCountId"
          :aria-expanded="isExpanded"
          :aria-label="i18nStrings?.notificationBarAriaLabel ?? '展开或收起通知列表'"
          :class="cx(cs.button, isExpanded && cs.expanded)"
        >
          <Icon :class="cs.icon" size="normal" name="angle-down" />
        </button>
      </div>

      <ul
        v-if="!isExpanded"
        :id="flashbarId"
        :class="cx(cs['flash-list'], cs.collapsed, cs['visual-refresh'])"
        :aria-label="i18nStrings?.ariaLabel"
        :aria-describedby="itemCountId"
        :style="{ '--awsui-flashbar-stack-depth-ka4djm': stackDepth }"
      >
        <li
          v-for="(item, index) in visibleList"
          :key="item.id ?? index"
          :aria-hidden="index !== 0"
          :class="
            index === 0
              ? cx(cs['flash-list-item'], cs.item)
              : cx(cs.flash, cs[`flash-type-${itemColorKey(item)}`], cs.item)
          "
          :style="{ '--awsui-flashbar-stack-index-ka4djm': index }"
        >
          <FlashItem v-if="index === 0" :item="item" :i18n-strings="i18nStrings" @dismiss="onDismiss">
            <template v-if="$slots.header" #header="slotProps">
              <slot name="header" v-bind="slotProps" />
            </template>
            <template v-if="$slots.default" #default="slotProps">
              <slot v-bind="slotProps" />
            </template>
            <template v-if="$slots.action" #action="slotProps">
              <slot name="action" v-bind="slotProps" />
            </template>
          </FlashItem>
        </li>
      </ul>
    </template>
  </div>
</template>
