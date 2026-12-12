<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { toast, messageBox, CsButton, CsDrawer, CsSpaceBetween } from '@acdc-awa/cloudscape-vue'
import { createInbound, deleteInbound, updateInbound } from '@/api/admin'
import type { InboundItem } from '@/api/types'
import { errMsg } from '@/api/http'
import InboundConfigEditor, {
  type InboundEditorChangePayload,
} from '@/views/admin/servers/InboundConfigEditor.vue'
import { buildInboundPayload, serializeInboundForEditor } from '@/views/admin/nodes/inboundSerializer'
import { isUdsListen } from '@/components/topology/model'

const props = defineProps<{
  visible: boolean
  serverId: number
  inbound: InboundItem | null
  fullscreen?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const router = useRouter()

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v),
})

const formType = ref('user')
const formCertId = ref(0)
const changePayload = ref<InboundEditorChangePayload | null>(null)
const editorRef = ref<InstanceType<typeof InboundConfigEditor> | null>(null)
const saving = ref(false)
const deleting = ref(false)

watch(
  () => [props.visible, props.inbound?.id ?? 0] as const,
  ([open]) => {
    if (!open) return
    formType.value = props.inbound?.type ?? 'user'
    formCertId.value = props.inbound?.cert_id ?? 0
    changePayload.value = null
  },
)

const editorModel = computed(() => serializeInboundForEditor(props.inbound))

function openFullPage() {
  if (!props.inbound?.id) return
  visibleModel.value = false
  void router.push({
    name: 'admin.node-edit',
    params: { id: props.inbound.id },
    query: props.serverId ? { server_id: String(props.serverId) } : {},
  })
}

async function save() {
  const c = changePayload.value
  if (!c) {
    toast.warning('请先在表单中编辑入站配置')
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
    const payload = buildInboundPayload(props.serverId, c, formType.value, formCertId.value)
    const { data } = props.inbound
      ? await updateInbound(props.inbound.id, payload)
      : await createInbound(payload)
    if (data.code === 0) {
      toast.success(props.inbound ? '入站已保存' : '入站已创建')
      visibleModel.value = false
      emit('changed')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, props.inbound ? '保存入站失败' : '创建入站失败'))
  } finally {
    saving.value = false
  }
}

async function remove() {
  const inb = props.inbound
  if (!inb) return
  try {
    await messageBox.confirm(`删除入站「${inb.tag}」？`, '删除入站', { type: 'error' })
  } catch {
    return
  }
  deleting.value = true
  try {
    const { data } = await deleteInbound(inb.id)
    if (data.code === 0) {
      toast.success('入站已删除')
      visibleModel.value = false
      emit('changed')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <CsDrawer
    v-model:visible="visibleModel"
    :header="inbound ? `编辑入站：${inbound.tag}` : '新建入站'"
    :size="680"
    :mode="fullscreen ? 'overlay' : 'docked'"
  >
    <template v-if="inbound" #actions>
      <CsButton
        variant="icon"
        icon-name="external"
        aria-label="在完整页面中编辑"
        title="在完整页面中编辑"
        @click="openFullPage"
      />
    </template>

    <InboundConfigEditor
      v-if="visibleModel"
      ref="editorRef"
      :key="inbound ? `drawer-edit-${inbound.id}` : `drawer-create-${serverId}`"
      :server-id="serverId"
      :inbound-id="inbound?.id || 0"
      :inbound-type="formType"
      :target-inbound-id="inbound?.target_inbound_id"
      :target-address="inbound?.target_address || ''"
      :target-port="inbound?.target_port || 0"
      :protocol="inbound?.protocol || 'vless'"
      :listen="inbound?.listen || '0.0.0.0'"
      :cert-id="formCertId"
      :model-value="editorModel"
      @change="changePayload = $event"
      @update:inbound-type="formType = $event"
      @update:cert-id="formCertId = $event || 0"
    />

    <template #footer>
      <div class="dlg-footer">
        <div>
          <CsButton
            v-if="inbound"
            variant="danger-outline"
            icon-name="remove"
            :loading="deleting"
            :disabled="saving"
            @click="remove"
          >
            删除入站
          </CsButton>
        </div>
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton :disabled="saving || deleting" @click="visibleModel = false">取消</CsButton>
          <CsButton variant="primary" :loading="saving" :disabled="deleting" @click="save">
            {{ inbound ? '保存入站' : '创建入站' }}
          </CsButton>
        </CsSpaceBetween>
      </div>
    </template>
  </CsDrawer>
</template>

<style scoped>
.dlg-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  width: 100%;
}
</style>
