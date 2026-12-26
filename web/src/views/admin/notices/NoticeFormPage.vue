<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  CsButton,
  CsContainer,
  CsEmpty,
  CsForm,
  CsFormField,
  CsHeader,
  CsInput,
  CsPage,
  CsSegmentedControl,
  CsSpaceBetween,
  CsSpinner,
  toast,
  messageBox,
  type SegmentedOption,
} from '@acdc-awa/cloudscape-vue'
import {
  createAdminNotice,
  deleteAdminNotice,
  getAdminNotices,
  updateAdminNotice,
} from '@/api/admin'
import type { NoticeAlertType, NoticeCategory, NoticeItem, NoticePayload } from '@/api/types'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'
import MarkdownEditor from '@/components/MarkdownEditor.vue'

const route = useRoute()

const routeNoticeId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => routeNoticeId.value > 0)

const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)
const deleting = ref(false)
const currentNotice = ref<NoticeItem | null>(null)

const categoryOptions: SegmentedOption[] = [
  { id: 'alert', text: '主页提示' },
  { id: 'notice', text: '系统公告' },
  { id: 'guide', text: '使用指南' },
]

const alertTypeOptions: SegmentedOption[] = [
  { id: 'info', text: '信息' },
  { id: 'warning', text: '警告' },
  { id: 'error', text: '错误' },
]

const statusOptions: SegmentedOption[] = [
  { id: 1, text: '发布' },
  { id: 0, text: '草稿' },
]

const form = reactive({
  id: 0,
  category: 'notice' as NoticeCategory,
  alert_type: 'info' as NoticeAlertType,
  title: '',
  content: '',
  status: 1,
})

function normalizeCategory(raw: unknown): NoticeCategory {
  if (raw === 'alert') return 'alert'
  if (raw === 'guide') return 'guide'
  return 'notice'
}

function normalizeAlertType(raw: unknown): NoticeAlertType {
  if (raw === 'warning') return 'warning'
  if (raw === 'error') return 'error'
  return 'info'
}

