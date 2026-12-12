<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  CsButton,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsPage,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  messageBox,
  toast,
} from '@acdc-awa/cloudscape-vue'
import InboundConfigEditor, {
  type InboundEditorChangePayload,
} from '@/views/admin/servers/InboundConfigEditor.vue'
import {
  createInbound,
  deleteInbound,
  getInbounds,
  getServers,
  updateInbound,
  type InboundItem,
  type ServerItem,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'
import { buildInboundPayload, serializeInboundForEditor } from './inboundSerializer'
import { isUdsListen } from '@/components/topology/model'

const route = useRoute()

const inboundId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => inboundId.value > 0)

const servers = ref<ServerItem[]>([])
const inbound = ref<InboundItem | null>(null)
const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)
const deleting = ref(false)

const formServerId = ref(0)
const serverSubmitted = ref(false)
const formType = ref('user')
const formCertId = ref(0)
const inboundChange = ref<InboundEditorChangePayload | null>(null)
const editorRef = ref<InstanceType<typeof InboundConfigEditor> | null>(null)

const serverFieldError = computed(() =>
  serverSubmitted.value && !formServerId.value ? '请选择所属服务器' : undefined,
)

const serverOptions = computed(() =>
  servers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id })),
)

const currentServer = computed(
  () => servers.value.find((s) => s.id === formServerId.value) ?? null,
)

const editorModel = computed(() => serializeInboundForEditor(inbound.value))

