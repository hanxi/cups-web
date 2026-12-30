<template>
  <div
    class="fixed inset-0 z-[60] flex flex-col bg-default text-default"
    role="dialog"
    aria-modal="true"
    :aria-label="t('ui.reselect_corners')"
  >
    <header
      class="flex items-center gap-2 border-b border-default px-3 pb-2"
      style="padding-top: calc(env(safe-area-inset-top, 0px) + 0.5rem);"
    >
      <UIcon name="i-lucide-crop" class="size-5 shrink-0" />
      <h2 class="min-w-0 flex-1 truncate text-base font-semibold">{{ t('ui.reselect_corners') }}</h2>
    </header>

    <div ref="stageRef" class="relative min-h-0 flex-1 overflow-hidden bg-black">
      <img
        :src="imageUrl"
        :alt="t('ui.preview')"
        class="pointer-events-none absolute inset-0 h-full w-full select-none object-contain"
        draggable="false"
      />
      <svg
        v-if="width > 0 && height > 0 && quad.length === 4"
        class="absolute inset-0 h-full w-full touch-none select-none"
        :class="dragging ? 'cursor-grabbing' : 'cursor-grab'"
        :viewBox="viewBox"
        preserveAspectRatio="xMidYMid meet"
      >
        <!-- 四边形：非法时变红 -->
        <polygon
          :points="quadPoints"
          :fill="valid ? 'rgba(34,197,94,0.12)' : 'rgba(239,68,68,0.12)'"
          :stroke="valid ? '#22c55e' : '#ef4444'"
          stroke-width="2"
          stroke-linejoin="round"
          vector-effect="non-scaling-stroke"
          pointer-events="none"
        />
        <!-- 四角手柄：外层透明大圆便于触摸，内层小圆可见 -->
        <g v-for="(point, index) in quad" :key="index">
          <circle
            :cx="point.x"
            :cy="point.y"
            :r="hitRadius"
            fill="transparent"
            pointer-events="all"
            @pointerdown.prevent="startDrag(index, $event)"
          />
          <circle
            :cx="point.x"
            :cy="point.y"
            :r="dotRadius"
            fill="#fff"
            :stroke="valid ? '#16a34a' : '#dc2626'"
            stroke-width="2"
            vector-effect="non-scaling-stroke"
            pointer-events="none"
          />
        </g>
      </svg>
    </div>

    <footer
      class="border-t border-default px-3 pt-3"
      style="padding-bottom: calc(env(safe-area-inset-bottom, 0px) + 0.75rem);"
    >
      <div class="flex gap-2">
        <UButton variant="outline" color="neutral" class="min-h-12 flex-1" @click="cancel">
          {{ t('ui.cancel') }}
        </UButton>
        <UButton
          color="primary"
          icon="i-lucide-check"
          class="min-h-12 flex-1"
          :disabled="!valid"
          @click="confirm"
        >
          {{ t('ui.confirm') }}
        </UButton>
      </div>
    </footer>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { defaultQuad, isQuadValid } from '../../utils/scan/quad.js'

const { t } = useI18n()

const props = defineProps({
  imageUrl: { type: String, default: '' },
  quad: { type: Array, default: null },
  width: { type: Number, default: 0 },
  height: { type: Number, default: 0 }
})
const emit = defineEmits(['confirm', 'cancel'])

const stageRef = ref(null)
const quad = ref([])
const dragging = ref(false)

let dragPointerId = null
let dragIndex = -1

const viewBox = computed(() => `0 0 ${props.width} ${props.height}`)
const longEdge = computed(() => Math.max(props.width || 0, props.height || 0) || 1)
// 手柄半径按图像长边比例换算，保证不同尺寸下触摸区域相近
const hitRadius = computed(() => longEdge.value * 0.06)
const dotRadius = computed(() => longEdge.value * 0.013)
const quadPoints = computed(() => quad.value.map(point => `${point.x},${point.y}`).join(' '))
const valid = computed(() => {
  if (!(props.width > 0 && props.height > 0) || quad.value.length !== 4) return false
  try {
    return isQuadValid(quad.value, props.width, props.height)
  } catch {
    return false
  }
})

