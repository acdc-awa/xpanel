<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  CsButton,
  CsColumnLayout,
  CsContainer,
  CsDatePicker,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsPage,
  CsSegmentedControl,
  CsSelect,
  CsSpaceBetween,
  CsSpinner,
  CsToggle,
  toast,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import TipIcon from '@/components/base/TipIcon.vue'
import {
  getPermissionGroups,
  getPlans,
  getUser,
  updateUser,
  type AdminUser,
  type PermissionGroup,
  type Plan,
} from '@/api/admin'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'

const route = useRoute()
const router = useRouter()

const userId = computed(() => Number(route.params.id) || 0)
const detailRoute = () => ({ name: 'admin.user-detail', params: { id: userId.value } })
const { goBack, goAfterSave } = usePageBack(detailRoute)
const user = ref<AdminUser | null>(null)
const plans = ref<Plan[]>([])
const groups = ref<PermissionGroup[]>([])
const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)

useAdminBreadcrumbs(
  computed(() => [
    {
      text: user.value?.email || `用户 #${userId.value}`,
      href: `/admin/users/${userId.value}`,
    },
    { text: '编辑' },
  ]),
)

const roleOptions: SegmentedOption[] = [
  { id: 'user', text: '普通用户' },
  { id: 'admin', text: '管理员' },
]

