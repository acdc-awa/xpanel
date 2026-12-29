<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { MQ, useMediaQuery } from '@/utils/media'
import {
  CsAlert,
  CsBadge,
  CsButton,
  CsContainer,
  CsEmpty,
  CsFormField,
  CsHeader,
  CsInput,
  CsModal,
  CsPage,
  CsPopover,
  CsPropertyFilter,
  CsSpaceBetween,
  CsTable,
  CsToolbar,
  toast,
  type PropertyFilterOption,
  type PropertyFilterProperty,
  type PropertyFilterQuery,
  type TableColumn,
} from '@acdc-awa/cloudscape-vue'
import { deleteMedia, listMedia, renameMedia, uploadMedia, type MediaItem } from '@/api/media'
import { formatDate } from '@/utils/format'
import HighlightText from '@/components/base/HighlightText.vue'
import MediaProcessModal from './media/MediaProcessModal.vue'

const isMobile = useMediaQuery(MQ.tablet)
const loading = ref(false)
const uploading = ref(false)
const deleting = ref(false)

const items = ref<MediaItem[]>([])
const totalCount = ref(0)
const totalBytes = ref(0)
const maxTotalBytes = ref(500 * 1024 * 1024)
const maxFileBytes = ref(5 * 1024 * 1024)

const filterProperties: PropertyFilterProperty[] = [
  { key: 'ext', propertyLabel: '格式', groupValuesLabel: '选择图片格式', single: true },
]

const filterOptions: PropertyFilterOption[] = [
  { propertyKey: 'ext', value: 'webp', label: 'WebP' },
  { propertyKey: 'ext', value: 'png', label: 'PNG' },
  { propertyKey: 'ext', value: 'jpg', label: 'JPEG' },
  { propertyKey: 'ext', value: 'gif', label: 'GIF' },
]

const filterQuery = ref<PropertyFilterQuery>({ tokens: [], operation: 'and' })
const searchQuery = computed(() =>
  filterQuery.value.tokens
    .filter((t) => !t.propertyKey)
    .map((t) => t.value.trim())
    .filter(Boolean)
    .join(' '),
)
const extFilter = computed(
  () => filterQuery.value.tokens.find((t) => t.propertyKey === 'ext')?.value || 'all',
)

const mediaColumns: TableColumn[] = [
  { id: 'thumb', header: '预览', width: 72 },
  { id: 'name', header: '名称', minWidth: 140 },
  { id: 'meta', header: '规格', width: 224 },
  { id: 'created_at', header: '上传时间', width: 156 },
  { id: 'actions', header: '操作', width: 240 },
]

// 文件选择与后处理弹窗
const fileInputRef = ref<HTMLInputElement | null>(null)
const dragOver = ref(false)
const pendingFile = ref<File | null>(null)
const processModalOpen = ref(false)

// 重命名弹窗
const renameTarget = ref<MediaItem | null>(null)
const renameDraft = ref('')
const renaming = ref(false)
const renameModalOpen = computed({
  get: () => Boolean(renameTarget.value),
  set: (v) => {
    if (!v) renameTarget.value = null
  },
})

// 删除确认弹窗
const deleteTarget = ref<MediaItem | null>(null)
const deleteModalOpen = computed({
  get: () => Boolean(deleteTarget.value),
  set: (v) => {
    if (!v) deleteTarget.value = null
  },
})

// 大图预览灯箱
const previewItem = ref<MediaItem | null>(null)

const filteredItems = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return items.value.filter((item) => {
    if (extFilter.value !== 'all' && item.ext !== extFilter.value) return false
    if (
      q &&
      !(item.name || '').toLowerCase().includes(q) &&
      !item.filename.toLowerCase().includes(q) &&
      !item.url.toLowerCase().includes(q)
    ) {
      return false
    }
    return true
  })
})

const quotaPercent = computed(() => {
  if (!maxTotalBytes.value) return 0
  return Math.min(100, Math.round((totalBytes.value / maxTotalBytes.value) * 100))
})

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

function fullUrl(item: MediaItem): string {
  return `${window.location.origin}${item.url}`
}

