<script setup lang="ts">
import { computed } from 'vue'
import {
  CsAlert,
  CsButton,
  CsContainer,
  CsExpandableSection,
  CsFormItem,
  CsInput,
  CsInputNumber,
  CsSelect,
  CsSpaceBetween,
  CsToggle,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import type { QuicParamsFields, XhttpConfig } from '../types'
import { useInboundValidation } from '../validation-context'
import QuicParamsSection from './QuicParamsSection.vue'

const props = defineProps<{
  modelValue: XhttpConfig
  /** 是否处于 HTTP/3 QUIC 模式（安全为 TLS 且 ALPN 仅设为 h3） */
  isH3?: boolean
  quicParams?: QuicParamsFields
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: XhttpConfig): void
  (e: 'update:quicParams', value: QuicParamsFields): void
}>()

const { fieldError, touchField } = useInboundValidation()

function updateField<K extends keyof XhttpConfig>(key: K, val: XhttpConfig[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: val,
  })
}

function updateFields(patch: Partial<XhttpConfig>) {
  emit('update:modelValue', {
    ...props.modelValue,
    ...patch,
  })
}

// packet-up 专属参数：服务端 auto 三种全收，因此 auto 下也要能配。
const showPacketUp = computed(() => props.modelValue.mode === 'packet-up' || props.modelValue.mode === 'auto')
// 流式上行参数：packet-up 不产生上行流，隐藏即可（生成侧也按模式裁剪）。
const showStreamUp = computed(
  () => props.modelValue.mode === 'stream-up' || props.modelValue.mode === 'stream-one' || props.modelValue.mode === 'auto',
)

// extra 一旦存在，xray 只认 host/path/mode 三个外层键，其余全部来自 extra。
const extraActive = computed(() => {
  const extra = props.modelValue.rawExtra?.extra
  return !!extra && typeof extra === 'object' && Object.keys(extra).length > 0
})

const modeOptions = [
  { label: 'auto（自动）', value: 'auto' },
  { label: 'packet-up（分包上行）', value: 'packet-up' },
  { label: 'stream-up（流式上行）', value: 'stream-up' },
  { label: 'stream-one（单请求全双工）', value: 'stream-one' },
]

const placementOptions = [
  { label: 'path（路径片段）', value: 'path' },
  { label: 'query（查询参数）', value: 'query' },
  { label: 'header（请求头）', value: 'header' },
  { label: 'cookie（Cookie）', value: 'cookie' },
]

const sessionPlacementOptions = [{ label: '默认 (path)', value: '' }, ...placementOptions]

const paddingPlacementOptions = [
  { label: 'queryInHeader（查询串放进请求头）', value: 'queryInHeader' },
  { label: 'query（查询参数）', value: 'query' },
  { label: 'header（请求头）', value: 'header' },
  { label: 'cookie（Cookie）', value: 'cookie' },
]

const paddingMethodOptions = [
  { label: 'repeat-x（重复字符）', value: 'repeat-x' },
  { label: 'tokenish（类 token 随机串）', value: 'tokenish' },
]

const showSessionKey = computed(() => Boolean(props.modelValue.sessionIDPlacement) && props.modelValue.sessionIDPlacement !== 'path')
const showSeqKey = computed(() => Boolean(props.modelValue.seqPlacement) && props.modelValue.seqPlacement !== 'path')
const hasSessionTable = computed(() => Boolean(props.modelValue.sessionIDTable.trim()))

function onTogglePaddingObfs(enabled: boolean) {
  if (!enabled) {
    updateField('paddingObfsMode', false)
    return
  }
  // 开启自定义填充规则时自动预填 Xray 默认值，确保整组显式写入并下发，避免客户端缺字段断联。
  updateFields({
    paddingObfsMode: true,
    xPaddingBytes: props.modelValue.xPaddingBytes.trim() || '100-1000',
    paddingKey: props.modelValue.paddingKey.trim() || 'x_padding',
    paddingHeader: props.modelValue.paddingHeader.trim() || 'X-Padding',
    paddingPlacement: props.modelValue.paddingPlacement || 'queryInHeader',
    paddingMethod: props.modelValue.paddingMethod || 'repeat-x',
  })
}

