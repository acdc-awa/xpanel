<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import {
  CsAlert,
  CsButton,
  CsFormField,
  CsInput,
  CsModal,
  CsSelect,
  CsSlider,
  CsSpaceBetween,
  CsSteps,
  CsToggle,
  type StepItem,
} from '@acdc-awa/cloudscape-vue'

const MAX_UPLOAD_BYTES = 5 * 1024 * 1024
const MAX_DIMENSION = 4096
const MIN_SCALE_PERCENT = 10
const MAX_SCALE_PERCENT = 200

type CropMode = 'none' | 'free' | '16:9' | '4:3' | '1:1'
type OutputFormat = 'image/webp' | 'image/jpeg' | 'image/png'

const props = defineProps<{
  modelValue: boolean
  file: File | null
  uploading?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'confirm', payload: { blob: Blob; filename: string; name: string }): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const cropModeOptions = [
  { value: 'none', label: '不裁剪（完整原图）' },
  { value: 'free', label: '自由裁剪' },
  { value: '16:9', label: '16:9 宽屏' },
  { value: '4:3', label: '4:3 标准' },
  { value: '1:1', label: '1:1 正方形' },
]

const formatOptions = [
  { value: 'image/webp', label: 'WebP（推荐，体积最小）' },
  { value: 'image/jpeg', label: 'JPEG（通用有损压缩）' },
  { value: 'image/png', label: 'PNG（无损透明）' },
]

const isGifSource = computed(() => {
  if (!props.file) return false
  return props.file.type === 'image/gif' || props.file.name.toLowerCase().endsWith('.gif')
})

// 3 步流程：0 = 裁剪，1 = 缩放，2 = 格式与压缩
const activeStep = ref(0)

// 动图默认走原图直传以保留动画帧
const directUpload = ref(false)
const cropMode = ref<CropMode>('none')
const scalePercent = ref<number>(100)
const outputFormat = ref<OutputFormat>('image/webp')
const quality = ref(82)
const imageName = ref('')

const objectUrl = ref('')
const croppedBaseUrl = ref('')
const outputPreviewUrl = ref('')
const imgEl = ref<HTMLImageElement | null>(null)

const naturalWidth = ref(0)
const naturalHeight = ref(0)
const displayWidth = ref(0)
const displayHeight = ref(0)

// 裁剪框（归一化比例 0..1）
const crop = reactive({ x: 0.1, y: 0.1, w: 0.8, h: 0.8 })

const previewBlob = ref<Blob | null>(null)
const previewWidth = ref(0)
const previewHeight = ref(0)
const previewBytes = ref(0)
const computing = ref(false)

let previewTimer: ReturnType<typeof setTimeout> | null = null
let previewSeq = 0

type DragKind = 'move' | 'nw' | 'ne' | 'sw' | 'se'
const dragState = ref<{
  kind: DragKind
  startClientX: number
  startClientY: number
  startX: number
  startY: number
  startW: number
  startH: number
} | null>(null)

const croppedDims = computed(() => {
  if (!naturalWidth.value || !naturalHeight.value) return { w: 0, h: 0 }
  if (cropMode.value === 'none') {
    return { w: naturalWidth.value, h: naturalHeight.value }
  }
  return {
    w: Math.max(1, Math.round(crop.w * naturalWidth.value)),
    h: Math.max(1, Math.round(crop.h * naturalHeight.value)),
  }
})

const scaledDims = computed(() => {
  const { w: sw, h: sh } = croppedDims.value
  if (!sw || !sh) return { w: 0, h: 0 }
  const ratio = scalePercent.value / 100
  return {
    w: Math.max(1, Math.round(sw * ratio)),
    h: Math.max(1, Math.round(sh * ratio)),
  }
})

const dimensionError = computed(() => {
  if (directUpload.value) return ''
  const { w, h } = scaledDims.value
  if (w > MAX_DIMENSION || h > MAX_DIMENSION) {
    return `缩放后尺寸 ${w} × ${h} 超过服务端 ${MAX_DIMENSION} × ${MAX_DIMENSION} px 上限，请调低缩放比例`
  }
  return ''
})

