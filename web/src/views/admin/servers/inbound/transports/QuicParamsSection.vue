<script setup lang="ts">
import { computed } from 'vue'
import {
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsSelect,
  CsToggle,
} from '@acdc-awa/cloudscape-vue'
import type { QuicParamsFields } from '../types'
import { useInboundValidation } from '../validation-context'
import TipIcon from '@/components/base/TipIcon.vue'

const props = defineProps<{
  modelValue: QuicParamsFields
  /** hysteria：带宽由外层常用区管理，窗口默认 8MB/20MB；xhttp-h3：内嵌单向 brutalUp，窗口走 quic-go 默认 */
  mode: 'hysteria' | 'xhttp-h3'
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: QuicParamsFields): void
}>()

function updateField<K extends keyof QuicParamsFields>(key: K, val: QuicParamsFields[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: val,
  })
}

const isHysteria = computed(() => props.mode === 'hysteria')
const { fieldError, fieldWarning, touchField } = useInboundValidation()

const congestionOptions = computed(() =>
  isHysteria.value
    ? [
        { label: '自动（客户端上报带宽走 Brutal，否则 BBR）', value: '' },
        { label: 'brutal（按客户端协商，可配上限）', value: 'brutal' },
        { label: 'force-brutal（强制，仅需上行带宽）', value: 'force-brutal' },
        { label: 'bbr', value: 'bbr' },
        { label: 'reno', value: 'reno' },
      ]
    : [
        { label: '自动（BBR）', value: '' },
        { label: 'bbr', value: 'bbr' },
        { label: 'reno', value: 'reno' },
        { label: 'force-brutal（需填上行带宽）', value: 'force-brutal' },
      ],
)

const bbrProfileOptions = [
  { label: '自动（standard）', value: '' },
  { label: 'conservative（保守）', value: 'conservative' },
  { label: 'standard（标准）', value: 'standard' },
  { label: 'aggressive（激进）', value: 'aggressive' },
]

// 窗口与入流上限默认值严格对齐 Xray-core 源码（hysteria/hub.go 与 splithttp/hub.go）
const placeholders = computed(() =>
  isHysteria.value
    ? {
        maxIncomingStreams: '默认 1024',
        initStream: '默认 8388608 (8MB)',
        maxStream: '默认 8388608 (8MB)',
        initConn: '默认 20971520 (20MB)',
        maxConn: '默认 20971520 (20MB)',
      }
    : {
        maxIncomingStreams: '默认 100 (quic-go)',
        initStream: '默认 quic-go (512KB)',
        maxStream: '默认 quic-go (6MB)',
        initConn: '默认 quic-go (1.5MB)',
        maxConn: '默认 quic-go (15MB)',
      },
)
</script>

