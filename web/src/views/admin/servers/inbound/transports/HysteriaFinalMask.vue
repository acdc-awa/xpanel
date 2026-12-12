<script setup lang="ts">
import { computed } from 'vue'
import {
  CsCheckbox,
  CsContainer,
  CsExpandableSection,
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
} from '@acdc-awa/cloudscape-vue'
import type { HysteriaConfig, HysteriaMasquerade, QuicParamsFields } from '../types'
import { useInboundValidation } from '../validation-context'
import TipIcon from '@/components/base/TipIcon.vue'
import QuicParamsSection from './QuicParamsSection.vue'

const props = defineProps<{
  modelValue: HysteriaConfig
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: HysteriaConfig): void
}>()

const { fieldError, fieldWarning, touchField } = useInboundValidation()

function updateField<K extends keyof HysteriaConfig>(key: K, val: HysteriaConfig[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: val,
  })
}

function updateMasq<K extends keyof HysteriaMasquerade>(key: K, val: HysteriaMasquerade[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    masquerade: { ...props.modelValue.masquerade, [key]: val },
  })
}

function updateQuicParams(next: QuicParamsFields) {
  emit('update:modelValue', {
    ...props.modelValue,
    ...next,
  })
}

const obfsOptions = [
  { label: '不启用', value: 'none' },
  { label: 'salamander（固定长度填充）', value: 'salamander' },
  { label: 'gecko（随机长度分片）', value: 'gecko' },
]

const portHopModeOptions = [
  { label: 'intervalRemote（定时换目标端口）', value: 'intervalRemote' },
  { label: 'perConnRemote（每个连接随机端口）', value: 'perConnRemote' },
]

const masqueradeOptions = [
  { label: '404（默认，无伪装）', value: '404' },
  { label: 'file（本地静态目录）', value: 'file' },
  { label: 'proxy（反代到目标站点）', value: 'proxy' },
  { label: 'string（固定响应内容）', value: 'string' },
]

// 高级折叠区摘要提示：已配置非默认值时在标题体现，避免折起后误以为未启用
const obfsHeader = computed(() =>
  props.modelValue.obfs_type !== 'none'
    ? `流量混淆（高级，已启用：${props.modelValue.obfs_type}）`
    : '流量混淆（高级，finalmask.udp[salamander]）',
)

const hopHeader = computed(() =>
  props.modelValue.port_hop_enabled
    ? `端口跳跃（高级，已启用${props.modelValue.port_hop_ports.trim() ? `：${props.modelValue.port_hop_ports.trim()}` : ''}）`
    : '端口跳跃（高级，finalmask.udp[udphop]）',
)

const hasQuicTuning = computed(() => {
  const m = props.modelValue
  return Boolean(
    m.congestion ||
      m.bbr_profile ||
      m.max_idle_timeout != null ||
      m.max_incoming_streams != null ||
      m.init_stream_receive_window != null ||
      m.max_stream_receive_window != null ||
      m.init_connection_receive_window != null ||
      m.max_connection_receive_window != null ||
      m.disable_path_mtu_discovery ||
      m.disable_gso ||
      m.disable_stateless_reset ||
      m.brutal_disable_loss_compensation ||
      (m.udp_idle_timeout != null && m.udp_idle_timeout !== 60),
  )
})

const quicHeader = computed(() =>
  hasQuicTuning.value
    ? 'QUIC 与协议底层调优（高级，已自定义）'
    : 'QUIC 与协议底层调优（高级，finalmask.quicParams + udpIdleTimeout）',
)
</script>