useAdminBreadcrumbs(
  computed(() => {
    if (isEdit.value) {
      return [{ text: `编辑：${inbound.value?.tag || `入站 #${inboundId.value}`}` }]
    }
    return [{ text: '新建入站' }]
  }),
)

const listRoute = () => {
  const qSid = Number(route.query.server_id) || 0
  return {
    path: '/admin/nodes',
    query: qSid > 0 ? { server_id: String(qSid) } : {},
  }
}

const { goBack, goAfterSave } = usePageBack(listRoute)

function goBackToList() {
  goAfterSave()
}

async function loadData() {
  loading.value = true
  notFound.value = false
  inbound.value = null
  inboundChange.value = null
  try {
    const [sRes, iRes] = await Promise.all([
      getServers(),
      isEdit.value ? getInbounds(undefined) : Promise.resolve(null),
    ])

    if (sRes.data.code === 0) {
      servers.value = sRes.data.data.items
    } else {
      toast.error(sRes.data.message)
    }

    if (isEdit.value) {
      if (iRes && iRes.data.code === 0) {
        const found = iRes.data.data.items.find((x) => x.id === inboundId.value) ?? null
        inbound.value = found
        notFound.value = !found
        if (found) {
          formServerId.value = found.server_id
          formType.value = found.type || 'user'
          formCertId.value = found.cert_id || 0
        }
      } else {
        if (iRes) toast.error(iRes.data.message)
        notFound.value = true
      }
    } else {
      const qServer = Number(route.query.server_id)
      if (qServer > 0 && servers.value.some((s) => s.id === qServer)) {
        formServerId.value = qServer
      } else {
        formServerId.value = servers.value[0]?.id ?? 0
      }
      formType.value = 'user'
      formCertId.value = 0
    }
  } catch (e) {
    toast.error(errMsg(e, '加载入站数据失败'))
    if (isEdit.value) notFound.value = true
  } finally {
    loading.value = false
  }
}

watch(
  () => route.params.id,
  () => {
    void loadData()
  },
  { immediate: true },
)

async function handleSave() {
  serverSubmitted.value = true
  const c = inboundChange.value
  if (!c) {
    toast.warning('请先在表单中编辑入站配置')
    return
  }
  if (!formServerId.value) {
    toast.warning('请选择所属服务器')
    await editorRef.value?.validateForSubmit()
    return
  }
  const ok = await editorRef.value?.validateForSubmit()
  if (ok === false) {
    toast.warning('请先补全漏填项或修正标红字段')
    return
  }
  if (!c.tag.trim()) {
    toast.warning('请填写标签')
    return
  }
  if (!isUdsListen(c.listen) && !c.port) {
    toast.warning('请填写监听端口')
    return
  }
  if (c.validationError) {
    toast.warning(`请先修正配置：${c.validationError}`)
    return
  }

  saving.value = true
  try {
    const payload = buildInboundPayload(formServerId.value, c, formType.value, formCertId.value)
    if (isEdit.value && inbound.value) {
      const { data } = await updateInbound(inbound.value.id, payload)
      if (data.code === 0) {
        toast.success('入站已保存')
        goBackToList()
      } else {
        toast.error(data.message)
      }
    } else {
      const { data } = await createInbound(payload)
      if (data.code === 0) {
        toast.success('入站已创建')
        goBackToList()
      } else {
        toast.error(data.message)
      }
    }
  } catch (e) {
    toast.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete() {
  const target = inbound.value
  if (!target) return
  try {
    await messageBox.confirm(`确认删除入站「${target.tag}」？`, '删除入站', { type: 'error' })
  } catch {
    return
  }
  deleting.value = true
  try {
    const { data } = await deleteInbound(target.id)
    if (data.code === 0) {
      toast.success('已删除')
      goBackToList()
    } else {
      toast.error(errMsg(data.message, '删除失败'))
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="page-loading">
      <CsSpinner size="large" aria-label="加载入站信息" />
    </div>

    <CsEmpty v-else-if="notFound" description="未找到该入站记录，可能已被删除。">
      <template #actions>
        <CsButton variant="primary" @click="goBackToList">返回入站列表</CsButton>
      </template>
    </CsEmpty>

    <CsForm v-else variant="full-page" @submit="handleSave">
      <template #header>
        <PageBackButton :fallback="listRoute" fallback-label="返回入站列表" />
        <CsHeader
          variant="h1"
          :description="
            isEdit
              ? `修改服务器「${currentServer?.name || '#' + formServerId}」的入站配置，保存后自动生成并推送到节点。`
              : '为 Xray 服务器创建 VLESS、Hysteria 2 或 Tunnel 入站监听。'
          "
        >
          {{ isEdit ? `编辑入站：${inbound?.tag}` : '新建入站' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <CsContainer v-if="!isEdit" header="所属服务器">
          <CsFormField
            label="目标服务器"
            required
            description="选择要承载该入站监听的服务器，托管证书列表将随之联动。"
            :error-text="serverFieldError"
          >
            <CsSelect
              v-model="formServerId"
              :options="serverOptions"
              filterable
              placeholder="选择服务器"
            />
          </CsFormField>
        </CsContainer>

        <InboundConfigEditor
          ref="editorRef"
          :key="isEdit ? `edit-${inboundId}` : `create-${formServerId}`"
          :model-value="editorModel"
          :protocol="inbound?.protocol || 'vless'"
          :inbound-type="formType"
          :listen="inbound?.listen || '0.0.0.0'"
          :inbound-id="inbound?.id || 0"
          :cert-id="formCertId"
          :server-id="formServerId"
          :target-inbound-id="inbound?.target_inbound_id"
          :target-address="inbound?.target_address || ''"
          :target-port="inbound?.target_port || 0"
          @change="inboundChange = $event"
          @update:inbound-type="(v: string) => (formType = v)"
          @update:cert-id="(v: number) => (formCertId = v || 0)"
        />
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton
            v-if="isEdit"
            variant="danger-outline"
            icon-name="remove"
            :loading="deleting"
            :disabled="saving"
            @click="handleDelete"
          >
            删除入站
          </CsButton>
          <CsButton variant="link" :disabled="saving || deleting" @click="goBack">
            取消
          </CsButton>
          <CsButton
            variant="primary"
            :loading="saving"
            :disabled="deleting"
            @click="handleSave"
          >
            {{ isEdit ? '保存入站' : '创建入站' }}
          </CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped>
.page-loading {
  display: flex;
  justify-content: center;
  padding: 64px 0;
}
</style>
