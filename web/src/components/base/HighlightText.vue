<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  text?: string | number | null
  keyword?: string | string[]
}>()

interface Segment {
  text: string
  hit: boolean
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

const segments = computed<Segment[]>(() => {
  const raw = props.text == null ? '' : String(props.text)
  if (!raw) return []

  const list = (Array.isArray(props.keyword) ? props.keyword : [props.keyword ?? ''])
    .map((k) => k.trim())
    .filter((k) => k.length > 0)

  if (!list.length) return [{ text: raw, hit: false }]

  // 长词优先匹配，避免短词截断长词
  const unique = Array.from(new Set(list)).sort((a, b) => b.length - a.length)
  const re = new RegExp(`(${unique.map(escapeRegExp).join('|')})`, 'gi')
  const parts = raw.split(re)
  const lowerSet = new Set(unique.map((k) => k.toLowerCase()))

  return parts
    .filter((p) => p.length > 0)
    .map((p) => ({
      text: p,
      hit: lowerSet.has(p.toLowerCase()),
    }))
})
</script>

<template>
  <template v-for="(seg, idx) in segments" :key="idx">
    <mark v-if="seg.hit" class="hl-mark">{{ seg.text }}</mark>
    <template v-else>{{ seg.text }}</template>
  </template>
</template>

<style scoped>
.hl-mark {
  background: #fef08a;
  color: #0f141a;
  padding: 0 2px;
  border-radius: 4px;
  font-weight: 700;
}

:global(.awsui-dark-mode) .hl-mark {
  background: #facc15;
  color: #0f141a;
}
</style>
