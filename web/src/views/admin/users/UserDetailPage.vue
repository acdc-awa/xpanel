<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsButtonDropdown,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsInputNumber,
  CsKeyValuePairs,
  CsLoading,
  CsModal,
  CsPage,
  CsProgressBar,
  CsSpaceBetween,
  CsSpinner,
  CsStatusIndicator,
  messageBox,
  toast,
  type ButtonDropdownItem,
  type ButtonDropdownItemClickDetail,
  type KeyValuePair,
} from '@acdc-awa/cloudscape-vue'
import {
  deleteUser,
  getPermissionGroups,
  getPlans,
  getUser,
  getUserSubscribeToken,
  resetUserSubscribeToken,
  resetUserTraffic,
  toggleUser,
  type AdminUser,
  type PermissionGroup,
  type Plan,
} from '@/api/admin'
import { adjustUserBalance } from '@/api/gift_card'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import PageBackButton from '@/components/base/PageBackButton.vue'
import { useAuthStore } from '@/stores/auth'
import { useSiteStore } from '@/stores/site'
import { formatBytes, formatMoney } from '@/utils/format'
import { buildSubscribeUrl } from '@/config/site'
import { formatDateTime } from '@/utils/timezone'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const siteStore = useSiteStore()

const userId = computed(() => Number(route.params.id) || 0)
const user = ref<AdminUser | null>(null)
const plans = ref<Plan[]>([])
const groups = ref<PermissionGroup[]>([])
const loading = ref(true)
const refreshing = ref(false)
const notFound = ref(false)

useAdminBreadcrumbs(
  computed(() => [{ text: user.value?.email || `用户 #${userId.value}` }]),
)

const isSelf = computed(() => Boolean(user.value && user.value.id === (authStore.user?.id ?? 0)))

const headerDescription = computed(() => {
  const u = user.value
  if (!u) return ''
  const parts = [`ID #${u.id}`, u.role === 'admin' ? '管理员' : '普通用户']
  if (u.created_at) parts.push(`注册于 ${formatDateTime(u.created_at, '—')}`)
  return parts.join('，')
})

const planName = computed(() => {
  const pid = user.value?.plan_id
  if (!pid) return '未绑定套餐'
  return plans.value.find((p) => p.id === pid)?.name || `套餐 #${pid}`
})

const groupNameById = (gid?: number) => {
  if (!gid) return '未分配权限组'
  return groups.value.find((g) => g.id === gid)?.name || `权限组 #${gid}`
}

const effectiveGroupLabel = computed(() => {
  const u = user.value
  if (!u) return '—'
  if (u.permission_group_id) {
    return `${groupNameById(u.permission_group_id)}（独立覆盖）`
  }
  if (u.effective_group_id) {
    return `${groupNameById(u.effective_group_id)}（继承自套餐）`
  }
  return '未分配权限组'
})

const usagePercent = computed(() => {
  const u = user.value
  if (!u || !u.total_bytes) return 0
  return Math.min(100, Math.round((u.used_bytes / u.total_bytes) * 100))
})

const overviewItems: KeyValuePair[] = [
  { key: 'status', label: '账号状态' },
  { key: 'balance', label: '账户余额' },
  { key: 'traffic', label: '套餐用量' },
  { key: 'uuid', label: '连接凭据（UUID）' },
]

const configItems = computed<KeyValuePair[]>(() => {
  const u = user.value
  if (!u) return []
  return [
    { key: 'role', label: '用户角色', value: u.role === 'admin' ? '管理员' : '普通用户' },
    { key: 'plan', label: '绑定套餐', value: planName.value },
    { key: 'group', label: '生效权限组', value: effectiveGroupLabel.value },
    { key: 'expire', label: '到期时间', value: u.expire_at ? formatDateTime(u.expire_at, '—') : '永不过期' },
    { key: 'renew_expire', label: '到期自动续费', value: u.auto_renew_expire ? '已开启' : '未开启' },
    { key: 'renew_exhaust', label: '流量耗尽自动续费', value: u.auto_renew_exhaust ? '已开启' : '未开启' },
    { key: 'remark', label: '管理备注', value: u.remark || '—' },
  ]
})