function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value))
}

function normalizeQuad(source) {
  const width = props.width
  const height = props.height
  if (!(width > 0 && height > 0)) return []
  let points = Array.isArray(source) && source.length === 4 ? source : null
  if (!points) {
    try {
      points = defaultQuad(width, height)
    } catch {
      points = null
    }
  }
  if (!Array.isArray(points) || points.length !== 4) return []
  return points.map(point => ({
    x: clamp(Number(point?.x) || 0, 0, width),
    y: clamp(Number(point?.y) || 0, 0, height)
  }))
}

function resetQuad() {
  if (dragPointerId !== null) endDrag()
  quad.value = normalizeQuad(props.quad)
}

watch(
  () => [props.imageUrl, props.width, props.height, JSON.stringify(props.quad || null)].join('|'),
  resetQuad,
  { immediate: true }
)

function clientToImage(clientX, clientY) {
  const stage = stageRef.value
  if (!stage || !(props.width > 0) || !(props.height > 0)) return null
  const rect = stage.getBoundingClientRect()
  if (!rect.width || !rect.height) return null
  // 图片按 object-contain 显示，SVG 用 meet 保持同比例，下面把触点映射回图像坐标
  const imageAspect = props.width / props.height
  const stageAspect = rect.width / rect.height
  let drawWidth
  let drawHeight
  let offsetX
  let offsetY
  if (imageAspect > stageAspect) {
    drawWidth = rect.width
    drawHeight = rect.width / imageAspect
    offsetX = 0
    offsetY = (rect.height - drawHeight) / 2
  } else {
    drawHeight = rect.height
    drawWidth = rect.height * imageAspect
    offsetX = (rect.width - drawWidth) / 2
    offsetY = 0
  }
  const x = ((clientX - rect.left - offsetX) / drawWidth) * props.width
  const y = ((clientY - rect.top - offsetY) / drawHeight) * props.height
  return { x: clamp(x, 0, props.width), y: clamp(y, 0, props.height) }
}

function removeDragListeners() {
  window.removeEventListener('pointermove', onDragMove)
  window.removeEventListener('pointerup', endDrag)
  window.removeEventListener('pointercancel', endDrag)
}

function startDrag(index, event) {
  if (dragPointerId !== null) return
  if (quad.value.length !== 4) return
  if (event.pointerType === 'mouse' && event.button !== 0) return
  dragPointerId = event.pointerId
  dragIndex = index
  dragging.value = true
  try {
    event.currentTarget?.setPointerCapture?.(event.pointerId)
  } catch {
    // 部分浏览器不支持指针捕获，窗口监听仍可收到事件
  }
  window.addEventListener('pointermove', onDragMove, { passive: false })
  window.addEventListener('pointerup', endDrag)
  window.addEventListener('pointercancel', endDrag)
}

function onDragMove(event) {
  if (event.pointerId !== dragPointerId || dragIndex < 0) return
  event.preventDefault()
  const point = clientToImage(event.clientX, event.clientY)
  if (!point) return
  const next = quad.value.slice()
  next[dragIndex] = point
  quad.value = next
}

function endDrag(event) {
  if (dragPointerId === null) return
  if (event && event.pointerId !== dragPointerId) return
  dragPointerId = null
  dragIndex = -1
  dragging.value = false
  removeDragListeners()
}

function confirm() {
  if (!valid.value) return
  if (dragPointerId !== null) endDrag()
  const rounded = quad.value.map(point => ({
    x: Math.round(point.x),
    y: Math.round(point.y)
  }))
  const candidates = [rounded, quad.value.map(point => ({ x: point.x, y: point.y }))]
  for (const candidate of candidates) {
    try {
      if (isQuadValid(candidate, props.width, props.height)) {
        emit('confirm', candidate)
        return
      }
    } catch {
      // 尝试下一个候选
    }
  }
}

function cancel() {
  if (dragPointerId !== null) endDrag()
  emit('cancel')
}

onBeforeUnmount(() => {
  if (dragPointerId !== null) endDrag()
})
</script>