// 双层叠加预览的归一化比例：始终以较大一方铺满舞台，确保放大到 200% 也不被裁切
const scaleCompare = computed(() => {
  const pct = scalePercent.value
  const baseFrac = pct > 100 ? 100 / pct : 1
  const scaledFrac = pct < 100 ? pct / 100 : 1
  return {
    baseStyle: {
      width: `${baseFrac * 100}%`,
      height: `${baseFrac * 100}%`,
      opacity: pct < 100 ? 0.28 : 1,
    },
    scaledStyle: {
      width: `${scaledFrac * 100}%`,
      height: `${scaledFrac * 100}%`,
      opacity: pct > 100 ? 0.36 : 1,
    },
  }
})

const stepItems = computed<StepItem[]>(() => {
  const stepStatus = (idx: number): StepItem['status'] => {
    if (directUpload.value) return 'stopped'
    if (idx === 1 && dimensionError.value) return 'error'
    if (idx < activeStep.value) return 'success'
    if (idx === activeStep.value) return 'in-progress'
    return 'pending'
  }

  const cropDetail =
    cropMode.value === 'none'
      ? '不裁剪'
      : `${cropMode.value === 'free' ? '自由' : cropMode.value}（${croppedDims.value.w}×${croppedDims.value.h}）`

  const scaleDetail = dimensionError.value ? '超出上限' : `${scalePercent.value}%`

  const fmtLabel =
    outputFormat.value === 'image/webp'
      ? `WebP ${quality.value}%`
      : outputFormat.value === 'image/jpeg'
        ? `JPEG ${quality.value}%`
        : 'PNG 无损'

  return [
    { status: stepStatus(0), header: '1. 裁剪', details: cropDetail, disabled: directUpload.value },
    { status: stepStatus(1), header: '2. 缩放', details: scaleDetail, disabled: directUpload.value },
    { status: stepStatus(2), header: '3. 格式与压缩', details: fmtLabel, disabled: directUpload.value },
  ]
})

function goToStep(index: number) {
  if (directUpload.value) return
  if (activeStep.value === 1 && index > 1 && dimensionError.value) return
  activeStep.value = Math.max(0, Math.min(2, index))
}

function aspectForMode(mode: CropMode): number | null {
  if (mode === '16:9') return 16 / 9
  if (mode === '4:3') return 4 / 3
  if (mode === '1:1') return 1
  return null
}

function resetCropForMode(mode: CropMode) {
  if (mode === 'none') {
    crop.x = 0
    crop.y = 0
    crop.w = 1
    crop.h = 1
    return
  }
  const targetRatio = aspectForMode(mode)
  if (!targetRatio || !naturalWidth.value || !naturalHeight.value) {
    crop.x = 0.08
    crop.y = 0.08
    crop.w = 0.84
    crop.h = 0.84
    return
  }
  const imgRatio = naturalWidth.value / naturalHeight.value
  let w = 0.86
  let h = (w * imgRatio) / targetRatio
  if (h > 0.86) {
    h = 0.86
    w = (h * targetRatio) / imgRatio
  }
  crop.w = Math.min(1, Math.max(0.1, w))
  crop.h = Math.min(1, Math.max(0.1, h))
  crop.x = (1 - crop.w) / 2
  crop.y = (1 - crop.h) / 2
}

function cleanupUrls() {
  if (objectUrl.value) {
    URL.revokeObjectURL(objectUrl.value)
    objectUrl.value = ''
  }
  if (croppedBaseUrl.value) {
    URL.revokeObjectURL(croppedBaseUrl.value)
    croppedBaseUrl.value = ''
  }
  if (outputPreviewUrl.value) {
    URL.revokeObjectURL(outputPreviewUrl.value)
    outputPreviewUrl.value = ''
  }
}

watch(
  () => [props.modelValue, props.file] as const,
  ([open, file]) => {
    cleanupUrls()
    previewBlob.value = null
    naturalWidth.value = 0
    naturalHeight.value = 0
    displayWidth.value = 0
    displayHeight.value = 0
    activeStep.value = 0
    if (!open || !file) return

    directUpload.value = isGifSource.value
    cropMode.value = 'none'
    scalePercent.value = 100
    outputFormat.value =
      file.type === 'image/png' ? 'image/webp' : file.type === 'image/jpeg' ? 'image/jpeg' : 'image/webp'
    quality.value = 82
    const baseName = file.name.replace(/\.[^.]+$/, '').trim()
    imageName.value = /^(image|blob)$/i.test(baseName) ? '' : baseName.slice(0, 120)
    objectUrl.value = URL.createObjectURL(file)
  },
  { immediate: true },
)

