<template>
  <div v-if="active" class="space-y-3 rounded-lg border border-default bg-default p-3 sm:p-4">
    <header
      class="flex items-center gap-2 border-b border-default pb-2"
    >
      <UIcon name="i-lucide-scan-line" class="size-5 shrink-0" />
      <h2 class="min-w-0 flex-1 truncate text-base font-semibold">{{ t('ui.camera_scan') }}</h2>
      <span
        v-if="pages.length"
        class="shrink-0 rounded-full bg-elevated px-2 py-0.5 text-xs tabular-nums text-muted"
      >
        {{ t('ui.scan_pages_count', { p0: pages.length }) }}
      </span>
    </header>

    <main class="space-y-3">
      <div class="space-y-3">
        <!-- 继续拍下一页 + 新页默认增强模式 -->
        <div class="space-y-2">
          <UButton
            color="primary"
            variant="soft"
            icon="i-lucide-camera"
            class="min-h-12 w-full"
            :disabled="processing || generating"
            @click="openCapture"
          >
            {{ t('ui.add_next_page') }}
          </UButton>
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs text-muted">{{ t('ui.scan_mode') }}</span>
            <div class="flex flex-wrap items-center justify-end gap-1" role="group" :aria-label="t('ui.scan_mode')">
              <UButton
                v-for="option in modeOptions"
                :key="option.value"
                size="xs"
                :variant="mode === option.value ? 'soft' : 'ghost'"
                :color="mode === option.value ? 'primary' : 'neutral'"
                class="min-h-10 px-2.5"
                :aria-pressed="mode === option.value"
                :disabled="processing || generating"
                @click="mode = option.value"
              >
                {{ t(option.label) }}
              </UButton>
            </div>
          </div>
        </div>

        <!-- 处理中 -->
        <div v-if="processing" class="space-y-2">
          <div
            role="status"
            class="flex items-center gap-2 rounded-lg border border-default bg-elevated px-3 py-2 text-sm"
          >
            <UIcon name="i-lucide-loader-circle" class="size-4 shrink-0 animate-spin text-primary" />
            <span class="min-w-0 flex-1">{{ processingLabel }}</span>
            <span v-if="progress > 0" class="shrink-0 text-xs tabular-nums text-muted">{{ progressPercent }}%</span>
          </div>
          <div v-if="progress > 0" class="h-1 overflow-hidden rounded-full bg-elevated">
            <div class="h-full rounded-full bg-primary transition-all" :style="{ width: progressPercent + '%' }"></div>
          </div>
        </div>

        <!-- 错误 / 成功提示 -->
        <div
          v-if="error"
          role="alert"
          class="flex items-start gap-2 rounded-lg border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
        >
          <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-4 shrink-0" />
          <span class="min-w-0 flex-1 break-words">{{ error }}</span>
        </div>
        <div
          v-if="success && !error"
          role="status"
          class="flex items-center gap-2 rounded-lg border border-success/40 bg-success/10 px-3 py-2 text-sm text-success"
        >
          <UIcon name="i-lucide-check-circle" class="size-4 shrink-0" />
          <span>{{ t('ui.scan_pdf_generated') }}</span>
        </div>

        <!-- 空状态 -->
        <div
          v-if="!pages.length && !processing"
          class="flex flex-col items-center gap-3 rounded-xl border border-dashed border-default px-4 py-10 text-center"
        >
          <UIcon name="i-lucide-scan-line" class="size-12 text-muted" />
          <p class="text-sm font-medium">{{ t('ui.scan_no_pages') }}</p>
          <p class="max-w-xs text-xs leading-relaxed text-muted">{{ t('ui.camera_scan_hint') }}</p>
          <UButton
            color="primary"
            icon="i-lucide-camera"
            class="min-h-11"
            :disabled="processing || generating"
            @click="openCapture"
          >
            {{ t('ui.scan_capture_or_select') }}
          </UButton>
        </div>

        <!-- 页面列表：拖动或方向键排序 -->
        <div v-if="pages.length" ref="listRef" class="space-y-2">
          <div
            v-for="(page, index) in pages"
            :key="page.id"
            :data-page-id="page.id"
            class="rounded-xl border border-default bg-elevated/40 p-2"
            :class="[
              draggingId === page.id ? 'opacity-50' : '',
              dragOverId === page.id && draggingId !== page.id ? 'ring-2 ring-primary' : ''
            ]"
          >
            <div class="flex items-start gap-2">
              <UButton
                square
                variant="ghost"
                color="neutral"
                size="sm"
                icon="i-lucide-grip-vertical"
                class="shrink-0 touch-none min-h-11 min-w-11"
                :aria-label="t('ui.page_order')"
                :disabled="processing || generating || pages.length < 2"
                @pointerdown.prevent="startDrag(page, $event)"
                @keydown.up.prevent="movePage(index, -1)"
                @keydown.down.prevent="movePage(index, 1)"
              />
              <button
                type="button"
                class="shrink-0 overflow-hidden rounded-lg border border-default bg-white"
                :aria-label="t('ui.reselect_corners')"
                :disabled="processing || generating"
                @click="openCrop(page)"
              >
                <img
                  :src="page.rectifiedUrl"
                  :alt="t('ui.preview')"
                  class="h-24 w-20 object-contain"
                  loading="lazy"
                />
              </button>
              <div class="min-w-0 flex-1 space-y-1.5">
                <div class="flex items-center justify-between gap-2">
                  <span class="inline-flex h-6 min-w-6 items-center justify-center rounded-full bg-primary/10 px-1.5 text-xs font-semibold tabular-nums text-primary">
                    {{ index + 1 }}
                  </span>
                  <UButton
                    square
                    variant="ghost"
                    color="error"
                    size="xs"
                    icon="i-lucide-trash-2"
                    class="min-h-10 min-w-10"
                    :aria-label="t('ui.delete')"
                    :disabled="processing || generating"
                    @click="deletePage(page)"
                  />
                </div>
                <div class="flex flex-wrap items-center gap-1" role="group" :aria-label="t('ui.scan_mode')">
                  <UButton
                    v-for="option in modeOptions"
                    :key="option.value"
                    size="xs"
                    :variant="page.mode === option.value ? 'soft' : 'ghost'"
                    :color="page.mode === option.value ? 'primary' : 'neutral'"
                    class="min-h-9 px-2"
                    :aria-pressed="page.mode === option.value"
                    :disabled="processing || generating"
                    @click="setPageMode(page, option.value)"
                  >
                    {{ t(option.label) }}
                  </UButton>
                </div>
                <div class="flex flex-wrap items-center gap-1">
                  <UButton
                    size="xs"
                    :variant="page.autoQuad ? 'soft' : 'ghost'"
                    :color="page.autoQuad ? 'primary' : 'neutral'"
                    icon="i-lucide-crop"
                    class="min-h-10"
                    :disabled="processing || generating"
                    @click="openCrop(page)"
                  >
                    {{ t('ui.reselect_corners') }}
                  </UButton>
                  <UButton
                    size="xs"
                    variant="ghost"
                    color="neutral"
                    icon="i-lucide-camera"
                    class="min-h-10"
                    :disabled="processing || generating"
                    @click="startRetake(page)"
                  >
                    {{ t('ui.retake') }}
                  </UButton>
                  <UButton
                    square
                    size="xs"
                    variant="ghost"
                    color="neutral"
                    icon="i-lucide-rotate-ccw"
                    class="min-h-10 min-w-10"
                    :aria-label="t('ui.rotate_left')"
                    :disabled="processing || generating"
                    @click="rotatePage(page, -90)"
                  />
                  <UButton
                    square
                    size="xs"
                    variant="ghost"
                    color="neutral"
                    icon="i-lucide-rotate-cw"
                    class="min-h-10 min-w-10"
                    :aria-label="t('ui.rotate_right')"
                    :disabled="processing || generating"
                    @click="rotatePage(page, 90)"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </main>

    <!-- 底部：纸张 + 生成 PDF 并打印 -->
    <footer class="border-t border-default bg-default">
      <div class="space-y-2 pt-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs text-muted">{{ t('ui.paper_size') }}</span>
          <div class="flex items-center gap-1" role="group" :aria-label="t('ui.paper_size')">
            <UButton
              v-for="size in paperOptions"
              :key="size"
              size="sm"
              :variant="paper === size ? 'soft' : 'ghost'"
              :color="paper === size ? 'primary' : 'neutral'"
              class="min-h-10 min-w-12"
              :aria-pressed="paper === size"
              :disabled="processing || generating"
              @click="paper = size"
            >
              {{ size }}
            </UButton>
          </div>
        </div>
        <UButton
          color="primary"
          icon="i-lucide-printer"
          class="min-h-12 w-full"
          :loading="generating"
          :disabled="!pages.length || processing || generating"
          @click="generatePdf"
        >
          {{ t('ui.generate_pdf_preview') }}
        </UButton>
      </div>
    </footer>

    <ScanCapture
      v-if="showCapture && active"
      :active="active"
      @captured="onCaptured"
      @close="onCaptureClose"
      @error="onCaptureError"
    />

    <QuadEditor
      v-if="editingPage"
      :image-url="editingImageUrl"
      :quad="editingPage.quad"
      :width="editingPage.width"
      :height="editingPage.height"
      @confirm="onQuadConfirm"
      @cancel="onQuadCancel"
    />
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import ScanCapture from './ScanCapture.vue'
import QuadEditor from './QuadEditor.vue'
import { defaultQuad } from '../../utils/scan/quad.js'
import { jpegFromCanvas, processScanImage } from '../../utils/scan/pipeline.js'
import { pagesToPdf } from '../../utils/scan/pdf.js'