function onChangeSessionPlacement(val: XhttpConfig['sessionIDPlacement']) {
  if (!val || val === 'path') {
    updateFields({ sessionIDPlacement: val, sessionIDKey: '' })
    return
  }
  const prevDefault = props.modelValue.sessionIDKey.trim()
  const nextKey =
    !prevDefault || prevDefault === 'X-Session' || prevDefault === 'x_session'
      ? val === 'header'
        ? 'X-Session'
        : 'x_session'
      : prevDefault
  updateFields({ sessionIDPlacement: val, sessionIDKey: nextKey })
}

function onChangeSeqPlacement(val: XhttpConfig['seqPlacement']) {
  if (!val || val === 'path') {
    updateFields({ seqPlacement: val, seqKey: '' })
    return
  }
  const prevDefault = props.modelValue.seqKey.trim()
  const nextKey =
    !prevDefault || prevDefault === 'X-Seq' || prevDefault === 'x_seq'
      ? val === 'header'
        ? 'X-Seq'
        : 'x_seq'
      : prevDefault
  updateFields({ seqPlacement: val, seqKey: nextKey })
}

// GET 只允许 packet-up，其它模式写了会让 xray 拒绝整份配置，所以选项按当前模式门控。
const uplinkMethodOptions = computed(() => {
  const opts = [
    { label: '默认 (POST)', value: '' },
    { label: 'POST', value: 'POST' },
    { label: 'PUT', value: 'PUT' },
    { label: 'PATCH', value: 'PATCH' },
  ]
  if (props.modelValue.mode === 'packet-up') opts.push({ label: 'GET（仅 packet-up）', value: 'GET' })
  return opts
})

const uplinkDataPlacementOptions = computed(() => {
  const opts = [
    { label: '默认 (auto)', value: '' },
    { label: 'body（放请求体）', value: 'body' },
  ]
  // header/cookie 仅 packet-up 允许。
  if (props.modelValue.mode === 'packet-up') {
    opts.push({ label: 'header（拆分进请求头）', value: 'header' })
    opts.push({ label: 'cookie（拆分进 Cookie）', value: 'cookie' })
  }
  return opts
})

const headers = computed(() => props.modelValue.headers ?? [])

function setHeader(index: number, field: 'key' | 'value', val: string) {
  const next = headers.value.map((h, i) => (i === index ? { ...h, [field]: val } : h))
  updateField('headers', next)
}

function addHeader() {
  updateField('headers', [...headers.value, { key: '', value: '' }])
}

function removeHeader(index: number) {
  updateField('headers', headers.value.filter((_, i) => i !== index))
}
</script>