function markdownSnippet(item: MediaItem): string {
  const rawAlt = (item.name || '').trim() || '图片'
  const safeAlt = rawAlt.replace(/[\[\]]/g, '\\$&')
  return `![${safeAlt}](${item.url})`
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`已复制${label}`)
  } catch {
    toast.error('复制失败，请检查剪贴板权限')
  }
}

async function fetchMedia() {
  loading.value = true
  try {
    const res = await listMedia()
    const data = res.data.data
    items.value = data.items || []
    totalCount.value = data.total_count
    totalBytes.value = data.total_bytes
    maxTotalBytes.value = data.max_total_bytes
    maxFileBytes.value = data.max_file_bytes
  } catch (err: any) {
    toast.error(err?.response?.data?.msg || '加载图片列表失败')
  } finally {
    loading.value = false
  }
}

function triggerFilePick() {
  fileInputRef.value?.click()
}

function acceptImageFile(file: File | null | undefined) {
  if (!file) return
  const allowedMimes = new Set(['image/png', 'image/jpeg', 'image/webp', 'image/gif'])
  const allowedExt = /\.(png|jpe?g|webp|gif)$/i
  if (!allowedMimes.has(file.type) && !allowedExt.test(file.name)) {
    toast.error('仅支持 PNG、JPEG、WebP、GIF 格式')
    return
  }
  pendingFile.value = file
  processModalOpen.value = true
}

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  acceptImageFile(file)
}

function onDrop(e: DragEvent) {
  dragOver.value = false
  const file = e.dataTransfer?.files?.[0]
  acceptImageFile(file)
}

function onGlobalPaste(e: ClipboardEvent) {
  if (processModalOpen.value || deleteModalOpen.value || renameModalOpen.value) return
  const target = e.target as HTMLElement | null
  if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) return
  const files = e.clipboardData?.files
  if (!files || !files.length) return
  const img = Array.from(files).find((f) => f.type.startsWith('image/'))
  if (img) {
    e.preventDefault()
    acceptImageFile(img)
  }
}

async function handleProcessConfirm(payload: { blob: Blob; filename: string; name: string }) {
  uploading.value = true
  try {
    const res = await uploadMedia(payload.blob, payload.filename, payload.name)
    const data = res.data.data
    processModalOpen.value = false
    pendingFile.value = null
    toast.success(data.deduplicated ? '图片已存在，已复用链接' : '上传成功')
    await fetchMedia()
  } catch (err: any) {
    toast.error(err?.response?.data?.msg || '上传失败')
  } finally {
    uploading.value = false
  }
}

function openRename(item: MediaItem) {
  renameTarget.value = item
  renameDraft.value = item.name || ''
}

async function confirmRename() {
  if (!renameTarget.value) return
  const target = renameTarget.value
  renaming.value = true
  try {
    await renameMedia(target.filename, renameDraft.value)
    toast.success('已保存')
    renameTarget.value = null
    await fetchMedia()
  } catch (err: any) {
    toast.error(err?.response?.data?.msg || '保存失败')
  } finally {
    renaming.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  const target = deleteTarget.value
  deleting.value = true
  try {
    await deleteMedia(target.filename)
    toast.success('已删除')
    deleteTarget.value = null
    await fetchMedia()
  } catch (err: any) {
    toast.error(err?.response?.data?.msg || '删除失败')
  } finally {
    deleting.value = false
  }
}

function onPreviewKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && previewItem.value) {
    previewItem.value = null
  }
}

