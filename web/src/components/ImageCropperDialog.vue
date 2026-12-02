<script setup lang="ts">
import { ref, watch, nextTick, computed, onMounted, onUnmounted } from 'vue'
import { CsButton, CsIcon, CsModal, CsSlider, toast } from '@acdc-awa/cloudscape-vue'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    imageSrc: string
    title?: string
    targetSize?: number
    /** 导出格式：webp（默认，带透明通道且体积比 PNG 小 5-15 倍，不支持时自动回落 PNG）或 png。 */
    format?: 'webp' | 'png'
  }>(),
  {
    title: '裁剪图片',
    targetSize: 128,
    format: 'webp',
  }
)

const emit = defineEmits<{
  (e: 'update:modelValue', val: boolean): void
  (e: 'crop', dataUrl: string): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const canvasRef = ref<HTMLCanvasElement | null>(null)
const previewCanvasRef = ref<HTMLCanvasElement | null>(null)
/** 弹窗正文容器：舞台宽度以它的实测宽度为准。 */
const containerRef = ref<HTMLElement | null>(null)

// 视图与变换状态
const scale = ref(1)
const minScale = ref(0.2)
const maxScale = ref(5)
const rotation = ref(0) // 0, 90, 180, 270
const offsetX = ref(0)
const offsetY = ref(0)
// 圆角（占裁剪框边长的百分比，0–50；50% 即正圆）。导出时烘焙进 PNG 的透明角里。
const cornerRadius = ref(0)
const cropRadius = computed(() => radiusForSide(cropBoxSize.value))
const formatRadius = (value: number) => `${value}%`

function radiusForSide(side: number): number {
  return (side * cornerRadius.value) / 100
}

/** 往当前路径追加圆角矩形（调用方负责 beginPath）；老浏览器走 arcTo 兜底。 */
function traceRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  radius: number
) {
  const r = Math.max(0, Math.min(radius, Math.min(w, h) / 2))
  if (typeof (ctx as any).roundRect === 'function') {
    ;(ctx as any).roundRect(x, y, w, h, r)
    return
  }
  ctx.moveTo(x + r, y)
  ctx.arcTo(x + w, y, x + w, y + h, r)
  ctx.arcTo(x + w, y + h, x, y + h, r)
  ctx.arcTo(x, y + h, x, y, r)
  ctx.arcTo(x, y, x + w, y, r)
  ctx.closePath()
}

const isDragging = ref(false)
const dragStart = { x: 0, y: 0 }
const dragOffsetStart = { x: 0, y: 0 }

const imgObj = ref<HTMLImageElement | null>(null)
const imageLoaded = ref(false)
const estimatedKb = ref(0)

// 裁剪舞台与裁剪框的基准尺寸（逻辑像素，正方形）。
// 裁剪框固定占舞台的 CROP_BOX_SIZE / STAGE_SIZE，窄视口下按同一比例一起收缩：
// 原来是两个写死的 340 / 260，≤360px 视口里弹窗被压到 94vw，340px 的舞台右侧
// 被弹窗的 overflow:hidden 裁掉约 34px，裁剪框也不再居中。
const STAGE_SIZE = 340
const CROP_BOX_SIZE = 260
const STAGE_MIN = 240
/** 舞台与正文容器之间保留的余量（含边框/滚动条）。 */
const STAGE_GAP = 4
// 小预览的 CSS 尺寸（后备缓冲再乘 dpr）
const PREVIEW_SIZE = 32

const stageSize = ref(STAGE_SIZE)
const cropBoxSize = computed(() => Math.round((stageSize.value * CROP_BOX_SIZE) / STAGE_SIZE))

// canvas 后备缓冲必须按设备像素比放大：直接用 CSS 像素当 width/height，
// Retina 屏和浏览器 125%/150% 缩放下裁剪预览与 64px 小预览都会发虚。
// 上限取 3，避免 4K/5K 屏上无意义地放大内存占用。
const dpr = ref(typeof window !== 'undefined' ? Math.min(window.devicePixelRatio || 1, 3) : 1)