const { t } = useI18n()

const props = defineProps({
  active: { type: Boolean, default: false }
})
const emit = defineEmits(['pdf'])

const modeOptions = [
  { value: 'color', label: 'ui.enhance_color' },
  { value: 'bw', label: 'ui.enhance_bw' },
  { value: 'original', label: 'ui.enhance_original' }
]
const paperOptions = ['A4', 'A5']

const pages = ref([])
const showCapture = ref(false)
const editingPage = ref(null)
const editingImageUrl = ref('')
const processing = ref(false)
const error = ref('')
const mode = ref('color')
const paper = ref('A4')

// 以下为内部辅助状态，不改变对外契约
const generating = ref(false)
const success = ref(false)
const progress = ref(0)
const processingPageNumber = ref(null)
const pendingReplaceId = ref(null)
const listRef = ref(null)
const draggingId = ref(null)
const dragOverId = ref(null)

let nextPageId = 1
let abortController = null
let opToken = 0
let dragPointerId = null
let disposed = false
const rawUrlMap = new Map()

const progressPercent = computed(() => Math.round((progress.value || 0) * 100))
const processingLabel = computed(() => t('ui.scanning_page', { p0: processingPageNumber.value || 1 }))

function describeError(err, key = 'ui.scan_failed') {
  const base = t(key)
  const detail = err && typeof err.message === 'string' ? err.message.trim() : ''
  return detail && detail !== base ? `${base}: ${detail}` : base
}