onMounted(() => {
  void fetchMedia()
  window.addEventListener('paste', onGlobalPaste)
  window.addEventListener('keydown', onPreviewKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('paste', onGlobalPaste)
  window.removeEventListener('keydown', onPreviewKeydown)
})
</script>

<template>
  <CsPage>
    <CsHeader variant="h1">
      图床管理
      <template #actions>
        <CsButton icon-name="refresh" :loading="loading" @click="fetchMedia">刷新</CsButton>
      </template>
    </CsHeader>

    <input
      ref="fileInputRef"
      type="file"
      accept="image/png,image/jpeg,image/webp,image/gif"
      class="sr-only"
      @change="onFileChange"
    />

    <!-- 上传区 -->
    <CsContainer>
      <template #header>
        <CsHeader variant="h2">
          上传图片
          <template #actions>
            <span class="quota-text">
              共 {{ totalCount }} 张，{{ formatBytes(totalBytes) }} / {{ formatBytes(maxTotalBytes) }}（{{ quotaPercent }}%）
            </span>
          </template>
        </CsHeader>
      </template>

      <div
        class="upload-dropzone"
        :class="{ 'is-dragover': dragOver }"
        role="button"
        tabindex="0"
        @click="triggerFilePick"
        @keydown.enter.prevent="triggerFilePick"
        @dragover.prevent="dragOver = true"
        @dragleave.prevent="dragOver = false"
        @drop.prevent="onDrop"
      >
        <div class="dropzone-title">点击、拖拽或 Ctrl+V 粘贴图片</div>
        <div class="dropzone-sub">
          支持 PNG / JPEG / WebP / GIF，单图上限 {{ formatBytes(maxFileBytes) }}
        </div>
      </div>
    </CsContainer>

    <!-- 已上传图片列表 -->
    <CsToolbar>
      <CsPropertyFilter
        v-model:query="filterQuery"
        class="media-filter"
        :filtering-properties="filterProperties"
        :filtering-options="filterOptions"
        filtering-placeholder="按格式筛选，或搜索名称或路径"
        inline-tokens
      />
      <CsButton
        v-if="isMobile"
        class="media-refresh-inline"
        variant="icon"
        icon-name="refresh"
        aria-label="刷新"
        @click="fetchMedia"
      />
      <template #actions>
        <CsButton v-if="!isMobile" icon-name="refresh" @click="fetchMedia">刷新</CsButton>
      </template>
    </CsToolbar>

    <CsContainer>
      <template #header>
        <CsHeader variant="h2" :counter="`(${filteredItems.length})`">
          已上传图片
        </CsHeader>
      </template>

      <CsEmpty
        v-if="!loading && filteredItems.length === 0"
        description="暂无图片"
      />

      <CsTable
        v-else
        :items="filteredItems"
        :columns="mediaColumns"
        track-by="filename"
        fixed-layout
        :loading="loading"
        loading-text="加载中…"
        aria-label="已上传图片列表"
      >
        <template #cell-thumb="{ item }">
          <button
            type="button"
            class="table-thumb-btn"
            title="点击查看大图"
            @click="previewItem = item"
          >
            <img
              :src="item.url"
              :alt="item.name || item.filename"
              :width="item.width || undefined"
              :height="item.height || undefined"
              class="table-thumb"
              loading="lazy"
            />
          </button>
        </template>

        <template #cell-name="{ item }">
          <div class="table-name-cell">
            <CsPopover
              trigger="hover"
              trigger-type="custom"
              position="top"
              size="medium"
              :dismiss-button="false"
            >
              <template #reference>
                <button
                  type="button"
                  class="table-name-btn"
                  :class="{ 'is-unnamed': !item.name }"
                >
                  <HighlightText v-if="item.name" :text="item.name" :keyword="searchQuery" />
                  <template v-else>未命名</template>
                </button>
              </template>
              <template #content>
                <div class="path-popover">
                  <div class="path-popover-url">
                    <HighlightText :text="item.url" :keyword="searchQuery" />
                  </div>
                  <div class="path-popover-actions">
                    <CsButton
                      variant="inline-link"
                      @click="copyText(fullUrl(item), '外链')"
                    >
                      复制外链
                    </CsButton>
                  </div>
                </div>
              </template>
            </CsPopover>
          </div>
        </template>

        <template #cell-meta="{ item }">
          <div class="table-meta-cell">
            <CsBadge color="grey">{{ item.ext.toUpperCase() }}</CsBadge>
            <span class="table-meta-text">{{ item.width }} × {{ item.height }}</span>
            <span class="table-meta-text">{{ formatBytes(item.size) }}</span>
          </div>
        </template>

        <template #cell-created_at="{ item }">
          <span class="table-time">{{ formatDate(item.created_at) }}</span>
        </template>

        <template #cell-actions="{ item }">
          <div class="table-actions">
            <CsButton variant="inline-link" @click="copyText(markdownSnippet(item), ' Markdown')">
              复制 MD
            </CsButton>
            <CsButton variant="inline-link" @click="copyText(fullUrl(item), '外链')">
              外链
            </CsButton>
            <CsButton variant="inline-link" @click="openRename(item)">
              重命名
            </CsButton>
            <CsButton variant="inline-link" @click="deleteTarget = item">
              删除
            </CsButton>
          </div>
        </template>
      </CsTable>
    </CsContainer>

    <!-- 裁剪压缩预处理工作台 -->
    <MediaProcessModal
      v-model="processModalOpen"
      :file="pendingFile"
      :uploading="uploading"
      @confirm="handleProcessConfirm"
    />

    <!-- 重命名弹窗 -->
    <CsModal v-model:visible="renameModalOpen" header="重命名" size="small">
      <CsSpaceBetween v-if="renameTarget" direction="vertical" size="m">
        <div class="dialog-preview">
          <img
            :src="renameTarget.url"
            :alt="renameTarget.name || renameTarget.filename"
            :width="renameTarget.width || undefined"
            :height="renameTarget.height || undefined"
            class="dialog-thumb"
          />
          <div class="dialog-url">{{ renameTarget.url }}</div>
        </div>
        <CsFormField label="名称">
          <CsInput
            v-model="renameDraft"
            :maxlength="120"
            placeholder="媒体名称，留空则清除"
            @keydown.enter="confirmRename"
          />
        </CsFormField>
      </CsSpaceBetween>
      <template #footer>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton variant="link" :disabled="renaming" @click="renameTarget = null">取消</CsButton>
          <CsButton variant="primary" :loading="renaming" @click="confirmRename">保存</CsButton>
        </CsSpaceBetween>
      </template>
    </CsModal>

    <!-- 删除确认弹窗 -->
    <CsModal v-model:visible="deleteModalOpen" header="删除图片" size="small">
      <CsSpaceBetween v-if="deleteTarget" direction="vertical" size="m">
        <CsAlert type="warning">
          删除后无法恢复，已引用该链接的页面将无法显示图片。
        </CsAlert>
        <div class="dialog-preview">
          <img
            :src="deleteTarget.url"
            :alt="deleteTarget.filename"
            :width="deleteTarget.width || undefined"
            :height="deleteTarget.height || undefined"
            class="dialog-thumb"
          />
          <div class="dialog-url">{{ deleteTarget.url }}</div>
        </div>
      </CsSpaceBetween>
      <template #footer>
        <CsSpaceBetween direction="horizontal" size="xs">
          <CsButton variant="link" :disabled="deleting" @click="deleteTarget = null">取消</CsButton>
          <CsButton variant="primary" :loading="deleting" @click="confirmDelete">删除</CsButton>
        </CsSpaceBetween>
      </template>
    </CsModal>

    <!-- 原图灯箱 -->
    <Teleport to="body">
      <div
        v-if="previewItem"
        class="media-lightbox"
        role="dialog"
        aria-modal="true"
        aria-label="原图预览"
        @click="previewItem = null"
      >
        <button
          type="button"
          class="media-lightbox-close"
          aria-label="关闭预览"
          @click.stop="previewItem = null"
        >
          ×
        </button>
        <img
          :src="previewItem.url"
          :alt="previewItem.filename"
          class="media-lightbox-img"
          @click.stop
        />
        <div class="media-lightbox-caption" @click.stop>
          {{ previewItem.url }}（{{ previewItem.width }} × {{ previewItem.height }}，{{ formatBytes(previewItem.size) }}）
        </div>
      </div>
    </Teleport>
  </CsPage>
</template>

<style scoped lang="scss">
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
}