function syncStageSize() {
  // 舞台尺寸必须服从弹窗正文区的**实测**宽度：不同 size 档的 modal 宽度、
  // 正文左右 20px 内边距、以及窄视口下的 94vw 收缩都在 CSS 里，靠常量推算
  // 必然在某一档对不上（曾按 480px 估算，实际 small 档只有 320px，黑色舞台
  // 比弹窗还宽、左右溢出）。
  const container = containerRef.value
  const avail = container
    ? Math.floor(container.getBoundingClientRect().width) - STAGE_GAP
    : Math.floor(Math.min(window.innerWidth * 0.94, 600)) - 44
  const next = Math.max(STAGE_MIN, Math.min(STAGE_SIZE, avail))
  if (next === stageSize.value) return

  // 按裁剪框的缩放比例等比换算，保住用户已经调好的构图。
  // 这里不能直接 resetTransform：移动端软键盘弹出会触发 resize，
  // 那样会把用户刚拖好的裁剪位置清掉。
  const prevBox = cropBoxSize.value
  stageSize.value = next
  const k = cropBoxSize.value / prevBox
  if (imgObj.value && Number.isFinite(k) && k > 0) {
    scale.value *= k
    minScale.value *= k
    maxScale.value *= k
    offsetX.value *= k
    offsetY.value *= k
  }

  nextTick(() => {
    draw()
    updatePreview()
  })
}

function syncDpr() {
  const next = Math.min(window.devicePixelRatio || 1, 3)
  if (next === dpr.value) return
  dpr.value = next
  // 必须等一帧：dpr 是 canvas :width/:height 的绑定源，Vue 在微任务里写这两个属性时
  // 会清空位图并重置 ctx。同步 draw() 画进的是旧尺寸缓冲，随后即被清掉且无人补画
  // （窗口拖到不同缩放的显示器且宽度不变时就会命中）。
  nextTick(() => {
    draw()
    updatePreview()
  })
}

function onViewportChange() {
  syncStageSize()
  syncDpr()
}

// 弹窗在 visible 变为 true 后才挂到 DOM，正文宽度此时才可测；同时监听容器
// 自身尺寸（窗口缩放、滚动条出现、modal size 变化都会改变它）。
let containerObserver: ResizeObserver | null = null
watch(containerRef, (el) => {
  containerObserver?.disconnect()
  containerObserver = null
  if (!el || typeof ResizeObserver === 'undefined') return
  containerObserver = new ResizeObserver(() => syncStageSize())
  containerObserver.observe(el)
  syncStageSize()
})

onMounted(() => {
  syncStageSize()
  window.addEventListener('resize', onViewportChange)
})

onUnmounted(() => {
  window.removeEventListener('resize', onViewportChange)
  containerObserver?.disconnect()
})

watch(
  () => [props.modelValue, props.imageSrc],
  ([val, src]) => {
    if (val && src) {
      syncStageSize()
      syncDpr()
      loadImage(src as string)
    } else {
      imageLoaded.value = false
    }
  }
)

function loadImage(src: string) {
  imageLoaded.value = false
  imgObj.value = null
  const img = new Image()
  img.crossOrigin = 'anonymous'
  img.onload = () => {
    imgObj.value = img
    imageLoaded.value = true
    resetTransform()
    nextTick(() => {
      draw()
      updatePreview()
    })
  }
  img.onerror = () => {
    imgObj.value = null
    imageLoaded.value = false
    toast.error('图片加载失败，请检查图片格式或重新选择')
  }
  img.src = src
}

function resetTransform() {
  if (!imgObj.value) return
  const { width, height } = imgObj.value
  const fitScale = Math.max(cropBoxSize.value / width, cropBoxSize.value / height)
  scale.value = fitScale
  minScale.value = fitScale * 0.5
  maxScale.value = fitScale * 4
  offsetX.value = 0
  offsetY.value = 0
  rotation.value = 0
}

function rotate(deg: number) {
  rotation.value = (rotation.value + deg + 360) % 360
  draw()
  updatePreview()
}

function onWheel(e: WheelEvent) {
  e.preventDefault()
  const factor = e.deltaY < 0 ? 1.08 : 0.92
  const next = Math.max(minScale.value, Math.min(maxScale.value, scale.value * factor))
  scale.value = Number(next.toFixed(3))
  draw()
  updatePreview()
}

