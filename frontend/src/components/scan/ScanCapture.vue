<template>
  <div v-show="active" class="fixed inset-0 z-50 overflow-hidden bg-black text-white">
    <!-- 实时取景：video 从取景层打开起就稳定挂载可见，避免 iOS 16 渲染回归 -->
    <div class="absolute inset-0">
      <video
        ref="videoRef"
        class="absolute inset-0 h-full w-full object-contain bg-black"
        autoplay
        playsinline
        muted
      />
      <svg
        v-if="frameSize.w > 0"
        class="pointer-events-none absolute inset-0 h-full w-full"
        :viewBox="viewBox"
        preserveAspectRatio="xMidYMid meet"
        aria-hidden="true"
      >
        <!-- 取景引导角标（检测不到纸张时不画裁剪框，只留四角引导） -->
        <path
          v-if="guidePath"
          :d="guidePath"
          fill="none"
          stroke="rgba(255,255,255,0.6)"
          stroke-width="2"
          stroke-linecap="round"
          vector-effect="non-scaling-stroke"
        />
        <!-- 自动检出的纸张四边形 -->
        <template v-if="liveQuad">
          <polygon
            :points="liveQuadPoints"
            fill="rgba(34,197,94,0.18)"
            stroke="#22c55e"
            stroke-width="2"
            stroke-linejoin="round"
            vector-effect="non-scaling-stroke"
          />
          <circle
            v-for="(point, index) in liveQuad"
            :key="index"
            :cx="point.x"
            :cy="point.y"
            r="5"
            fill="#22c55e"
            stroke="#fff"
            stroke-width="2"
            vector-effect="non-scaling-stroke"
          />
        </template>
      </svg>
      <!-- 底部快门 -->
      <div
        v-if="cameraReady"
        class="absolute inset-x-0 bottom-0 z-10 flex flex-col items-center gap-3 px-4"
        style="padding-bottom: calc(env(safe-area-inset-bottom, 0px) + 1.25rem);"
      >
        <button
          type="button"
          class="flex h-[4.5rem] w-[4.5rem] items-center justify-center rounded-full border-4 border-white/90 bg-white/20 transition active:scale-95 disabled:opacity-50"
          :aria-label="t('ui.take_photo')"
          :disabled="capturing"
          @click="capture"
        >
          <span class="block h-14 w-14 rounded-full bg-white" aria-hidden="true"></span>
        </button>
      </div>
    </div>

    <!-- 无法使用实时取景：系统相机 / 选择图片 -->
    <div
      v-if="!cameraReady && !starting"
      class="absolute inset-0 z-10 overflow-y-auto overscroll-contain bg-black px-6 pb-6"
      style="padding-top: calc(env(safe-area-inset-top, 0px) + 4rem);"
    >
      <div class="flex min-h-full flex-col items-center justify-center gap-4 text-center">
        <UIcon name="i-lucide-camera" class="size-14 text-white/50" />
        <p class="max-w-xs text-sm leading-relaxed text-white/80">{{ t('ui.camera_scan_hint') }}</p>
        <p v-if="statusKey" class="max-w-xs text-sm leading-relaxed text-amber-300">{{ t(statusKey) }}</p>
        <p v-if="cameraErrorName" class="max-w-xs text-xs text-white/50">{{ cameraErrorName }}</p>
        <UButton
          v-if="needTapPlay"
          color="primary"
          size="lg"
          icon="i-lucide-play"
          class="min-h-12"
          @click="retryPlay"
        >
          {{ t('ui.camera_tap_to_play') }}
        </UButton>
        <UButton
          color="primary"
          :variant="needTapPlay ? 'outline' : 'solid'"
          size="lg"
          icon="i-lucide-camera"
          class="min-h-12"
          :disabled="capturing"
          @click="openFilePicker"
        >
          {{ t('ui.scan_capture_or_select') }}
        </UButton>
        <UButton
          variant="outline"
          color="neutral"
          size="md"
          icon="i-lucide-image"
          class="min-h-11 !text-white"
          :disabled="capturing"
          @click="openAlbumPicker"
        >
          {{ t('ui.scan_pick_album') }}
        </UButton>
        <UButton
          v-if="!needTapPlay && statusKey"
          variant="outline"
          color="neutral"
          icon="i-lucide-refresh-cw"
          class="min-h-11 !text-white"
          :loading="starting"
          :disabled="starting"
          @click="retryCamera"
        >
          {{ t('ui.retry') }}
        </UButton>
      </div>
    </div>

    <!-- 顶部栏 -->
    <div
      class="absolute inset-x-0 top-0 z-20 flex items-center justify-between gap-2 bg-black/50 px-3 pb-2"
      style="padding-top: calc(env(safe-area-inset-top, 0px) + 0.5rem);"
    >
      <div class="flex min-w-0 items-center gap-2">
        <UIcon name="i-lucide-scan-line" class="size-5 shrink-0" />
        <span class="truncate text-sm font-medium">{{ t('ui.camera_scan') }}</span>
      </div>
      <UButton
        variant="ghost"
        color="neutral"
        class="min-h-10 min-w-10 !text-white"
        icon="i-lucide-x"
        :aria-label="t('ui.close')"
        @click="handleClose"
      />
    </div>

    <div v-if="starting" class="absolute inset-x-0 bottom-24 z-30 flex justify-center" role="status">
      <div class="flex items-center gap-2 rounded-full bg-black/70 px-4 py-2 text-sm text-white/80">
        <UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" />
        <span>{{ t('ui.scanning') }}</span>
      </div>
    </div>

    <!-- 系统相机降级入口：不加 multiple，避免一次多选 -->
    <input
      ref="fileInput"
      class="hidden"
      type="file"
      accept="image/jpeg,image/png,.jpg,.jpeg,.png"
      capture="environment"
      aria-hidden="true"
      tabindex="-1"
      @change="onFileChange"
    />
    <!-- 相册入口：不带 capture，iOS 会给出照片图库选项 -->
    <input
      ref="albumInput"
      class="hidden"
      type="file"
      accept="image/jpeg,image/png,.jpg,.jpeg,.png"
      aria-hidden="true"
      tabindex="-1"
      @change="onFileChange"
    />
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { detectDocumentQuad } from '../../utils/scan/quad.js'
import { waitForFrame } from './camera.js'