watch(cropMode, (mode) => {
  resetCropForMode(mode)
  schedulePreview()
})

watch([directUpload, scalePercent, outputFormat, quality], () => {
  schedulePreview()
})

function onImageLoad(e: Event) {
  const el = e.target as HTMLImageElement
  naturalWidth.value = el.naturalWidth
  naturalHeight.value = el.naturalHeight
  syncDisplaySize()
  resetCropForMode(cropMode.value)
  schedulePreview()
}

function syncDisplaySize() {
  if (!imgEl.value) return
  const rect = imgEl.value.getBoundingClientRect()
  displayWidth.value = rect.width
  displayHeight.value = rect.height
}

function startDrag(kind: DragKind, e: PointerEvent) {
  if (cropMode.value === 'none' || directUpload.value || activeStep.value !== 0) return
  e.preventDefault()
  e.stopPropagation()
  syncDisplaySize()
  dragState.value = {
    kind,
    startClientX: e.clientX,
    startClientY: e.clientY,
    startX: crop.x,
    startY: crop.y,
    startW: crop.w,
    startH: crop.h,
  }
  window.addEventListener('pointermove', onPointerMove)
  window.addEventListener('pointerup', onPointerUp)
}

function onPointerMove(e: PointerEvent) {
  const d = dragState.value
  if (!d || displayWidth.value <= 0 || displayHeight.value <= 0) return
  const dx = (e.clientX - d.startClientX) / displayWidth.value
  const dy = (e.clientY - d.startClientY) / displayHeight.value
  const minFrac = 0.08
  const lockedRatio = aspectForMode(cropMode.value)
  const imgRatio = naturalWidth.value && naturalHeight.value ? naturalWidth.value / naturalHeight.value : 1

  if (d.kind === 'move') {
    crop.x = Math.max(0, Math.min(1 - d.startW, d.startX + dx))
    crop.y = Math.max(0, Math.min(1 - d.startH, d.startY + dy))
    return
  }

  let left = d.startX
  let top = d.startY
  let right = d.startX + d.startW
  let bottom = d.startY + d.startH

  if (d.kind === 'nw' || d.kind === 'sw') {
    left = Math.max(0, Math.min(right - minFrac, d.startX + dx))
  }
  if (d.kind === 'ne' || d.kind === 'se') {
    right = Math.min(1, Math.max(left + minFrac, d.startX + d.startW + dx))
  }
  if (d.kind === 'nw' || d.kind === 'ne') {
    top = Math.max(0, Math.min(bottom - minFrac, d.startY + dy))
  }
  if (d.kind === 'sw' || d.kind === 'se') {
    bottom = Math.min(1, Math.max(top + minFrac, d.startY + d.startH + dy))
  }

  if (lockedRatio) {
    let w = right - left
    let h = (w * imgRatio) / lockedRatio
    const maxH = d.kind === 'nw' || d.kind === 'ne' ? bottom : 1 - top
    if (h > maxH) {
      h = maxH
      w = (h * lockedRatio) / imgRatio
    }
    if (d.kind === 'nw' || d.kind === 'sw') {
      left = right - w
    } else {
      right = left + w
    }
    if (d.kind === 'nw' || d.kind === 'ne') {
      top = bottom - h
    } else {
      bottom = top + h
    }
  }

  crop.x = Math.max(0, left)
  crop.y = Math.max(0, top)
  crop.w = Math.max(minFrac, Math.min(1 - crop.x, right - left))
  crop.h = Math.max(minFrac, Math.min(1 - crop.y, bottom - top))
}

function onPointerUp() {
  if (!dragState.value) return
  dragState.value = null
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', onPointerUp)
  schedulePreview()
}

function schedulePreview() {
  if (previewTimer) clearTimeout(previewTimer)
  previewTimer = setTimeout(() => {
    void computeOutput()
  }, 120)
}

