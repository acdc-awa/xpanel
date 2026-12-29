<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsButtonDropdown,
  CsContainer,
  CsEmpty,
  CsHeader,
  CsKeyValuePairs,
  CsModal,
  CsPage,
  CsSpaceBetween,
  CsSpinner,
  CsStatusIndicator,
  CsTabs,
  CsTooltip,
  messageBox,
  toast,
  type ButtonDropdownItem,
  type ButtonDropdownItemClickDetail,
  type KeyValuePair,
  type TabItem,
} from '@acdc-awa/cloudscape-vue'
import {
  deleteServer,
  getInbounds,
  getServers,
  resetServerSecret,
  runServerCommand,
  type CommandResult,
  type InboundItem,
  type ServerItem,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'
import { formatDateTime } from '@/utils/timezone'
import { formatExpireDate, getExpiryStatus } from '@/utils/vps'
import { indicatorTypeOf, onlineChip, pushStateChip, pushStateSummary, xrayChip } from '@/utils/server-status'
import OnlineUsersPanel from './OnlineUsersPanel.vue'
import ServerOverviewTab from './settings/ServerOverviewTab.vue'
import ServerMetricsTab from './settings/ServerMetricsTab.vue'
import ServerVersionsTab from './settings/ServerVersionsTab.vue'
import ServerDiagnosticsTab from './settings/ServerDiagnosticsTab.vue'

const route = useRoute()
const router = useRouter()

const serverId = computed(() => Number(route.params.id) || 0)
const server = ref<ServerItem | null>(null)
const loading = ref(true)
const notFound = ref(false)
const refreshing = ref(false)

const inbounds = ref<InboundItem[]>([])
const inboundsLoading = ref(false)
const statusData = ref<CommandResult<any> | null>(null)
const statusLoading = ref(false)

const tabs: TabItem[] = [
  { id: 'overview', label: '概览' },
  { id: 'metrics', label: '监控' },
  { id: 'versions', label: '版本与升级' },
  { id: 'diagnostics', label: '诊断' },
  { id: 'online', label: '在线用户' },
]

const validTabIds = new Set(tabs.map((t) => t.id))
const activeTab = ref(
  typeof route.query.tab === 'string' && validTabIds.has(route.query.tab) ? route.query.tab : 'overview',
)

watch(activeTab, (tab) => {
  if (route.query.tab !== tab) {
    void router.replace({ query: { ...route.query, tab } })
  }
})

watch(
  () => route.query.tab,
  (tab) => {
    if (typeof tab === 'string' && validTabIds.has(tab) && tab !== activeTab.value) {
      activeTab.value = tab
    }
  },
)

useAdminBreadcrumbs(
  computed(() => [{ text: server.value?.name || `服务器 #${serverId.value}` }]),
)

const { goAfterSave } = usePageBack('/admin/servers')

const offline = computed(() => (server.value?.status ?? 0) !== 1)

const headerDescription = computed(() => {
  const s = server.value
  if (!s) return ''
  const parts: string[] = []
  if (s.host) parts.push(s.host)
  if (s.location) parts.push(s.location)
  const expiry = getExpiryStatus(s.expire_at)
  if (expiry) parts.push(`到期 ${formatExpireDate(s.expire_at)}（${expiry.text}）`)
  return parts.join('，')
})

const comm = computed(() => (server.value ? onlineChip(server.value) : null))
const xray = computed(() => (server.value ? xrayChip(server.value) : null))
const pushChip = computed(() => (server.value ? pushStateChip(server.value) : null))
const pushSummary = computed(() => {
  if (!server.value) return ''
  return offline.value ? '离线前最后一次上报' : pushStateSummary(server.value)
})

const summaryItems: KeyValuePair[] = [
  { key: 'comm', label: '通信状态' },
  { key: 'xray', label: 'Xray 进程' },
  { key: 'push', label: '配置同步' },
  { key: 'inbounds', label: '托管入站' },
]

const actionItems = computed<ButtonDropdownItem[]>(() => [
  { id: 'push_config', text: '推送配置', disabled: offline.value },
  { id: 'restart_xray', text: '重启 Xray', disabled: offline.value },
  { id: 'reset_secret', text: '重置通信密钥' },
  { id: 'delete', text: '删除服务器' },
])

function fmtTime(t: string | null | undefined) {
  if (!t) return '—'
  return formatDateTime(t, '—')
}

async function loadServer() {
  if (!serverId.value) {
    notFound.value = true
    loading.value = false
    return
  }
  try {
    const { data } = await getServers()
    if (data.code === 0) {
      const found = data.data.items.find((s) => s.id === serverId.value) ?? null
      server.value = found
      notFound.value = !found
    }
  } catch (e) {
    toast.error(errMsg(e, '加载服务器信息失败'))
  } finally {
    loading.value = false
  }
}

async function loadInbounds() {
  if (!serverId.value) return
  inboundsLoading.value = true
  try {
    const { data } = await getInbounds(serverId.value)
    if (data.code === 0) inbounds.value = data.data.items
  } catch {
    /* 摘要加载失败不打扰 */
  } finally {
    inboundsLoading.value = false
  }
}

async function loadLiveStatus() {
  if (!server.value || offline.value) {
    statusData.value = null
    return
  }
  statusLoading.value = true
  try {
    const { data } = await runServerCommand<CommandResult>({ ids: [server.value.id], type: 'get_status' })
    statusData.value = data.data
  } catch {
    statusData.value = null
  } finally {
    statusLoading.value = false
  }
}

async function refreshAll() {
  refreshing.value = true
  try {
    await loadServer()
    await Promise.all([loadInbounds(), loadLiveStatus()])
  } finally {
    refreshing.value = false
  }
}

watch(
  serverId,
  async () => {
    loading.value = true
    notFound.value = false
    server.value = null
    inbounds.value = []
    statusData.value = null
    await loadServer()
    if (server.value) {
      await Promise.all([loadInbounds(), loadLiveStatus()])
    }
  },
  { immediate: true },
)

function goInbounds() {
  if (!server.value) return
  void router.push({ path: '/admin/nodes', query: { server_id: server.value.id } })
}

// 轻量弹窗：展示重置后的新通信凭据
const secretModalVisible = ref(false)
const secretInfo = ref<{ node_id: string; secret: string; install_cmd?: string } | null>(null)

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

async function handleAction(detail: ButtonDropdownItemClickDetail) {
  if (!server.value) return
  const s = server.value

  if (detail.id === 'push_config') {
    try {
      const { data } = await runServerCommand<CommandResult>({ ids: [s.id], type: 'push_config' })
      if (data.code === 0) {
        if (data.data?.ok === false) {
          toast.error(data.data.error || '配置推送失败')
        } else {
          toast.success('配置已推送至服务器')
        }
        void loadServer()
      } else {
        toast.error(data.message)
      }
    } catch (e) {
      toast.error(errMsg(e, '推送失败'))
    }
    return
  }

  if (detail.id === 'restart_xray') {
    try {
      await messageBox.confirm(`确认重启服务器「${s.name}」的 Xray 进程？当前活跃连接会短暂中断。`, '重启 Xray', {
        type: 'warning',
      })
    } catch {
      return
    }
    try {
      const { data } = await runServerCommand({ ids: [s.id], type: 'restart_xray' })
      if (data.code === 0) {
        toast.success('重启指令已下发')
        void refreshAll()
      } else {
        toast.error(data.message)
      }
    } catch (e) {
      toast.error(errMsg(e, '重启失败'))
    }
    return
  }

  if (detail.id === 'reset_secret') {
    try {
      await messageBox.confirm(
        `确认重置服务器「${s.name}」的密钥？旧密钥立即失效，需在服务器 Agent 配置（/etc/xray-agent/config.yml）中更新。`,
        '重置通信密钥',
        { type: 'warning' },
      )
    } catch {
      return
    }
    try {
      const { data } = await resetServerSecret(s.id)
      if (data.code === 0) {
        secretInfo.value = {
          node_id: data.data.node_id,
          secret: data.data.secret,
          install_cmd: data.data.install_cmd,
        }
        secretModalVisible.value = true
        toast.success('密钥已重置')
      } else {
        toast.error(data.message)
      }
    } catch (e) {
      toast.error(errMsg(e, '重置失败'))
    }
    return
  }

  if (detail.id === 'delete') {
    try {
      await messageBox.confirm(
        `确认删除服务器「${s.name}」？该服务器将从列表与拓扑中移除，关联的入站、待推送配置与上报数据一并清除，Agent 将无法再连接。历史流量仍保留在统计中并标注「已删除」。`,
        '删除服务器',
        { type: 'error' },
      )
    } catch {
      return
    }
    try {
      const { data } = await deleteServer(s.id)
      if (data.code === 0) {
        toast.success('已删除')
        void router.replace('/admin/servers')
      } else {
        toast.error(data.message)
      }
    } catch (e) {
      toast.error(errMsg(e, '删除失败'))
    }
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="detail-loading">
      <CsSpinner size="large" />
    </div>

    <CsContainer v-else-if="notFound || !server">
      <CsEmpty description="未找到该服务器，可能已被删除">
        <CsButton @click="router.push('/admin/servers')">返回服务器列表</CsButton>
      </CsEmpty>
    </CsContainer>

    <CsSpaceBetween v-else size="l">
      <!-- 页头：遵循 AWS Details page with tabs 规范 -->
      <div>
        <PageBackButton fallback="/admin/servers" fallback-label="返回服务器管理" />
        <CsHeader variant="h1" :description="headerDescription || undefined">
          {{ server.name }}
          <template #actions>
            <CsSpaceBetween direction="horizontal" size="xs">
              <CsButton icon-name="refresh" :loading="refreshing" @click="refreshAll">刷新</CsButton>
              <CsButtonDropdown :items="actionItems" @item-click="handleAction">操作</CsButtonDropdown>
            </CsSpaceBetween>
          </template>
        </CsHeader>
      </div>

      <!-- 持久化顶部摘要 Container：切换任何 Tab 都保持可见 -->
      <CsContainer header="运行状态">
        <CsSpaceBetween size="m">
          <CsKeyValuePairs :items="summaryItems" :columns="4">
            <template #value="{ item }">
              <div v-if="item.key === 'comm' && comm" class="summary-stack">
                <CsTooltip :content="comm.tip">
                  <CsStatusIndicator :type="indicatorTypeOf(comm.color)" :text="comm.text" />
                </CsTooltip>
                <span class="summary-sub">最后心跳 {{ fmtTime(server.last_seen_at) }}</span>
              </div>
              <CsTooltip v-else-if="item.key === 'xray' && xray" :content="xray.tip">
                <CsBadge :color="xray.color">{{ xray.text }}</CsBadge>
              </CsTooltip>
              <div v-else-if="item.key === 'push' && pushChip" class="summary-stack">
                <CsTooltip :content="pushChip.tip">
                  <CsBadge :color="pushChip.color">{{ pushChip.text }}</CsBadge>
                </CsTooltip>
                <span class="summary-sub">{{ pushSummary }}</span>
              </div>
              <span v-else-if="item.key === 'inbounds'" class="summary-inbounds">
                <span class="summary-metric">{{ inboundsLoading ? '…' : inbounds.length }}</span>
                <span class="summary-unit">个</span>
                <CsButton variant="inline-link" @click="goInbounds">前往管理</CsButton>
              </span>
            </template>
          </CsKeyValuePairs>

          <CsAlert
            v-if="server.xray_last_error"
            :type="server.xray_state === 'failed' ? 'error' : 'warning'"
            :header="server.xray_state === 'failed' ? 'Xray 启动失败' : '上次启动警告'"
          >
            {{ server.xray_last_error }}
            <template v-if="server.xray_failures">（连续失败 {{ server.xray_failures }} 次，最后尝试 {{ fmtTime(server.xray_error_at) }}）</template>
            <template v-if="server.xray_state === 'failed'">（已停止重试，可尝试重启 Xray）</template>
          </CsAlert>

          <CsAlert v-if="server.config_drift" type="error" header="磁盘偏离">
            服务器磁盘配置与主控不一致。磁盘哈希 {{ (server.xray_disk_hash || '').slice(0, 12) || '未上报' }}…，
            重新推送配置即可对齐。
          </CsAlert>

          <CsAlert
            v-if="server.config_status === 'pending' && server.push_error"
            type="warning"
            header="推送失败"
          >
            {{ server.push_error }}（已重试 {{ server.push_attempts || 0 }} 次，最后尝试 {{ fmtTime(server.push_last_try_at) }}）
          </CsAlert>
        </CsSpaceBetween>
      </CsContainer>

      <!-- 主体分任务页签（One tab, one task） -->
      <CsTabs v-model="activeTab" :tabs="tabs">
        <div v-show="activeTab === 'overview'">
          <ServerOverviewTab
            :server="server"
            :status-data="statusData"
            :status-loading="statusLoading"
            @saved="refreshAll"
            @config-saved="goAfterSave"
          />
        </div>
        <div v-show="activeTab === 'metrics'">
          <ServerMetricsTab
            :server-id="server.id"
            :active="activeTab === 'metrics'"
          />
        </div>
        <div v-show="activeTab === 'versions'">
          <ServerVersionsTab
            :server="server"
            :active="activeTab === 'versions'"
            @changed="refreshAll"
          />
        </div>
        <div v-show="activeTab === 'diagnostics'">
          <ServerDiagnosticsTab
            :server="server"
            :active="activeTab === 'diagnostics'"
          />
        </div>
        <div v-if="activeTab === 'online'">
          <OnlineUsersPanel :server-id="server.id" boxed />
        </div>
      </CsTabs>
    </CsSpaceBetween>

    <!-- 轻量弹窗：新密钥仅展示一次 -->
    <CsModal v-model:visible="secretModalVisible" header="新的通信凭据" size="medium">
      <CsSpaceBetween v-if="secretInfo" size="m">
        <CsAlert type="success" header="密钥已重置">
          请立即复制并更新服务器 <code>/etc/xray-agent/config.yml</code> 后重启 Agent，关闭窗口后密钥不再明文显示。
        </CsAlert>
        <CsKeyValuePairs
          :columns="1"
          :items="[
            { key: 'node_id', label: 'Node ID', value: secretInfo.node_id },
            { key: 'secret', label: 'Secret', value: secretInfo.secret },
            ...(secretInfo.install_cmd ? [{ key: 'install_cmd', label: '一键重装命令', value: secretInfo.install_cmd }] : []),
          ]"
        >
          <template #value="{ item }">
            <div class="secret-copy-row">
              <code class="secret-code">{{ item.value }}</code>
              <CsButton
                variant="inline-icon"
                icon-name="copy"
                :aria-label="`复制 ${item.label}`"
                @click="copyText(String(item.value ?? ''), item.label)"
              />
            </div>
          </template>
        </CsKeyValuePairs>
      </CsSpaceBetween>
      <template #footer>
        <CsButton variant="primary" @click="secretModalVisible = false">我已保存</CsButton>
      </template>
    </CsModal>
  </CsPage>
</template>

<style scoped lang="scss">
.detail-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}

.summary-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.summary-sub {
  font-size: 12px;
  line-height: 1.4;
  color: var(--color-text-body-secondary-66ygbb, #656871);
  font-variant-numeric: tabular-nums;
}

.summary-inbounds {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
}

.summary-metric {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.summary-unit {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.secret-copy-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.secret-code {
  font-family: var(--x-font-mono);
  font-size: 12px;
  word-break: break-all;
}
</style>