function onMouseDown(e: MouseEvent) {
  isDragging.value = true
  dragStart.x = e.clientX
  dragStart.y = e.clientY
  dragOffsetStart.x = offsetX.value
  dragOffsetStart.y = offsetY.value
}

function onMouseMove(e: MouseEvent) {
  if (!isDragging.value) return
  const dx = e.clientX - dragStart.x
  const dy = e.clientY - dragStart.y
  offsetX.value = dragOffsetStart.x + dx
  offsetY.value = dragOffsetStart.y + dy
  draw()
  updatePreview()
}

function onMouseUp() {
  isDragging.value = false
}

// 触摸事件
function onTouchStart(e: TouchEvent) {
  if (e.touches.length === 1) {
    isDragging.value = true
    dragStart.x = e.touches[0].clientX
    dragStart.y = e.touches[0].clientY
    dragOffsetStart.x = offsetX.value
    dragOffsetStart.y = offsetY.value
  }
}

function onTouchMove(e: TouchEvent) {
  if (!isDragging.value || e.touches.length !== 1) return
  const dx = e.touches[0].clientX - dragStart.x
  const dy = e.touches[0].clientY - dragStart.y
  offsetX.value = dragOffsetStart.x + dx
  offsetY.value = dragOffsetStart.y + dy
  draw()
  updatePreview()
}

function draw() {
  const canvas = canvasRef.value
  if (!canvas || !imgObj.value) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.clearRect(0, 0, canvas.width, canvas.height)
  ctx.save()

  // 后备缓冲是 stageSize × dpr，先把坐标系换算回 CSS 像素，
  // 之后所有几何量都按 stageSize 计算，与裁剪框、导出比例保持同一套口径
  ctx.scale(dpr.value, dpr.value)

  // 移至画布中心
  ctx.translate(stageSize.value / 2 + offsetX.value, stageSize.value / 2 + offsetY.value)
  ctx.rotate((rotation.value * Math.PI) / 180)
  ctx.scale(scale.value, scale.value)

  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(imgObj.value, -imgObj.value.width / 2, -imgObj.value.height / 2)
  ctx.restore()

  // 圆角预览：把裁剪框内的四个角清成透明（露出舞台底色），
  // 与导出结果的圆角口径一致；半径 0 时 path 为空，不会有任何像素被清掉。
  const radius = cropRadius.value
  if (radius > 0) {
    const box = cropBoxSize.value
    const origin = (stageSize.value - box) / 2
    ctx.save()
    ctx.setTransform(dpr.value, 0, 0, dpr.value, 0, 0)
    ctx.globalCompositeOperation = 'destination-out'
    ctx.beginPath()
    ctx.rect(origin, origin, box, box)
    traceRoundedRect(ctx, origin, origin, box, box, radius)
    ctx.fill('evenodd')
    ctx.restore()
  }
}

function generateCroppedDataUrl(): string {
  if (!imgObj.value) return ''
  const size = props.targetSize || 256
  const cropCanvas = document.createElement('canvas')
  cropCanvas.width = size
  cropCanvas.height = size
  const ctx = cropCanvas.getContext('2d')
  if (!ctx) return ''

  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'

  // 圆角裁切：透明角直接烘焙进导出的 PNG
  ctx.beginPath()
  traceRoundedRect(ctx, 0, 0, size, size, radiusForSide(size))
  ctx.clip()

  const ratio = size / cropBoxSize.value
  ctx.translate(size / 2 + offsetX.value * ratio, size / 2 + offsetY.value * ratio)
  ctx.rotate((rotation.value * Math.PI) / 180)
  ctx.scale(scale.value * ratio, scale.value * ratio)
  ctx.drawImage(imgObj.value, -imgObj.value.width / 2, -imgObj.value.height / 2)

  if (props.format === 'webp') {
    const webp = cropCanvas.toDataURL('image/webp', 0.9)
    if (webp.startsWith('data:image/webp')) {
      return webp
    }
  }
  return cropCanvas.toDataURL('image/png')
}

