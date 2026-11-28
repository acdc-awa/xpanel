<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { CsButton, CsDrawer, CsSpaceBetween } from '@acdc-awa/cloudscape-vue'
import OutboundFormBody from '@/views/admin/outbounds/OutboundFormBody.vue'
import type { ServerOutbound } from '@/api/admin'

const props = defineProps<{
  visible: boolean
  serverId: number
  outbound?: ServerOutbound | null
  fullscreen?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
  (e: 'deleted'): void
}>()

const router = useRouter()
const formBodyRef = ref<InstanceType<typeof OutboundFormBody> | null>(null)
const bodyState = ref({ saving: false, deleting: false, canDelete: false })

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v),
})

const drawerHeader = computed(() =>
  props.outbound ? `编辑出站：${props.outbound.tag}` : '新建出站',
)

function openFullPage() {
  if (!props.outbound?.id || !props.serverId) return
  visibleModel.value = false
  void router.push({
    name: 'admin.outbound-edit',
    params: { serverId: props.serverId, id: props.outbound.id },
  })
}

async function handleSave() {
  await formBodyRef.value?.save()
}

async function handleDelete() {
  await formBodyRef.value?.removeOutbound()
}

function handleSaved() {
  visibleModel.value = false
  emit('saved')
}

function handleDeleted() {
  visibleModel.value = false
  emit('deleted')
}
</script>

<template>
  <CsDrawer
    v-model:visible="visibleModel"
    :header="drawerHeader"
    :size="560"
    :mode="fullscreen ? 'overlay' : 'docked'"
  >
    <template v-if="outbound && !outbound.owner_inbound_id" #actions>
      <CsButton
        variant="icon"
        icon-name="external"
        aria-label="在完整页面中编辑"
        title="在完整页面中编辑"
        @click="openFullPage"
      />
    </template>

    <OutboundFormBody
      v-if="visibleModel"
      ref="formBodyRef"
      :key="outbound ? `drawer-edit-${serverId}-${outbound.id}` : `drawer-create-${serverId}`"
      :server-id="serverId"
      :outbound="outbound"
      @state-change="bodyState = $event"
      @saved="handleSaved"
      @deleted="handleDeleted"
    />

    <template #footer>
      <div class="drawer-footer">
        <div>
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
        </div>
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton
            :disabled="bodyState.saving || bodyState.deleting"
            @click="visibleModel = false"
          >
            取消
          </CsButton>
          <CsButton
            variant="primary"
            :loading="bodyState.saving"
            :disabled="bodyState.deleting"
            @click="handleSave"
          >
            {{ outbound ? '保存' : '创建' }}
          </CsButton>
        </CsSpaceBetween>
      </div>
    </template>
  </CsDrawer>
</template>

<style scoped>
.drawer-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  width: 100%;
}
</style>
