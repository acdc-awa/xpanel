<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  CsAlert,
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsForm,
  CsFormField,
  CsHeader,
  CsIconButton,
  CsInput,
  CsKeyValuePairs,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  toast,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import { createServer } from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'

const router = useRouter()
const { goBack } = usePageBack('/admin/servers')

useAdminBreadcrumbs([{ text: '新建服务器' }])

const billingCycleOptions = [
  { label: '月付', value: '月付' },
  { label: '季付', value: '季付' },
  { label: '半年付', value: '半年付' },
  { label: '年付', value: '年付' },
  { label: '两年付', value: '两年付' },
  { label: '三年付', value: '三年付' },
  { label: '一次性 / 永久', value: '一次性' },
]

const form = reactive({
  server_type: 'xray' as const,
  name: '',
  host: '',
  location: '',
  remark: '',
  expire_at: '' as string | null,
  billing_cycle: '',
  price: '',
  idc_address: '',
})

const errors = reactive({ name: '', host: '', form: '' })
const creating = ref(false)
const createdResult = ref<{
  id: number
  name: string
  node_id: string
  secret: string
  install_cmd: string
} | null>(null)

function resetForm() {
  form.name = ''
  form.host = ''
  form.location = ''
  form.remark = ''
  form.expire_at = null
  form.billing_cycle = ''
  form.price = ''
  form.idc_address = ''
  errors.name = ''
  errors.host = ''
  errors.form = ''
  createdResult.value = null
}

async function submitCreate() {
  errors.name = form.name.trim() ? '' : '请填写服务器名称'
  errors.host = form.host.trim() ? '' : '请填写主机地址或域名'
  errors.form = ''
  if (errors.name || errors.host) {
    errors.form = '请先补全服务器名称与主机地址'
    return
  }

  creating.value = true
  try {
    const { data } = await createServer({
      server_type: form.server_type,
      name: form.name.trim(),
      host: form.host.trim(),
      location: form.location.trim(),
      remark: form.remark.trim(),
      expire_at: form.expire_at || null,
      billing_cycle: form.billing_cycle,
      price: form.price.trim(),
      idc_address: form.idc_address.trim(),
    })
    if (data.code === 0) {
      createdResult.value = {
        id: data.data.server.id,
        name: data.data.server.name,
        node_id: data.data.node_id,
        secret: data.data.secret,
        install_cmd: data.data.install_cmd,
      }
      try {
        sessionStorage.setItem('topology-focus-id', `server-${data.data.server.id}`)
      } catch {
        /* 隐私模式等场景忽略 */
      }
      toast.success('服务器已创建')
    } else {
      errors.form = data.message || '创建失败'
    }
  } catch (e) {
    errors.form = errMsg(e, '创建失败')
  } finally {
    creating.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}
</script>

<template>
  <CsPage>
    <!-- 创建成功后的凭据交付页 -->
    <CsSpaceBetween v-if="createdResult" size="l">
      <div>
        <PageBackButton fallback="/admin/servers" fallback-label="返回服务器管理" />
        <CsHeader variant="h1" description="请在目标服务器上以 root 身份执行安装命令完成 Agent 注册。">
          服务器已创建：{{ createdResult.name }}
        </CsHeader>
      </div>

      <CsAlert type="success" header="安装凭据仅展示这一次">
        请先复制保存下方一键安装命令或 Secret；安装完成后可在服务器详情页查看在线状态并下发配置。进入「路由管理 → 画布」时会自动定位到这台新服务器。
      </CsAlert>

      <CsContainer header="Agent 安装与通信凭据">
        <CsKeyValuePairs
          :columns="1"
          :items="[
            { key: 'install_cmd', label: '一键安装命令', value: createdResult.install_cmd },
            { key: 'node_id', label: 'Node ID', value: createdResult.node_id },
            { key: 'secret', label: '通信密钥（Secret）', value: createdResult.secret },
          ]"
        >
          <template #value="{ item }">
            <div class="cred-row">
              <code class="cred-code">{{ item.value }}</code>
              <CsIconButton
                icon-name="copy"
                :label="`复制 ${item.label}`"
                @click="copyText(String(item.value ?? ''), item.label)"
              />
              <TipIcon
                v-if="item.key === 'secret'"
                type="warn"
                content="Secret 仅在创建时明文展示一次，后续如需更换可在服务器详情页「操作 → 重置通信密钥」。"
              />
            </div>
          </template>
        </CsKeyValuePairs>
      </CsContainer>

      <div class="result-actions">
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton @click="resetForm">继续新建</CsButton>
          <CsButton @click="router.push('/admin/servers')">返回服务器列表</CsButton>
          <CsButton
            variant="primary"
            @click="router.push({ name: 'admin.server-detail', params: { id: createdResult.id } })"
          >前往服务器详情</CsButton>
        </CsSpaceBetween>
      </div>
    </CsSpaceBetween>

    <!-- 标准 AWS Single-page create 表单 -->
    <CsForm v-else variant="full-page" :error-text="errors.form || undefined" @submit="submitCreate">
      <template #header>
        <PageBackButton fallback="/admin/servers" fallback-label="返回服务器管理" />
        <CsHeader variant="h1" description="登记一台新的 Xray 节点服务器，创建后将生成对应的 Agent 一键安装命令。">
          新建服务器
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <CsContainer header="基础设施与连接定位">
          <CsSpaceBetween size="l">
            <CsFormField label="服务器名称" required :error-text="errors.name">
              <CsInput v-model="form.name" placeholder="如 Tokyo-01 / 广州移动 BGP" autocomplete="off" />
            </CsFormField>

            <CsFormField label="主机地址 / 域名" required :error-text="errors.host">
              <CsInput v-model="form.host" placeholder="如 tokyo01.example.com / 120.232.x.x" autocomplete="off" />
            </CsFormField>

            <CsFormField label="地区位置">
              <CsInput v-model="form.location" placeholder="如 日本 / 广州（选填）" />
            </CsFormField>

            <CsFormField label="管理备注">
              <CsInput v-model="form.remark" placeholder="仅管理员可见（选填）" />
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>

        <CsContainer header="VPS 采购与续费资产（选填）">
          <CsSpaceBetween size="l">
            <CsColumnLayout :columns="2">
              <CsFormField label="到期日期" stretch>
                <CsDatePicker
                  v-model="form.expire_at"
                  type="date"
                  value-format="YYYY-MM-DD"
                  placeholder="选择到期日期"
                  clearable
                />
              </CsFormField>
              <CsFormField label="计费周期" stretch>
                <CsSelect
                  :model-value="form.billing_cycle"
                  :options="billingCycleOptions"
                  filterable
                  clearable
                  placeholder="选择计费周期"
                  @update:model-value="(v: string | number | (string | number)[] | '') => (form.billing_cycle = String(v ?? ''))"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsColumnLayout :columns="2">
              <CsFormField label="续费价格" stretch>
                <CsInput v-model="form.price" placeholder="如 ¥35.00 / $24.99 / 120/年" clearable />
              </CsFormField>
              <CsFormField label="IDC 控制台地址" stretch>
                <CsInput v-model="form.idc_address" placeholder="控制台网址，如 https://..." clearable />
              </CsFormField>
            </CsColumnLayout>
          </CsSpaceBetween>
        </CsContainer>
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton variant="link" @click="goBack">取消</CsButton>
          <CsButton variant="primary" :loading="creating" @click="submitCreate">创建服务器</CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.cred-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}

.cred-code {
  flex: 1;
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  word-break: break-all;
}

.result-actions {
  display: flex;
  justify-content: flex-end;
}
</style>