async function computeOutput() {
  const file = props.file
  const el = imgEl.value
  if (!file || !el || !naturalWidth.value || !naturalHeight.value) return
  if (dimensionError.value) return

  const seq = ++previewSeq
  if (directUpload.value) {
    previewBlob.value = file
    previewWidth.value = naturalWidth.value
    previewHeight.value = naturalHeight.value
    previewBytes.value = file.size
    if (croppedBaseUrl.value) {
      URL.revokeObjectURL(croppedBaseUrl.value)
      croppedBaseUrl.value = ''
    }
    if (outputPreviewUrl.value) {
      URL.revokeObjectURL(outputPreviewUrl.value)
      outputPreviewUrl.value = ''
    }
    computing.value = false
    return
  }

  computing.value = true
  try {
    const sx = cropMode.value === 'none' ? 0 : Math.round(crop.x * naturalWidth.value)
    const sy = cropMode.value === 'none' ? 0 : Math.round(crop.y * naturalHeight.value)
    const { w: sw, h: sh } = croppedDims.value
    const { w: dw, h: dh } = scaledDims.value

    // 若做了裁剪，同步生成一份裁剪底图供第 2 步双层对比使用；未裁剪直接复用 objectUrl
    if (cropMode.value !== 'none') {
      const baseCanvas = document.createElement('canvas')
      const maxPrev = 960
      const baseScale = Math.max(sw, sh) > maxPrev ? maxPrev / Math.max(sw, sh) : 1
      baseCanvas.width = Math.max(1, Math.round(sw * baseScale))
      baseCanvas.height = Math.max(1, Math.round(sh * baseScale))
      const bctx = baseCanvas.getContext('2d')
      if (bctx) {
        bctx.imageSmoothingEnabled = true
        bctx.imageSmoothingQuality = 'high'
        bctx.drawImage(el, sx, sy, sw, sh, 0, 0, baseCanvas.width, baseCanvas.height)
        const baseBlob = await new Promise<Blob | null>((resolve) =>
          baseCanvas.toBlob((b) => resolve(b), 'image/webp', 0.85),
        )
        if (seq === previewSeq && baseBlob) {
          const nextBase = URL.createObjectURL(baseBlob)
          if (croppedBaseUrl.value) URL.revokeObjectURL(croppedBaseUrl.value)
          croppedBaseUrl.value = nextBase
        }
      }
    } else if (croppedBaseUrl.value) {
      URL.revokeObjectURL(croppedBaseUrl.value)
      croppedBaseUrl.value = ''
    }

    const canvas = document.createElement('canvas')
    canvas.width = dw
    canvas.height = dh
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    if (outputFormat.value === 'image/jpeg') {
      ctx.fillStyle = '#ffffff'
      ctx.fillRect(0, 0, dw, dh)
    }
    ctx.imageSmoothingEnabled = true
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(el, sx, sy, sw, sh, 0, 0, dw, dh)

    const q = outputFormat.value === 'image/png' ? undefined : quality.value / 100
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob((b) => resolve(b), outputFormat.value, q),
    )
    if (seq !== previewSeq || !blob) return
    previewBlob.value = blob
    previewWidth.value = dw
    previewHeight.value = dh
    previewBytes.value = blob.size

    const nextUrl = URL.createObjectURL(blob)
    if (outputPreviewUrl.value) URL.revokeObjectURL(outputPreviewUrl.value)
    outputPreviewUrl.value = nextUrl
  } finally {
    if (seq === previewSeq) computing.value = false
  }
}

const isTooLarge = computed(() => previewBytes.value > MAX_UPLOAD_BYTES)

const cropBoxStyle = computed(() => ({
  left: `${crop.x * 100}%`,
  top: `${crop.y * 100}%`,
  width: `${crop.w * 100}%`,
  height: `${crop.h * 100}%`,
}))

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

function handleConfirm() {
  if (!previewBlob.value || isTooLarge.value || computing.value || dimensionError.value) return
  let ext = 'webp'
  if (directUpload.value && props.file) {
    const m = props.file.name.toLowerCase().match(/\.(png|jpe?g|webp|gif)$/)
    ext = m ? m[1].replace('jpeg', 'jpg') : 'png'
  } else if (outputFormat.value === 'image/jpeg') {
    ext = 'jpg'
  } else if (outputFormat.value === 'image/png') {
    ext = 'png'
  }
  emit('confirm', { blob: previewBlob.value, filename: `upload.${ext}`, name: imageName.value.trim() })
}

