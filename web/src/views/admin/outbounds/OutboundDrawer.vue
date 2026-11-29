<script setup lang="ts">
import { computed, ref } from 'vue'
import { CsButton, CsDrawer, CsSpaceBetween } from '@acdc-awa/cloudscape-vue'
import OutboundFormBody from './OutboundFormBody.vue'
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

const formBodyRef = ref<InstanceType<typeof OutboundFormBody> | null>(null)
const bodyState = ref({ saving: false, deleting: false, canDelete: false })

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v),
})

const drawerHeader = computed(() =>
  props.outbound ? `编辑出站：${props.outbound.tag}` : '新建出站',
)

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
    <OutboundFormBody
      v-if="visibleModel && serverId > 0"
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
