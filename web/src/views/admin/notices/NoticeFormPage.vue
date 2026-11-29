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
  CsPopover,
  CsRadio,
  CsRadioGroup,
  CsSpaceBetween,
  CsSpinner,
  toast,
  messageBox,
} from '@acdc-awa/cloudscape-vue'
import {
  createAdminNotice,
  deleteAdminNotice,
  getAdminNotices,
  updateAdminNotice,
} from '@/api/admin'
import type { NoticeItem, NoticePayload } from '@/api/types'
import { errMsg } from '@/api/http'
import { useAdminBreadcrumbs } from '@/composables/useAdminBreadcrumbs'
import { usePageBack } from '@/composables/usePageBack'
import PageBackButton from '@/components/base/PageBackButton.vue'
import { renderMarkdown } from '@/utils/markdown'

const route = useRoute()

const routeNoticeId = computed(() => Number(route.params.id) || 0)
const isEdit = computed(() => routeNoticeId.value > 0)

const loading = ref(true)
const notFound = ref(false)
const saving = ref(false)
const deleting = ref(false)
const currentNotice = ref<NoticeItem | null>(null)

const form = reactive({
  id: 0,
  category: 'notice' as 'notice' | 'guide',
  title: '',
  content: '',
  status: 1,
})

// 4x4 表格选择控件交互逻辑
const tablePopoverOpen = ref(false)
const hoverRows = ref(2)
const hoverCols = ref(2)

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
        category: found.category === 'guide' ? 'guide' : 'notice',
        title: found.title,
        content: found.content,
        status: found.status,
      })
    } else {
      const qCat = route.query.category === 'guide' ? 'guide' : 'notice'
      Object.assign(form, {
        id: 0,
        category: qCat,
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

function insertMarkdown(prefix: string, suffix = '') {
  const cur = form.content || ''
  form.content = cur + prefix + suffix
}

function onGridHover(row: number, col: number) {
  hoverRows.value = row
  hoverCols.value = col
}

function insertTable(rows: number, cols: number) {
  let tableMd = ''
  const headers: string[] = []
  const dividers: string[] = []
  for (let c = 1; c <= cols; c++) {
    headers.push(`列 ${c}`)
    dividers.push('---')
  }
  tableMd += `| ${headers.join(' | ')} |\n`
  tableMd += `| ${dividers.join(' | ')} |\n`

  for (let r = 1; r <= rows; r++) {
    const cells: string[] = []
    for (let c = 1; c <= cols; c++) {
      cells.push(`内容 ${r}-${c}`)
    }
    tableMd += `| ${cells.join(' | ')} |\n`
  }

  const cur = form.content || ''
  form.content = (cur ? cur.trimEnd() + '\n\n' : '') + tableMd.trim() + '\n'
  tablePopoverOpen.value = false
}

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
              ? '编辑公告或使用指南正文；置顶、登录弹窗与展示排序请在公告列表页操作。'
              : '编写新的系统公告或使用指南，支持 Markdown 与实时渲染预览。'
          "
        >
          {{ isEdit ? `编辑公告：${form.title || '#' + routeNoticeId}` : '新建公告' }}
        </CsHeader>
      </template>

      <CsSpaceBetween size="l">
        <!-- 1. 基础信息 -->
        <CsContainer header="基本信息">
          <div class="notice-base-bar">
            <CsFormField label="公告标题" required class="notice-title-field">
              <CsInput
                v-model="form.title"
                class="notice-title-input"
                placeholder="如：系统升级维护通知 / 节点新增上线"
                :maxlength="100"
              />
            </CsFormField>

            <CsFormField label="类型" class="notice-status-field">
              <CsRadioGroup v-model="form.category" direction="horizontal">
                <CsRadio value="notice" label="系统公告" />
                <CsRadio value="guide" label="使用指南" />
              </CsRadioGroup>
            </CsFormField>

            <CsFormField label="状态" class="notice-status-field">
              <CsRadioGroup v-model="form.status" direction="horizontal">
                <CsRadio :value="1">发布</CsRadio>
                <CsRadio :value="0">草稿</CsRadio>
              </CsRadioGroup>
            </CsFormField>
          </div>
        </CsContainer>

        <!-- 2. 正文双栏 Markdown -->
        <CsContainer header="公告正文">
          <div class="md-toolbar-strip">
            <div class="btn-group">
              <button type="button" class="tool-btn" title="一级标题" @click="insertMarkdown('# ')">H1</button>
              <button type="button" class="tool-btn" title="二级标题" @click="insertMarkdown('## ')">H2</button>
              <button type="button" class="tool-btn" title="三级标题" @click="insertMarkdown('### ')">H3</button>
            </div>

            <div class="btn-group">
              <button type="button" class="tool-btn font-bold" title="粗体" @click="insertMarkdown('**粗体**')">B</button>
              <button type="button" class="tool-btn font-italic" title="斜体" @click="insertMarkdown('*斜体*')">I</button>
              <button type="button" class="tool-btn" title="引用块" @click="insertMarkdown('> ')">“</button>
            </div>

            <div class="btn-group">
              <button type="button" class="tool-btn" title="无序列表" @click="insertMarkdown('- ')">• 列表</button>
              <button type="button" class="tool-btn" title="行内代码" @click="insertMarkdown('`code`')">`代码`</button>
              <button type="button" class="tool-btn" title="插入链接" @click="insertMarkdown('[链接文字](url)')">链接</button>
            </div>

            <CsPopover v-model:visible="tablePopoverOpen" placement="bottom-start" :width="170">
              <template #reference>
                <button type="button" class="tool-btn highlight-btn" title="插入表格 (最大 4x4)">
                  ⊞ 表格 ▾
                </button>
              </template>

              <div class="table-picker-card">
                <div class="table-picker-label">
                  <span>插入表格：</span>
                  <strong class="text-primary">{{ hoverRows }} × {{ hoverCols }}</strong>
                </div>
                <div class="table-grid-4x4">
                  <div v-for="r in 4" :key="'r-' + r" class="grid-row">
                    <div
                      v-for="c in 4"
                      :key="'c-' + c"
                      class="grid-cell"
                      :class="{ 'cell-active': r <= hoverRows && c <= hoverCols }"
                      @mouseenter="onGridHover(r, c)"
                      @click="insertTable(r, c)"
                    />
                  </div>
                </div>
              </div>
            </CsPopover>
          </div>

          <div class="md-editor-split">
            <div class="md-pane">
              <span class="md-pane-label">Markdown 源码</span>
              <CsInput
                v-model="form.content"
                type="textarea"
                :rows="18"
                placeholder="在此输入 Markdown 源码..."
                class="md-textarea"
              />
            </div>

            <div class="md-pane">
              <span class="md-pane-label">实时预览</span>
              <div
                class="md-preview-body markdown-content"
                v-html="
                  renderMarkdown(form.content) ||
                  '<div class=\'preview-empty-hint\'>在左侧输入内容，此处将实时渲染 Markdown 视觉效果...</div>'
                "
              />
            </div>
          </div>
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
  gap: 24px;
  align-items: end;
}

.notice-title-input :deep(input) {
  block-size: 40px;
  font-size: 16px;
}

.notice-status-field :deep([role='radiogroup']) {
  display: flex;
  align-items: center;
  min-block-size: 40px;
}

.md-toolbar-strip {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  padding: 5px 8px;
  background: var(--color-background-container-content-mjfil9);
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  margin-bottom: 10px;

  .btn-group {
    display: flex;
    align-items: center;
    gap: 3px;
    padding-right: 6px;
    border-right: 1px solid var(--color-border-divider-default-diwd4w);

    &:last-child {
      border-right: none;
      padding-right: 0;
    }
  }

  .tool-btn {
    height: 25px;
    padding: 0 6px;
    border: 1px solid transparent;
    background: transparent;
    border-radius: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--color-text-body-secondary-66ygbb);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: all 0.15s ease;

    &:hover {
      background: var(--color-background-cell-shaded-twxsbz);
      color: var(--color-text-link-default-qabnuk);
      border-color: rgba(0, 108, 224, 0.2);
    }

    &.font-bold {
      font-weight: 700;
    }

    &.font-italic {
      font-style: italic;
    }

    &.highlight-btn {
      color: var(--color-text-link-default-qabnuk);
      font-weight: 600;
    }
  }
}

.md-editor-split {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  align-items: stretch;
}

.md-pane {
  display: flex;
  flex-direction: column;
  min-inline-size: 0;
  min-block-size: 0;
}

.md-pane-label {
  margin-bottom: 4px;
  font-size: 12px;
  line-height: 16px;
  color: var(--color-text-body-secondary-66ygbb);
}

.md-preview-body {
  flex: 1 1 auto;
  overflow-y: auto;
  padding: 12px 14px;
  background: var(--color-background-container-content-mjfil9);
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;

  :deep(.preview-empty-hint) {
    color: var(--color-text-body-secondary-66ygbb);
    font-size: 13px;
    padding-top: 50px;
    text-align: center;
  }
}

.table-picker-card {
  padding: 4px;

  .table-picker-label {
    font-size: 12px;
    color: var(--color-text-body-secondary-66ygbb);
    margin-bottom: 8px;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .table-grid-4x4 {
    display: flex;
    flex-direction: column;
    gap: 4px;

    .grid-row {
      display: flex;
      gap: 4px;
    }

    .grid-cell {
      width: 26px;
      height: 26px;
      border: 1px solid var(--color-border-divider-default-diwd4w);
      background: var(--color-background-cell-shaded-twxsbz);
      border-radius: 4px;
      cursor: pointer;
      transition: all 0.12s ease;

      &.cell-active {
        background: rgba(0, 108, 224, 0.25);
        border-color: var(--color-text-link-default-qabnuk);
      }
    }
  }
}

.text-primary {
  color: var(--color-text-link-default-qabnuk);
}

.form-actions-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

@media (max-width: $bp-tablet-max) {
  .notice-base-bar {
    grid-template-columns: 1fr;
    gap: 12px;
  }

  .md-editor-split {
    grid-template-columns: 1fr;
  }
}
</style>
