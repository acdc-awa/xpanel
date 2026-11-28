<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsAlert,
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
  toast,
} from '@acdc-awa/cloudscape-vue'
import OutboundFormBody from './OutboundFormBody.vue'
import {
  getServerOutbounds,
  getServers,
  type ServerItem,
  type ServerOutbound,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'

const route = useRoute()
const router = useRouter()

const routeServerId = computed(() => Number(route.params.serverId) || 0)
const routeOutboundId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => routeOutboundId.value > 0)

const servers = ref<ServerItem[]>([])
const selectedServerId = ref(0)
const outbound = ref<ServerOutbound | null>(null)
const loading = ref(true)
const notFound = ref(false)
const formBodyRef = ref<InstanceType<typeof OutboundFormBody> | null>(null)
const bodyState = ref({ saving: false, deleting: false, canDelete: false })

const effectiveServerId = computed(() => (isEdit.value ? routeServerId.value : selectedServerId.value))
const currentServer = computed(() => servers.value.find((s) => s.id === effectiveServerId.value) ?? null)
const serverOptions = computed(() =>
  servers.value.map((s) => ({ label: `${s.name} (${s.host})`, value: s.id })),
)

useAdminBreadcrumbs(
  computed(() => {
    if (isEdit.value) {
      return [
        { text: outbound.value?.tag || `出站 #${routeOutboundId.value}` },
        { text: '编辑' },
      ]
    }
    return [{ text: '新建出站' }]
  }),
)

function goBackToList() {
  const sid = effectiveServerId.value || Number(route.query.server_id) || 0
  void router.push({
    path: '/admin/outbounds',
    query: sid > 0 ? { server_id: String(sid) } : {},
  })
}

async function loadData() {
  loading.value = true
  notFound.value = false
  outbound.value = null
  try {
    const sRes = await getServers()
    if (sRes.data.code === 0) {
      servers.value = sRes.data.data.items
    } else {
      toast.error(sRes.data.message)
    }

    if (isEdit.value) {
      if (!routeServerId.value) {
        notFound.value = true
        return
      }
      const oRes = await getServerOutbounds(routeServerId.value)
      if (oRes.data.code === 0) {
        const found = oRes.data.data.items.find((o) => o.id === routeOutboundId.value) ?? null
        outbound.value = found
        notFound.value = !found
      } else {
        toast.error(oRes.data.message)
        notFound.value = true
      }
    } else {
      const qServer = Number(route.query.server_id)
      if (qServer > 0 && servers.value.some((s) => s.id === qServer)) {
        selectedServerId.value = qServer
      } else {
        selectedServerId.value = servers.value[0]?.id ?? 0
      }
    }
  } catch (e) {
    toast.error(errMsg(e, '加载出站数据失败'))
    if (isEdit.value) notFound.value = true
  } finally {
    loading.value = false
  }
}

watch(
  () => [route.params.serverId, route.params.id] as const,
  () => {
    void loadData()
  },
  { immediate: true },
)

async function handleSubmit() {
  await formBodyRef.value?.save()
}

async function handleDelete() {
  await formBodyRef.value?.removeOutbound()
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="page-loading">
      <CsSpinner size="large" aria-label="加载出站信息" />
    </div>

    <CsEmpty v-else-if="notFound" description="未找到该出站记录，可能已被删除或所属服务器已变更。">
      <template #actions>
        <CsButton variant="primary" @click="goBackToList">返回出站列表</CsButton>
      </template>
    </CsEmpty>

    <CsAlert
      v-else-if="isEdit && outbound?.owner_inbound_id"
      type="info"
      header="系统派生出站不可直接编辑"
    >
      该出站随 Tunnel 入站自动维护，请前往入站编辑页修改转发目标。
      <template #action>
        <CsButton @click="goBackToList">返回出站列表</CsButton>
      </template>
    </CsAlert>

    <CsForm v-else variant="full-page" @submit="handleSubmit">
      <template #header>
        <CsHeader
          variant="h1"
          :description="
            isEdit
              ? `修改服务器「${currentServer?.name || '#' + effectiveServerId}」的出站通道配置，保存后自动推送生效。`
              : '为服务器新建基础出口、跨服引用入站或自定义 Xray 出站配置。'
          "
        >
          {{ isEdit ? `编辑出站：${outbound?.tag}` : '新建出站' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <CsContainer v-if="!isEdit" header="所属服务器">
          <CsFormField
            label="目标服务器"
            description="出站归属单台服务器；跨服引用时会自动排除当前服务器以防止环路。"
          >
            <CsSelect
              v-model="selectedServerId"
              :options="serverOptions"
              filterable
              placeholder="请选择所属服务器"
            />
          </CsFormField>
        </CsContainer>

        <OutboundFormBody
          v-if="effectiveServerId > 0"
          ref="formBodyRef"
          :key="isEdit ? `edit-${effectiveServerId}-${routeOutboundId}` : `create-${effectiveServerId}`"
          :server-id="effectiveServerId"
          :outbound="outbound"
          @state-change="bodyState = $event"
          @saved="goBackToList"
          @deleted="goBackToList"
        />
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton
            v-if="bodyState.canDelete"
            variant="danger-outline"
            icon-name="remove"
            :loading="bodyState.deleting"
            :disabled="bodyState.saving"
            @click="handleDelete"
          >
            删除出站
          </CsButton>
          <CsButton variant="link" :disabled="bodyState.saving || bodyState.deleting" @click="goBackToList">
            取消
          </CsButton>
          <CsButton
            variant="primary"
            :loading="bodyState.saving"
            :disabled="!effectiveServerId || bodyState.deleting"
            @click="handleSubmit"
          >
            {{ isEdit ? '保存更改' : '创建出站' }}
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