.quota-text {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.upload-dropzone {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 24px 16px;
  border: 1.5px dashed var(--color-border-input-default-jtkw9d);
  border-radius: 8px;
  background: var(--color-background-cell-shaded-twxsbz);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;

  &:hover,
  &.is-dragover {
    border-color: var(--color-border-item-selected-7104rh, #006ce0);
    background: var(--color-background-dropdown-item-hover-pvfsrg);
  }
}

.dropzone-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04);
}

.dropzone-sub {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb);
}

.media-filter {
  flex: 1 1 260px;
  max-inline-size: 560px;
  min-inline-size: 0;
}

:deep(.cs-toolbar) {
  align-items: flex-start;
}

@media (max-width: $bp-tablet-max) {
  :deep(.cs-toolbar-main) {
    flex: 1 1 auto;
    align-items: flex-start;
  }

  :deep(.cs-toolbar-actions:empty) {
    display: none;
  }

  .media-filter {
    flex: 1 1 120px;
    max-inline-size: none;
  }

  .media-refresh-inline {
    margin-inline-start: auto;
    flex: 0 0 auto;
    margin-block-start: 2px;
  }
}

.table-thumb-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 56px;
  height: 38px;
  padding: 0;
  border: none;
  border-radius: 4px;
  background: transparent;
  cursor: zoom-in;
  overflow: hidden;
  transition: opacity 0.15s ease;

  &:hover {
    opacity: 0.85;
  }
}