function revokeUrl(url) {
  if (!url) return
  try { URL.revokeObjectURL(url) } catch {
    // URL 可能已经释放
  }
}

function cleanupPage(page) {
  if (!page) return
  revokeUrl(page.rectifiedUrl)
  const rawUrl = rawUrlMap.get(page.id)
  if (rawUrl) {
    revokeUrl(rawUrl)
    rawUrlMap.delete(page.id)
  }
}

function beginOperation() {
  const token = ++opToken
  abortController = new AbortController()
  processing.value = true
  progress.value = 0
  error.value = ''
  success.value = false
  return {
    token,
    signal: abortController.signal,
    onProgress: value => {
      if (token !== opToken) return
      if (typeof value !== 'number' || !Number.isFinite(value)) return
      progress.value = Math.min(1, Math.max(0, value))
    }
  }
}

function isCurrentOperation(token) {
  return !disposed && token === opToken
}

function finishOperation(token) {
  if (token !== opToken) return
  abortController = null
  processing.value = false
  processingPageNumber.value = null
  progress.value = 0
}

function abortOperation() {
  if (abortController) abortController.abort()
  abortController = null
  opToken += 1
  processing.value = false
  processingPageNumber.value = null
  progress.value = 0
}

function normalizeAngle(degrees) {
  return ((Math.round((Number(degrees) || 0) / 90) * 90) % 360 + 360) % 360
}

