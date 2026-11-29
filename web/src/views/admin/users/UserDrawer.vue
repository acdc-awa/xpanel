<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import {
  CsAlert,
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsDrawer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsInput,
  CsInputNumber,
  CsKeyValuePairs,
  CsLoading,
  CsModal,
  CsProgressBar,
  CsSegmentedControl,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsStatusIndicator,
  messageBox,
  toast,
  CsToggle,
  type KeyValuePair,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  createUser,
  deleteUser,
  getUser,
  getUserSubscribeToken,
  resetUserSubscribeToken,
  resetUserTraffic,
  toggleUser,
  updateUser,
  type AdminUser,
  type PermissionGroup,
  type Plan,
} from '@/api/admin'
import { adjustUserBalance } from '@/api/gift_card'
import { errMsg } from '@/api/http'
import { buildSubscribeUrl } from '@/config/site'
import { useAuthStore } from '@/stores/auth'
import { useSiteStore } from '@/stores/site'
import { formatBytes, formatMoney } from '@/utils/format'
import { formatDateTime } from '@/utils/timezone'

const props = defineProps<{
  visible: boolean
  mode: 'create' | 'edit'
  userId?: number | null
  plans: Plan[]
  permissionGroups: PermissionGroup[]
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
  (e: 'deleted'): void
  (e: 'updated'): void
}>()

const authStore = useAuthStore()
const siteStore = useSiteStore()

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v),
})

const user = ref<AdminUser | null>(null)
const loading = ref(false)
const notFound = ref(false)
const saving = ref(false)
const toggling = ref(false)
const deleting = ref(false)
const createdResult = ref<{ uuid: string; email: string } | null>(null)

let loadSeq = 0

const isSelf = computed(() => Boolean(user.value && user.value.id === (authStore.user?.id ?? 0)))

const drawerHeader = computed(() => {
  if (props.mode === 'create') {
    return createdResult.value ? '用户已创建' : '新增用户'
  }
  if (user.value?.email) return `编辑用户：${user.value.email}`
  return props.userId ? `编辑用户 #${props.userId}` : '编辑用户'
})

const roleOptions: SegmentedOption[] = [
  { id: 'user', text: '普通用户' },
  { id: 'admin', text: '管理员' },
]

// ---- 编辑态表单 ----
const editForm = reactive({
  email: '',
  role: 'user' as 'admin' | 'user',
  plan_id: 0,
  permission_group_id: 0,
  expire_at: '',
  password: '',
  remark: '',
  auto_renew_expire: false,
  auto_renew_exhaust: false,
})
const editErrors = reactive({ email: '', form: '' })

// ---- 新建态表单 ----
const createForm = reactive({
  email: '',
  password: '',
  plan_id: 0,
  permission_group_id: 0,
  expire_at: '',
  remark: '',
})
const createErrors = reactive({ email: '', password: '', form: '' })

const planOptions = computed(() => [
  { label: '无套餐', value: 0 },
  ...props.plans.map((p) => ({ label: p.name, value: p.id })),
])

const editCurrentPlan = computed(() =>
  editForm.plan_id ? props.plans.find((p) => p.id === editForm.plan_id) || null : null,
)

const editInheritedGroupName = computed(() => {
  const gid = editCurrentPlan.value?.permission_group_id
  if (!gid) return '未分配权限组'
  return props.permissionGroups.find((g) => g.id === gid)?.name || `权限组 #${gid}`
})

const editGroupOptions = computed(() => [
  { label: `继承套餐默认（${editInheritedGroupName.value}）`, value: 0 },
  ...props.permissionGroups.map((g) => ({ label: g.name, value: g.id })),
])

const createGroupOptions = computed(() => [
  { label: '跟随套餐', value: 0 },
  ...props.permissionGroups.map((g) => ({ label: g.name, value: g.id })),
])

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

function populateEditForm(u: AdminUser) {
  editForm.email = u.email || ''
  editForm.role = u.role === 'admin' ? 'admin' : 'user'
  editForm.plan_id = u.plan_id || 0
  editForm.permission_group_id = u.permission_group_id || 0
  editForm.expire_at = u.expire_at || ''
  editForm.password = ''
  editForm.remark = u.remark || ''
  editForm.auto_renew_expire = Boolean(u.auto_renew_expire)
  editForm.auto_renew_exhaust = Boolean(u.auto_renew_exhaust)
  editErrors.email = ''
  editErrors.form = ''
}