const actionItems = computed<ButtonDropdownItem[]>(() => {
  const u = user.value
  if (!u) return []
  const items: ButtonDropdownItem[] = [
    { id: 'adjust_balance', text: '调整余额' },
    { id: 'subscribe', text: '查看 / 重置订阅' },
    { id: 'reset_traffic', text: '重置流量' },
    { id: 'toggle', text: u.status === 1 ? '封禁用户' : '解封用户', disabled: isSelf.value },
  ]
  if (u.role !== 'admin') {
    items.push({ id: 'delete', text: '删除用户' })
  }
  return items
})

async function loadAux() {
  try {
    const [pRes, gRes] = await Promise.all([getPlans(), getPermissionGroups()])
    if (pRes.data.code === 0) plans.value = pRes.data.data.items
    if (gRes.data.code === 0) groups.value = gRes.data.data.items
  } catch {
    /* 辅助列表失败不阻塞详情 */
  }
}

async function loadUser() {
  if (!userId.value) {
    notFound.value = true
    loading.value = false
    return
  }
  try {
    const { data } = await getUser(userId.value)
    if (data.code === 0 && data.data.user) {
      user.value = data.data.user
      notFound.value = false
    } else {
      user.value = null
      notFound.value = true
    }
  } catch {
    user.value = null
    notFound.value = true
  } finally {
    loading.value = false
  }
}

async function refreshAll() {
  refreshing.value = true
  try {
    await Promise.all([loadUser(), loadAux()])
  } finally {
    refreshing.value = false
  }
}

watch(
  userId,
  async () => {
    loading.value = true
    notFound.value = false
    user.value = null
    await Promise.all([loadUser(), loadAux()])
  },
  { immediate: true },
)