// pipeline 自动找边失败时会返回 defaultQuad 但保持整图不裁切；
// 用坐标比对识别这种情况，以便拍照后直接引导用户拖四角
function isFallbackQuad(quad, width, height) {
  if (!Array.isArray(quad) || quad.length !== 4) return true
  if (!(width > 0) || !(height > 0)) return false
  let expected
  try {
    expected = defaultQuad(width, height)
  } catch {
    return false
  }
  if (!Array.isArray(expected) || expected.length !== 4) return false
  const toleranceX = Math.max(1, width * 0.01)
  const toleranceY = Math.max(1, height * 0.01)
  return quad.every((point, index) => {
    const target = expected[index]
    return Number.isFinite(point?.x) && Number.isFinite(point?.y) &&
      Math.abs(point.x - target.x) <= toleranceX &&
      Math.abs(point.y - target.y) <= toleranceY
  })
}

function sourceSize(source) {
  return {
    width: source.naturalWidth || source.width || 0,
    height: source.naturalHeight || source.height || 0
  }
}

async function decodeImage(blob) {
  if (typeof createImageBitmap === 'function') {
    try {
      return await createImageBitmap(blob)
    } catch {
      // 回退到 <img> 解码
    }
  }
  const url = URL.createObjectURL(blob)
  try {
    return await new Promise((resolve, reject) => {
      const img = new Image()
      img.onload = () => resolve(img)
      img.onerror = () => reject(new Error('image decode failed'))
      img.src = url
    })
  } finally {
    revokeUrl(url)
  }
}

function rotateSource(source, degrees) {
  const angle = normalizeAngle(degrees)
  const { width, height } = sourceSize(source)
  if (!width || !height) throw new Error('invalid image size')
  const swap = angle === 90 || angle === 270
  const canvas = document.createElement('canvas')
  canvas.width = swap ? height : width
  canvas.height = swap ? width : height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('no 2d context')
  ctx.imageSmoothingEnabled = true
  ctx.imageSmoothingQuality = 'high'
  ctx.translate(canvas.width / 2, canvas.height / 2)
  ctx.rotate((angle * Math.PI) / 180)
  ctx.drawImage(source, -width / 2, -height / 2, width, height)
  return canvas
}

async function rotatedJpeg(result, rotation) {
  const angle = normalizeAngle(rotation)
  if (!angle) return result.jpeg
  let source = result.rectified || null
  let decoded = null
  if (!source) {
    decoded = await decodeImage(result.jpeg)
    source = decoded
  }
  try {
    const canvas = rotateSource(source, angle)
    return await jpegFromCanvas(canvas)
  } finally {
    if (decoded && typeof decoded.close === 'function') decoded.close()
  }
}

