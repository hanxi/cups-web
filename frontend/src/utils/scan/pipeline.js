// 拍照扫描处理管线：解码 → 预缩（长边 ≤3000px）→ 自动找边/手动四角 → 透视拉正 → 增强 → JPEG。
// 坐标约定（对 scan-ui 的固定契约）：
// - processScanImage 返回的 width/height 是「quad 所在工作图」的尺寸（解码后预缩到长边 ≤3000px；
//   源图本身 ≤3000px 时即原图尺寸）。
// - 返回的 quad 是该工作图的像素坐标（顺时针 TL,TR,BR,BL）；传回的 options.quad 也按同一工作图坐标使用。
// - 拉正后的输出尺寸请读 rectified.width / rectified.height。
// 自动检测失败时返回 defaultQuad（工作图坐标），但保留整张原图处理，不强行裁切。

import { detectDocumentQuad, defaultQuad, isQuadValid } from './quad.js'
import { estimateAspect, warpPerspective } from './warp.js'
import { enhanceBackground } from './enhance.js'

const MAX_SOURCE_EDGE = 3000
const MIN_OUTPUT_EDGE = 1600
const MAX_OUTPUT_EDGE = 2000
const DETECT_EDGE = 400
const JPEG_QUALITY = 0.88

function abortError() {
  if (typeof DOMException === 'function') return new DOMException('The operation was aborted.', 'AbortError')
  const err = new Error('The operation was aborted.')
  err.name = 'AbortError'
  return err
}

function throwIfAborted(signal) {
  if (signal && signal.aborted) throw abortError()
}

function defaultCreateCanvas(width, height) {
  if (typeof document !== 'undefined' && typeof document.createElement === 'function') {
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    return canvas
  }
  if (typeof OffscreenCanvas === 'function') return new OffscreenCanvas(width, height)
  throw new Error('当前环境不支持 Canvas')
}

function measure(source) {
  const width = source?.naturalWidth || source?.width
  const height = source?.naturalHeight || source?.height
  if (!(width > 0) || !(height > 0)) throw new Error('无法读取图片尺寸')
  return { width, height }
}

function drawToCanvas(source, width, height, createCanvas) {
  const canvas = createCanvas(width, height)
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  ctx.drawImage(source, 0, 0, width, height)
  return canvas
}

async function decodeImageBlob(blob, { signal } = {}) {
  if (!blob) throw new TypeError('需要图片文件')
  throwIfAborted(signal)
  if (typeof createImageBitmap === 'function') {
    try {
      const bitmap = await createImageBitmap(blob, { imageOrientation: 'from-image' })
      throwIfAborted(signal)
      return bitmap
    } catch (err) {
      if (err?.name === 'AbortError') throw err
      try {
        // 部分浏览器不认 imageOrientation 选项；默认解码仍按 EXIF 方向
        const bitmap = await createImageBitmap(blob)
        throwIfAborted(signal)
        return bitmap
      } catch (fallbackErr) {
        if (fallbackErr?.name === 'AbortError') throw fallbackErr
      }
    }
  }
  if (typeof Image === 'function' && typeof URL !== 'undefined') {
    return await new Promise((resolve, reject) => {
      const url = URL.createObjectURL(blob)
      const img = new Image()
      let onAbort = null
      const cleanup = () => {
        URL.revokeObjectURL(url)
        if (onAbort && signal) signal.removeEventListener('abort', onAbort)
      }
      onAbort = () => {
        cleanup()
        reject(abortError())
      }
      img.onload = () => {
        cleanup()
        if (signal?.aborted) reject(abortError())
        else resolve(img)
      }
      img.onerror = () => {
        cleanup()
        reject(new Error('图片解码失败'))
      }
      if (signal) {
        if (signal.aborted) {
          cleanup()
          reject(abortError())
          return
        }
        signal.addEventListener('abort', onAbort, { once: true })
      }
      img.src = url
    })
  }
  throw new Error('当前环境无法解码图片')
}

function cloneQuad(quad) {
  return quad.map((p) => ({ x: p.x, y: p.y }))
}

function fullQuad(width, height) {
  return [
    { x: 0, y: 0 },
    { x: width, y: 0 },
    { x: width, y: height },
    { x: 0, y: height },
  ]
}

async function detectOnThumbnail(source, workWidth, workHeight, deps, signal) {
  const k = Math.min(1, DETECT_EDGE / Math.max(workWidth, workHeight))
  const detectWidth = Math.max(1, Math.round(workWidth * k))
  const detectHeight = Math.max(1, Math.round(workHeight * k))
  const canvas = drawToCanvas(source, detectWidth, detectHeight, deps.createCanvas)
  const ctx = canvas.getContext('2d')
  const imageData = ctx.getImageData(0, 0, detectWidth, detectHeight)
  const quad = await deps.detect(imageData)
  throwIfAborted(signal)
  if (!quad || quad.length !== 4) return null
  const sx = workWidth / detectWidth
  const sy = workHeight / detectHeight
  return quad.map((p) => ({ x: p.x * sx, y: p.y * sy }))
}