function updatePreview() {
  const previewCanvas = previewCanvasRef.value
  if (!previewCanvas || !imgObj.value) return
  const ctx = previewCanvas.getContext('2d')
  if (!ctx) return

  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.clearRect(0, 0, previewCanvas.width, previewCanvas.height)
  ctx.save()
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.scale(dpr.value, dpr.value)

  ctx.beginPath()
  traceRoundedRect(ctx, 0, 0, PREVIEW_SIZE, PREVIEW_SIZE, radiusForSide(PREVIEW_SIZE))
  ctx.clip()

  const ratio = PREVIEW_SIZE / cropBoxSize.value
  ctx.save()
  ctx.translate(PREVIEW_SIZE / 2 + offsetX.value * ratio, PREVIEW_SIZE / 2 + offsetY.value * ratio)
  ctx.rotate((rotation.value * Math.PI) / 180)
  ctx.scale(scale.value * ratio, scale.value * ratio)
  ctx.drawImage(imgObj.value, -imgObj.value.width / 2, -imgObj.value.height / 2)
  ctx.restore()
  // 外层 restore 同时解除圆角裁剪，避免下次重绘时旧裁剪区（旧半径）继续生效
  ctx.restore()

  // 计算输出 Base64 大小
  const dataUrl = generateCroppedDataUrl()
  estimatedKb.value = Math.round((dataUrl.length * 0.75) / 1024)
}

function handleConfirm() {
  const dataUrl = generateCroppedDataUrl()
  emit('crop', dataUrl)
  visible.value = false
}
</script>

<template>
  <CsModal
    v-model:visible="visible"
    :header="title"
    size="medium"
    :close-on-click-overlay="false"
  >
    <div ref="containerRef" class="cropper-container">
      <div
        class="cropper-stage"
        :style="{ width: stageSize + 'px', height: stageSize + 'px' }"
        @mousedown="onMouseDown"
        @mousemove="onMouseMove"
        @mouseup="onMouseUp"
        @mouseleave="onMouseUp"
        @touchstart.passive="onTouchStart"
        @touchmove.passive="onTouchMove"
        @touchend="onMouseUp"
        @wheel="onWheel"
      >
        <canvas
          ref="canvasRef"
          :width="stageSize * dpr"
          :height="stageSize * dpr"
          class="cropper-canvas"
        />

        <!-- 裁剪遮罩与裁剪框 -->
        <div class="cropper-mask">
          <div
            class="crop-box"
            :style="{
              width: cropBoxSize + 'px',
              height: cropBoxSize + 'px',
              borderRadius: cropRadius + 'px',
            }"
          >
            <div class="crop-grid">
              <span class="grid-line h1" />
              <span class="grid-line h2" />
              <span class="grid-line v1" />
              <span class="grid-line v2" />
            </div>
          </div>
        </div>
      </div>

      <!-- 控制工具栏 -->
      <div class="cropper-controls">
        <div class="zoom-slider-row">
          <CsIcon name="zoom-out" class="ctrl-icon" />
          <CsSlider
            v-model="scale"
            :min="minScale"
            :max="maxScale"
            :step="0.02"
            aria-label="缩放"
            @change="() => { draw(); updatePreview() }"
          />
          <CsIcon name="zoom-in" class="ctrl-icon" />
        </div>

        <div class="radius-slider-row">
          <span class="ctrl-label">圆角</span>
          <CsSlider
            v-model="cornerRadius"
            :min="0"
            :max="50"
            :step="1"
            aria-label="圆角弧度"
            :value-formatter="formatRadius"
            @change="() => { draw(); updatePreview() }"
          />
          <span class="ctrl-value">{{ Math.round(cornerRadius) }}%</span>
        </div>

        <div class="action-btn-row">
          <div class="rotate-row">
            <CsButton icon-name="undo" :wrap-text="false" @click="rotate(-90)">向左旋转</CsButton>
            <CsButton icon-name="redo" :wrap-text="false" @click="rotate(90)">向右旋转</CsButton>
            <CsButton icon-name="refresh" :wrap-text="false" @click="() => { resetTransform(); draw(); updatePreview() }">
              复位
            </CsButton>
          </div>

          <div class="preview-mini">
            <canvas
              ref="previewCanvasRef"
              :width="PREVIEW_SIZE * dpr"
              :height="PREVIEW_SIZE * dpr"
              class="preview-canvas"
            />
            <div class="size-hint">
              <span>{{ targetSize }}×{{ targetSize }}</span>
              <span class="kb-text">~{{ estimatedKb }} KB</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <CsButton @click="visible = false">取消</CsButton>
      <CsButton variant="primary" icon-name="check" :disabled="!imageLoaded" @click="handleConfirm">
        完成裁剪并应用
      </CsButton>
    </template>
  </CsModal>