useAdminBreadcrumbs(
  computed(() => {
    if (isEdit.value) {
      return [{ text: `编辑：${form.title || currentNotice.value?.title || `公告 #${routeNoticeId.value}`}` }]
    }
    return [{ text: '新建公告' }]
  }),
)

const { goBack, goAfterSave } = usePageBack('/admin/notices')

function goBackToList() {
  goAfterSave()
}

async function loadData() {
  loading.value = true
  notFound.value = false
  currentNotice.value = null
  try {
    if (isEdit.value) {
      const { data } = await getAdminNotices()
      if (data.code !== 0) {
        toast.error(data.message)
        notFound.value = true
        return
      }
      const found = data.data.find((n) => n.id === routeNoticeId.value) ?? null
      if (!found) {
        notFound.value = true
        return
      }
      currentNotice.value = found
      Object.assign(form, {
        id: found.id,
        category: normalizeCategory(found.category),
        alert_type: normalizeAlertType(found.alert_type),
        title: found.title,
        content: found.content,
        status: found.status,
      })
    } else {
      Object.assign(form, {
        id: 0,
        category: normalizeCategory(route.query.category),
        alert_type: 'info',
        title: '',
        content: '',
        status: 1,
      })
    }
  } catch (e) {
    toast.error(errMsg(e, '加载公告数据失败'))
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

async function handleSubmit() {
  if (!form.title.trim() || !form.content.trim()) {
    toast.warning('请填写公告标题与内容')
    return
  }

  saving.value = true
  try {
    // 置顶/弹窗/排序由列表开关与拖拽维护，后端缺省即不改。
    const payload: NoticePayload = {
      category: form.category,
      alert_type: form.category === 'alert' ? form.alert_type : 'info',
      title: form.title.trim(),
      content: form.content,
      status: form.status,
    }
    const { data } = isEdit.value
      ? await updateAdminNotice(form.id, payload)
      : await createAdminNotice(payload)

    if (data.code === 0) {
      toast.success(isEdit.value ? '公告已保存' : '公告已创建')
      goBackToList()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '保存公告失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete() {
  if (!isEdit.value || !form.id) return
  try {
    await messageBox.confirm(
      `确定要删除公告「${form.title || currentNotice.value?.title || '#' + form.id}」吗？`,
      '删除公告',
      {
        type: 'error',
        confirmButtonText: '确定删除',
        cancelButtonText: '取消',
      },
    )
  } catch {
    return
  }
  deleting.value = true
  try {
    const { data } = await deleteAdminNotice(form.id)
    if (data.code === 0) {
      toast.success('公告已删除')
      goBackToList()
    } else {
      toast.error(data.message)
    }
  } catch (e) {
    toast.error(errMsg(e, '删除公告失败'))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <CsPage>
    <div v-if="loading" class="page-loading">
      <CsSpinner size="large" aria-label="加载公告信息" />
    </div>

    <CsEmpty v-else-if="notFound" description="未找到该公告记录，可能已被删除。">
      <template #actions>
        <CsButton variant="primary" @click="goBackToList">返回公告列表</CsButton>
      </template>
    </CsEmpty>

    <CsForm v-else variant="full-page" @submit="handleSubmit">
      <template #header>
        <PageBackButton fallback="/admin/notices" fallback-label="返回公告管理" />
        <CsHeader
          variant="h1"
          :description="
            isEdit
              ? '编辑主页提示、系统公告或使用指南正文；置顶、登录弹窗与展示排序请在公告列表页操作。'
              : '编写新的主页提示、系统公告或使用指南，支持 Markdown 与实时渲染预览。'
          "
        >
          {{ isEdit ? `编辑公告：${form.title || '#' + routeNoticeId}` : '新建公告' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <!-- 1. 基础信息 -->
        <CsContainer header="基本信息">
          <div class="notice-base-bar" :class="{ 'has-alert-type': form.category === 'alert' }">
            <CsFormField label="公告标题" required class="notice-title-field">
              <CsInput
                v-model="form.title"
                class="notice-title-input"
                placeholder="公告标题"
                :maxlength="100"
              />
            </CsFormField>

            <CsFormField label="类型" class="notice-status-field">
              <CsSegmentedControl
                label="公告类型"
                :selected-id="form.category"
                :options="categoryOptions"
                @change="({ selectedId }) => (form.category = normalizeCategory(selectedId))"
              />
            </CsFormField>

            <CsFormField
              v-if="form.category === 'alert'"
              label="提示级别"
              class="notice-status-field"
            >
              <CsSegmentedControl
                label="提示级别"
                :selected-id="form.alert_type"
                :options="alertTypeOptions"
                @change="({ selectedId }) => (form.alert_type = normalizeAlertType(selectedId))"
              />
            </CsFormField>

            <CsFormField label="状态" class="notice-status-field">
              <CsSegmentedControl
                label="发布状态"
                :selected-id="form.status"
                :options="statusOptions"
                @change="({ selectedId }) => (form.status = Number(selectedId))"
              />
            </CsFormField>
          </div>
        </CsContainer>

        <!-- 2. 正文单框 Markdown（编辑 / 预览切换） -->
        <CsContainer header="公告正文">
          <MarkdownEditor
            v-model="form.content"
            :height="420"
            placeholder="输入 Markdown 正文..."
            empty-preview-text="在「编辑」页签输入内容后，切回此处可查看 Markdown 渲染效果。"
          />
        </CsContainer>
      </CsSpaceBetween>

      <template #actions>
        <div class="form-actions-bar">
          <div>
            <CsButton
              v-if="isEdit && form.id"
              variant="danger-outline"
              icon-name="remove"
              :loading="deleting"
              :disabled="saving"
              @click="handleDelete"
            >
              删除公告
            </CsButton>
          </div>
          <CsSpaceBetween direction="horizontal" size="xs">
            <CsButton :disabled="saving || deleting" @click="goBack">取消</CsButton>
            <CsButton variant="primary" :loading="saving" :disabled="deleting" @click="handleSubmit">
              {{ isEdit ? '保存修改' : '创建公告' }}
            </CsButton>
          </CsSpaceBetween>
        </div>
      </template>
    </CsForm>
  </CsPage>
</template>

<style scoped lang="scss">
.page-loading {
  padding: 64px 0;
  text-align: center;
}

.notice-base-bar {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  gap: 16px;
  align-items: start;

  &.has-alert-type {
    grid-template-columns: minmax(0, 1fr) auto auto auto;
  }
}

.notice-title-input :deep(input) {
  block-size: 40px;
  font-size: 16px;
}

.form-actions-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

@media (max-width: $bp-tablet-max) {
  .notice-base-bar,
  .notice-base-bar.has-alert-type {
    grid-template-columns: 1fr;
    gap: 12px;
  }
}
</style>