<template>
  <div class="hysteria-finalmask-box">
    <!-- 常用项 1：带宽限制（finalmask.quicParams.brutal*） -->
    <CsContainer header="带宽限制 (finalmask.quicParams.brutal)">
      <template #info>
        <TipIcon content="留空自动走 BBR；上下行都填写才会启用 Brutal 并交叉下发到订阅与机间出站（服务端上行=客户端下行）。" />
      </template>
      <div class="form-grid">
        <CsFormItem
          :error="fieldError('quic.bw_up')"
          :warning="fieldWarning('quic.bw_up')"
        >
          <template #label>
            服务端上行 (brutalUp)
            <TipIcon content="服务端发出方向 = 客户端下行；单位支持 k/m/g/t 与 mbps/gbps。" />
          </template>
          <CsInput
            :model-value="modelValue.bw_up"
            placeholder="如 100 mbps（留空走 BBR）"
            class="mono"
            @update:model-value="(v: string) => updateField('bw_up', v)"
            @blur="touchField('quic.bw_up')"
          />
        </CsFormItem>

        <CsFormItem
          :error="fieldError('quic.bw_down')"
          :warning="fieldWarning('quic.bw_down')"
        >
          <template #label>
            服务端下行 (brutalDown)
            <TipIcon content="服务端接收方向 = 客户端上行；与上行同时填写才会启用 Brutal。" />
          </template>
          <CsInput
            :model-value="modelValue.bw_down"
            placeholder="如 100 mbps（留空走 BBR）"
            class="mono"
            @update:model-value="(v: string) => updateField('bw_down', v)"
            @blur="touchField('quic.bw_down')"
          />
        </CsFormItem>
      </div>
    </CsContainer>

    <!-- 常用项 2：伪装站点（hysteriaSettings.masquerade，纯服务端） -->
    <CsContainer header="伪装站点 (hysteriaSettings.masquerade，仅服务端)" class="section-gap">
      <template #info>
        <TipIcon content="伪装响应只对「未通过 Hysteria 认证的普通 HTTP 请求」生效；代理流量不受影响。默认 404。" />
      </template>
      <div class="form-grid">
        <CsFormItem label="伪装类型">
          <CsSelect
            :model-value="modelValue.masquerade.type"
            :options="masqueradeOptions"
            style="width: 100%"
            @update:model-value="(v: any) => updateMasq('type', String(v) as HysteriaMasquerade['type'])"
          />
        </CsFormItem>

        <CsFormItem
          v-if="modelValue.masquerade.type === 'file'"
          label="静态目录 (dir)"
          required
          :error="fieldError('hysteria.masquerade.dir')"
        >
          <CsInput
            :model-value="modelValue.masquerade.dir"
            placeholder="/var/www/html"
            class="mono"
            @update:model-value="(v: string) => updateMasq('dir', v)"
            @blur="touchField('hysteria.masquerade.dir')"
          />
        </CsFormItem>

        <template v-if="modelValue.masquerade.type === 'proxy'">
          <CsFormItem
            label="目标 URL (url)"
            required
            :error="fieldError('hysteria.masquerade.url')"
          >
            <CsInput
              :model-value="modelValue.masquerade.url"
              placeholder="https://example.com 或 unix:/run/app.sock"
              class="mono"
              @update:model-value="(v: string) => updateMasq('url', v)"
              @blur="touchField('hysteria.masquerade.url')"
            />
          </CsFormItem>
          <CsFormItem label="反代选项">
            <div class="control-cell inline-row">
              <CsCheckbox
                :model-value="modelValue.masquerade.rewriteHost"
                label="改写 Host"
                @update:model-value="(v: boolean) => updateMasq('rewriteHost', v)"
              />
              <CsCheckbox
                :model-value="modelValue.masquerade.xForwarded"
                label="追加 X-Forwarded"
                @update:model-value="(v: boolean) => updateMasq('xForwarded', v)"
              />
              <CsCheckbox
                :model-value="modelValue.masquerade.insecure"
                label="跳过证书校验"
                @update:model-value="(v: boolean) => updateMasq('insecure', v)"
              />
            </div>
          </CsFormItem>
        </template>

        <template v-if="modelValue.masquerade.type === 'string'">
          <CsFormItem label="响应内容 (content)">
            <CsInput
              :model-value="modelValue.masquerade.content"
              type="textarea"
              :rows="3"
              placeholder="HTML 响应内容"
              class="mono"
              @update:model-value="(v: string) => updateMasq('content', v)"
            />
          </CsFormItem>
          <CsFormItem label="状态码 (statusCode)" :error="fieldError('hysteria.masquerade.statusCode')">
            <CsInputNumber
              :model-value="modelValue.masquerade.statusCode"
              :min="100"
              :max="599"
              :step="1"
              placeholder="默认 200"
              style="width: 100%"
              class="mono"
              @update:model-value="(v: number | null) => updateMasq('statusCode', v == null ? undefined : v)"
            />
          </CsFormItem>
        </template>
      </div>
    </CsContainer>

    <!-- 高级折叠区 1：流量混淆（finalmask.udp[type=salamander]） -->
    <CsContainer class="section-gap" :disable-content-paddings="true">
      <CsExpandableSection :header="obfsHeader" variant="container">
        <div class="form-grid">
          <CsFormItem>
            <template #label>
              混淆方式 (obfs)
              <TipIcon content="非必要可保持关闭。开启后订阅与机间出站会自动同源下发；选 gecko 对应 mihomo 的 packetSize 分片。" />
            </template>
            <CsSelect
              :model-value="modelValue.obfs_type"
              :options="obfsOptions"
              style="width: 100%"
              @update:model-value="(v: any) => updateField('obfs_type', String(v) as HysteriaConfig['obfs_type'])"
            />
          </CsFormItem>

          <CsFormItem
            v-if="modelValue.obfs_type !== 'none'"
            label="混淆密码 (obfs-password)"
            required
            :error="fieldError('hysteria.obfs_password')"
          >
            <CsInput
              :model-value="modelValue.obfs_password"
              placeholder="必填，需与客户端一致"
              class="mono"
              @update:model-value="(v: string) => updateField('obfs_password', v)"
              @blur="touchField('hysteria.obfs_password')"
            />
          </CsFormItem>

          <template v-if="modelValue.obfs_type === 'gecko'">
            <CsFormItem label="最小分片字节" :error="fieldError('hysteria.obfs_packet')">
              <CsInputNumber
                :model-value="modelValue.obfs_min_packet"
                :min="1"
                :max="2048"
                :step="64"
                placeholder="512"
                style="width: 100%"
                class="mono"
                @update:model-value="(v: number | null) => updateField('obfs_min_packet', Number(v) || 512)"
              />
            </CsFormItem>

            <CsFormItem label="最大分片字节" :error="fieldError('hysteria.obfs_packet')">
              <CsInputNumber
                :model-value="modelValue.obfs_max_packet"
                :min="1"
                :max="2048"
                :step="64"
                placeholder="512–1200（上限 2048）"
                style="width: 100%"
                class="mono"
                @update:model-value="(v: number | null) => updateField('obfs_max_packet', Number(v) || 1200)"
              />
            </CsFormItem>
          </template>
        </div>
      </CsExpandableSection>
    </CsContainer>

    <!-- 高级折叠区 2：端口跳跃（finalmask.udp[type=udphop]，仅客户端消费） -->
    <CsContainer class="section-gap" :disable-content-paddings="true">
      <CsExpandableSection :header="hopHeader" variant="container">
        <div class="hop-toggle">
          <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
            <CsToggle
              :model-value="modelValue.port_hop_enabled"
              label="启用端口跳跃（仅下发客户端）"
              @update:model-value="(v: boolean) => updateField('port_hop_enabled', v)"
            />
            <TipIcon content="生成服务端配置时自动剥离；需先在宿主机防火墙 / NAT 将目标端口段转发至本入站监听端口。" />
          </CsSpaceBetween>
        </div>
        <div v-if="modelValue.port_hop_enabled" class="form-grid">
          <CsFormItem label="跳跃方式 (mode)">
            <CsSelect
              :model-value="modelValue.port_hop_mode"
              :options="portHopModeOptions"
              style="width: 100%"
              @update:model-value="(v: any) => updateField('port_hop_mode', String(v) as HysteriaConfig['port_hop_mode'])"
            />
          </CsFormItem>

          <CsFormItem
            label="目标端口集合"
            required
            :error="fieldError('hysteria.port_hop_ports')"
          >
            <CsInput
              :model-value="modelValue.port_hop_ports"
              placeholder="如 20000-30000"
              class="mono"
              @update:model-value="(v: string) => updateField('port_hop_ports', v)"
              @blur="touchField('hysteria.port_hop_ports')"
            />
          </CsFormItem>

          <CsFormItem
            v-if="modelValue.port_hop_mode === 'intervalRemote'"
            label="跳跃间隔 (秒)"
            :error="fieldError('hysteria.port_hop_interval')"
          >
            <CsInput
              :model-value="modelValue.port_hop_interval"
              placeholder="默认 30，如 10-20"
              class="mono"
              @update:model-value="(v: string) => updateField('port_hop_interval', v)"
            />
          </CsFormItem>
        </div>
      </CsExpandableSection>
    </CsContainer>

    <!-- 高级折叠区 3：QUIC 与协议底层调优（公共 QuicParamsSection + udpIdleTimeout） -->
    <CsContainer class="section-gap" :disable-content-paddings="true">
      <CsExpandableSection :header="quicHeader" variant="container">
        <QuicParamsSection
          :model-value="modelValue"
          mode="hysteria"
          @update:model-value="updateQuicParams"
        >
          <template #extra-fields>
            <CsFormItem>
              <template #label>
                UDP 空闲超时 (udpIdleTimeout，秒)
                <TipIcon content="UDP 会话在无数据交换时的超时释放时间，留空走内核默认 60 秒。" />
              </template>
              <CsInputNumber
                :model-value="modelValue.udp_idle_timeout"
                :min="5"
                :max="600"
                :step="10"
                placeholder="默认 60"
                style="width: 100%"
                class="mono"
                @update:model-value="(v: number | null) => updateField('udp_idle_timeout', v == null ? undefined : v)"
              />
            </CsFormItem>
          </template>
        </QuicParamsSection>
      </CsExpandableSection>
    </CsContainer>
  </div>
</template>

<style scoped lang="scss">
.hysteria-finalmask-box {
  display: flex;
  flex-direction: column;
}

.section-gap {
  margin-top: 16px;
}

.hop-toggle {
  margin-bottom: 12px;
}

.inline-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 14px;
}

.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 18px;
}

@media (max-width: $bp-tablet-max) {
  .form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
