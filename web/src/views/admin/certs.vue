<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsBadge,
  CsButton,
  CsButtonDropdown,
  CsCardFact,
  CsCardFacts,
  CsConfirmDialog,
  CsContainer,
  CsDrawer,
  CsEmpty,
  CsForm,
  CsFormItem,
  CsHeader,
  CsIconButton,
  CsInput,
  CsInputNumber,
  CsModal,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsTable,
  CsTabs,
  CsToolbar,
  CsTooltip,
  toast,
  type ButtonDropdownItem,
  type TableColumn,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import HighlightText from '@/components/base/HighlightText.vue'
import {
  getCerts,
  createCert,
  generateSelfSignedCert,
  updateCert,
  deleteCert,
  getCACerts,
  createCACert,
  generateCACert,
  updateCACert,
  issueCertFromCA,
  deleteCACert,
  type CertItem,
  type CACertItem,
} from '@/api/admin'
import { errMsg } from '@/api/http'

const activeTab = ref('server')
const isMobile = useMediaQuery(MQ.tablet)

const certCreateItems: ButtonDropdownItem[] = [
  { id: 'issue', text: '基于 CA 签发', iconName: 'security' },
  { id: 'self-signed', text: '生成自签', iconName: 'lock-private' },
  { id: 'upload', text: '上传外部证书', iconName: 'upload' },
]
function onCertCreateAction(id: string | number) {
  if (id === 'issue') openIssue()
  else if (id === 'self-signed') openSelfSigned()
  else if (id === 'upload') openUploadCert()
}

const caCreateItems: ButtonDropdownItem[] = [
  { id: 'generate', text: '生成新根 CA', iconName: 'add-plus' },
  { id: 'import', text: '导入外部 CA', iconName: 'file-open' },
]
function onCACreateAction(id: string | number) {
  if (id === 'generate') openGenerateCA()
  else if (id === 'import') openImportCA()
}
const certTabs = [
  { id: 'server', label: 'TLS 服务端证书' },
  { id: 'ca', label: 'CA 根证书体系' },
]

// ===== 密钥算法选项与展示标签 =====
const keyTypeOptions = [
  { label: 'ECDSA P-384（推荐，高强度椭圆曲线）', value: 'ecdsa_p384' },
  { label: 'RSA 2048（传统高兼容）', value: 'rsa_2048' },
  { label: 'RSA 4096（高强度 RSA）', value: 'rsa_4096' },
]

function formatKeyType(kt?: string): string {
  if (!kt) return '—'
  const map: Record<string, string> = {
    ecdsa_p384: 'ECDSA P-384',
    ecdsa_p256: 'ECDSA P-256',
    ecdsa_p521: 'ECDSA P-521',
    rsa_2048: 'RSA 2048',
    rsa_4096: 'RSA 4096',
    ed25519: 'Ed25519',
  }
  return map[kt.toLowerCase()] || kt.toUpperCase()
}

// ================= TLS 服务端证书 =================
const certList = ref<CertItem[]>([])
const certLoading = ref(false)
const certKeyword = ref('')

const filteredCerts = computed(() => {
  const kw = certKeyword.value.trim().toLowerCase()
  if (!kw) return certList.value
  return certList.value.filter((c) => {
    const fields = [
      c.domain,
      c.common_name || '',
      ...(c.san_dns || []),
      ...(c.san_ip || []),
      c.remark || '',
      c.ca_name || '',
      c.issuer_cn || '',
    ]
    return fields.some((f) => f.toLowerCase().includes(kw))
  })
})

const certColumns: TableColumn[] = [
  { id: 'domain', header: '域名 / CN' },
  { id: 'source', header: '来源' },
  { id: 'key_type', header: '密钥算法' },
  { id: 'expire', header: '有效期' },
  { id: 'refs', header: '引用入站' },
  { id: 'remark', header: '备注' },
  { id: 'actions', header: '操作', width: '1%' },
]

async function loadCerts() {
  certLoading.value = true
  try {
    const { data } = await getCerts()
    if (data.code === 0) {
      certList.value = data.data.items
      if (selectedCertId.value !== null) {
        const refreshed = certList.value.find((c) => c.id === selectedCertId.value)
        if (!refreshed) {
          certDrawerOpen.value = false
          selectedCertId.value = null
        } else {
          certRemarkDraft.value = refreshed.remark || ''
        }
      }
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载证书失败'))
  } finally {
    certLoading.value = false
  }
}

// ================= CA 根证书 =================
const caList = ref<CACertItem[]>([])
const caLoading = ref(false)
const caKeyword = ref('')

const filteredCAs = computed(() => {
  const kw = caKeyword.value.trim().toLowerCase()
  if (!kw) return caList.value
  return caList.value.filter((ca) => {
    const fields = [ca.name, ca.common_name, ca.organization, ca.remark]
    return fields.some((f) => (f || '').toLowerCase().includes(kw))
  })
})

const caColumns: TableColumn[] = [
  { id: 'name', header: 'CA 名称 / CN' },
  { id: 'mode', header: '类型' },
  { id: 'key_type', header: '密钥算法' },
  { id: 'expire', header: '有效期' },
  { id: 'issued', header: '已签发' },
  { id: 'remark', header: '备注' },
  { id: 'actions', header: '操作', width: '1%' },
]

async function loadCAs() {
  caLoading.value = true
  try {
    const { data } = await getCACerts()
    if (data.code === 0) {
      caList.value = data.data.items
      if (selectedCAId.value !== null) {
        const refreshed = caList.value.find((ca) => ca.id === selectedCAId.value)
        if (!refreshed) {
          caDrawerOpen.value = false
          selectedCAId.value = null
        } else {
          caRemarkDraft.value = refreshed.remark || ''
        }
      }
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '加载 CA 证书失败'))
  } finally {
    caLoading.value = false
  }
}

function loadAll() {
  loadCerts()
  loadCAs()
}
onMounted(loadAll)

const issueCaOptions = computed(() =>
  caList.value
    .filter((ca) => ca.has_key)
    .map((ca) => ({
      label: `${ca.name}（${ca.common_name || ca.name}，${formatKeyType(ca.key_type)}）`,
      value: ca.id,
    })),
)

// ================= 右侧抽屉：服务端证书详情 =================
const certDrawerOpen = ref(false)
const selectedCertId = ref<number | null>(null)
const selectedCert = computed(() => certList.value.find((c) => c.id === selectedCertId.value) ?? null)