function createPage(file, targetMode, result) {
  const jpeg = result.jpeg
  const url = URL.createObjectURL(jpeg)
  return {
    id: nextPageId++,
    rawFile: file,
    quad: Array.isArray(result.quad) && result.quad.length === 4
      ? result.quad.map(point => ({ x: point.x, y: point.y }))
      : null,
    mode: targetMode,
    rectifiedUrl: url,
    jpeg,
    width: result.width,
    height: result.height,
    rotation: 0,
    // 标记四边形是否由用户手动确认：自动找边失败时 pipeline 会返回 defaultQuad 但未裁切，
    // 切换增强模式时只有手动确认过的 quad 才应作为裁切参数传入
    quadManual: false,
    autoQuad: isFallbackQuad(result.quad, result.width, result.height)
  }
}

function openCapture() {
  if (processing.value || generating.value) return
  pendingReplaceId.value = null
  error.value = ''
  success.value = false
  showCapture.value = true
}

function startRetake(page) {
  if (!page || processing.value || generating.value) return
  if (pages.value.indexOf(page) < 0) return
  pendingReplaceId.value = page.id
  error.value = ''
  success.value = false
  showCapture.value = true
}

function onCaptureClose() {
  pendingReplaceId.value = null
  showCapture.value = false
  error.value = ''
}

function onCaptureError(message) {
  error.value = typeof message === 'string' && message ? message : t('ui.scan_failed')
}

async function onCaptured(file) {
  if (!file || processing.value || generating.value) return
  showCapture.value = false
  const replacePage = pendingReplaceId.value !== null
    ? pages.value.find(page => page.id === pendingReplaceId.value) || null
    : null
  pendingReplaceId.value = null
  const replaceIndex = replacePage ? pages.value.indexOf(replacePage) : -1
  const targetMode = replacePage ? replacePage.mode : mode.value

  processingPageNumber.value = replaceIndex >= 0 ? replaceIndex + 1 : pages.value.length + 1
  const { token, signal, onProgress } = beginOperation()
  let autoEditPage = null
  try {
    const result = await processScanImage(file, {
      mode: targetMode,
      signal,
      onProgress
    })
    if (!isCurrentOperation(token) || signal.aborted) return
    const page = createPage(file, targetMode, result)
    if (replacePage && pages.value.indexOf(replacePage) >= 0) {
      const index = pages.value.indexOf(replacePage)
      pages.value.splice(index, 1, page)
      cleanupPage(replacePage)
    } else {
      pages.value.push(page)
    }
    if (page.autoQuad) autoEditPage = page
  } catch (err) {
    if (err?.name === 'AbortError' || signal.aborted || !isCurrentOperation(token)) return
    error.value = describeError(err, 'ui.scan_failed')
  } finally {
    finishOperation(token)
  }
  if (autoEditPage && !disposed && props.active && pages.value.indexOf(autoEditPage) >= 0) {
    openCrop(autoEditPage)
  }
}

async function reprocessPage(page, overrides = {}) {
  if (!page || processing.value || generating.value) return false
  const index = pages.value.indexOf(page)
  if (index < 0) return false
  const nextMode = overrides.mode || page.mode
  const nextQuad = overrides.quad !== undefined
    ? overrides.quad
    : (overrides.useStoredQuad ? page.quad : undefined)

  processingPageNumber.value = index + 1
  const { token, signal, onProgress } = beginOperation()
  try {
    const options = { mode: nextMode, signal, onProgress }
    if (Array.isArray(nextQuad) && nextQuad.length === 4) options.quad = nextQuad
    const result = await processScanImage(page.rawFile, options)
    if (!isCurrentOperation(token) || signal.aborted) return false
    if (pages.value.indexOf(page) < 0) return false
    const jpeg = await rotatedJpeg(result, page.rotation)
    if (!isCurrentOperation(token) || signal.aborted) return false
    const url = URL.createObjectURL(jpeg)
    const oldUrl = page.rectifiedUrl
    page.mode = nextMode
    page.quad = Array.isArray(result.quad) && result.quad.length === 4
      ? result.quad.map(point => ({ x: point.x, y: point.y }))
      : (Array.isArray(nextQuad) && nextQuad.length === 4
          ? nextQuad.map(point => ({ x: point.x, y: point.y }))
          : null)
    page.jpeg = jpeg
    page.rectifiedUrl = url
    page.width = result.width
    page.height = result.height
    if (overrides.manual) {
      page.quadManual = true
      page.autoQuad = false
    } else if (overrides.useStoredQuad) {
      page.autoQuad = false
    } else {
      page.autoQuad = isFallbackQuad(result.quad, result.width, result.height)
    }
    revokeUrl(oldUrl)
    return true
  } catch (err) {
    if (err?.name === 'AbortError' || signal.aborted || !isCurrentOperation(token)) return false
    error.value = describeError(err, 'ui.scan_failed')
    return false
  } finally {
    finishOperation(token)
  }
}