function goEdit() {
  if (!user.value) return
  void router.push({ name: 'admin.user-edit', params: { id: user.value.id } })
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制到剪贴板`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

// ---- 轻量弹窗 1：调整余额 ----
const adjustOpen = ref(false)
const adjustForm = reactive({ delta_yuan: 0, remark: '' })
const adjusting = ref(false)

function openAdjust() {
  adjustForm.delta_yuan = 0
  adjustForm.remark = ''
  adjustOpen.value = true
}

async function submitAdjust() {
  if (!user.value) return
  if (adjustForm.delta_yuan === 0) {
    toast.warning('变动金额不能为 0')
    return
  }
  adjusting.value = true
  try {
    const { data } = await adjustUserBalance(user.value.id, {
      amount_cents: Math.round(adjustForm.delta_yuan * 100),
      remark: adjustForm.remark || undefined,
    })
    if (data.code === 0) {
      toast.success('余额调整成功')
      adjustOpen.value = false
      user.value.balance_cents = data.data.new_balance
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '调整余额失败'))
  } finally {
    adjusting.value = false
  }
}

// ---- 轻量弹窗 2：订阅信息 ----
const subInfoOpen = ref(false)
const subInfoToken = ref('')
const subInfoLoading = ref(false)
const subInfoResetting = ref(false)

const subInfoUrl = computed(() =>
  subInfoToken.value ? buildSubscribeUrl(subInfoToken.value, siteStore.subscribeUrl, siteStore.subscribePath) : '',
)

async function openSubscribeInfo() {
  if (!user.value) return
  subInfoToken.value = ''
  subInfoOpen.value = true
  subInfoLoading.value = true
  try {
    const { data } = await getUserSubscribeToken(user.value.id)
    if (data.code === 0) {
      subInfoToken.value = data.data.subscribe_token
    } else {
      toast.error(data.message)
      subInfoOpen.value = false
    }
  } catch (e) {
    toast.error(errMsg(e, '获取订阅信息失败'))
    subInfoOpen.value = false
  } finally {
    subInfoLoading.value = false
  }
}

async function doResetSubscribeToken() {
  if (!user.value) return
  try {
    await messageBox.confirm(
      '重置后该用户的原订阅地址及连接密钥（UUID）将立即失效，在线服务器将实时断开旧凭据连接。确定重置？',
      '重置订阅地址',
      { type: 'warning', confirmButtonText: '重置', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  subInfoResetting.value = true
  try {
    const { data } = await resetUserSubscribeToken(user.value.id)
    if (data.code === 0) {
      subInfoToken.value = data.data.subscribe_token
      if (data.data.uuid) user.value.uuid = data.data.uuid
      toast.success('订阅地址及连接密钥已重置')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '重置订阅地址失败'))
  } finally {
    subInfoResetting.value = false
  }
}

async function doResetTraffic() {
  if (!user.value) return
  try {
    await messageBox.confirm(
      `确认重置「${user.value.email}」的流量周期？重置后其已用流量清零并重新计算限额。`,
      '重置流量',
      { type: 'warning' },
    )
  } catch {
    return
  }
  try {
    const { data } = await resetUserTraffic(user.value.id)
    if (data.code === 0) {
      toast.success('流量已重置')
      user.value.used_bytes = 0
      user.value.up_bytes = 0
      user.value.down_bytes = 0
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '重置失败'))
  }
}

async function doToggle() {
  if (!user.value) return
  try {
    const { data } = await toggleUser(user.value.id)
    if (data.code === 0) {
      toast.success(data.message)
      await loadUser()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  }
}

async function doDelete() {
  if (!user.value) return
  try {
    await messageBox.confirm(`确定删除用户 ${user.value.email}？该操作不可逆。`, '删除用户', {
      type: 'error',
      confirmButtonText: '删除',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  try {
    const { data } = await deleteUser(user.value.id)
    if (data.code === 0) {
      toast.success('用户已删除')
      void router.replace('/admin/users')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  }
}

function handleAction(detail: ButtonDropdownItemClickDetail) {
  if (detail.id === 'adjust_balance') openAdjust()
  else if (detail.id === 'subscribe') void openSubscribeInfo()
  else if (detail.id === 'reset_traffic') void doResetTraffic()
  else if (detail.id === 'toggle') void doToggle()
  else if (detail.id === 'delete') void doDelete()
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="detail-loading">
      <CsSpinner size="large" />
    </div>

    <CsContainer v-else-if="notFound || !user">
      <CsEmpty description="未找到该用户，可能已被删除">
        <CsButton @click="router.push('/admin/users')">返回用户列表</CsButton>
      </CsEmpty>
    </CsContainer>

    <CsSpaceBetween v-else size="l">
      <div>
        <PageBackButton fallback="/admin/users" fallback-label="返回用户管理" />
        <CsHeader variant="h1" :description="headerDescription">
          {{ user.email }}
          <template #actions>
            <CsSpaceBetween direction="horizontal" size="xs">
              <CsButton icon-name="refresh" :loading="refreshing" @click="refreshAll">刷新</CsButton>
              <CsButtonDropdown :items="actionItems" @item-click="handleAction">操作</CsButtonDropdown>
              <CsButton variant="primary" @click="goEdit">编辑</CsButton>
            </CsSpaceBetween>
          </template>
        </CsHeader>
      </div>

      <CsContainer header="账户概览">
        <CsSpaceBetween size="m">
          <CsKeyValuePairs :items="overviewItems" :columns="4">
            <template #value="{ item }">
              <CsStatusIndicator
                v-if="item.key === 'status'"
                :type="user.status === 1 ? 'success' : 'stopped'"
                :text="user.status === 1 ? '正常' : '已封禁'"
              />
              <span v-else-if="item.key === 'balance'" class="inline-action-val">
                <span class="metric-mono">{{ formatMoney(user.balance_cents || 0) }}</span>
                <CsButton variant="inline-link" @click="openAdjust">调整余额</CsButton>
              </span>
              <div v-else-if="item.key === 'traffic'" class="traffic-stack">
                <span class="inline-action-val">
                  <span class="metric-mono">
                    {{ formatBytes(user.used_bytes) }} / {{ user.total_bytes ? formatBytes(user.total_bytes) : '不限' }}
                  </span>
                  <CsButton variant="inline-link" @click="doResetTraffic">重置</CsButton>
                </span>
                <CsProgressBar
                  v-if="user.total_bytes > 0"
                  :value="usagePercent"
                  :bar-height="6"
                  hide-text
                  :aria-label="`套餐流量已用 ${usagePercent}%`"
                />
              </div>
              <span v-else-if="item.key === 'uuid'" class="inline-action-val">
                <code class="uuid-mono">{{ user.uuid || '—' }}</code>
                <CsButton
                  v-if="user.uuid"
                  variant="inline-icon"
                  icon-name="copy"
                  aria-label="复制 UUID"
                  @click="copyText(user.uuid, 'UUID')"
                />
                <CsButton variant="inline-link" @click="openSubscribeInfo">订阅地址</CsButton>
              </span>
            </template>
          </CsKeyValuePairs>
        </CsSpaceBetween>
      </CsContainer>

      <CsContainer header="套餐与权限">
        <CsKeyValuePairs :items="configItems" :columns="3">
          <template #value="{ item }">
            <CsBadge v-if="item.key === 'role'" :color="user.role === 'admin' ? 'blue' : 'grey'">
              {{ item.value }}
            </CsBadge>
            <span v-else>{{ item.value }}</span>
          </template>
        </CsKeyValuePairs>
      </CsContainer>
    </CsSpaceBetween>

    <!-- 轻量弹窗：调整余额 -->
    <CsModal v-model:visible="adjustOpen" header="调整用户余额" size="small" :close-on-click-overlay="false">
      <CsForm @submit="submitAdjust">
        <CsSpaceBetween size="m">
          <CsKeyValuePairs
            :columns="2"
            :items="[
              { key: 'email', label: '用户', value: user?.email || '—' },
              { key: 'balance', label: '当前余额', value: formatMoney(user?.balance_cents || 0) },
            ]"
          />
          <CsFormField label="变动金额（元）" constraint-text="正数为增加余额，负数为扣减余额" stretch>
            <CsInputNumber v-model="adjustForm.delta_yuan" :step="10" :precision="2" placeholder="输入金额" />
          </CsFormField>
          <CsFormField label="备注（选填）" stretch>
            <CsInput v-model="adjustForm.remark" placeholder="如 线下充值 / 退款扣回" clearable />
          </CsFormField>
        </CsSpaceBetween>
      </CsForm>
      <template #footer>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton @click="adjustOpen = false">取消</CsButton>
          <CsButton variant="primary" :loading="adjusting" @click="submitAdjust">确认调整</CsButton>
        </CsSpaceBetween>
      </template>
    </CsModal>

    <!-- 轻量弹窗：订阅信息 -->
    <CsModal v-model:visible="subInfoOpen" header="订阅信息" size="medium">
      <CsLoading :loading="subInfoLoading">
        <CsSpaceBetween size="m">
          <CsAlert type="info">
            重置订阅地址会同步轮换连接密钥（UUID），原订阅链接与在线连接将立即失效。
          </CsAlert>
          <CsKeyValuePairs
            :columns="1"
            :items="[
              { key: 'email', label: '用户', value: user?.email || '—' },
              { key: 'url', label: '订阅地址', value: subInfoUrl || '—' },
            ]"
          >
            <template #value="{ item }">
              <div v-if="item.key === 'url'" class="sub-url-row">
                <code class="uuid-mono">{{ item.value }}</code>
                <CsButton
                  v-if="subInfoUrl"
                  variant="inline-icon"
                  icon-name="copy"
                  aria-label="复制订阅地址"
                  @click="copyText(subInfoUrl, '订阅地址')"
                />
              </div>
              <span v-else>{{ item.value }}</span>
            </template>
          </CsKeyValuePairs>
        </CsSpaceBetween>
      </CsLoading>
      <template #footer-left>
        <CsButton variant="danger-outline" :loading="subInfoResetting" @click="doResetSubscribeToken">
          重置订阅与密钥
        </CsButton>
      </template>
      <template #footer>
        <CsButton @click="subInfoOpen = false">关闭</CsButton>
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

.inline-action-val {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.metric-mono {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--color-text-body-default-b2us04, #0f141a);
}

.traffic-stack {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.uuid-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  word-break: break-all;
}

.sub-url-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}
</style>