.table-thumb {
  max-width: 100%;
  max-height: 100%;
  width: auto;
  height: auto;
  object-fit: contain;
  border-radius: 4px;
}

.table-name-cell {
  display: flex;
  align-items: center;
  min-width: 0;
  max-width: 100%;

  > :deep(*) {
    min-width: 0;
    max-width: 100%;
  }
}

.table-name-btn {
  display: inline-block;
  max-width: 100%;
  padding: 0;
  border: none;
  background: transparent;
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04);
  text-align: left;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  cursor: pointer;

  &:hover {
    color: var(--color-text-link-default-qabnuk);
    text-decoration: underline;
  }

  &.is-unnamed {
    font-weight: 400;
    color: var(--color-text-body-secondary-66ygbb);

    &:hover {
      color: var(--color-text-link-default-qabnuk);
    }
  }
}

.path-popover {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.path-popover-url {
  font-family: var(--x-font-mono);
  font-size: 12px;
  color: var(--color-text-body-default-b2us04);
  word-break: break-all;
}

.path-popover-actions {
  display: flex;
  align-items: center;
  margin-top: 2px;
}

.table-meta-cell {
  display: inline-flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 8px;
  white-space: nowrap;
}

.table-meta-text {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb);
  white-space: nowrap;
}

.table-time {
  font-size: 13px;
  color: var(--color-text-body-secondary-66ygbb);
  white-space: nowrap;
}

.table-actions {
  display: inline-flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 12px;
  white-space: nowrap;

  :deep(button),
  :deep(span) {
    white-space: nowrap;
    flex-shrink: 0;
  }
}

.dialog-preview {
  display: flex;
  align-items: center;
  gap: 12px;
}

.dialog-thumb {
  width: 56px;
  height: 56px;
  object-fit: contain;
  border-radius: 4px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  background: var(--color-background-cell-shaded-twxsbz);
  flex-shrink: 0;
}

.dialog-url {
  font-family: var(--x-font-mono);
  font-size: 12px;
  word-break: break-all;
  color: var(--color-text-body-default-b2us04);
}

.media-lightbox {
  position: fixed;
  inset: 0;
  z-index: var(--x-z-lightbox, 6000);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 24px;
  background: rgba(0, 0, 0, 0.82);
  cursor: zoom-out;
}

.media-lightbox-close {
  position: fixed;
  top: 20px;
  right: 20px;
  width: 36px;
  height: 36px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid rgba(255, 255, 255, 0.24);
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.72);
  color: #ffffff;
  font-size: 20px;
  line-height: 1;
  cursor: pointer;

  &:hover {
    background: rgba(15, 23, 42, 0.92);
  }
}

.media-lightbox-img {
  max-width: 92vw;
  max-height: 85vh;
  width: auto;
  height: auto;
  object-fit: contain;
  border-radius: 4px;
  cursor: default;
}

.media-lightbox-caption {
  font-family: var(--x-font-mono);
  font-size: 13px;
  color: rgba(255, 255, 255, 0.9);
  text-align: center;
}
</style>