async function setPageMode(page, nextMode) {
  if (nextMode === page.mode) return
  // 自动找边（未手动确认）的页面切换增强模式时重新自动找边，
  // 避免 pipeline 自动失败时把 defaultQuad 当作手动裁切
  await reprocessPage(page, { mode: nextMode, useStoredQuad: page.quadManual === true })
}

function ensureRawUrl(page) {
  let url = rawUrlMap.get(page.id)
  if (!url) {
    url = URL.createObjectURL(page.rawFile)
    rawUrlMap.set(page.id, url)
  }
  return url
}

function openCrop(page) {
  if (!page || processing.value || generating.value) return
  if (pages.value.indexOf(page) < 0) return
  try {
    editingImageUrl.value = ensureRawUrl(page)
    editingPage.value = page
    error.value = ''
    success.value = false
  } catch (err) {
    error.value = describeError(err, 'ui.scan_failed')
  }
}

function closeEditor() {
  const page = editingPage.value
  editingPage.value = null
  editingImageUrl.value = ''
  if (!page) return
  const rawUrl = rawUrlMap.get(page.id)
  if (rawUrl) {
    revokeUrl(rawUrl)
    rawUrlMap.delete(page.id)
  }
}

async function onQuadConfirm(quad) {
  const page = editingPage.value
  closeEditor()
  if (!page) return
  if (!Array.isArray(quad) || quad.length !== 4) return
  await reprocessPage(page, { quad, manual: true })
}

function onQuadCancel() {
  closeEditor()
}

async function rotatePage(page, delta) {
  if (!page || processing.value || generating.value) return
  const index = pages.value.indexOf(page)
  if (index < 0) return

  processingPageNumber.value = index + 1
  const { token } = beginOperation()
  try {
    const decoded = await decodeImage(page.jpeg)
    try {
      if (!isCurrentOperation(token)) return
      const canvas = rotateSource(decoded, delta)
      const jpeg = await jpegFromCanvas(canvas)
      if (!isCurrentOperation(token)) return
      if (pages.value.indexOf(page) < 0) return
      const url = URL.createObjectURL(jpeg)
      const oldUrl = page.rectifiedUrl
      page.jpeg = jpeg
      page.rectifiedUrl = url
      page.rotation = normalizeAngle(page.rotation + delta)
      revokeUrl(oldUrl)
    } finally {
      if (decoded && typeof decoded.close === 'function') decoded.close()
    }
  } catch (err) {
    if (!isCurrentOperation(token)) return
    error.value = describeError(err, 'ui.scan_failed')
  } finally {
    finishOperation(token)
  }
}

function deletePage(page) {
  if (!page || processing.value || generating.value) return
  const index = pages.value.indexOf(page)
  if (index < 0) return
  if (editingPage.value === page) closeEditor()
  pages.value.splice(index, 1)
  cleanupPage(page)
  success.value = false
}

function movePage(index, delta) {
  if (processing.value || generating.value) return
  const target = index + delta
  if (target < 0 || target >= pages.value.length) return
  const [item] = pages.value.splice(index, 1)
  pages.value.splice(target, 0, item)
  success.value = false
}

