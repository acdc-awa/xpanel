<script setup lang="ts">
import {
  CsContainer,
  CsFormItem,
  CsSelect,
  CsToggle,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import type { SockoptConfig } from '../types'

const props = defineProps<{
  modelValue: SockoptConfig
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: SockoptConfig): void
}>()

function updateField<K extends keyof SockoptConfig>(key: K, val: SockoptConfig[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: val,
  })
}

const congestionOptions = [
  { label: 'bbr (推荐高吞吐/抗丢包)', value: 'bbr' },
  { label: 'cubic (标准 Linux 默认)', value: 'cubic' },
  { label: 'reno (经典算法)', value: 'reno' },
]
</script>

<template>
  <CsContainer header="Socket 底层网络配置 (Sockopt)">
    <div class="form-grid-2">
      <!-- TCP 拥塞控制 -->
      <CsFormItem label="TCP 拥塞控制算法 (tcpCongestion)">
        <template #info>
          <TipIcon content="Linux 建议 bbr：高吞吐、抗丢包，跨国链路收益明显；留空跟随系统默认。" />
        </template>
        <CsSelect
          :model-value="modelValue.tcp_congestion"
          :options="congestionOptions"
          filterable
          allow-create
          placeholder="留空跟随系统默认"
          style="width: 100%"
          clearable
          @update:model-value="(v: any) => updateField('tcp_congestion', v ? String(v) : '')"
        />
      </CsFormItem>

      <!-- 仅 IPv6 监听（v6only） -->
      <CsFormItem label="仅 IPv6 (v6only)">
        <template #info>
          <TipIcon
            content="只在监听地址填 `::` 时生效：开启后该端口只接受 IPv6 连接（不再双栈）；监听 0.0.0.0 或具体 IPv4 时该开关无意义。"
          />
        </template>
        <div class="control-cell">
          <CsToggle
            :model-value="modelValue.v6only"
            label="仅接受 IPv6 连接"
            @update:model-value="(v: boolean) => updateField('v6only', v)"
          />
        </div>
      </CsFormItem>
    </div>
  </CsContainer>
</template>
