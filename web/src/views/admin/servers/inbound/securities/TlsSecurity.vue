<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import {
  CsContainer,
  CsExpandableSection,
  CsFormItem,
  CsInput,
  CsMultiselect,
  CsSelect,
  CsToggle,
} from '@acdc-awa/cloudscape-vue'
import { getCerts, type CertItem } from '@/api/admin'
import TipIcon from '@/components/base/TipIcon.vue'
import type { TlsConfig } from '../types'
import { useInboundValidation } from '../validation-context'

const props = defineProps<{
  modelValue: TlsConfig
  /** 固定 ALPN（Hysteria 2 必须是 h3）：非空时禁用输入并强制该值。 */
  alpnFixed?: string
  /** QUIC 传输（Hysteria 2）：只支持 TLS 1.3，版本范围与加密套件无意义。 */
  quic?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: TlsConfig): void
  (e: 'update:certId', value: number): void
}>()

const certs = ref<CertItem[]>([])
const { fieldError, touchField } = useInboundValidation()

const certOptions = computed(() =>
  certs.value.map((cert) => ({
    value: cert.id,
    label: `${cert.domain}（到期 ${cert.not_after}）${
      cert.ca_name ? `（CA：${cert.ca_name}）` : cert.self_signed ? '（自签，自动 Pin）' : '（外部导入）'
    }`,
  }))
)

const tlsVersionOptions = [
  { label: 'TLS 1.2', value: '1.2' },
  { label: 'TLS 1.3', value: '1.3' },
]

const alpnOptions = [
  { label: 'h3', value: 'h3', labelTag: 'HTTP/3 QUIC' },
  { label: 'h2', value: 'h2', labelTag: 'HTTP/2' },
  { label: 'h1.1', value: 'http/1.1', labelTag: 'HTTP/1.1' },
]

const alpnList = computed<string[]>(() => {
  const raw = props.alpnFixed || props.modelValue.alpn || ''
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
})

function onAlpnChange(values: (string | number)[]) {
  updateField('alpn', values.map((v) => String(v)).join(','))
}

const selectedCert = computed(() => certs.value.find((ct) => ct.id === props.modelValue.cert_id) || null)

const effectiveClientPin = computed<boolean>(() => {
  if (typeof props.modelValue.client_pin === 'boolean') {
    return props.modelValue.client_pin
  }
  if (selectedCert.value) {
    return Boolean(selectedCert.value.self_signed || selectedCert.value.ca_id)
  }
  return Boolean(props.modelValue.pinned_peer_cert_sha256?.trim())
})

const clientPinHint = computed(() => {
  if (!effectiveClientPin.value) {
    return '订阅默认走系统 CA 校验（接入点可独立覆写）。'
  }
  if (selectedCert.value?.pin_sha256) {
    return `订阅自动下发托管证书叶子指纹 ${selectedCert.value.pin_sha256.slice(0, 16)}...（换证自动同步）。`
  }
  if (props.modelValue.cert_id) {
    return '订阅将自动下发所选托管证书的叶子指纹。'
  }
  return '请在下方填写本地证书的 SHA-256 指纹（同时供机间直连防 MITM）。'
})

async function loadCerts() {
  try {
    const { data } = await getCerts()
    if (data.code === 0 && data.data) {
      certs.value = data.data.items || []
    }
  } catch {
    certs.value = []
  }
}

onMounted(() => {
  loadCerts()
})

function updateField<K extends keyof TlsConfig>(key: K, val: TlsConfig[K]) {
  emit('update:modelValue', {
    ...props.modelValue,
    [key]: val,
  })
}

function onCertChange(val: any) {
  const cid = Number(val || 0)
  const cert = cid ? certs.value.find((ct) => ct.id === cid) || null : null
  const nextPin = cert ? Boolean(cert.self_signed || cert.ca_id) : false
  emit('update:modelValue', {
    ...props.modelValue,
    cert_id: cid,
    client_pin: nextPin,
    pinned_peer_cert_sha256: cid ? '' : props.modelValue.pinned_peer_cert_sha256,
  })
  emit('update:certId', cid)
}

function onClientPinToggle(val: boolean) {
  emit('update:modelValue', {
    ...props.modelValue,
    client_pin: val,
    pinned_peer_cert_sha256: val ? props.modelValue.pinned_peer_cert_sha256 : '',
  })
}
</script>