function rowIdAtY(clientY) {
  const list = listRef.value
  if (!list) return null
  let nearestId = null
  let nearestDistance = Infinity
  for (const row of list.querySelectorAll('[data-page-id]')) {
    const id = Number(row.dataset.pageId)
    if (id === draggingId.value) continue
    const rect = row.getBoundingClientRect()
    if (clientY >= rect.top && clientY <= rect.bottom) return id
    const distance = Math.abs(clientY - (rect.top + rect.bottom) / 2)
    if (distance < nearestDistance) {
      nearestId = id
      nearestDistance = distance
    }
  }
  return nearestId
}

function onDragMove(event) {
  if (event.pointerId !== dragPointerId) return
  event.preventDefault()
  const id = rowIdAtY(event.clientY)
  if (id !== null) dragOverId.value = id
}

function removeDragListeners() {
  window.removeEventListener('pointermove', onDragMove)
  window.removeEventListener('pointerup', endDrag)
  window.removeEventListener('pointercancel', endDrag)
}

function cancelDrag() {
  if (dragPointerId === null) return
  removeDragListeners()
  dragPointerId = null
  draggingId.value = null
  dragOverId.value = null
}

function endDrag(event) {
  if (dragPointerId === null) return
  if (event && event.pointerId !== dragPointerId) return
  removeDragListeners()
  const draggedId = draggingId.value
  const targetId = dragOverId.value
  dragPointerId = null
  draggingId.value = null
  dragOverId.value = null
  if (draggedId === null || targetId === null || draggedId === targetId) return
  const from = pages.value.findIndex(page => page.id === draggedId)
  const to = pages.value.findIndex(page => page.id === targetId)
  if (from < 0 || to < 0 || from === to) return
  const [item] = pages.value.splice(from, 1)
  pages.value.splice(to, 0, item)
  success.value = false
}

function startDrag(page, event) {
  if (processing.value || generating.value || pages.value.length < 2) return
  if (dragPointerId !== null) return
  if (event.pointerType === 'mouse' && event.button !== 0) return
  if (!page || pages.value.indexOf(page) < 0) return
  dragPointerId = event.pointerId
  draggingId.value = page.id
  dragOverId.value = page.id
  try {
    event.currentTarget?.setPointerCapture?.(event.pointerId)
  } catch {
    // 部分浏览器不支持指针捕获，窗口监听仍可收到事件
  }
  window.addEventListener('pointermove', onDragMove, { passive: false })
  window.addEventListener('pointerup', endDrag)
  window.addEventListener('pointercancel', endDrag)
}

async function generatePdf() {
  if (generating.value || processing.value) return
  if (!pages.value.length) {
    error.value = t('ui.scan_no_pages')
    return
  }
  error.value = ''
  success.value = false
  generating.value = true
  const count = pages.value.length
  try {
    const pdf = await pagesToPdf(pages.value.map(page => page.jpeg), { paper: paper.value })
    if (!pdf || disposed || !props.active) return
    success.value = true
    emit('pdf', pdf, count)
  } catch (err) {
    if (!disposed) error.value = describeError(err, 'ui.unknown_error')
  } finally {
    generating.value = false
  }
}

watch(paper, () => {
  success.value = false
})

watch(() => props.active, active => {
  if (active) {
    error.value = ''
    success.value = false
    // 进入扫描模式先显示工作区，用户主动点「加下一页」才打开全屏取景
    showCapture.value = false
  } else {
    pendingReplaceId.value = null
    showCapture.value = false
    cancelDrag()
    closeEditor()
    abortOperation()
  }
}, { immediate: true })

onBeforeUnmount(() => {
  disposed = true
  cancelDrag()
  closeEditor()
  abortOperation()
  for (const page of pages.value) cleanupPage(page)
  pages.value = []
})
</script>