function resetCreateForm() {
  createForm.email = ''
  createForm.password = ''
  createForm.plan_id = 0
  createForm.permission_group_id = 0
  createForm.expire_at = ''
  createForm.remark = ''
  createErrors.email = ''
  createErrors.password = ''
  createErrors.form = ''
  createdResult.value = null
}

async function loadUser(id: number) {
  const seq = ++loadSeq
  loading.value = true
  notFound.value = false
  try {
    const { data } = await getUser(id)
    if (seq !== loadSeq) return
    if (data.code === 0 && data.data.user) {
      user.value = data.data.user
      populateEditForm(data.data.user)
    } else {
      user.value = null
      notFound.value = true
    }
  } catch {
    if (seq !== loadSeq) return
    user.value = null
    notFound.value = true
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function addQuickExpire(target: 'edit' | 'create', days: number) {
  const current = target === 'edit' ? editForm.expire_at : createForm.expire_at
  const base = current ? new Date(current) : new Date()
  const start = base.getTime() < Date.now() ? new Date() : base
  start.setDate(start.getDate() + days)
  const iso = start.toISOString()
  if (target === 'edit') editForm.expire_at = iso
  else createForm.expire_at = iso
}

function clearExpire(target: 'edit' | 'create') {
  if (target === 'edit') editForm.expire_at = ''
  else createForm.expire_at = ''
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制到剪贴板`)
  } catch {
    toast.warning('复制失败，请手动复制')
  }
}

async function saveEdit() {
  if (!user.value) return
  const trimmedEmail = editForm.email.trim()
  editErrors.email = ''
  editErrors.form = ''
  if (!trimmedEmail) {
    editErrors.email = '请填写登录邮箱'
    editErrors.form = '请检查表单填写项'
    return
  }
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
    editErrors.email = '请输入有效的邮箱地址'
    editErrors.form = '请输入有效的邮箱地址'
    return
  }

  saving.value = true
  try {
    const { data } = await updateUser(user.value.id, {
      email: trimmedEmail,
      role: editForm.role,
      plan_id: editForm.plan_id,
      permission_group_id: editForm.permission_group_id,
      expire_at: editForm.expire_at || null,
      password: editForm.password.trim() || undefined,
      remark: editForm.remark,
      auto_renew_expire: editForm.auto_renew_expire,
      auto_renew_exhaust: editForm.auto_renew_exhaust,
    })
    if (data.code === 0) {
      toast.success('用户配置已更新')
      visibleModel.value = false
      emit('saved')
      return
    }
    editErrors.form = data.message || '保存失败'
  } catch (e) {
    editErrors.form = errMsg(e, '保存失败')
  } finally {
    saving.value = false
  }
}

async function submitCreate() {
  const email = createForm.email.trim()
  createErrors.email = ''
  createErrors.password = ''
  createErrors.form = ''
  if (!email) {
    createErrors.email = '请填写邮箱'
    createErrors.form = '请填写邮箱与密码'
    return
  }
  if (!createForm.password) {
    createErrors.password = '请填写初始密码'
    createErrors.form = '请填写邮箱与密码'
    return
  }

  saving.value = true
  try {
    const { data } = await createUser({
      email,
      password: createForm.password,
      plan_id: createForm.plan_id || undefined,
      permission_group_id: createForm.permission_group_id || undefined,
      expire_at: createForm.expire_at || undefined,
      remark: createForm.remark.trim() || undefined,
    })
    if (data.code === 0) {
      createdResult.value = { uuid: data.data.uuid, email: data.data.email }
      toast.success('用户已创建')
      emit('saved')
    } else {
      createErrors.form = data.message || '创建失败'
    }
  } catch (e) {
    createErrors.form = errMsg(e, '创建失败')
  } finally {
    saving.value = false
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
      emit('updated')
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
      emit('updated')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '重置订阅地址失败'))
  } finally {
    subInfoResetting.value = false
  }
}

// ---- 快捷运维动作 ----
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
      emit('updated')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '重置失败'))
  }
}

async function doToggle() {
  if (!user.value || isSelf.value) return
  toggling.value = true
  try {
    const { data } = await toggleUser(user.value.id)
    if (data.code === 0) {
      toast.success(data.message)
      user.value.status = user.value.status === 1 ? 0 : 1
      emit('updated')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '操作失败'))
  } finally {
    toggling.value = false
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
  deleting.value = true
  try {
    const { data } = await deleteUser(user.value.id)
    if (data.code === 0) {
      toast.success('用户已删除')
      visibleModel.value = false
      emit('deleted')
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除失败'))
  } finally {
    deleting.value = false
  }
}

watch(
  () => [props.visible, props.mode, props.userId] as const,
  ([vis, mode, uid]) => {
    if (!vis) {
      adjustOpen.value = false
      subInfoOpen.value = false
      return
    }
    if (mode === 'create') {
      user.value = null
      notFound.value = false
      loading.value = false
      resetCreateForm()
      return
    }
    createdResult.value = null
    if (uid && uid > 0) {
      void loadUser(uid)
    } else {
      user.value = null
      notFound.value = true
      loading.value = false
    }
  },
  { immediate: true },
)
</script>

<template>
  <CsDrawer
    v-model:visible="visibleModel"
    :header="drawerHeader"
    :size="580"
    mode="docked"
  >
    <!-- ========== 新建用户 ========== -->
    <template v-if="mode === 'create'">
      <CsSpaceBetween v-if="createdResult" size="m">
        <CsAlert type="success" header="用户创建成功">
          UUID 已生成，用户购买套餐或由管理员分配权限组后即可连接节点。
        </CsAlert>
        <CsContainer header="账号凭据">
          <CsKeyValuePairs
            :columns="1"
            :items="[
              { key: 'email', label: '登录邮箱', value: createdResult.email },
              { key: 'uuid', label: '连接凭据（UUID）', value: createdResult.uuid },
            ]"
          >
            <template #value="{ item }">
              <span v-if="item.key === 'uuid'" class="inline-action-val">
                <code class="uuid-mono">{{ item.value }}</code>
                <CsButton
                  variant="inline-icon"
                  icon-name="copy"
                  aria-label="复制 UUID"
                  @click="copyText(createdResult.uuid, 'UUID')"
                />
              </span>
              <span v-else>{{ item.value }}</span>
            </template>
          </CsKeyValuePairs>
        </CsContainer>
      </CsSpaceBetween>

      <CsForm v-else :error-text="createErrors.form || undefined" @submit="submitCreate">
        <CsSpaceBetween size="m">
          <CsFormField label="登录邮箱" required :error-text="createErrors.email" stretch>
            <CsInput v-model="createForm.email" placeholder="user@example.com" clearable />
          </CsFormField>

          <CsFormField label="初始密码" required :error-text="createErrors.password" constraint-text="至少 8 位" stretch>
            <CsInput v-model="createForm.password" type="password" show-password placeholder="至少 8 位" />
          </CsFormField>

          <CsColumnLayout :columns="2">
            <CsFormField label="初始套餐（选填）" stretch>
              <CsSelect
                :model-value="createForm.plan_id"
                :options="planOptions"
                placeholder="选择套餐"
                @update:model-value="(v: string | number | (string | number)[] | '') => (createForm.plan_id = Number(v) || 0)"
              />
            </CsFormField>
            <CsFormField label="权限组（选填）" stretch>
              <CsSelect
                :model-value="createForm.permission_group_id"
                :options="createGroupOptions"
                placeholder="跟随套餐"
                @update:model-value="(v: string | number | (string | number)[] | '') => (createForm.permission_group_id = Number(v) || 0)"
              />
            </CsFormField>
          </CsColumnLayout>

          <CsFormField label="到期时间（选填）" constraint-text="留空表示永不过期" stretch>
            <CsSpaceBetween size="xs">
              <CsDatePicker
                v-model="createForm.expire_at"
                type="datetime"
                placeholder="留空表示永不过期"
                value-format="YYYY-MM-DDTHH:mm:ssZ"
              />
              <CsSpaceBetween direction="horizontal" size="xs">
                <CsButton @click="addQuickExpire('create', 30)">+1 个月</CsButton>
                <CsButton @click="addQuickExpire('create', 90)">+1 季度</CsButton>
                <CsButton @click="addQuickExpire('create', 180)">+半年</CsButton>
                <CsButton @click="addQuickExpire('create', 365)">+1 年</CsButton>
                <CsButton @click="clearExpire('create')">清空</CsButton>
              </CsSpaceBetween>
            </CsSpaceBetween>
          </CsFormField>

          <CsFormField label="管理备注（选填）" stretch>
            <CsInput
              v-model="createForm.remark"
              type="textarea"
              :rows="2"
              :maxlength="255"
              show-word-limit
              placeholder="仅管理员可见，如渠道来源、联系信息等"
            />
          </CsFormField>
        </CsSpaceBetween>
      </CsForm>
    </template>

    <!-- ========== 编辑用户 ========== -->
    <template v-else>
      <div v-if="loading" class="drawer-loading">
        <CsSpinner size="large" />
      </div>

      <CsEmpty v-else-if="notFound || !user" description="未找到该用户，可能已被删除" />

      <CsSpaceBetween v-else size="l">
        <!-- 1. 账户实时概览 -->
        <CsContainer header="账户概览">
          <template #actions>
            <span class="meta-caption">
              ID #{{ user.id }}<template v-if="user.created_at">，注册于 {{ formatDateTime(user.created_at, '—') }}</template>
            </span>
          </template>
          <CsKeyValuePairs :items="overviewItems" :columns="2">
            <template #value="{ item }">
              <CsStatusIndicator
                v-if="item.key === 'status'"
                :type="user.status === 1 ? 'success' : 'stopped'"
                :text="user.status === 1 ? '正常' : '已封禁'"
              />
              <span v-else-if="item.key === 'balance'" class="inline-action-val">
                <span class="metric-mono">{{ formatMoney(user.balance_cents || 0) }}</span>
                <CsButton variant="inline-link" @click="openAdjust">调整</CsButton>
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
        </CsContainer>

        <!-- 2. 可编辑表单 -->
        <CsForm :error-text="editErrors.form || undefined" @submit="saveEdit">
          <CsSpaceBetween size="l">
            <CsContainer header="账号信息">
              <CsSpaceBetween size="m">
                <CsFormField label="登录邮箱" required :error-text="editErrors.email" stretch>
                  <template #info>
                    <TipIcon
                      type="warn"
                      content="邮箱即登录账号。修改后该用户所有会话将被登出，需用新邮箱重新登录。"
                    />
                  </template>
                  <CsInput v-model="editForm.email" placeholder="user@example.com" clearable />
                </CsFormField>

                <CsFormField label="用户角色">
                  <template #info>
                    <TipIcon content="管理员拥有登录管理后台与运维配置全权（系统必须至少保留 1 名激活状态管理员）。" />
                  </template>
                  <CsSegmentedControl
                    :model-value="editForm.role"
                    :options="roleOptions"
                    label="用户角色"
                    @update:model-value="(v: string | number) => (editForm.role = v === 'admin' ? 'admin' : 'user')"
                  />
                </CsFormField>

                <CsFormField label="重置密码" constraint-text="留空表示保持原密码不变" stretch>
                  <CsInput v-model="editForm.password" type="password" show-password placeholder="输入新密码（选填）" />
                </CsFormField>

                <CsFormField label="管理备注" stretch>
                  <CsInput
                    v-model="editForm.remark"
                    :maxlength="255"
                    clearable
                    placeholder="仅管理员可见，如渠道来源、联系信息等"
                  />
                </CsFormField>
              </CsSpaceBetween>
            </CsContainer>

            <CsContainer header="套餐与权限">
              <template #info>
                <TipIcon content="用户节点权限由「生效权限组」决定（优先使用管理员指定的独立权限组，未指定时继承当前有效套餐的权限组；未分配权限组的用户无法连接任何节点）。" />
              </template>

              <CsSpaceBetween size="m">
                <CsColumnLayout :columns="2">
                  <CsFormField label="绑定套餐" stretch>
                    <CsSelect
                      :model-value="editForm.plan_id"
                      :options="planOptions"
                      placeholder="选择套餐"
                      @update:model-value="(v: string | number | (string | number)[] | '') => (editForm.plan_id = Number(v) || 0)"
                    />
                  </CsFormField>

                  <CsFormField label="所属权限组（覆盖默认）" stretch>
                    <CsSelect
                      :model-value="editForm.permission_group_id"
                      :options="editGroupOptions"
                      @update:model-value="(v: string | number | (string | number)[] | '') => (editForm.permission_group_id = Number(v) || 0)"
                    />
                  </CsFormField>
                </CsColumnLayout>

                <CsFormField label="到期时间" constraint-text="留空表示永不过期" stretch>
                  <CsSpaceBetween size="xs">
                    <CsDatePicker
                      v-model="editForm.expire_at"
                      type="datetime"
                      placeholder="留空表示永不过期"
                      value-format="YYYY-MM-DDTHH:mm:ssZ"
                    />
                    <CsSpaceBetween direction="horizontal" size="xs">
                      <CsButton @click="addQuickExpire('edit', 30)">+1 个月</CsButton>
                      <CsButton @click="addQuickExpire('edit', 90)">+1 季度</CsButton>
                      <CsButton @click="addQuickExpire('edit', 180)">+半年</CsButton>
                      <CsButton @click="addQuickExpire('edit', 365)">+1 年</CsButton>
                      <CsButton @click="clearExpire('edit')">永久 / 清空</CsButton>
                    </CsSpaceBetween>
                  </CsSpaceBetween>
                </CsFormField>

                <CsFormField
                  label="到期自动续费"
                  description="到期时自动使用账户余额续费当前套餐，余额不足则取消套餐。"
                >
                  <CsToggle v-model="editForm.auto_renew_expire">开启到期自动续费</CsToggle>
                </CsFormField>

                <CsFormField
                  label="流量耗尽自动续费"
                  description="本周期流量用尽后自动使用账户余额续购并重置流量。"
                >
                  <CsToggle v-model="editForm.auto_renew_exhaust">开启流量耗尽自动续费</CsToggle>
                </CsFormField>
              </CsSpaceBetween>
            </CsContainer>
          </CsSpaceBetween>
        </CsForm>
      </CsSpaceBetween>
    </template>

    <!-- ========== 抽屉底部操作条 ========== -->
    <template #footer>
      <div v-if="mode === 'create'" class="drawer-footer drawer-footer--end">
        <template v-if="createdResult">
          <CsButton variant="primary" @click="visibleModel = false">完成</CsButton>
        </template>
        <template v-else>
          <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
            <CsButton :disabled="saving" @click="visibleModel = false">取消</CsButton>
            <CsButton variant="primary" :loading="saving" @click="submitCreate">创建用户</CsButton>
          </CsSpaceBetween>
        </template>
      </div>

      <div v-else-if="user && !loading && !notFound" class="drawer-footer">
        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton
            :loading="toggling"
            :disabled="isSelf || saving || deleting"
            @click="doToggle"
          >
            {{ user.status === 1 ? '封禁' : '解封' }}
          </CsButton>
          <CsButton
            v-if="user.role !== 'admin'"
            variant="danger-outline"
            icon-name="remove"
            :loading="deleting"
            :disabled="saving || toggling"
            @click="doDelete"
          >
            删除
          </CsButton>
        </CsSpaceBetween>

        <CsSpaceBetween direction="horizontal" size="xs" align-items="center">
          <CsButton :disabled="saving || deleting" @click="visibleModel = false">取消</CsButton>
          <CsButton variant="primary" :loading="saving" :disabled="deleting" @click="saveEdit">
            保存修改
          </CsButton>
        </CsSpaceBetween>
      </div>
    </template>
  </CsDrawer>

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
</template>

<style scoped lang="scss">
.drawer-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}

.meta-caption {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb, #656871);
}

.inline-action-val {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.metric-mono {
  font-size: 14px;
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

.drawer-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  inline-size: 100%;
  flex-wrap: wrap;
}

.drawer-footer--end {
  justify-content: flex-end;
}

.sub-url-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}
</style>