onBeforeUnmount(() => {
  cleanupUrls()
  if (previewTimer) clearTimeout(previewTimer)
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', onPointerUp)
})
</script>

<template>
  <CsModal
    v-model:visible="visible"
    header="上传图片"
    size="large"
    scrollable
    :close-on-click-overlay="false"
  >
    <CsSpaceBetween direction="vertical" size="m">
      <!-- 顶部 Cloudscape Steps 分步导航 -->
      <div class="steps-bar">
        <CsSteps
          :steps="stepItems"
          orientation="horizontal"
          interactive
          aria-label="图片处理步骤"
          @step-click="goToStep"
        />
      </div>

      <CsAlert v-if="isGifSource" type="info">
        GIF 动图已默认开启原图直传以保留动画帧。
      </CsAlert>

      <CsAlert v-if="isTooLarge" type="error">
        当前体积 {{ formatBytes(previewBytes) }}，超过 5 MB 上限，请缩小比例或降低质量。
      </CsAlert>

      <div class="process-layout">
        <!-- 左侧预览舞台：步骤 1 展示裁剪框；步骤 2 展示双层缩放对比；步骤 3 展示成图 -->
        <div class="stage-panel">
          <div class="stage-canvas-wrap">
            <!-- 原始 Image 始终保留在 DOM 中供 Canvas 采样 -->
            <div
              v-if="objectUrl"
              class="stage-img-box"
              :class="{ 'is-hidden': !directUpload && activeStep > 0 }"
            >
              <img
                ref="imgEl"
                :src="objectUrl"
                alt="待上传图片预览"
                class="stage-img"
                draggable="false"
                @load="onImageLoad"
              />
              <div
                v-if="!directUpload && activeStep === 0 && cropMode !== 'none' && naturalWidth > 0"
                class="crop-overlay"
              >
                <div
                  class="crop-box"
                  :style="cropBoxStyle"
                  @pointerdown="startDrag('move', $event)"
                >
                  <span class="crop-grid-v1" />
                  <span class="crop-grid-v2" />
                  <span class="crop-grid-h1" />
                  <span class="crop-grid-h2" />
                  <span class="crop-handle is-nw" @pointerdown="startDrag('nw', $event)" />
                  <span class="crop-handle is-ne" @pointerdown="startDrag('ne', $event)" />
                  <span class="crop-handle is-sw" @pointerdown="startDrag('sw', $event)" />
                  <span class="crop-handle is-se" @pointerdown="startDrag('se', $event)" />
                </div>
              </div>
            </div>

            <!-- 步骤 2：底层原图 + 上层缩放图叠加对比（<100% 底层淡化，>100% 上层淡化） -->
            <div
              v-if="!directUpload && activeStep === 1 && naturalWidth > 0"
              class="scale-compare-stage"
              :style="{ aspectRatio: `${croppedDims.w} / ${croppedDims.h}` }"
            >
              <img
                :src="croppedBaseUrl || objectUrl"
                alt="原图参考层"
                class="scale-layer scale-layer-base"
                :style="scaleCompare.baseStyle"
                draggable="false"
              />
              <img
                :src="outputPreviewUrl || croppedBaseUrl || objectUrl"
                alt="缩放后预览层"
                class="scale-layer scale-layer-scaled"
                :class="{ 'is-enlarged': scalePercent > 100, 'is-shrunk': scalePercent < 100 }"
                :style="scaleCompare.scaledStyle"
                draggable="false"
              />
            </div>

            <!-- 步骤 3：最终输出成图预览 -->
            <div
              v-if="!directUpload && activeStep === 2 && (outputPreviewUrl || objectUrl)"
              class="stage-img-box"
            >
              <img
                :src="outputPreviewUrl || objectUrl"
                alt="处理后预览"
                class="stage-img"
                draggable="false"
              />
            </div>
          </div>

          <div v-if="file" class="stats-bar">
            <div class="stat-col">
              <span class="stat-label">原始图片</span>
              <span class="stat-val">
                {{ naturalWidth }} × {{ naturalHeight }}（{{ formatBytes(file.size) }}）
              </span>
            </div>
            <div class="stat-col">
              <span class="stat-label">当前输出</span>
              <span class="stat-val">
                <template v-if="computing">计算中…</template>
                <template v-else>
                  {{ previewWidth }} × {{ previewHeight }}（{{ formatBytes(previewBytes) }}）
                </template>
              </span>
            </div>
          </div>
        </div>

        <!-- 右侧按步骤切换的参数面板 -->
        <div class="controls-panel">
          <CsSpaceBetween direction="vertical" size="m">
            <!-- 步骤 1：裁剪 -->
            <template v-if="activeStep === 0 || directUpload">
              <CsFormField label="处理方式">
                <CsToggle v-model="directUpload">
                  原图直传
                </CsToggle>
              </CsFormField>

              <CsFormField v-if="directUpload" label="名称（可选）">
                <CsInput
                  v-model="imageName"
                  :maxlength="120"
                  placeholder="例如：节点导入示意图"
                />
              </CsFormField>

              <template v-if="!directUpload">
                <CsFormField label="裁剪比例">
                  <CsSelect v-model="cropMode" :options="cropModeOptions" />
                </CsFormField>

                <div v-if="naturalWidth > 0" class="step-hint-box">
                  裁剪后尺寸：<strong>{{ croppedDims.w }} × {{ croppedDims.h }} px</strong>
                </div>
              </template>
            </template>

            <!-- 步骤 2：缩放 -->
            <template v-else-if="activeStep === 1">
              <CsFormField
                :label="`缩放比例（${scalePercent}%）`"
                :error-text="dimensionError"
              >
                <CsSlider
                  v-model="scalePercent"
                  :min="MIN_SCALE_PERCENT"
                  :max="MAX_SCALE_PERCENT"
                  :step="1"
                  :reference-values="[10, 50, 100, 150, 200]"
                />
              </CsFormField>

              <div class="scale-presets">
                <CsButton
                  v-for="pct in [25, 50, 75, 100, 150, 200]"
                  :key="pct"
                  :variant="scalePercent === pct ? 'primary' : 'normal'"
                  @click="scalePercent = pct"
                >
                  {{ pct }}%
                </CsButton>
              </div>

              <div v-if="naturalWidth > 0" class="step-hint-box">
                <div>
                  缩放前：<strong>{{ croppedDims.w }} × {{ croppedDims.h }} px</strong>
                </div>
                <div>
                  缩放后：<strong>{{ scaledDims.w }} × {{ scaledDims.h }} px</strong>
                  <span class="hint-muted">（{{ scalePercent }}%）</span>
                </div>
              </div>
            </template>

            <!-- 步骤 3：格式与压缩 -->
            <template v-else>
              <CsFormField label="输出格式">
                <CsSelect v-model="outputFormat" :options="formatOptions" />
              </CsFormField>

              <CsFormField
                v-if="outputFormat !== 'image/png'"
                :label="`压缩质量（${quality}%）`"
              >
                <CsSlider v-model="quality" :min="40" :max="95" :step="1" />
              </CsFormField>

              <CsFormField label="名称（可选）">
                <CsInput
                  v-model="imageName"
                  :maxlength="120"
                  placeholder="例如：节点导入示意图"
                />
              </CsFormField>
            </template>
          </CsSpaceBetween>
        </div>
      </div>
    </CsSpaceBetween>

    <template #footer>
      <div class="modal-footer-bar">
        <CsButton variant="link" :disabled="uploading" @click="visible = false">取消</CsButton>

        <CsSpaceBetween direction="horizontal" size="xs">
          <template v-if="directUpload">
            <CsButton
              variant="primary"
              :loading="uploading"
              :disabled="!previewBlob || computing || isTooLarge"
              @click="handleConfirm"
            >
              上传
            </CsButton>
          </template>
          <template v-else>
            <CsButton
              v-if="activeStep > 0"
              :disabled="uploading"
              @click="goToStep(activeStep - 1)"
            >
              上一步
            </CsButton>

            <CsButton
              v-if="activeStep < 2"
              variant="primary"
              :disabled="activeStep === 1 && Boolean(dimensionError)"
              @click="goToStep(activeStep + 1)"
            >
              下一步
            </CsButton>

            <CsButton
              v-else
              variant="primary"
              :loading="uploading"
              :disabled="!previewBlob || computing || isTooLarge || Boolean(dimensionError)"
              @click="handleConfirm"
            >
              上传
            </CsButton>
          </template>
        </CsSpaceBetween>
      </div>
    </template>
  </CsModal>