<template>
  <div class="tls-box">
    <!-- 微卡片 1: 托管证书与 SNI 核心 -->
    <CsContainer header="服务端 TLS 证书与 SNI 绑定 (必填核心)">
      <div class="form-grid-2">
        <CsFormItem label="面板托管证书" :error="fieldError('tls.cert_id')">
          <template v-if="selectedCert?.self_signed" #info>
            <TipIcon content="自签证书：引用本入站的中转出站将自动绑定指纹校验 (SHA-256)，防止中间人攻击。" />
          </template>
          <CsSelect
            :model-value="modelValue.cert_id || undefined"
            :options="certOptions"
            style="width: 100%"
            clearable
            placeholder="不绑定（使用本地证书）"
            @change="onCertChange"
          />
        </CsFormItem>

        <CsFormItem label="分享/客户端 SNI (serverName)">
          <template #info>
            <TipIcon content="服务端不读取该字段；作为订阅与机间连接的默认 SNI 使用。" />
          </template>
          <CsInput
            :model-value="modelValue.server_name"
            placeholder="如 example.com"
            class="mono"
            @update:model-value="(v: string) => updateField('server_name', v)"
          />
        </CsFormItem>

        <CsFormItem
          label="ALPN（按添加顺序优先协商）"
          :error="fieldError('tls.alpn')"
          :constraint-text="props.alpnFixed ? `Hysteria 2 走 QUIC，服务端 ALPN 必须为 ${props.alpnFixed}；填其它值会导致握手 no application protocol。` : '留空由内核使用默认 ALPN（通常为 h2, http/1.1）。'"
        >
          <CsMultiselect
            :model-value="alpnList"
            :options="alpnOptions"
            :disabled="!!props.alpnFixed"
            inline-tokens
            inline-token-dismissible
            placeholder="选择 ALPN 协议（留空使用默认）"
            aria-label="ALPN"
            @update:model-value="onAlpnChange"
          />
        </CsFormItem>

        <CsFormItem label="证书文件路径 (Cert File)" :error="fieldError('tls.cert_file')">
          <CsInput
            :model-value="modelValue.cert_file"
            placeholder="/etc/xray/cert.pem"
            class="mono"
            @update:model-value="(v: string) => updateField('cert_file', v)"
            @blur="touchField('tls.cert_file')"
          />
        </CsFormItem>

        <CsFormItem
          label="私钥文件路径 (Key File)"
          :error="fieldError('tls.key_file')"
          :constraint-text="'未绑定面板托管证书时，必须填写成对的证书/私钥路径，且文件需真实存在于节点上。'"
        >
          <CsInput
            :model-value="modelValue.key_file"
            placeholder="/etc/xray/key.pem"
            class="mono"
            @update:model-value="(v: string) => updateField('key_file', v)"
            @blur="touchField('tls.key_file')"
          />
        </CsFormItem>

        <CsFormItem
          label="客户端默认下发 Pin SHA-256"
          :constraint-text="clientPinHint"
        >
          <template #info>
            <TipIcon content="控制客户端订阅「继承入站」时是否默认下发证书指纹；与接入点的覆写不冲突。本地路径证书开启并填写哈希后，机间直连也会一并复用防 MITM。" />
          </template>
          <div class="control-cell">
            <CsToggle :model-value="effectiveClientPin" @update:model-value="onClientPinToggle">
              {{ effectiveClientPin ? '开启下发' : '关闭' }}
            </CsToggle>
          </div>
        </CsFormItem>

        <CsFormItem
          v-if="!modelValue.cert_id && effectiveClientPin"
          label="本地证书指纹 (SHA-256 Pin)"
          constraint-text="十六进制完整证书 DER SHA-256，留空则不生效。"
        >
          <CsInput
            :model-value="modelValue.pinned_peer_cert_sha256"
            placeholder="如 9f86d081884c7d659a2feaa0c55ad015..."
            class="mono"
            @update:model-value="(v: string) => updateField('pinned_peer_cert_sha256', v)"
          />
        </CsFormItem>
      </div>
    </CsContainer>

    <!-- 折叠区必须自带容器：ExpandableSection 的 default 变体没有左右内边距，
         直接放在面板上会让内容贴到页签边缘（与上方卡片对不齐）。 -->
    <CsContainer class="section-gap" :disable-content-paddings="true">
      <CsExpandableSection
        :header="props.quic ? '服务端 TLS 策略（QUIC 仅 TLS 1.3）' : '服务端 TLS 策略（选填调优）'"
        variant="container"
      >
        <div class="form-grid-2">
          <template v-if="!props.quic">
            <CsFormItem label="TLS 协议版本范围">
              <div class="version-row">
                <CsSelect
                  :model-value="modelValue.min_version"
                  :options="tlsVersionOptions"
                  placeholder="最低版本"
                  clearable
                  style="width: 50%"
                  @update:model-value="(v: any) => updateField('min_version', String(v))"
                />
                <CsSelect
                  :model-value="modelValue.max_version"
                  :options="tlsVersionOptions"
                  placeholder="最高版本"
                  clearable
                  style="width: 50%"
                  @update:model-value="(v: any) => updateField('max_version', String(v))"
                />
              </div>
            </CsFormItem>

            <CsFormItem label="加密套件 (Cipher Suites)">
              <CsInput
                :model-value="modelValue.cipher_suites"
                placeholder="留空使用默认套件，逗号分隔"
                class="mono"
                @update:model-value="(v: string) => updateField('cipher_suites', v)"
              />
            </CsFormItem>
          </template>

          <CsFormItem label="拒绝未知 SNI 握手" :class="{ 'span-two': props.quic }">
            <div class="control-cell">
              <CsToggle
                :model-value="modelValue.reject_unknown_sni"
                label="rejectUnknownSni"
                @update:model-value="(v: boolean) => updateField('reject_unknown_sni', v)"
              />
            </div>
          </CsFormItem>
        </div>
      </CsExpandableSection>
    </CsContainer>
  </div>
</template>

<style scoped lang="scss">
.tls-box {
  display: flex;
  flex-direction: column;
}

.section-gap {
  margin-top: 12px;
}

.span-two {
  grid-column: 1 / -1;
}

.version-row {
  display: flex;
  gap: 8px;
  width: 100%;
}

.mono {
  font-family: var(--x-font-mono);
  font-variant-numeric: tabular-nums;
}
</style>