const form = reactive({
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

const errors = reactive({ email: '', form: '' })

const planOptions = computed(() => [
  { label: '无套餐', value: 0 },
  ...plans.value.map((p) => ({ label: p.name, value: p.id })),
])

const currentPlan = computed(() => (form.plan_id ? plans.value.find((p) => p.id === form.plan_id) || null : null))

const inheritedGroupName = computed(() => {
  const gid = currentPlan.value?.permission_group_id
  if (!gid) return '未分配权限组'
  return groups.value.find((g) => g.id === gid)?.name || `权限组 #${gid}`
})

const groupOptions = computed(() => [
  { label: `继承套餐默认（${inheritedGroupName.value}）`, value: 0 },
  ...groups.value.map((g) => ({ label: g.name, value: g.id })),
])

function populateForm(u: AdminUser) {
  form.email = u.email || ''
  form.role = u.role === 'admin' ? 'admin' : 'user'
  form.plan_id = u.plan_id || 0
  form.permission_group_id = u.permission_group_id || 0
  form.expire_at = u.expire_at || ''
  form.password = ''
  form.remark = u.remark || ''
  form.auto_renew_expire = Boolean(u.auto_renew_expire)
  form.auto_renew_exhaust = Boolean(u.auto_renew_exhaust)
  errors.email = ''
  errors.form = ''
}

function addQuickExpire(days: number) {
  const base = form.expire_at ? new Date(form.expire_at) : new Date()
  const start = base.getTime() < Date.now() ? new Date() : base
  start.setDate(start.getDate() + days)
  form.expire_at = start.toISOString()
}

function clearExpire() {
  form.expire_at = ''
}

async function loadAll() {
  loading.value = true
  notFound.value = false
  try {
    const [uRes, pRes, gRes] = await Promise.all([getUser(userId.value), getPlans(), getPermissionGroups()])
    if (pRes.data.code === 0) plans.value = pRes.data.data.items
    if (gRes.data.code === 0) groups.value = gRes.data.data.items
    if (uRes.data.code === 0 && uRes.data.data.user) {
      user.value = uRes.data.data.user
      populateForm(user.value)
    } else {
      notFound.value = true
    }
  } catch {
    notFound.value = true
  } finally {
    loading.value = false
  }
}

watch(userId, () => void loadAll(), { immediate: true })

function cancel() {
  goBack()
}

async function save() {
  if (!user.value) return
  const trimmedEmail = form.email.trim()
  errors.email = ''
  errors.form = ''
  if (!trimmedEmail) {
    errors.email = '请填写登录邮箱'
    errors.form = '请检查表单填写项'
    return
  }
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
    errors.email = '请输入有效的邮箱地址'
    errors.form = '请输入有效的邮箱地址'
    return
  }

  saving.value = true
  try {
    const { data } = await updateUser(user.value.id, {
      email: trimmedEmail,
      role: form.role,
      plan_id: form.plan_id,
      permission_group_id: form.permission_group_id,
      expire_at: form.expire_at || null,
      password: form.password.trim() || undefined,
      remark: form.remark,
      auto_renew_expire: form.auto_renew_expire,
      auto_renew_exhaust: form.auto_renew_exhaust,
    })
    if (data.code === 0) {
      toast.success('用户配置已更新')
      goAfterSave(detailRoute())
      return
    }
    errors.form = data.message || '保存失败'
  } catch (e) {
    errors.form = errMsg(e, '保存失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="edit-loading">
      <CsSpinner size="large" />
    </div>

    <CsContainer v-else-if="notFound || !user">
      <CsEmpty description="未找到该用户">
        <CsButton @click="router.push('/admin/users')">返回用户列表</CsButton>
      </CsEmpty>
    </CsContainer>

    <CsForm v-else variant="full-page" :error-text="errors.form || undefined" @submit="save">
      <template #header>
        <PageBackButton :fallback="detailRoute" fallback-label="返回用户详情" />
        <CsHeader variant="h1" description="编辑用户的登录账号、角色权限、套餐绑定及续费策略。">
          编辑用户：{{ user.email }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <CsContainer header="账号信息">
          <CsSpaceBetween size="l">
            <CsFormField label="登录邮箱" required :error-text="errors.email">
              <template #info>
                <TipIcon
                  type="warn"
                  content="邮箱即登录账号。修改后该用户所有会话将被登出，需用新邮箱重新登录。"
                />
              </template>
              <CsInput v-model="form.email" placeholder="user@example.com" clearable />
            </CsFormField>

            <CsFormField label="用户身份与角色">
              <template #info>
                <TipIcon content="管理员拥有登录管理后台与运维配置全权（系统必须至少保留 1 名激活状态管理员）。" />
              </template>
              <CsSegmentedControl
                :model-value="form.role"
                :options="roleOptions"
                label="用户角色"
                @update:model-value="(v: string | number) => (form.role = v === 'admin' ? 'admin' : 'user')"
              />
            </CsFormField>

            <CsFormField label="重置密码" constraint-text="留空表示保持原密码不变">
              <CsInput v-model="form.password" type="password" show-password placeholder="输入新密码（选填）" />
            </CsFormField>

            <CsFormField label="管理备注">
              <CsInput
                v-model="form.remark"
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

          <CsSpaceBetween size="l">
            <CsColumnLayout :columns="2">
              <CsFormField label="绑定套餐" stretch>
                <CsSelect
                  :model-value="form.plan_id"
                  :options="planOptions"
                  placeholder="选择套餐"
                  @update:model-value="(v: string | number | (string | number)[] | '') => (form.plan_id = Number(v) || 0)"
                />
              </CsFormField>

              <CsFormField label="所属权限组（覆盖套餐默认）" stretch>
                <CsSelect
                  :model-value="form.permission_group_id"
                  :options="groupOptions"
                  @update:model-value="(v: string | number | (string | number)[] | '') => (form.permission_group_id = Number(v) || 0)"
                />
              </CsFormField>
            </CsColumnLayout>

            <CsFormField label="到期时间" constraint-text="留空表示永不过期">
              <CsSpaceBetween size="xs">
                <CsDatePicker
                  v-model="form.expire_at"
                  type="datetime"
                  placeholder="留空表示永不过期"
                  value-format="YYYY-MM-DDTHH:mm:ssZ"
                />
                <CsSpaceBetween direction="horizontal" size="xs">
                  <CsButton @click="addQuickExpire(30)">+1 个月</CsButton>
                  <CsButton @click="addQuickExpire(90)">+1 季度</CsButton>
                  <CsButton @click="addQuickExpire(180)">+半年</CsButton>
                  <CsButton @click="addQuickExpire(365)">+1 年</CsButton>
                  <CsButton @click="clearExpire">永久 / 清空</CsButton>
                </CsSpaceBetween>
              </CsSpaceBetween>
            </CsFormField>

            <CsFormField
              label="到期自动续费"
              description="到期时自动使用账户余额续费当前套餐，余额不足则取消套餐。"
            >
              <CsToggle v-model="form.auto_renew_expire">开启到期自动续费</CsToggle>
            </CsFormField>

            <CsFormField
              label="流量耗尽自动续费"
              description="本周期流量用尽后自动使用账户余额续购并重置流量。"
            >
              <CsToggle v-model="form.auto_renew_exhaust">开启流量耗尽自动续费</CsToggle>
            </CsFormField>
          </CsSpaceBetween>
        </CsContainer>
      </CsSpaceBetween>

      <template #actions>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton variant="link" @click="cancel">取消</CsButton>
          <CsButton variant="primary" :loading="saving" @click="save">保存修改</CsButton>
        </CsSpaceBetween>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.edit-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}
</style>