</template>

<style scoped lang="scss">
.cropper-container {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
}

.cropper-stage {
  position: relative;
  border-radius: 8px;
  overflow: hidden;
  background: #1e1e24;
  cursor: grab;
  user-select: none;
  touch-action: none;
  box-shadow: inset 0 0 10px rgba(0, 0, 0, 0.4);

  &:active {
    cursor: grabbing;
  }
}

.cropper-canvas {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}

.cropper-mask {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  box-shadow: 0 0 0 9999px rgba(0, 0, 0, 0.55);
}

.crop-box {
  position: relative;
  border: 2px solid var(--color-text-status-info-su6k9n, #006ce0);
  border-radius: 16px;
  box-shadow: 0 0 0 9999px rgba(0, 0, 0, 0.55);
  box-sizing: border-box;
}

.crop-grid {
  width: 100%;
  height: 100%;
  position: relative;

  .grid-line {
    position: absolute;
    background: rgba(255, 255, 255, 0.25);

    &.h1 { top: 33.33%; left: 0; right: 0; height: 1px; }
    &.h2 { top: 66.66%; left: 0; right: 0; height: 1px; }
    &.v1 { left: 33.33%; top: 0; bottom: 0; width: 1px; }
    &.v2 { left: 66.66%; top: 0; bottom: 0; width: 1px; }
  }
}

.cropper-controls {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.zoom-slider-row,
.radius-slider-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 4px;

  .ctrl-icon {
    color: var(--color-text-body-secondary-66ygbb);
    flex: none;
  }

  .ctrl-label {
    flex: none;
    font-size: 12px;
    color: var(--color-text-body-secondary-66ygbb);
  }

  .ctrl-value {
    flex: none;
    min-width: 32px;
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-body-secondary-66ygbb);
    text-align: end;
  }

  /* 官方类名带哈希后缀，必须是属性选择器才能命中 */
  :deep([class*='awsui_root_pcgz5']) {
    flex: 1 1 auto;
    min-width: 120px;
  }
}

.action-btn-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.rotate-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.preview-mini {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--color-background-layout-main-y4565g);
  padding: 4px 8px;
  border-radius: 8px;
  border: 1px solid var(--color-border-divider-default-diwd4w);
}

.preview-canvas {
  width: 32px;
  height: 32px;
  /* 棋盘格衬底：让烘焙进 PNG 的透明圆角可见 */
  background-color: #fff;
  background-image:
    linear-gradient(45deg, #e2e8f0 25%, transparent 25%, transparent 75%, #e2e8f0 75%),
    linear-gradient(45deg, #e2e8f0 25%, transparent 25%, transparent 75%, #e2e8f0 75%);
  background-position: 0 0, 4px 4px;
  background-size: 8px 8px;
  border: 1px solid rgba(0, 0, 0, 0.08);
}

:global(html.dark) .preview-canvas {
  background-color: #1e293b;
  background-image:
    linear-gradient(45deg, #334155 25%, transparent 25%, transparent 75%, #334155 75%),
    linear-gradient(45deg, #334155 25%, transparent 25%, transparent 75%, #334155 75%);
  border-color: rgba(255, 255, 255, 0.14);
}

.size-hint {
  display: flex;
  flex-direction: column;
  font-size: 12px;
  line-height: 1.2;
  color: var(--color-text-status-inactive-fqjc97);

  .kb-text {
    color: var(--color-text-status-info-su6k9n, #006ce0);
    font-weight: 600;
  }
}

</style>