<template>
  <div class="quic-params-section">
    <div class="form-grid">
      <CsFormItem :error="fieldError('quic.congestion')">
        <template #label>
          拥塞控制 (congestion)
          <TipIcon
            :content="
              isHysteria
                ? '自动/brutal：客户端上报接收带宽即走 Brutal（服务端填写 brutalUp 可作上限封顶），未上报则回落 BBR；force-brutal 仅需服务端上行带宽且不与客户端协商。'
                : 'XHTTP HTTP/3 无 Brutal 协商头：默认走 BBR；如需单向限速请选 force-brutal 并填服务端上行带宽（不支持 brutal）。'
            "
          />
        </template>
        <CsSelect
          :model-value="modelValue.congestion"
          :options="congestionOptions"
          style="width: 100%"
          @update:model-value="(v: any) => updateField('congestion', String(v ?? '') as QuicParamsFields['congestion'])"
        />
      </CsFormItem>

      <CsFormItem>
        <template #label>
          BBR 档位 (bbrProfile)
          <TipIcon content="仅在拥塞控制为 bbr（或自动回落到 BBR）时生效，默认 standard。" />
        </template>
        <CsSelect
          :model-value="modelValue.bbr_profile"
          :options="bbrProfileOptions"
          style="width: 100%"
          @update:model-value="(v: any) => updateField('bbr_profile', String(v ?? '') as QuicParamsFields['bbr_profile'])"
        />
      </CsFormItem>

      <CsFormItem
        v-if="!isHysteria"
        :error="fieldError('quic.bw_up')"
        :warning="fieldWarning('quic.bw_up')"
      >
        <template #label>
          服务端上行带宽 (brutalUp)
          <TipIcon content="仅在拥塞控制为 force-brutal 时生效，用于服务端单向发送速率上限；支持 mbps / gbps 等单位。" />
        </template>
        <CsInput
          :model-value="modelValue.bw_up"
          placeholder="如 100 mbps（留空不限）"
          class="mono"
          @update:model-value="(v: string) => updateField('bw_up', v)"
          @blur="touchField('quic.bw_up')"
        />
      </CsFormItem>

      <CsFormItem
        label="最大空闲超时 (maxIdleTimeout，秒)"
        :error="fieldError('quic.max_idle_timeout')"
      >
        <CsInputNumber
          :model-value="modelValue.max_idle_timeout"
          :min="4"
          :max="120"
          :step="1"
          placeholder="默认 30"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('max_idle_timeout', v == null ? undefined : v)"
        />
      </CsFormItem>

      <CsFormItem
        label="对端入流上限 (maxIncomingStreams)"
        :error="fieldError('quic.max_incoming_streams')"
      >
        <CsInputNumber
          :model-value="modelValue.max_incoming_streams"
          :min="8"
          :step="64"
          :placeholder="placeholders.maxIncomingStreams"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('max_incoming_streams', v == null ? undefined : v)"
        />
      </CsFormItem>

      <CsFormItem
        label="初始流接收窗口 (initStreamReceiveWindow)"
        :error="fieldError('quic.init_stream_receive_window')"
      >
        <CsInputNumber
          :model-value="modelValue.init_stream_receive_window"
          :min="16384"
          :step="1048576"
          :placeholder="placeholders.initStream"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('init_stream_receive_window', v == null ? undefined : v)"
        />
      </CsFormItem>

      <CsFormItem
        label="最大流接收窗口 (maxStreamReceiveWindow)"
        :error="fieldError('quic.max_stream_receive_window')"
      >
        <CsInputNumber
          :model-value="modelValue.max_stream_receive_window"
          :min="16384"
          :step="1048576"
          :placeholder="placeholders.maxStream"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('max_stream_receive_window', v == null ? undefined : v)"
        />
      </CsFormItem>

      <CsFormItem
        label="初始连接接收窗口 (initConnectionReceiveWindow)"
        :error="fieldError('quic.init_connection_receive_window')"
      >
        <CsInputNumber
          :model-value="modelValue.init_connection_receive_window"
          :min="16384"
          :step="1048576"
          :placeholder="placeholders.initConn"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('init_connection_receive_window', v == null ? undefined : v)"
        />
      </CsFormItem>

      <CsFormItem
        label="最大连接接收窗口 (maxConnectionReceiveWindow)"
        :error="fieldError('quic.max_connection_receive_window')"
      >
        <CsInputNumber
          :model-value="modelValue.max_connection_receive_window"
          :min="16384"
          :step="1048576"
          :placeholder="placeholders.maxConn"
          style="width: 100%"
          class="mono"
          @update:model-value="(v: number | null) => updateField('max_connection_receive_window', v == null ? undefined : v)"
        />
      </CsFormItem>

      <!-- 插槽：供 Hysteria 2 在同一网格内追加 udpIdleTimeout 等协议级调优项 -->
      <slot name="extra-fields" />
    </div>

    <div class="toggle-grid">
      <CsToggle
        :model-value="modelValue.disable_path_mtu_discovery"
        label="禁用路径 MTU 探测"
        @update:model-value="(v: boolean) => updateField('disable_path_mtu_discovery', v)"
      />
      <CsToggle
        :model-value="modelValue.brutal_disable_loss_compensation"
        label="关闭 Brutal 丢包补偿"
        @update:model-value="(v: boolean) => updateField('brutal_disable_loss_compensation', v)"
      />
      <CsToggle
        :model-value="modelValue.disable_gso"
        label="关闭 UDP GSO"
        @update:model-value="(v: boolean) => updateField('disable_gso', v)"
      />
      <CsToggle
        :model-value="modelValue.disable_stateless_reset"
        label="关闭 QUIC Stateless Reset"
        @update:model-value="(v: boolean) => updateField('disable_stateless_reset', v)"
      />
    </div>
  </div>
</template>

<style scoped lang="scss">
.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 18px;
}

.toggle-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px 18px;
  margin-top: 8px;
}

@media (max-width: $bp-tablet-max) {
  .form-grid,
  .toggle-grid {
    grid-template-columns: 1fr;
  }
}
</style>