const certRemarkEditing = ref(false)
const certRemarkDraft = ref('')
const certRemarkSaving = ref(false)

function openCertDrawer(row: CertItem) {
  selectedCertId.value = row.id
  certRemarkEditing.value = false
  certRemarkDraft.value = row.remark || ''
  certDrawerOpen.value = true
}

function startEditCertRemark() {
  if (!selectedCert.value) return
  certRemarkDraft.value = selectedCert.value.remark || ''
  certRemarkEditing.value = true
}

function cancelEditCertRemark() {
  certRemarkEditing.value = false
  certRemarkDraft.value = selectedCert.value?.remark || ''
}

async function saveCertRemark() {
  const row = selectedCert.value
  if (!row) return
  certRemarkSaving.value = true
  try {
    const { data } = await updateCert(row.id, { remark: certRemarkDraft.value.trim() })
    if (data.code === 0) {
      toast.success('证书备注已保存')
      certRemarkEditing.value = false
      await loadCerts()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存备注失败'))
  } finally {
    certRemarkSaving.value = false
  }
}

function allSanCount(row: CertItem): number {
  return (row.san_dns?.length || 0) + (row.san_ip?.length || 0)
}

function issuerSummary(cn?: string, org?: string): string {
  if (cn && org && cn !== org) return `${cn}（${org}）`
  return cn || org || '—'
}

// ================= 右侧抽屉：CA 根证书详情 =================
const caDrawerOpen = ref(false)
const selectedCAId = ref<number | null>(null)
const selectedCA = computed(() => caList.value.find((ca) => ca.id === selectedCAId.value) ?? null)

const caRemarkEditing = ref(false)
const caRemarkDraft = ref('')
const caRemarkSaving = ref(false)

function openCADrawer(ca: CACertItem) {
  selectedCAId.value = ca.id
  caRemarkEditing.value = false
  caRemarkDraft.value = ca.remark || ''
  caDrawerOpen.value = true
}

function startEditCARemark() {
  if (!selectedCA.value) return
  caRemarkDraft.value = selectedCA.value.remark || ''
  caRemarkEditing.value = true
}

function cancelEditCARemark() {
  caRemarkEditing.value = false
  caRemarkDraft.value = selectedCA.value?.remark || ''
}

async function saveCARemark() {
  const ca = selectedCA.value
  if (!ca) return
  caRemarkSaving.value = true
  try {
    const { data } = await updateCACert(ca.id, { remark: caRemarkDraft.value.trim() })
    if (data.code === 0) {
      toast.success('CA 备注已保存')
      caRemarkEditing.value = false
      await loadCAs()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存备注失败'))
  } finally {
    caRemarkSaving.value = false
  }
}

// ================= 复制与下载工具 =================
async function copyText(text: string, title = '内容') {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${title}已复制到剪贴板`)
  } catch {
    toast.info('复制失败，请手动选择复制')
  }
}

function downloadPem(content: string, baseName: string) {
  const safeName = baseName.replace(/[^A-Za-z0-9._-]+/g, '_').replace(/^_+/, '') || 'cert'
  const blob = new Blob([content], { type: 'application/x-pem-file;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `${safeName}.pem`
  a.click()
  URL.revokeObjectURL(url)
}

// ================= 确认弹窗 =================
const confirmState = reactive({
  visible: false,
  header: '',
  warning: '',
  message: '',
  confirmText: '确认',
  action: null as null | (() => void | Promise<void>),
})

function askConfirm(opts: {
  header: string
  warning: string
  message?: string
  confirmText?: string
  action: () => void | Promise<void>
}) {
  confirmState.header = opts.header
  confirmState.warning = opts.warning
  confirmState.message = opts.message ?? ''
  confirmState.confirmText = opts.confirmText ?? '确认'
  confirmState.action = opts.action
  confirmState.visible = true
}

async function runConfirmed() {
  const action = confirmState.action
  confirmState.visible = false
  confirmState.action = null
  if (action) await action()
}

// ---- 生成自签证书 ----
const ssOpen = ref(false)
const ssSaving = ref(false)
const ssForm = reactive({
  domain: '',
  san_dns: '',
  san_ip: '',
  organization: '',
  country: '',
  key_type: 'ecdsa_p384',
  valid_days: 3650,
  remark: '',
})

function splitSan(value: string): string[] {
  return value
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean)
}

function openSelfSigned() {
  ssForm.domain = ''
  ssForm.san_dns = ''
  ssForm.san_ip = ''
  ssForm.organization = 'xray-panel relay'
  ssForm.country = ''
  ssForm.key_type = 'ecdsa_p384'
  ssForm.valid_days = 3650
  ssForm.remark = ''
  ssOpen.value = true
}

async function saveSelfSigned() {
  if (!ssForm.domain.trim()) {
    toast.warning('请填写主域名或通用名称')
    return
  }
  ssSaving.value = true
  try {
    const { data } = await generateSelfSignedCert({
      domain: ssForm.domain.trim(),
      san_dns: splitSan(ssForm.san_dns),
      san_ip: splitSan(ssForm.san_ip),
      organization: ssForm.organization.trim(),
      country: ssForm.country.trim(),
      key_type: ssForm.key_type,
      valid_days: Number(ssForm.valid_days) || 3650,
      remark: ssForm.remark.trim(),
    })
    if (data.code === 0) {
      toast.success('自签证书已生成并推送引用服务器')
      ssOpen.value = false
      await loadCerts()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '生成失败'))
  } finally {
    ssSaving.value = false
  }
}

// ---- 基于 CA 签发证书 ----
const issueOpen = ref(false)
const issueSaving = ref(false)
const issueForm = reactive({
  ca_id: 0,
  domain: '',
  san_dns: '',
  san_ip: '',
  organization: '',
  country: '',
  key_type: 'ecdsa_p384',
  valid_days: 365,
  remark: '',
})

function openIssue(preselectedCaId = 0) {
  const available = issueCaOptions.value
  if (available.length === 0) {
    toast.warning('当前暂无可用于签发的 CA（需持有私钥），请先生成或导入完整 CA')
    return
  }
  const preset = available.find((ca) => ca.value === preselectedCaId)
  issueForm.ca_id = preset ? preselectedCaId : available[0].value
  issueForm.domain = ''
  issueForm.san_dns = ''
  issueForm.san_ip = ''
  issueForm.organization = ''
  issueForm.country = ''
  issueForm.key_type = 'ecdsa_p384'
  issueForm.valid_days = 365
  issueForm.remark = ''
  issueOpen.value = true
}

async function saveIssue() {
  if (!issueForm.ca_id) {
    toast.warning('请选择签发 CA 根证书')
    return
  }
  if (!issueForm.domain.trim()) {
    toast.warning('请填写主域名或通用名称')
    return
  }
  issueSaving.value = true
  try {
    const { data } = await issueCertFromCA(issueForm.ca_id, {
      domain: issueForm.domain.trim(),
      san_dns: splitSan(issueForm.san_dns),
      san_ip: splitSan(issueForm.san_ip),
      organization: issueForm.organization.trim(),
      country: issueForm.country.trim(),
      key_type: issueForm.key_type,
      valid_days: Number(issueForm.valid_days) || 365,
      remark: issueForm.remark.trim(),
    })
    if (data.code === 0) {
      toast.success('证书已由 CA 签发并组装完整证书链')
      issueOpen.value = false
      activeTab.value = 'server'
      loadAll()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '签发失败'))
  } finally {
    issueSaving.value = false
  }
}

// ---- 生成根 CA ----
const genCAOpen = ref(false)
const genCASaving = ref(false)
const genCAForm = reactive({
  name: '',
  common_name: '',
  organization: '',
  country: '',
  key_type: 'ecdsa_p384',
  valid_days: 3650,
  remark: '',
})

function openGenerateCA() {
  genCAForm.name = ''
  genCAForm.common_name = ''
  genCAForm.organization = 'Internal Security CA'
  genCAForm.country = 'CN'
  genCAForm.key_type = 'ecdsa_p384'
  genCAForm.valid_days = 3650
  genCAForm.remark = ''
  genCAOpen.value = true
}

async function saveGenerateCA() {
  if (!genCAForm.name.trim()) {
    toast.warning('请填写 CA 标识名称')
    return
  }
  genCASaving.value = true
  try {
    const { data } = await generateCACert({
      name: genCAForm.name.trim(),
      common_name: genCAForm.common_name.trim() || genCAForm.name.trim(),
      organization: genCAForm.organization.trim(),
      country: genCAForm.country.trim(),
      key_type: genCAForm.key_type,
      valid_days: Number(genCAForm.valid_days) || 3650,
      remark: genCAForm.remark.trim(),
    })
    if (data.code === 0) {
      toast.success('CA 根证书已生成')
      genCAOpen.value = false
      await loadCAs()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '生成 CA 失败'))
  } finally {
    genCASaving.value = false
  }
}

// ---- 导入外部 CA（自动从证书提取 CN） ----
const importCAOpen = ref(false)
const importCASaving = ref(false)
const importCAForm = reactive({
  ca_cert_pem: '',
  ca_key_pem: '',
  remark: '',
})

function openImportCA() {
  importCAForm.ca_cert_pem = ''
  importCAForm.ca_key_pem = ''
  importCAForm.remark = ''
  importCAOpen.value = true
}

async function saveImportCA() {
  if (!importCAForm.ca_cert_pem.trim()) {
    toast.warning('请填写 CA 根证书 PEM')
    return
  }
  importCASaving.value = true
  try {
    const { data } = await createCACert({
      ca_cert_pem: importCAForm.ca_cert_pem.trim(),
      ca_key_pem: importCAForm.ca_key_pem.trim(),
      remark: importCAForm.remark.trim(),
    })
    if (data.code === 0) {
      toast.success(
        importCAForm.ca_key_pem.trim() ? '完整 CA 已导入（支持签发与验签）' : '纯公钥 CA 已导入（仅供服务器验签）',
      )
      importCAOpen.value = false
      await loadCAs()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '导入 CA 失败'))
  } finally {
    importCASaving.value = false
  }
}

// ---- 上传外部证书（自动从叶子证书提取 CN/SAN） ----
const uploadOpen = ref(false)
const uploadSaving = ref(false)
const uploadForm = reactive({ cert_pem: '', key_pem: '', remark: '' })

function openUploadCert() {
  uploadForm.cert_pem = ''
  uploadForm.key_pem = ''
  uploadForm.remark = ''
  uploadOpen.value = true
}

async function saveUploadCert() {
  if (!uploadForm.cert_pem.trim() || !uploadForm.key_pem.trim()) {
    toast.warning('请填写 PEM 证书链与私钥内容')
    return
  }
  uploadSaving.value = true
  try {
    const { data } = await createCert({
      cert_pem: uploadForm.cert_pem.trim(),
      key_pem: uploadForm.key_pem.trim(),
      remark: uploadForm.remark.trim(),
    })
    if (data.code === 0) {
      toast.success('证书已上传并自动解析 CN/SAN')
      uploadOpen.value = false
      await loadCerts()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '上传失败'))
  } finally {
    uploadSaving.value = false
  }
}

// ---- 删除证书 / CA ----
function removeCert(row: CertItem) {
  askConfirm({
    header: '删除证书',
    warning: '此操作不可恢复。',
    message: `确认删除证书「${row.domain}」？若正被入站引用，需先解绑。`,
    confirmText: '删除',
    action: async () => {
      try {
        const { data } = await deleteCert(row.id)
        if (data.code === 0) {
          toast.success('证书已删除')
          certDrawerOpen.value = false
          selectedCertId.value = null
          await loadCerts()
        } else {
          toast.error(data.message)
        }
      } catch (e) {
        toast.error(errMsg(e, '删除失败'))
      }
    },
  })
}

function removeCA(row: CACertItem) {
  askConfirm({
    header: '删除 CA 根证书',
    warning: '若已签发证书，需先将关联证书解绑并删除。',
    message: `确认删除 CA 根证书「${row.name}」？`,
    confirmText: '删除',
    action: async () => {
      try {
        const { data } = await deleteCACert(row.id)
        if (data.code === 0) {
          toast.success('CA 已删除')
          caDrawerOpen.value = false
          selectedCAId.value = null
          await loadCAs()
        } else {
          toast.error(data.message)
        }
      } catch (e) {
        toast.error(errMsg(e, '删除失败'))
      }
    },
  })
}

function daysLeft(notAfter: string): number {
  if (!notAfter) return 0
  const t = new Date(notAfter.replace(' ', 'T'))
  return Math.ceil((t.getTime() - Date.now()) / 86400000)
}

type ExpireColor = 'red' | 'severity-medium' | 'green' | 'grey'

function expireBadge(notAfter: string): { color: ExpireColor; text: string } {
  if (!notAfter) return { color: 'grey', text: '—' }
  const d = daysLeft(notAfter)
  if (d < 0) return { color: 'red', text: `已过期 ${-d} 天` }
  if (d <= 30) return { color: 'severity-medium', text: `剩 ${d} 天` }
  return { color: 'green', text: `剩 ${d} 天` }
}
</script>

<template>
  <CsPage>
    <CsTabs v-model="activeTab" :tabs="certTabs" aria-label="证书管理">
      <!-- ================= Tab 1: TLS 服务端证书 ================= -->
      <div v-if="activeTab === 'server'" class="cert-tab-body">
        <CsToolbar>
          <CsInput
            v-model="certKeyword"
            type="search"
            placeholder="搜索域名 / SAN / 备注 / 颁发者"
            clearable
            prefix-icon="search"
            class="cert-search"
          />
          <CsButton
            v-if="isMobile"
            class="cert-refresh-inline"
            variant="icon"
            icon-name="refresh"
            aria-label="刷新"
            @click="loadCerts"
          />
          <CsButtonDropdown
            v-if="isMobile"
            class="cert-add-inline"
            icon-only
            variant="primary"
            icon-name="add-plus"
            aria-label="新增证书"
            align="right"
            :items="certCreateItems"
            @select="onCertCreateAction"
          />
          <template #actions>
            <template v-if="!isMobile">
              <CsButton icon-name="refresh" @click="loadCerts">刷新</CsButton>
              <CsButtonDropdown
                variant="primary"
                text="新增证书"
                align="right"
                :items="certCreateItems"
                @select="onCertCreateAction"
              />
            </template>
          </template>
        </CsToolbar>

        <CsContainer>
          <template #header>
            <div class="cert-list-head">
              <span class="cert-list-title"><CsHeader variant="h2">TLS 服务端证书</CsHeader></span>
              <TipIcon
                content="服务端证书由主控推送到引用服务器落盘（/etc/xray/certs/），xray 每小时热重载；支持通配符证书、CA 签发完整链、多算法自签与外部导入。"
              />
              <span class="cert-list-count">共 {{ filteredCerts.length }} 份</span>
            </div>
          </template>
          <div v-if="certLoading" class="cert-loading">
            <CsSpinner size="large" />
          </div>

          <CsEmpty
            v-else-if="filteredCerts.length === 0"
            icon-name="key"
            :description="certKeyword ? '没有匹配的证书' : '暂无 TLS 证书，可「基于 CA 签发」、「生成自签」或「上传外部证书」'"
          />

          <CsTable
            v-else
            :items="filteredCerts"
            :columns="certColumns"
            track-by="id"
            compact
            :wrap-lines="false"
            aria-label="TLS 服务端证书列表"
          >
            <template #cell-domain="{ item }">
              <div class="cert-primary-cell">
                <button type="button" class="cert-link-btn" @click="openCertDrawer(item)">
                  <HighlightText :text="item.domain" :keyword="certKeyword" />
                </button>
                <CsBadge v-if="allSanCount(item) > 1" color="grey">
                  +{{ allSanCount(item) - 1 }} SAN
                </CsBadge>
              </div>
            </template>

            <template #cell-source="{ item }">
              <CsBadge v-if="item.ca_id" color="blue">
                CA：<HighlightText :text="item.ca_name || '托管 CA'" :keyword="certKeyword" />
              </CsBadge>
              <CsBadge v-else-if="item.self_signed" color="green">自签</CsBadge>
              <CsBadge v-else color="grey">外部导入</CsBadge>
            </template>

            <template #cell-key_type="{ item }">
              <span class="cert-mono-sm">{{ formatKeyType(item.key_type) }}</span>
            </template>

            <template #cell-expire="{ item }">
              <div class="cert-expire-cell">
                <CsBadge :color="expireBadge(item.not_after).color">
                  {{ expireBadge(item.not_after).text }}
                </CsBadge>
                <span class="cert-muted-mono">{{ item.not_after || '—' }}</span>
              </div>
            </template>

            <template #cell-refs="{ item }">
              <CsBadge v-if="item.refs && item.refs.length > 0" color="grey">
                {{ item.refs.length }} 个入站
              </CsBadge>
              <span v-else class="cert-muted">无</span>
            </template>

            <template #cell-remark="{ item }">
              <span class="cert-remark-cell" :title="item.remark || ''">
                <HighlightText v-if="item.remark" :text="item.remark" :keyword="certKeyword" />
                <template v-else>—</template>
              </span>
            </template>

            <template #cell-actions="{ item }">
              <div class="cert-row-actions">
                <CsButton icon-name="view-vertical" :wrap-text="false" @click="openCertDrawer(item)">详情</CsButton>
                <CsTooltip v-if="item.cert_pem" content="下载公钥（.pem）" placement="top">
                  <CsIconButton
                    icon-name="download"
                    label="下载公钥"
                    class="cert-icon-btn"
                    @click="downloadPem(item.cert_pem || '', item.domain)"
                  />
                </CsTooltip>
              </div>
            </template>
          </CsTable>
        </CsContainer>
      </div>

      <!-- ================= Tab 2: CA 根证书体系 ================= -->
      <div v-else-if="activeTab === 'ca'" class="cert-tab-body">
        <CsToolbar>
          <CsInput
            v-model="caKeyword"
            type="search"
            placeholder="搜索 CA 名称 / CN / 组织 / 备注"
            clearable
            prefix-icon="search"
            class="cert-search"
          />
          <CsButton
            v-if="isMobile"
            class="cert-refresh-inline"
            variant="icon"
            icon-name="refresh"
            aria-label="刷新"
            @click="loadCAs"
          />
          <CsButtonDropdown
            v-if="isMobile"
            class="cert-add-inline"
            icon-only
            variant="primary"
            icon-name="add-plus"
            aria-label="新增 CA"
            align="right"
            :items="caCreateItems"
            @select="onCACreateAction"
          />
          <template #actions>
            <template v-if="!isMobile">
              <CsButton icon-name="refresh" @click="loadCAs">刷新</CsButton>
              <CsButtonDropdown
                variant="primary"
                text="新增 CA"
                align="right"
                :items="caCreateItems"
                @select="onCACreateAction"
              />
            </template>
          </template>
        </CsToolbar>

        <CsContainer>
          <template #header>
            <div class="cert-list-head">
              <span class="cert-list-title"><CsHeader variant="h2">托管 CA 根证书</CsHeader></span>
              <TipIcon
                content="完整 CA（含私钥）可签发服务端 TLS 证书；纯公钥 CA 仅用于服务器出站 TLS 验签。"
              />
              <span class="cert-list-count">共 {{ filteredCAs.length }} 份</span>
            </div>
          </template>
          <div v-if="caLoading" class="cert-loading">
            <CsSpinner size="large" />
          </div>

          <CsEmpty
            v-else-if="filteredCAs.length === 0"
            icon-name="security"
            :description="caKeyword ? '没有匹配的 CA 证书' : '暂无 CA 证书，可点击上方「生成新根 CA」或「导入外部 CA」'"
          />

          <CsTable
            v-else
            :items="filteredCAs"
            :columns="caColumns"
            track-by="id"
            compact
            :wrap-lines="false"
            aria-label="托管 CA 根证书列表"
          >
            <template #cell-name="{ item }">
              <div class="cert-primary-cell">
                <button type="button" class="cert-link-btn" @click="openCADrawer(item)">
                  <HighlightText :text="item.name" :keyword="caKeyword" />
                </button>
                <span v-if="item.common_name && item.common_name !== item.name" class="cert-muted">
                  (<HighlightText :text="item.common_name" :keyword="caKeyword" />)
                </span>
              </div>
            </template>

            <template #cell-mode="{ item }">
              <CsBadge :color="item.has_key ? 'green' : 'severity-medium'">
                {{ item.has_key ? '完整（可签发）' : '纯公钥（仅验签）' }}
              </CsBadge>
            </template>

            <template #cell-key_type="{ item }">
              <span class="cert-mono-sm">{{ formatKeyType(item.key_type) }}</span>
            </template>

            <template #cell-expire="{ item }">
              <div class="cert-expire-cell">
                <CsBadge :color="expireBadge(item.not_after).color">
                  {{ expireBadge(item.not_after).text }}
                </CsBadge>
                <span class="cert-muted-mono">{{ item.not_after || '—' }}</span>
              </div>
            </template>

            <template #cell-issued="{ item }">
              <CsBadge v-if="item.issued_count > 0" color="grey">
                {{ item.issued_count }} 张
              </CsBadge>
              <span v-else class="cert-muted">0</span>
            </template>

            <template #cell-remark="{ item }">
              <span class="cert-remark-cell" :title="item.remark || ''">
                <HighlightText v-if="item.remark" :text="item.remark" :keyword="caKeyword" />
                <template v-else>—</template>
              </span>
            </template>

            <template #cell-actions="{ item }">
              <div class="cert-row-actions">
                <CsButton icon-name="view-vertical" :wrap-text="false" @click="openCADrawer(item)">详情</CsButton>
                <CsTooltip v-if="item.ca_cert_pem" content="下载 CA 公钥（.pem）" placement="top">
                  <CsIconButton
                    icon-name="download"
                    label="下载 CA 公钥"
                    class="cert-icon-btn"
                    @click="downloadPem(item.ca_cert_pem || '', item.name)"
                  />
                </CsTooltip>
              </div>
            </template>
          </CsTable>
        </CsContainer>
      </div>
    </CsTabs>

    <!-- ================= 右侧抽屉 1: 服务端证书详情 ================= -->
    <CsDrawer
      v-model:visible="certDrawerOpen"
      :header="selectedCert ? `证书详情：${selectedCert.domain}` : '证书详情'"
      :size="580"
    >
      <CsSpaceBetween v-if="selectedCert" size="l">
        <!-- 叶子证书信息 -->
        <CsContainer header="叶子证书信息">
          <template #actions>
            <CsBadge :color="expireBadge(selectedCert.not_after).color">
              {{ expireBadge(selectedCert.not_after).text }}
            </CsBadge>
          </template>
          <CsCardFacts>
            <CsCardFact label="通用名称 (CN)" :value="selectedCert.common_name || selectedCert.domain" mono />
            <CsCardFact label="来源">
              <CsBadge v-if="selectedCert.ca_id" color="blue">CA：{{ selectedCert.ca_name || '托管 CA' }}</CsBadge>
              <CsBadge v-else-if="selectedCert.self_signed" color="green">自签（自动 Pin）</CsBadge>
              <CsBadge v-else color="grey">外部导入</CsBadge>
            </CsCardFact>
            <CsCardFact label="密钥算法" :value="formatKeyType(selectedCert.key_type)" mono />
            <CsCardFact label="签名算法" :value="selectedCert.signature_algorithm || '—'" mono />
            <CsCardFact label="生效时间" :value="selectedCert.not_before || '—'" mono />
            <CsCardFact label="到期时间" :value="selectedCert.not_after || '—'" mono />
            <CsCardFact
              label="颁发者 (Issuer)"
              :value="issuerSummary(selectedCert.issuer_cn, selectedCert.issuer_o)"
              full-width
            />
            <CsCardFact label="SAN（域名 / IP）" full-width>
              <div
                v-if="(selectedCert.san_dns && selectedCert.san_dns.length) || (selectedCert.san_ip && selectedCert.san_ip.length)"
                class="cert-tag-list"
              >
                <CsBadge v-for="d in selectedCert.san_dns || []" :key="`dns-${d}`" color="blue">
                  DNS: {{ d }}
                </CsBadge>
                <CsBadge v-for="ip in selectedCert.san_ip || []" :key="`ip-${ip}`" color="grey">
                  IP: {{ ip }}
                </CsBadge>
              </div>
              <span v-else class="cert-muted">—</span>
            </CsCardFact>
            <CsCardFact v-if="selectedCert.serial_number" label="序列号" full-width>
              <code class="cert-mono-wrap">{{ selectedCert.serial_number }}</code>
            </CsCardFact>
            <CsCardFact v-if="selectedCert.pin_sha256" label="指纹 (Pin SHA-256)" full-width>
              <div class="pin-row">
                <code class="pin-text" :title="selectedCert.pin_sha256">{{ selectedCert.pin_sha256 }}</code>
                <CsIconButton
                  icon-name="copy"
                  label="复制证书指纹"
                  class="cert-icon-btn"
                  @click="copyText(selectedCert.pin_sha256, '证书指纹')"
                />
              </div>
            </CsCardFact>
            <CsCardFact label="备注" full-width>
              <div v-if="certRemarkEditing" class="remark-inline-edit">
                <CsInput
                  v-model="certRemarkDraft"
                  placeholder="填写证书用途、部署位置等备注"
                  @keyup.enter="saveCertRemark"
                  @keyup.escape="cancelEditCertRemark"
                />
                <CsTooltip content="保存" placement="top">
                  <CsIconButton
                    icon-name="check"
                    label="保存备注"
                    class="cert-icon-btn cert-icon-btn--save"
                    :disabled="certRemarkSaving"
                    @click="saveCertRemark"
                  />
                </CsTooltip>
                <CsTooltip content="取消" placement="top">
                  <CsIconButton
                    icon-name="close"
                    label="取消编辑"
                    class="cert-icon-btn"
                    :disabled="certRemarkSaving"
                    @click="cancelEditCertRemark"
                  />
                </CsTooltip>
              </div>
              <div v-else class="remark-inline-view">
                <span :class="selectedCert.remark ? 'remark-inline-text' : 'cert-muted'">
                  {{ selectedCert.remark || '无' }}
                </span>
                <CsIconButton icon-name="edit" label="编辑备注" class="cert-icon-btn" @click="startEditCertRemark" />
              </div>
            </CsCardFact>
          </CsCardFacts>
        </CsContainer>

        <!-- 上级 CA 链（仅证书链含上级证书时显示） -->
        <CsContainer v-if="selectedCert.chain && selectedCert.chain.length > 0" :header="`证书链上级 CA（${selectedCert.chain.length} 级）`">
          <div class="chain-list">
            <div v-for="(ca, idx) in selectedCert.chain" :key="idx" class="chain-item">
              <div class="chain-item-head">
                <CsBadge color="grey">L{{ idx + 1 }}</CsBadge>
                <strong class="chain-cn">{{ ca.common_name || ca.organization || '上级 CA' }}</strong>
                <CsBadge v-if="ca.key_type" color="grey">
                  {{ formatKeyType(ca.key_type) }}
                </CsBadge>
              </div>
              <div class="chain-item-meta">
                <span v-if="ca.organization">组织：{{ ca.organization }}</span>
                <span v-if="ca.not_after">到期：{{ ca.not_after }}</span>
              </div>
            </div>
          </div>
        </CsContainer>

        <!-- 引用入站 -->
        <CsContainer header="引用入站">
          <div v-if="selectedCert.refs && selectedCert.refs.length > 0" class="cert-tag-list">
            <CsBadge v-for="r in selectedCert.refs" :key="r.inbound_id" color="grey">
              {{ r.server_name }} / {{ r.inbound_tag }}
            </CsBadge>
          </div>
          <span v-else class="cert-muted">未被任何入站引用</span>
        </CsContainer>
      </CsSpaceBetween>

      <template #footer>
        <div class="drawer-footer">
          <CsTooltip
            v-if="selectedCert && selectedCert.refs && selectedCert.refs.length > 0"
            :content="`正被 ${selectedCert.refs.length} 个入站引用，请先解绑后再删除`"
            placement="top"
          >
            <CsButton variant="danger-outline" icon-name="remove" disabled>删除</CsButton>
          </CsTooltip>
          <CsButton
            v-else-if="selectedCert"
            variant="danger-outline"
            icon-name="remove"
            @click="removeCert(selectedCert)"
          >
            删除
          </CsButton>
          <div class="drawer-footer-right">
            <CsButton @click="certDrawerOpen = false">关闭</CsButton>
          </div>
        </div>
      </template>
    </CsDrawer>

    <!-- ================= 右侧抽屉 2: CA 根证书详情 ================= -->
    <CsDrawer
      v-model:visible="caDrawerOpen"
      :header="selectedCA ? `CA 详情：${selectedCA.name}` : 'CA 详情'"
      :size="580"
    >
      <CsSpaceBetween v-if="selectedCA" size="l">
        <CsContainer header="CA 证书信息">
          <template #actions>
            <CsBadge :color="expireBadge(selectedCA.not_after).color">
              {{ expireBadge(selectedCA.not_after).text }}
            </CsBadge>
          </template>
          <CsCardFacts>
            <CsCardFact label="通用名称 (CN)" :value="selectedCA.common_name || selectedCA.name" mono />
            <CsCardFact label="类型">
              <CsBadge :color="selectedCA.has_key ? 'green' : 'severity-medium'">
                {{ selectedCA.has_key ? '完整（可签发）' : '纯公钥（仅验签）' }}
              </CsBadge>
            </CsCardFact>
            <CsCardFact
              label="组织 / 国家"
              :value="[selectedCA.organization, selectedCA.country].filter(Boolean).join('，') || '—'"
            />
            <CsCardFact label="已签发证书" :value="`${selectedCA.issued_count} 张`" />
            <CsCardFact label="密钥算法" :value="formatKeyType(selectedCA.key_type)" mono />
            <CsCardFact label="签名算法" :value="selectedCA.signature_algorithm || '—'" mono />
            <CsCardFact label="生效时间" :value="selectedCA.not_before || '—'" mono />
            <CsCardFact label="到期时间" :value="selectedCA.not_after || '—'" mono />
            <CsCardFact
              label="颁发者 (Issuer)"
              :value="issuerSummary(selectedCA.issuer_cn, selectedCA.issuer_o)"
              full-width
            />
            <CsCardFact v-if="selectedCA.serial_number" label="序列号" full-width>
              <code class="cert-mono-wrap">{{ selectedCA.serial_number }}</code>
            </CsCardFact>
            <CsCardFact label="备注" full-width>
              <div v-if="caRemarkEditing" class="remark-inline-edit">
                <CsInput
                  v-model="caRemarkDraft"
                  placeholder="填写 CA 用途等备注"
                  @keyup.enter="saveCARemark"
                  @keyup.escape="cancelEditCARemark"
                />
                <CsTooltip content="保存" placement="top">
                  <CsIconButton
                    icon-name="check"
                    label="保存备注"
                    class="cert-icon-btn cert-icon-btn--save"
                    :disabled="caRemarkSaving"
                    @click="saveCARemark"
                  />
                </CsTooltip>
                <CsTooltip content="取消" placement="top">
                  <CsIconButton
                    icon-name="close"
                    label="取消编辑"
                    class="cert-icon-btn"
                    :disabled="caRemarkSaving"
                    @click="cancelEditCARemark"
                  />
                </CsTooltip>
              </div>
              <div v-else class="remark-inline-view">
                <span :class="selectedCA.remark ? 'remark-inline-text' : 'cert-muted'">
                  {{ selectedCA.remark || '无' }}
                </span>
                <CsIconButton icon-name="edit" label="编辑备注" class="cert-icon-btn" @click="startEditCARemark" />
              </div>
            </CsCardFact>
          </CsCardFacts>
        </CsContainer>

        <CsContainer v-if="selectedCA.chain && selectedCA.chain.length > 0" :header="`上级 CA 链（${selectedCA.chain.length} 级）`">
          <div class="chain-list">
            <div v-for="(ca, idx) in selectedCA.chain" :key="idx" class="chain-item">
              <div class="chain-item-head">
                <CsBadge color="grey">L{{ idx + 1 }}</CsBadge>
                <strong class="chain-cn">{{ ca.common_name || ca.organization || '上级 CA' }}</strong>
                <CsBadge v-if="ca.key_type" color="grey">
                  {{ formatKeyType(ca.key_type) }}
                </CsBadge>
              </div>
              <div class="chain-item-meta">
                <span v-if="ca.organization">组织：{{ ca.organization }}</span>
                <span v-if="ca.not_after">到期：{{ ca.not_after }}</span>
              </div>
            </div>
          </div>
        </CsContainer>
      </CsSpaceBetween>

      <template #footer>
        <div class="drawer-footer">
          <CsTooltip
            v-if="selectedCA && selectedCA.issued_count > 0"
            :content="`已签发 ${selectedCA.issued_count} 张证书，请先删除关联证书`"
            placement="top"
          >
            <CsButton variant="danger-outline" icon-name="remove" disabled>删除</CsButton>
          </CsTooltip>
          <CsButton
            v-else-if="selectedCA"
            variant="danger-outline"
            icon-name="remove"
            @click="removeCA(selectedCA)"
          >
            删除
          </CsButton>
          <div class="drawer-footer-right">
            <CsButton
              v-if="selectedCA && selectedCA.has_key"
              variant="primary"
              icon-name="security"
              @click="openIssue(selectedCA.id)"
            >
              签发证书
            </CsButton>
            <CsButton @click="caDrawerOpen = false">关闭</CsButton>
          </div>
        </div>
      </template>
    </CsDrawer>

    <!-- ===== 弹窗 1: 基于 CA 签发证书 ===== -->
    <CsModal
      v-model:visible="issueOpen"
      header="基于 CA 签发服务端 TLS 证书"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="签发根 CA" required>
          <CsSelect
            v-model="issueForm.ca_id"
            :options="issueCaOptions"
            placeholder="选择签发根 CA"
            style="width: 100%"
          />
        </CsFormItem>
        <div class="form-grid-2">
          <CsFormItem label="主域名 / 通用名称 (CN)" required constraint-text="支持前导通配符，自动写入 CN 与 SAN">
            <CsInput v-model="issueForm.domain" placeholder="如 relay.example.com 或 *.example.com" />
          </CsFormItem>
          <CsFormItem label="密钥算法">
            <CsSelect v-model="issueForm.key_type" :options="keyTypeOptions" style="width: 100%" />
          </CsFormItem>
        </div>
        <CsFormItem label="额外 SAN DNS（逗号分隔，可选通配符）">
          <CsInput v-model="issueForm.san_dns" placeholder="如 example.com, node-01.local" />
        </CsFormItem>
        <CsFormItem label="额外 SAN IP（逗号分隔）">
          <CsInput v-model="issueForm.san_ip" placeholder="如 192.168.1.100, 10.0.0.1" />
        </CsFormItem>
        <div class="form-grid-2">
          <CsFormItem label="组织名称 (O)">
            <CsInput v-model="issueForm.organization" placeholder="选填" />
          </CsFormItem>
          <CsFormItem label="有效天数">
            <CsInputNumber v-model="issueForm.valid_days" :min="1" :max="36500" style="width: 100%" />
          </CsFormItem>
        </div>
        <CsFormItem label="备注">
          <CsInput v-model="issueForm.remark" placeholder="选填" />
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="issueOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="issueSaving" @click="saveIssue">立即签发</CsButton>
      </template>
    </CsModal>

    <!-- ===== 弹窗 2: 生成自签证书 ===== -->
    <CsModal
      v-model:visible="ssOpen"
      header="新建自签证书"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <div class="form-grid-2">
          <CsFormItem label="主域名 / 通用名称 (CN)" required constraint-text="支持前导通配符，自动写入 CN 与 SAN">
            <CsInput v-model="ssForm.domain" placeholder="如 relay.example.com 或 *.example.com" />
          </CsFormItem>
          <CsFormItem label="密钥算法">
            <CsSelect v-model="ssForm.key_type" :options="keyTypeOptions" style="width: 100%" />
          </CsFormItem>
        </div>
        <CsFormItem label="额外 SAN DNS（逗号分隔）">
          <CsInput v-model="ssForm.san_dns" placeholder="如 example.com, relay-01.local" />
        </CsFormItem>
        <CsFormItem label="额外 SAN IP（逗号分隔）">
          <CsInput v-model="ssForm.san_ip" placeholder="如 127.0.0.1, 10.0.0.1" />
        </CsFormItem>
        <div class="form-grid-2">
          <CsFormItem label="组织名称 (O)">
            <CsInput v-model="ssForm.organization" placeholder="选填" />
          </CsFormItem>
          <CsFormItem label="有效天数">
            <CsInputNumber v-model="ssForm.valid_days" :min="1" :max="36500" style="width: 100%" />
          </CsFormItem>
        </div>
        <CsFormItem label="备注">
          <CsInput v-model="ssForm.remark" placeholder="选填" />
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="ssOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="ssSaving" @click="saveSelfSigned">生成并保存</CsButton>
      </template>
    </CsModal>

    <!-- ===== 弹窗 3: 生成根 CA ===== -->
    <CsModal
      v-model:visible="genCAOpen"
      header="新建根 CA"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="CA 标识名称（唯一）" required>
          <CsInput v-model="genCAForm.name" placeholder="如 root-ca" />
        </CsFormItem>
        <div class="form-grid-2">
          <CsFormItem label="通用名称 (CN)">
            <CsInput v-model="genCAForm.common_name" placeholder="留空默认与标识名称一致" />
          </CsFormItem>
          <CsFormItem label="密钥算法">
            <CsSelect v-model="genCAForm.key_type" :options="keyTypeOptions" style="width: 100%" />
          </CsFormItem>
        </div>
        <div class="form-grid-3">
          <CsFormItem label="组织名称 (O)">
            <CsInput v-model="genCAForm.organization" placeholder="选填" />
          </CsFormItem>
          <CsFormItem label="国家代码 (C)">
            <CsInput v-model="genCAForm.country" placeholder="如 CN" :maxlength="2" />
          </CsFormItem>
          <CsFormItem label="有效天数">
            <CsInputNumber v-model="genCAForm.valid_days" :min="30" :max="36500" style="width: 100%" />
          </CsFormItem>
        </div>
        <CsFormItem label="备注">
          <CsInput v-model="genCAForm.remark" placeholder="选填" />
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="genCAOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="genCASaving" @click="saveGenerateCA">立即生成</CsButton>
      </template>
    </CsModal>

    <!-- ===== 弹窗 4: 导入外部 CA（自动提取 CN） ===== -->
    <CsModal
      v-model:visible="importCAOpen"
      header="导入外部 CA 根证书"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="CA 根证书 PEM" required constraint-text="提交后自动解析证书 CN、算法与有效期">
          <CsInput
            v-model="importCAForm.ca_cert_pem"
            type="textarea"
            :rows="6"
            class="pem-input"
            placeholder="-----BEGIN CERTIFICATE-----..."
          />
        </CsFormItem>
        <CsFormItem label="CA 私钥 PEM" constraint-text="选填；留空则为纯公钥验签 CA，不可签发">
          <CsInput
            v-model="importCAForm.ca_key_pem"
            type="textarea"
            :rows="4"
            class="pem-input"
            placeholder="-----BEGIN PRIVATE KEY-----...（可选）"
          />
        </CsFormItem>
        <CsFormItem label="备注">
          <CsInput v-model="importCAForm.remark" placeholder="选填" />
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="importCAOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="importCASaving" @click="saveImportCA">导入 CA</CsButton>
      </template>
    </CsModal>

    <!-- ===== 弹窗 5: 上传外部证书（自动提取 CN/SAN） ===== -->
    <CsModal
      v-model:visible="uploadOpen"
      header="上传外部证书"
      size="medium"
      scrollable
      :close-on-click-overlay="false"
    >
      <CsForm label-position="top">
        <CsFormItem label="证书链 PEM（fullchain）" required constraint-text="提交后自动解析叶子证书 CN/SAN、密钥算法与上级 CA 链">
          <CsInput
            v-model="uploadForm.cert_pem"
            type="textarea"
            :rows="6"
            class="pem-input"
            placeholder="-----BEGIN CERTIFICATE-----..."
          />
        </CsFormItem>
        <CsFormItem label="私钥 PEM" required>
          <CsInput
            v-model="uploadForm.key_pem"
            type="textarea"
            :rows="5"
            class="pem-input"
            placeholder="-----BEGIN PRIVATE KEY-----..."
          />
        </CsFormItem>
        <CsFormItem label="备注">
          <CsInput v-model="uploadForm.remark" placeholder="选填" />
        </CsFormItem>
      </CsForm>
      <template #footer>
        <CsButton @click="uploadOpen = false">取消</CsButton>
        <CsButton variant="primary" :loading="uploadSaving" @click="saveUploadCert">上传并保存</CsButton>
      </template>
    </CsModal>

    <CsConfirmDialog
      v-model:visible="confirmState.visible"
      :header="confirmState.header"
      :warning="confirmState.warning"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      @confirm="runConfirmed"
    />
  </CsPage>
</template>

<style scoped lang="scss">
.cert-tab-body {
  display: flex;
  flex-direction: column;
  gap: 20px;
  min-inline-size: 0;
}

.cert-search {
  flex: 1 1 200px;
  max-inline-size: 280px;
  min-inline-size: 0;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .cert-search {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .cert-search :deep(input) {
    min-inline-size: 0;
  }

  .cert-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
  }

  .cert-add-inline {
    flex: 0 0 auto;
  }
}

.cert-list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 10px;
  min-inline-size: 0;

  .cert-list-title {
    display: inline-flex;
    flex: 0 0 auto;
    min-inline-size: 0;
  }
}

.cert-list-count {
  margin-inline-start: auto;
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.cert-loading {
  padding: 48px 0;
  text-align: center;
}

.cert-primary-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  min-inline-size: 0;
}

.cert-link-btn {
  appearance: none;
  border: 0;
  background: transparent;
  margin: 0;
  padding: 0;
  font-family: var(--x-font-mono);
  font-size: 14px;
  line-height: 1.55;
  font-weight: 600;
  color: inherit;
  text-align: start;
  cursor: pointer;

  &:hover {
    color: var(--color-text-link-default-qabnuk);
  }
}

.cert-expire-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cert-mono-sm {
  font-family: var(--x-font-mono);
  font-size: 13px;
  line-height: 1.5;
}

.cert-muted-mono {
  font-family: var(--x-font-mono);
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-text-body-secondary-66ygbb);
}

.cert-remark-cell {
  display: inline-block;
  max-inline-size: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  line-height: 1.5;
  color: var(--color-text-body-secondary-66ygbb);
}

.cert-muted {
  color: var(--color-text-body-secondary-66ygbb);
  font-size: 12px;
  line-height: 1.5;
}

.cert-tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.cert-mono-wrap {
  font-family: var(--x-font-mono);
  font-size: 12px;
  line-height: 1.5;
  word-break: break-all;
  color: var(--color-text-body-secondary-66ygbb);
}

.pin-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-inline-size: 0;
}

.pin-text {
  flex: 1 1 auto;
  min-inline-size: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--x-font-mono);
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-text-body-secondary-66ygbb);
}

.chain-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.chain-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--color-border-divider-default-diwd4w);

  &:last-child {
    padding-bottom: 0;
    border-bottom: none;
  }
}

.chain-item-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.chain-cn {
  font-size: 13px;
  line-height: 1.5;
  font-weight: 600;
}

.chain-item-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--color-text-body-secondary-66ygbb);
}

.cert-row-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.remark-inline-view {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-inline-size: 0;
}

.remark-inline-text {
  font-size: 14px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.remark-inline-edit {
  display: flex;
  align-items: center;
  gap: 6px;
}

.cert-icon-btn {
  inline-size: 30px;
  block-size: 30px;
  flex-shrink: 0;

  :deep(svg) {
    inline-size: 18px;
    block-size: 18px;
  }
}

.cert-icon-btn--save {
  color: var(--color-text-link-default-qabnuk);
}

.drawer-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

.drawer-footer-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.pem-input :deep(textarea) {
  font-family: var(--x-font-mono);
  font-size: 12px;
  line-height: 1.5;
}
</style>