<template>
  <CsContainer header="xhttp (SplitHTTP) 传输流配置">
    <CsAlert v-if="extraActive" type="warning" class="alert-gap">
      已配置 <code>extra</code>：xray 只保留外层的 mode / path / host，其余参数全部以 extra 为准，下方表单里的同类字段不会生效。
    </CsAlert>

    <div class="form-grid-2">
      <CsFormItem label="传输模式 (Mode)">
        <template #info>
          <TipIcon
            content="服务端 auto 同时接受三种模式；选具体模式则只接受它（stream-up 额外接受 stream-one）。客户端 auto 的实际选择：REALITY 用 stream-one（配了 downloadSettings 则 stream-up），其余（含 TLS H2）用 packet-up。"
          />
        </template>
        <CsSelect
          :model-value="modelValue.mode"
          :options="modeOptions"
          style="width: 100%"
          @update:model-value="(v: any) => updateField('mode', v)"
        />
      </CsFormItem>

      <CsFormItem label="分流 Path 路径">
        <template #info>
          <TipIcon content="反代按此路径把流量分到本端口。xray 用前缀匹配，必须与 Caddy / Nginx 的匹配串一致；同一接入层下不要出现互为前缀的路径。" />
        </template>
        <CsInput
          :model-value="modelValue.path"
          placeholder="/xhttp-stream"
          class="mono"
          @update:model-value="(v: string) => updateField('path', v)"
        />
      </CsFormItem>

      <CsFormItem label="HTTP Host 头 (可选)">
        <template #info>
          <TipIcon content="客户端请求头里的 Host。CDN 前置时填 CDN 域名；留空则由反代透传。订阅与反代必须同值。" />
        </template>
        <CsInput
          :model-value="modelValue.host"
          placeholder="留空由反代透传"
          class="mono"
          @update:model-value="(v: string) => updateField('host', v)"
        />
      </CsFormItem>
    </div>

    <!-- packet-up：分包上行。服务端只消费 scMaxEachPostBytes / scMaxBufferedPosts。 -->
    <CsExpandableSection v-if="showPacketUp" header="分包上行 packet-up" class="section-gap">
      <div class="form-grid-2">
        <CsFormItem label="单 POST 上限 (scMaxEachPostBytes)" :error="fieldError('xhttp.scMaxEachPostBytes')">
          <template #info>
            <TipIcon content="客户端每个 POST 最多携带的字节数，服务端也按它拒绝超限请求。默认 1000000（1MB），应小于 CDN / 反代允许的最大请求体；可写区间如 500000-1000000 降低指纹。" />
          </template>
          <CsInput
            :model-value="modelValue.scMaxEachPostBytes"
            placeholder="默认 1000000，或 500000-1000000"
            class="mono"
            @update:model-value="(v: string) => updateField('scMaxEachPostBytes', v)"
          />
        </CsFormItem>

        <CsFormItem label="上发最小间隔 (scMinPostsIntervalMs)" :error="fieldError('xhttp.scMinPostsIntervalMs')">
          <template #info>
            <TipIcon content="仅客户端：同一个代理请求下两个 POST 的最小间隔。默认 30 毫秒，可写区间如 10-50。" />
          </template>
          <CsInput
            :model-value="modelValue.scMinPostsIntervalMs"
            placeholder="默认 30，或 10-50"
            class="mono"
            @update:model-value="(v: string) => updateField('scMinPostsIntervalMs', v)"
          />
        </CsFormItem>

        <CsFormItem label="服务端缓冲请求数 (scMaxBufferedPosts)" :error="fieldError('xhttp.scMaxBufferedPosts')">
          <template #info>
            <TipIcon content="仅节点生效：同一代理请求下最多缓存多少个乱序 POST，超限断连。默认 30。" />
          </template>
          <CsInputNumber
            :model-value="modelValue.scMaxBufferedPosts"
            :min="0"
            :max="65536"
            :step="16"
            placeholder="留空为内核默认"
            style="width: 100%"
            class="mono"
            @update:model-value="(v: number | null) => updateField('scMaxBufferedPosts', v == null ? undefined : v)"
          />
        </CsFormItem>

        <CsFormItem label="上行 HTTP 方法 (uplinkHTTPMethod)" :error="fieldError('xhttp.uplinkHTTPMethod')">
          <template #info>
            <TipIcon content="换成带请求体的方法可减少特征；GET 仅 packet-up 支持，其它模式写了会让 xray 拒绝整份配置。" />
          </template>
          <CsSelect
            :model-value="modelValue.uplinkHTTPMethod"
            :options="uplinkMethodOptions"
            style="width: 100%"
            @update:model-value="(v: any) => updateField('uplinkHTTPMethod', v)"
          />
        </CsFormItem>

        <CsFormItem label="序列号位置 (seqPlacement)">
          <CsSelect
            :model-value="modelValue.seqPlacement"
            :options="sessionPlacementOptions"
            style="width: 100%"
            @update:model-value="(v: any) => onChangeSeqPlacement(String(v ?? '') as XhttpConfig['seqPlacement'])"
          />
        </CsFormItem>

        <CsFormItem v-if="showSeqKey" label="序列号键名 (seqKey)">
          <CsInput
            :model-value="modelValue.seqKey"
            :placeholder="modelValue.seqPlacement === 'header' ? '默认 X-Seq' : '默认 x_seq'"
            class="mono"
            @update:model-value="(v: string) => updateField('seqKey', v)"
          />
        </CsFormItem>

        <CsFormItem label="上行数据位置 (uplinkDataPlacement)" :error="fieldError('xhttp.uplinkDataPlacement')">
          <template #info>
            <TipIcon content="把上行数据拆进请求头 / Cookie 可进一步伪装；header 与 cookie 仅 packet-up 支持，非 packet-up 模式写了会让 xray 拒绝整份配置。" />
          </template>
          <CsSelect
            :model-value="modelValue.uplinkDataPlacement"
            :options="uplinkDataPlacementOptions"
            style="width: 100%"
            @update:model-value="(v: any) => updateField('uplinkDataPlacement', v)"
          />
        </CsFormItem>

        <CsFormItem label="上行数据键名 (uplinkDataKey)">
          <CsInput
            :model-value="modelValue.uplinkDataKey"
            placeholder="留空按位置取默认（如 X-Data / x_data）"
            class="mono"
            @update:model-value="(v: string) => updateField('uplinkDataKey', v)"
          />
        </CsFormItem>

        <CsFormItem label="上行分片大小 (uplinkChunkSize)" :error="fieldError('xhttp.uplinkChunkSize')">
          <template #info>
            <TipIcon content="仅客户端：数据拆到 header / cookie 时每片的最大字节，最小值 64。官方建议 cookie 用 3072、header 用 4096 一带；可写区间。" />
          </template>
          <CsInput
            :model-value="modelValue.uplinkChunkSize"
            placeholder="如 3072 或 4096-8192"
            class="mono"
            @update:model-value="(v: string) => updateField('uplinkChunkSize', v)"
          />
        </CsFormItem>
      </div>
    </CsExpandableSection>

    <!-- stream-up / stream-one：流式上行。 -->
    <CsExpandableSection v-if="showStreamUp" header="流式上行 stream-up / stream-one" class="section-gap">
      <div class="form-grid-2">
        <CsFormItem label="关闭 gRPC 伪装头 (noGRPCHeader)">
          <template #info>
            <TipIcon content="stream-up / stream-one 的上行默认带 Content-Type: application/grpc 伪装成 gRPC（穿 CF 需要它）；打开本开关则去掉该头。" />
          </template>
          <div class="control-cell">
            <CsToggle
              :model-value="modelValue.noGRPCHeader"
              label="不发送 gRPC 内容类型头"
              @update:model-value="(v: boolean) => updateField('noGRPCHeader', v)"
            />
          </div>
        </CsFormItem>

        <CsFormItem label="上行保活间隔 (scStreamUpServerSecs)" :error="fieldError('xhttp.scStreamUpServerSecs')">
          <template #info>
            <TipIcon content="仅节点生效：上行流每隔这段时间发一次填充字节保活（CF 会掐断 100 秒无数据的下行）。默认 20-80 秒；填 -1 关闭。" />
          </template>
          <CsInput
            :model-value="modelValue.scStreamUpServerSecs"
            placeholder="默认 20-80；-1 关闭"
            class="mono"
            @update:model-value="(v: string) => updateField('scStreamUpServerSecs', v)"
          />
        </CsFormItem>
      </div>
    </CsExpandableSection>

    <CsExpandableSection header="会话标识（两端共享）" class="section-gap">
      <div class="form-grid-2">
        <CsFormItem label="会话 ID 位置 (sessionIDPlacement)">
          <template #info>
            <TipIcon content="会话 ID 放在请求的哪个部位；两端必须一致。默认 path（拼在路径后）；stream-one 不产生会话 ID。" />
          </template>
          <CsSelect
            :model-value="modelValue.sessionIDPlacement"
            :options="sessionPlacementOptions"
            style="width: 100%"
            @update:model-value="(v: any) => onChangeSessionPlacement(String(v ?? '') as XhttpConfig['sessionIDPlacement'])"
          />
        </CsFormItem>

        <CsFormItem v-if="showSessionKey" label="会话 ID 键名 (sessionIDKey)">
          <CsInput
            :model-value="modelValue.sessionIDKey"
            :placeholder="modelValue.sessionIDPlacement === 'header' ? '默认 X-Session' : '默认 x_session'"
            class="mono"
            @update:model-value="(v: string) => updateField('sessionIDKey', v)"
          />
        </CsFormItem>

        <CsFormItem label="会话 ID 字符表 (sessionIDTable)">
          <template #info>
            <TipIcon content="仅控制客户端生成随机会话 ID（留空走默认 UUID）。可填预置表名（ALPHABET / Alphabet / BASE36 / Base62 / HEX / alphabet / base36 / hex / number）或自定义 ASCII 字符。字符表 + 长度必须能生成 ≥ 2^31 个 ID。" />
          </template>
          <CsInput
            :model-value="modelValue.sessionIDTable"
            placeholder="留空默认（UUID）"
            class="mono"
            @update:model-value="(v: string) => updateField('sessionIDTable', v)"
          />
        </CsFormItem>

        <CsFormItem label="会话 ID 长度区间 (sessionIDLength)" :error="fieldError('xhttp.sessionIDLength')">
          <template #info>
            <TipIcon content="仅在填写了字符表后生效；必须写成字符串「8-16」或单个整数，且起点大于 0。" />
          </template>
          <CsInput
            :model-value="modelValue.sessionIDLength"
            :disabled="!hasSessionTable"
            :placeholder="hasSessionTable ? '必填，如 8-16' : '填写字符表后生效（默认走 UUID）'"
            class="mono"
            @update:model-value="(v: string) => updateField('sessionIDLength', v)"
          />
        </CsFormItem>
      </div>
    </CsExpandableSection>

    <CsExpandableSection header="填充与混淆（两端共享）" class="section-gap">
      <div class="form-grid-2">
        <CsFormItem
          label="填充长度区间 (xPaddingBytes)"
          :required="modelValue.paddingObfsMode"
          :error="fieldError('xhttp.xPaddingBytes')"
        >
          <template #info>
            <TipIcon content="字符串「a-b」或整数；留空时 Xray 内核默认填充 100-1000 字节（不允许设为 0）。" />
          </template>
          <CsInput
            :model-value="modelValue.xPaddingBytes"
            placeholder="默认 100-1000"
            class="mono"
            @update:model-value="(v: string) => updateField('xPaddingBytes', v)"
            @blur="touchField('xhttp.xPaddingBytes')"
          />
        </CsFormItem>

        <CsFormItem label="自定义填充规则 (xPaddingObfsMode)">
          <template #info>
            <TipIcon content="关闭时走 Xray 固定默认（Referer 中的 x_padding + repeat-x）；开启后展开全部规则项并整组显式写入下发，避免客户端缺省值不一致导致断联。" />
          </template>
          <div class="control-cell">
            <CsToggle
              :model-value="modelValue.paddingObfsMode"
              label="启用自定义填充规则"
              @update:model-value="onTogglePaddingObfs"
            />
          </div>
        </CsFormItem>

        <template v-if="modelValue.paddingObfsMode">
          <CsFormItem label="填充键名 (xPaddingKey)" required :error="fieldError('xhttp.paddingKey')">
            <CsInput
              :model-value="modelValue.paddingKey"
              placeholder="如 x_padding"
              class="mono"
              @update:model-value="(v: string) => updateField('paddingKey', v)"
              @blur="touchField('xhttp.paddingKey')"
            />
          </CsFormItem>

          <CsFormItem label="填充请求头 (xPaddingHeader)" required :error="fieldError('xhttp.paddingHeader')">
            <CsInput
              :model-value="modelValue.paddingHeader"
              placeholder="如 X-Padding"
              class="mono"
              @update:model-value="(v: string) => updateField('paddingHeader', v)"
              @blur="touchField('xhttp.paddingHeader')"
            />
          </CsFormItem>

          <CsFormItem label="填充位置 (xPaddingPlacement)" required :error="fieldError('xhttp.paddingPlacement')">
            <CsSelect
              :model-value="modelValue.paddingPlacement"
              :options="paddingPlacementOptions"
              style="width: 100%"
              @update:model-value="(v: any) => updateField('paddingPlacement', v)"
            />
          </CsFormItem>

          <CsFormItem label="填充生成方式 (xPaddingMethod)" required :error="fieldError('xhttp.paddingMethod')">
            <CsSelect
              :model-value="modelValue.paddingMethod"
              :options="paddingMethodOptions"
              style="width: 100%"
              @update:model-value="(v: any) => updateField('paddingMethod', v)"
            />
          </CsFormItem>
        </template>
      </div>
    </CsExpandableSection>

    <!-- 客户端请求头：服务端不消费，生成侧会剥离。 -->
    <CsExpandableSection header="客户端请求头（headers）" class="section-gap">
      <CsFormItem :error="fieldError('xhttp.headers')">
        <div v-if="headers.length" class="kv-rows">
          <div v-for="(h, i) in headers" :key="i" class="kv-row">
            <CsInput
              :model-value="h.key"
              placeholder="Header 名称"
              class="mono"
              :invalid="Boolean(fieldError('xhttp.headers'))"
              @update:model-value="(v: string) => setHeader(i, 'key', v)"
            />
            <CsInput
              :model-value="h.value"
              placeholder="值"
              class="mono"
              :invalid="false"
              @update:model-value="(v: string) => setHeader(i, 'value', v)"
            />
            <CsButton variant="icon" icon-name="remove" :aria-label="`删除请求头 ${h.key || i + 1}`" @click="removeHeader(i)" />
          </div>
        </div>
        <CsButton icon-name="add-plus" class="add-header" @click="addHeader">添加请求头</CsButton>
        <div class="hint">Host 必须填在上方的 Host 字段，写进这里会被 xray 拒绝。</div>
      </CsFormItem>
    </CsExpandableSection>

    <!-- 服务端缓冲：只影响节点上的监听器 -->
    <CsExpandableSection header="服务端缓冲（仅节点生效）" class="section-gap">
      <div class="form-grid-2">
        <CsFormItem label="关闭 SSE 响应头 (noSSEHeader)">
          <template #info>
            <TipIcon content="前置 CDN / 反代对 SSE 响应头敏感时可关闭。" />
          </template>
          <div class="control-cell">
            <CsToggle
              :model-value="modelValue.noSSEHeader"
              label="不发送 SSE 头"
              @update:model-value="(v: boolean) => updateField('noSSEHeader', v)"
            />
          </div>
        </CsFormItem>

        <CsFormItem label="最大请求头字节 (serverMaxHeaderBytes)" :error="fieldError('xhttp.serverMaxHeaderBytes')">
          <CsInputNumber
            :model-value="modelValue.serverMaxHeaderBytes"
            :min="0"
            :max="1048576"
            :step="1024"
            placeholder="留空为内核默认"
            style="width: 100%"
            class="mono"
            @update:model-value="(v: number | null) => updateField('serverMaxHeaderBytes', v == null ? undefined : v)"
          />
        </CsFormItem>
      </div>
    </CsExpandableSection>

    <!-- xmux：客户端复用策略，服务端不消费但订阅/互联必须同源 -->
    <CsExpandableSection header="多路复用 xmux（下发客户端）" class="section-gap">
      <div class="xmux-toggle">
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsToggle
            :model-value="modelValue.xmuxEnabled"
            label="显式写入复用参数"
            @update:model-value="(v: boolean) => updateField('xmuxEnabled', v)"
          />
          <TipIcon
            content="不启用时交给内核默认（maxConnections=3，hMaxRequestTimes=600-900，hMaxReusableSecs=1800-3000）；一旦显式写入，必须整组填全，否则未填项会变成 0（不限制）。区间是启动时随机取一个固定值，不是动态限流。"
          />
        </CsSpaceBetween>
      </div>
      <div v-if="modelValue.xmuxEnabled" class="form-grid-2">
        <CsFormItem label="并发连接 maxConnections" :error="fieldError('xhttp.xmuxMaxConnections')">
          <CsInput
            :model-value="modelValue.xmuxMaxConnections"
            placeholder="默认 3"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxMaxConnections', v)"
          />
        </CsFormItem>

        <CsFormItem label="并发流 maxConcurrency" :error="fieldError('xhttp.xmuxMaxConcurrency')">
          <template #info>
            <TipIcon content="与 maxConnections 只能填一个，两边同时 >0 会被 xray 拒绝。" />
          </template>
          <CsInput
            :model-value="modelValue.xmuxMaxConcurrency"
            placeholder="留空；与 maxConnections 互斥"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxMaxConcurrency', v)"
          />
        </CsFormItem>

        <CsFormItem label="单连接请求上限 hMaxRequestTimes" :error="fieldError('xhttp.xmuxMaxRequestTimes')">
          <CsInput
            :model-value="modelValue.xmuxMaxRequestTimes"
            placeholder="默认 600-900"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxMaxRequestTimes', v)"
          />
        </CsFormItem>

        <CsFormItem label="连接可复用秒数 hMaxReusableSecs" :error="fieldError('xhttp.xmuxMaxReusableSecs')">
          <CsInput
            :model-value="modelValue.xmuxMaxReusableSecs"
            placeholder="默认 1800-3000"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxMaxReusableSecs', v)"
          />
        </CsFormItem>

        <CsFormItem label="复用次数上限 cMaxReuseTimes" :error="fieldError('xhttp.xmuxCMaxReuseTimes')">
          <template #info>
            <TipIcon content="一条底层连接最多被复用几次；0 或留空表示不限制。" />
          </template>
          <CsInput
            :model-value="modelValue.xmuxCMaxReuseTimes"
            placeholder="默认 0（不限制），或区间"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxCMaxReuseTimes', v)"
          />
        </CsFormItem>

        <CsFormItem label="空闲保活间隔 hKeepAlivePeriod" :error="fieldError('xhttp.xmuxHKeepAlivePeriod')">
          <template #info>
            <TipIcon content="H2/H3 空闲时每隔多少秒发保活包；0 为内核默认（H2 45s / H3 10s），-1 关闭。该值不允许写区间。" />
          </template>
          <CsInput
            :model-value="modelValue.xmuxHKeepAlivePeriod"
            placeholder="默认 0；-1 关闭"
            class="mono"
            @update:model-value="(v: string) => updateField('xmuxHKeepAlivePeriod', v)"
          />
        </CsFormItem>
      </div>
    </CsExpandableSection>

    <!-- HTTP/3 QUIC 调优：仅在安全为 TLS 且 ALPN 单独设为 h3 时生效（仅节点服务端） -->
    <CsExpandableSection
      v-if="isH3 && quicParams"
      header="HTTP/3 QUIC 调优（高级，finalmask.quicParams，仅节点生效）"
      class="section-gap"
    >
      <QuicParamsSection
        :model-value="quicParams"
        mode="xhttp-h3"
        @update:model-value="(v: QuicParamsFields) => emit('update:quicParams', v)"
      />
    </CsExpandableSection>
  </CsContainer>
</template>

<style scoped lang="scss">
.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}

.section-gap {
  margin-top: 12px;
}

.alert-gap {
  margin-bottom: 12px;
}

.xmux-toggle {
  margin-bottom: 12px;
}

.kv-rows {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 8px;
}

.kv-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr) auto;
  gap: 8px;
  align-items: center;
}

.add-header {
  margin-bottom: 4px;
}

.hint {
  font-size: 12px;
  color: var(--color-text-status-inactive-fqjc97);
}

.errors-gap {
  margin-top: 12px;
}
</style>