</template>

<style scoped lang="scss">
.steps-bar {
  padding: 10px 14px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  background: var(--color-background-cell-shaded-twxsbz);
}

.process-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(240px, 1fr);
  gap: 20px;
  align-items: start;
}

.stage-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.stage-canvas-wrap {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 260px;
  max-height: 380px;
  padding: 12px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  background: var(--color-background-cell-shaded-twxsbz);
  overflow: hidden;
  user-select: none;
}

.stage-img-box {
  position: relative;
  display: inline-flex;
  max-width: 100%;
  max-height: 356px;

  &.is-hidden {
    position: absolute;
    width: 0;
    height: 0;
    opacity: 0;
    pointer-events: none;
    overflow: hidden;
  }
}

.stage-img {
  display: block;
  max-width: 100%;
  max-height: 356px;
  width: auto;
  height: auto;
  object-fit: contain;
  pointer-events: none;
}

.scale-compare-stage {
  position: relative;
  max-width: 100%;
  max-height: 356px;
  width: 100%;
  height: auto;
  display: flex;
  align-items: center;
  justify-content: center;
}

.scale-layer {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  object-fit: contain;
  pointer-events: none;
  transition: width 0.12s ease, height 0.12s ease, opacity 0.12s ease;
}

.scale-layer-base {
  z-index: 1;
  box-shadow: 0 0 0 1px var(--color-border-divider-default-diwd4w);
}