/** canvas → JPEG Blob（默认质量 0.88） */
export function jpegFromCanvas(canvas, quality = 0.88) {
  if (!canvas) return Promise.reject(new TypeError('需要 canvas'))
  if (typeof canvas.toBlob === 'function') {
    return new Promise((resolve, reject) => {
      canvas.toBlob(
        (blob) => {
          if (blob) resolve(blob)
          else reject(new Error('JPEG 编码失败'))
        },
        'image/jpeg',
        quality,
      )
    })
  }
  if (typeof canvas.convertToBlob === 'function') {
    return canvas.convertToBlob({ type: 'image/jpeg', quality })
  }
  return Promise.reject(new Error('当前环境不支持 canvas 导出 JPEG'))
}

/**
 * 处理一张拍照图片。
 * options: { mode: 'color'|'bw'|'original', quad?, signal, onProgress, deps? }
 * deps 仅用于单测注入 { decode, createCanvas, detect, warp, enhance, encode }。
 * 返回 { quad, rectified, jpeg, width, height }。
 */
export async function processScanImage(fileOrBlob, options = {}) {
  const { mode = 'color', signal, onProgress } = options
  const deps = {
    decode: decodeImageBlob,
    createCanvas: defaultCreateCanvas,
    detect: detectDocumentQuad,
    warp: warpPerspective,
    enhance: enhanceBackground,
    encode: jpegFromCanvas,
    ...(options.deps || {}),
  }
  throwIfAborted(signal)
  onProgress?.(0)

  // 1. 解码（createImageBitmap / Image 默认按 EXIF 方向）并预缩到长边 ≤3000px
  const decoded = await deps.decode(fileOrBlob, { signal })
  throwIfAborted(signal)
  const original = measure(decoded)
  let workSource = decoded
  let workWidth = original.width
  let workHeight = original.height
  if (Math.max(workWidth, workHeight) > MAX_SOURCE_EDGE) {
    const k = MAX_SOURCE_EDGE / Math.max(workWidth, workHeight)
    workWidth = Math.max(1, Math.round(workWidth * k))
    workHeight = Math.max(1, Math.round(workHeight * k))
    workSource = drawToCanvas(decoded, workWidth, workHeight, deps.createCanvas)
  }
  throwIfAborted(signal)
  onProgress?.(0.08)

  // 2. 四角：手动 quad 直接用；否则缩略图自动检测，失败退回 defaultQuad 且不裁切
  let returnQuad
  let cropQuad
  if (options.quad) {
    if (!Array.isArray(options.quad) || options.quad.length !== 4) throw new TypeError('quad 需要 4 个点')
    returnQuad = cloneQuad(options.quad)
    cropQuad = returnQuad
  } else {
    let detected = null
    try {
      detected = await detectOnThumbnail(workSource, workWidth, workHeight, deps, signal)
    } catch (err) {
      if (err?.name === 'AbortError') throw err
      detected = null // 检测异常也走不裁切的降级
    }
    throwIfAborted(signal)
    if (detected && isQuadValid(detected, workWidth, workHeight)) {
      returnQuad = cloneQuad(detected)
      cropQuad = returnQuad
    } else {
      returnQuad = defaultQuad(workWidth, workHeight)
      cropQuad = fullQuad(workWidth, workHeight)
    }
  }
  onProgress?.(0.18)
  throwIfAborted(signal)

  // 3. 输出尺寸：长边 1600–2000px，宽高比优先用消失点估计
  const aspect = cropQuad === returnQuad ? estimateAspect(cropQuad, workWidth, workHeight) : workWidth / workHeight
  const longEdge = Math.min(MAX_OUTPUT_EDGE, Math.max(MIN_OUTPUT_EDGE, Math.max(workWidth, workHeight)))
  let outWidth
  let outHeight
  if (aspect >= 1) {
    outWidth = longEdge
    outHeight = Math.round(longEdge / aspect)
  } else {
    outHeight = longEdge
    outWidth = Math.round(longEdge * aspect)
  }
  outWidth = Math.max(1, outWidth)
  outHeight = Math.max(1, outHeight)

  // 4. 透视拉正
  const rectifiedRaw = await deps.warp(workSource, cropQuad, {
    width: outWidth,
    height: outHeight,
    signal,
    createCanvas: deps.createCanvas,
    onProgress: (p) => onProgress?.(0.18 + 0.42 * Math.max(0, Math.min(1, p))),
  })
  throwIfAborted(signal)
  onProgress?.(0.6)

  // 5. 去阴影/增强
  const rectified = await deps.enhance(rectifiedRaw, {
    mode,
    signal,
    onProgress: (p) => onProgress?.(0.6 + 0.35 * Math.max(0, Math.min(1, p))),
  })
  throwIfAborted(signal)
  onProgress?.(0.95)

  // 6. JPEG
  const jpeg = await deps.encode(rectified, JPEG_QUALITY)
  throwIfAborted(signal)
  onProgress?.(1)

  return {
    quad: cloneQuad(returnQuad),
    rectified,
    jpeg,
    width: workWidth,
    height: workHeight,
  }
}