const { t } = useI18n()

const props = defineProps({
  active: { type: Boolean, default: false }
})
const emit = defineEmits(['captured', 'close', 'error'])

const videoRef = ref(null)
const fileInput = ref(null)
const albumInput = ref(null)

// iOS 16.4.x 的实时取景存在 WebKit 230532 / 252465 渲染缺陷，
// 且系统相机 input 直接回传 JPEG，因此 iOS 一律走系统相机 / 相册入口。
const isIOS = typeof navigator !== 'undefined' && (
  /iP(hone|ad|od)/.test(navigator.userAgent) ||
  (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
)

const cameraReady = ref(false)
const starting = ref(false)
const statusKey = ref('')
const needTapPlay = ref(false)
const cameraErrorName = ref('')
const capturing = ref(false)
const liveQuad = ref(null)
const frameSize = ref({ w: 0, h: 0 })

// 360px 图实测检测约 85–125ms/帧，降到 ~550ms 一次并让出一帧，避免阻塞取景
const DETECT_INTERVAL = 550
const DETECT_LONG_EDGE = 360

let streamRef = null
let detectTimer = null
let detectFrameId = null
let detectCanvas = null
let detectBusy = false
let startToken = 0
let disposed = false
let detachTrackListeners = null
let prevBodyOverflow = ''

const viewBox = computed(() => `0 0 ${frameSize.value.w} ${frameSize.value.h}`)
const guidePath = computed(() => {
  const { w, h } = frameSize.value
  if (!w || !h) return ''
  const margin = Math.min(w, h) * 0.07
  const length = Math.min(w, h) * 0.12
  const right = w - margin
  const bottom = h - margin
  return [
    `M ${margin} ${margin + length} L ${margin} ${margin} L ${margin + length} ${margin}`,
    `M ${right - length} ${margin} L ${right} ${margin} L ${right} ${margin + length}`,
    `M ${right} ${bottom - length} L ${right} ${bottom} L ${right - length} ${bottom}`,
    `M ${margin + length} ${bottom} L ${margin} ${bottom} L ${margin} ${bottom - length}`
  ].join(' ')
})
const liveQuadPoints = computed(() => {
  const quad = liveQuad.value
  if (!quad) return ''
  return quad.map(point => `${point.x},${point.y}`).join(' ')
})

function canUseLiveCamera() {
  return typeof window !== 'undefined' &&
    window.isSecureContext === true &&
    typeof navigator !== 'undefined' &&
    typeof navigator.mediaDevices?.getUserMedia === 'function'
}

function stopTracks(stream) {
  if (!stream) return
  try {
    stream.getTracks().forEach(track => track.stop())
  } catch {
    // 摄像头可能已被系统回收
  }
}

function clearDetection() {
  if (detectTimer !== null) {
    clearTimeout(detectTimer)
    detectTimer = null
  }
  if (detectFrameId !== null) {
    if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(detectFrameId)
    else clearTimeout(detectFrameId)
    detectFrameId = null
  }
  detectBusy = false
}

function stopCamera() {
  // token 自增，让尚未返回的 getUserMedia 结果失效
  startToken += 1
  clearDetection()
  if (detachTrackListeners) {
    detachTrackListeners()
    detachTrackListeners = null
  }
  stopTracks(streamRef)
  streamRef = null
  const video = videoRef.value
  if (video) {
    try { video.pause() } catch {
      // 尚未开始播放时 pause 可能抛错
    }
    video.srcObject = null
  }
  cameraReady.value = false
  starting.value = false
  liveQuad.value = null
  frameSize.value = { w: 0, h: 0 }
}

function isStreamAlive() {
  if (!streamRef) return false
  const track = streamRef.getVideoTracks()[0]
  const video = videoRef.value
  return Boolean(track) &&
    track.readyState === 'live' &&
    Boolean(video) &&
    video.readyState >= 2 &&
    video.videoWidth > 0
}

function detectFrame() {
  if (!props.active || !streamRef || detectBusy) return
  const video = videoRef.value
  if (!video || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return
  detectBusy = true
  try {
    // 长边降到 360px 再检测，避免每帧处理整幅画面
    const scale = Math.min(1, DETECT_LONG_EDGE / Math.max(video.videoWidth, video.videoHeight))
    const w = Math.max(1, Math.round(video.videoWidth * scale))
    const h = Math.max(1, Math.round(video.videoHeight * scale))
    if (!detectCanvas) detectCanvas = document.createElement('canvas')
    detectCanvas.width = w
    detectCanvas.height = h
    const ctx = detectCanvas.getContext('2d', { willReadFrequently: true })
    if (!ctx) return
    ctx.drawImage(video, 0, 0, w, h)
    const imageData = ctx.getImageData(0, 0, w, h)
    if (frameSize.value.w !== w || frameSize.value.h !== h) frameSize.value = { w, h }
    const quad = detectDocumentQuad(imageData)
    liveQuad.value = Array.isArray(quad) && quad.length === 4
      ? quad.map(point => ({ x: point.x, y: point.y }))
      : null
  } catch {
    // 单帧检测失败不影响取景
    liveQuad.value = null
  } finally {
    detectBusy = false
  }
}

function scheduleFrame(callback) {
  if (typeof requestAnimationFrame === 'function') return requestAnimationFrame(callback)
  return setTimeout(callback, 16)
}

function scheduleDetection(delay = DETECT_INTERVAL) {
  if (!props.active || !streamRef) return
  if (detectTimer !== null) clearTimeout(detectTimer)
  detectTimer = setTimeout(() => {
    detectTimer = null
    detectFrameId = scheduleFrame(() => {
      detectFrameId = null
      if (!props.active || !streamRef) return
      detectFrame()
      scheduleDetection(DETECT_INTERVAL)
    })
  }, delay)
}

function startDetection() {
  clearDetection()
  // 首帧也放到下一帧执行，避免刚打开相机时抢占渲染
  scheduleDetection(0)
}

function onTrackEnded(stream) {
  if (streamRef !== stream) return
  // 权限过期或设备断开：回到降级入口，让用户重试
  stopCamera()
  statusKey.value = 'ui.camera_busy'
  emit('error', t(statusKey.value))
}

function attachTrackListeners(stream) {
  if (detachTrackListeners) detachTrackListeners()
  const tracks = stream.getVideoTracks()
  const handler = () => onTrackEnded(stream)
  tracks.forEach(track => track.addEventListener('ended', handler))
  detachTrackListeners = () => tracks.forEach(track => track.removeEventListener('ended', handler))
}

async function startCamera() {
  if (!props.active || disposed || cameraReady.value) return
  if (isIOS) {
    statusKey.value = ''
    starting.value = false
    return
  }
  stopCamera()
  statusKey.value = ''
  needTapPlay.value = false
  cameraErrorName.value = ''
  if (!canUseLiveCamera()) {
    statusKey.value = 'ui.camera_unavailable'
    return
  }
  const token = ++startToken
  starting.value = true
  const video = videoRef.value
  let stream = null
  try {
    // 只请求一次：失败后在 await 之后再调 getUserMedia 会失去手势/触发二次拒权
    stream = await navigator.mediaDevices.getUserMedia({
      video: { facingMode: { ideal: 'environment' } },
      audio: false
    })
    if (disposed || !props.active || token !== startToken) {
      stopTracks(stream)
      return
    }
    streamRef = stream
    attachTrackListeners(stream)
    if (!video) throw Object.assign(new Error('video element missing'), { name: 'InvalidStateError' })
    video.muted = true
    video.playsInline = true
    video.autoplay = true
    // 先注册首帧监听再设 srcObject，避免事件竞态
    const firstFrame = waitForFrame(video, 5000)
    video.srcObject = stream
    try {
      await video.play()
    } catch (playErr) {
      if (playErr?.name === 'NotAllowedError') {
        // 自动播放/低电量被拦，不是相机权限被拒
        cameraErrorName.value = playErr.name
        needTapPlay.value = true
        statusKey.value = 'ui.camera_tap_to_play'
        starting.value = false
        return
      }
      throw playErr
    }
    await firstFrame
    if (disposed || !props.active || token !== startToken) {
      stopTracks(stream)
      return
    }
    // iOS 16 渲染回归（WebKit 230532）：强制一次布局/重绘
    void video.offsetHeight
    cameraReady.value = true
    starting.value = false
    startDetection()
  } catch (err) {
    if (disposed || token !== startToken) return
    cameraErrorName.value = err?.name || err?.message || 'unknown'
    console.warn('[camera-scan] 摄像头启动失败:', cameraErrorName.value)
    stopCamera()
    if (err?.name === 'AbortError') return
    statusKey.value = cameraStatusKey(err)
    emit('error', t(statusKey.value))
  }
}

function cameraStatusKey(err) {
  switch (err?.name) {
    case 'NotAllowedError':
    case 'SecurityError': return 'ui.camera_blocked'
    case 'NotFoundError': return 'ui.camera_not_found'
    case 'NotReadableError': return 'ui.camera_busy'
    case 'OverconstrainedError':
    case 'TypeError': return 'ui.camera_unavailable'
    default:
      return err?.message === 'video timeout' || err?.message === 'video error'
        ? 'ui.camera_no_frame'
        : 'ui.camera_unavailable'
  }
}

function retryPlay() {
  const video = videoRef.value
  if (!video || !streamRef) return
  needTapPlay.value = false
  statusKey.value = ''
  cameraErrorName.value = ''
  video.play().then(() => {
    void video.offsetHeight
    cameraReady.value = true
    startDetection()
  }).catch(() => {
    needTapPlay.value = true
    statusKey.value = 'ui.camera_tap_to_play'
  })
}

function retryCamera() {
  if (!props.active || starting.value) return
  startCamera()
}

function openFilePicker() {
  fileInput.value?.click()
}

function openAlbumPicker() {
  albumInput.value?.click()
}

function onFileChange(event) {
  const input = event.target
  const file = input?.files?.[0]
  if (input) input.value = ''
  if (!file) return
  emit('captured', file)
}

async function capture() {
  if (capturing.value || !props.active) return
  capturing.value = true
  try {
    // 每次拍照前确认流仍可用；过期则重新按需申请权限
    if (!isStreamAlive()) {
      stopCamera()
      await startCamera()
      if (!cameraReady.value || !isStreamAlive()) return
    }
    const video = videoRef.value
    if (!video || video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      emit('error', t('ui.scan_failed'))
      return
    }
    const canvas = document.createElement('canvas')
    canvas.width = video.videoWidth
    canvas.height = video.videoHeight
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('no 2d context')
    ctx.drawImage(video, 0, 0, canvas.width, canvas.height)
    const blob = await new Promise((resolve, reject) => {
      try {
        canvas.toBlob(result => result ? resolve(result) : reject(new Error('empty frame')), 'image/jpeg', 0.92)
      } catch (err) {
        reject(err)
      }
    })
    if (disposed || !props.active) return
    const file = new File([blob], `scan-${Date.now()}.jpg`, {
      type: 'image/jpeg',
      lastModified: Date.now()
    })
    stopCamera()
    emit('captured', file)
  } catch {
    if (!disposed && props.active) emit('error', t('ui.scan_failed'))
  } finally {
    capturing.value = false
  }
}

function handleClose() {
  stopCamera()
  emit('close')
}

onMounted(() => {
  prevBodyOverflow = document.body.style.overflow
  document.body.style.overflow = 'hidden'
  if (props.active) startCamera()
})

watch(() => props.active, active => {
  if (active) startCamera()
  else stopCamera()
})

onBeforeUnmount(() => {
  disposed = true
  stopCamera()
  document.body.style.overflow = prevBodyOverflow
  if (fileInput.value) fileInput.value.value = ''
  if (albumInput.value) albumInput.value.value = ''
})
</script>