.scale-layer-scaled {
  z-index: 2;

  &.is-shrunk {
    box-shadow: 0 0 0 2px var(--color-border-item-selected-7104rh, #006ce0);
  }

  &.is-enlarged {
    box-shadow: 0 0 0 2px var(--color-border-item-selected-7104rh, #006ce0);
  }
}

.scale-presets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.crop-overlay {
  position: absolute;
  inset: 0;
  overflow: hidden;
}

.crop-box {
  position: absolute;
  border: 2px solid #ffffff;
  box-shadow: 0 0 0 9999px rgba(0, 0, 0, 0.52);
  cursor: move;
  box-sizing: border-box;
}

.crop-grid-v1,
.crop-grid-v2,
.crop-grid-h1,
.crop-grid-h2 {
  position: absolute;
  pointer-events: none;
  background: rgba(255, 255, 255, 0.35);
}

.crop-grid-v1 { top: 0; bottom: 0; left: 33.33%; width: 1px; }
.crop-grid-v2 { top: 0; bottom: 0; left: 66.66%; width: 1px; }
.crop-grid-h1 { left: 0; right: 0; top: 33.33%; height: 1px; }
.crop-grid-h2 { left: 0; right: 0; top: 66.66%; height: 1px; }

.crop-handle {
  position: absolute;
  width: 12px;
  height: 12px;
  background: #ffffff;
  border: 2px solid var(--color-border-item-selected-7104rh, #006ce0);
  border-radius: 999px;
  box-sizing: border-box;

  &.is-nw { top: -6px; left: -6px; cursor: nwse-resize; }
  &.is-ne { top: -6px; right: -6px; cursor: nesw-resize; }
  &.is-sw { bottom: -6px; left: -6px; cursor: nesw-resize; }
  &.is-se { bottom: -6px; right: -6px; cursor: nwse-resize; }
}

.stats-bar {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  background: var(--color-background-container-content-mjfil9);
}

.stat-col {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.stat-label {
  font-size: 12px;
  color: var(--color-text-body-secondary-66ygbb);
}

.stat-val {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-body-default-b2us04);
}

.controls-panel {
  min-width: 0;
}

.step-hint-box {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
  border-radius: 8px;
  background: var(--color-background-cell-shaded-twxsbz);
  font-size: 12px;
  line-height: 1.55;
  color: var(--color-text-body-secondary-66ygbb);

  strong {
    color: var(--color-text-body-default-b2us04);
  }

  code {
    font-family: var(--x-font-mono);
    font-size: 12px;
    color: var(--color-text-link-default-qabnuk);
  }
}

.hint-muted {
  color: var(--color-text-body-secondary-66ygbb);
}

.modal-footer-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  gap: 12px;
}

@media (max-width: $bp-tablet-max) {
  .process-layout {
    grid-template-columns: 1fr;
  }
}
</style>
