// 透视拉正：目标矩形 → 源四边形的 8 元单应性 + 逐像素双线性反变换采样。
// 约定：quad 按顺时针 TL,TR,BR,BL；目标矩形角点 (0,0)-(width,height)。

function abortError() {
  if (typeof DOMException === 'function') return new DOMException('The operation was aborted.', 'AbortError')
  const err = new Error('The operation was aborted.')
  err.name = 'AbortError'
  return err
}

function throwIfAborted(signal) {
  if (signal && signal.aborted) throw abortError()
}

function nextTick() {
  return new Promise((resolve) => setTimeout(resolve, 0))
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

function createImageDataLike(ctx, width, height) {
  if (ctx && typeof ctx.createImageData === 'function') {
    try {
      return ctx.createImageData(width, height)
    } catch {
      // 退回普通结构，仅使用 data / width / height
    }
  }
  return { data: new Uint8ClampedArray(width * height * 4), width, height }
}

function sourceSize(source) {
  const width = source?.naturalWidth || source?.videoWidth || source?.width
  const height = source?.naturalHeight || source?.videoHeight || source?.height
  if (!(width > 0) || !(height > 0)) throw new Error('无法读取源图尺寸')
  return { width, height }
}

function readSourcePixels(source, width, height, createCanvas) {
  if (typeof source?.getContext === 'function') {
    const ctx = source.getContext('2d', { willReadFrequently: true })
    return ctx.getImageData(0, 0, width, height)
  }
  const canvas = createCanvas(width, height)
  const ctx = canvas.getContext('2d')
  ctx.drawImage(source, 0, 0, width, height)
  return ctx.getImageData(0, 0, width, height)
}

function quadRectSize(quad) {
  const dist = (a, b) => Math.hypot(a.x - b.x, a.y - b.y)
  return {
    width: Math.max(dist(quad[0], quad[1]), dist(quad[3], quad[2])),
    height: Math.max(dist(quad[0], quad[3]), dist(quad[1], quad[2])),
  }
}

/**
 * 求把目标矩形 (0,0)-(dstWidth,dstHeight) 映射到源四边形 srcQuad 的单应性系数。
 * 返回 [h0..h7]，满足 u=(h0*x+h1*y+h2)/(h6*x+h7*y+1)，v=(h3*x+h4*y+h5)/(h6*x+h7*y+1)。
 */
export function rectToQuad(srcQuad, dstWidth, dstHeight) {
  if (!Array.isArray(srcQuad) || srcQuad.length !== 4) throw new TypeError('quad 需要 4 个点')
  if (!(dstWidth > 0) || !(dstHeight > 0)) throw new TypeError('目标矩形尺寸需要为正数')
  const dst = [
    { x: 0, y: 0 },
    { x: dstWidth, y: 0 },
    { x: dstWidth, y: dstHeight },
    { x: 0, y: dstHeight },
  ]
  const A = []
  for (let i = 0; i < 4; i++) {
    const x = dst[i].x
    const y = dst[i].y
    const u = srcQuad[i].x
    const v = srcQuad[i].y
    A.push([x, y, 1, 0, 0, 0, -u * x, -u * y, u])
    A.push([0, 0, 0, x, y, 1, -v * x, -v * y, v])
  }
  // 8 元高斯消元（列主元）
  for (let c = 0; c < 8; c++) {
    let pivot = c
    for (let r = c + 1; r < 8; r++) {
      if (Math.abs(A[r][c]) > Math.abs(A[pivot][c])) pivot = r
    }
    if (Math.abs(A[pivot][c]) < 1e-12) throw new Error('单应性矩阵退化：四点共线或重合')
    const row = A[c]
    A[c] = A[pivot]
    A[pivot] = row
    const d = A[c][c]
    for (let k = c; k < 9; k++) A[c][k] /= d
    for (let r = 0; r < 8; r++) {
      if (r === c) continue
      const f = A[r][c]
      if (!f) continue
      for (let k = c; k < 9; k++) A[r][k] -= f * A[c][k]
    }
  }
  return A.map((row) => row[8])
}

/**
 * 估计文档真实宽高比（宽/高）。有透视时用两个消失点按 Zhang & He 2004 复原；
 * 无透视或结果不可信时退回四边形对边平均长度比。
 * imageWidth / imageHeight 可选（主点取图像中心）；缺省时用四边形包围盒中心近似。
 */
export function estimateAspect(srcQuad, imageWidth, imageHeight) {
  const fallback = () => {
    const dist = (a, b) => Math.hypot(a.x - b.x, a.y - b.y)
    const width = (dist(srcQuad[0], srcQuad[1]) + dist(srcQuad[3], srcQuad[2])) / 2
    const height = (dist(srcQuad[0], srcQuad[3]) + dist(srcQuad[1], srcQuad[2])) / 2
    return height > 1e-6 ? width / height : 1
  }
  if (!Array.isArray(srcQuad) || srcQuad.length !== 4) return 1
  let h
  try {
    h = rectToQuad(srcQuad, 1, 1)
  } catch {
    return fallback()
  }
  const [h0, h1, h2, h3, h4, h5, h6, h7] = h
  const finite = (imageWidth > 0 && imageHeight > 0 && Number.isFinite(imageWidth) && Number.isFinite(imageHeight))
  let cx
  let cy
  let scale
  if (finite) {
    cx = imageWidth / 2
    cy = imageHeight / 2
    scale = Math.max(imageWidth, imageHeight)
  } else {
    const xs = srcQuad.map((p) => p.x)
    const ys = srcQuad.map((p) => p.y)
    const minX = Math.min(...xs)
    const maxX = Math.max(...xs)
    const minY = Math.min(...ys)
    const maxY = Math.max(...ys)
    cx = (minX + maxX) / 2
    cy = (minY + maxY) / 2
    scale = Math.max(maxX - minX, maxY - minY)
  }
  // 无透视（h6/h7≈0）时无法从四角恢复比例
  if (Math.abs(h6) < 1e-7 || Math.abs(h7) < 1e-7) return fallback()
  const v1x = h0 / h6
  const v1y = h3 / h6
  const v2x = h1 / h7
  const v2y = h4 / h7
  // 方形像素假设下，两个消失点方向正交，据此求焦距
  const f2 = -((v1x - cx) * (v2x - cx) + (v1y - cy) * (v2y - cy))
  if (!(f2 > 0) || !Number.isFinite(f2)) return fallback()
  const f = Math.sqrt(f2)
  if (f < scale * 0.15 || f > scale * 40) return fallback()
  const u1 = [(h0 - cx * h6) / f, (h3 - cy * h6) / f, h6]
  const u2 = [(h1 - cx * h7) / f, (h4 - cy * h7) / f, h7]
  const r = Math.hypot(u1[0], u1[1], u1[2]) / Math.hypot(u2[0], u2[1], u2[2])
  if (!Number.isFinite(r) || !(r > 0.15) || !(r < 7)) return fallback()
  return r
}

/**
 * 把源图中的 quad 拉正成 width×height 的 canvas。
 * source 可为 HTMLImageElement / HTMLCanvasElement / ImageBitmap（也可注入 createCanvas 便于测试）。
 * options: { width, height, signal, onProgress, createCanvas? }
 */
export async function warpPerspective(source, quad, options = {}) {
  const { signal, onProgress } = options
  const createCanvas = options.createCanvas || defaultCreateCanvas
  if (!Array.isArray(quad) || quad.length !== 4) throw new TypeError('quad 需要 4 个点')
  throwIfAborted(signal)
  const { width: sourceWidth, height: sourceHeight } = sourceSize(source)
  let width = Number(options.width)
  let height = Number(options.height)
  if (!(width > 0) || !(height > 0)) {
    const size = quadRectSize(quad)
    if (!(width > 0)) width = size.width
    if (!(height > 0)) height = size.height
  }
  const W = Math.max(1, Math.round(width))
  const H = Math.max(1, Math.round(height))
  const sourceData = readSourcePixels(source, sourceWidth, sourceHeight, createCanvas)
  const src = sourceData.data
  const [h0, h1, h2, h3, h4, h5, h6, h7] = rectToQuad(quad, W, H)

  const output = createCanvas(W, H)
  output.width = W
  output.height = H
  const ctx = output.getContext('2d')
  const out = createImageDataLike(ctx, W, H)
  const dst = out.data
  onProgress?.(0)

  for (let y = 0; y < H; y++) {
    throwIfAborted(signal)
    const yc = y + 0.5
    for (let x = 0; x < W; x++) {
      const xc = x + 0.5
      const den = h6 * xc + h7 * yc + 1
      const u = (h0 * xc + h1 * yc + h2) / den
      const v = (h3 * xc + h4 * yc + h5) / den
      const o = (y * W + x) * 4
      // quad 之外（映射到源图外）填白
      if (!(u >= 0 && u <= sourceWidth && v >= 0 && v <= sourceHeight)) {
        dst[o] = 255
        dst[o + 1] = 255
        dst[o + 2] = 255
        dst[o + 3] = 255
        continue
      }
      let fx = u - 0.5
      let fy = v - 0.5
      const maxX = sourceWidth - 1
      const maxY = sourceHeight - 1
      if (fx < 0) fx = 0
      else if (fx > maxX) fx = maxX
      if (fy < 0) fy = 0
      else if (fy > maxY) fy = maxY
      const x0 = fx | 0
      const y0 = fy | 0
      const x1 = x0 < maxX ? x0 + 1 : x0
      const y1 = y0 < maxY ? y0 + 1 : y0
      const tx = fx - x0
      const ty = fy - y0
      const i00 = (y0 * sourceWidth + x0) * 4
      const i10 = (y0 * sourceWidth + x1) * 4
      const i01 = (y1 * sourceWidth + x0) * 4
      const i11 = (y1 * sourceWidth + x1) * 4
      for (let c = 0; c < 3; c++) {
        const top = src[i00 + c] + (src[i10 + c] - src[i00 + c]) * tx
        const bottom = src[i01 + c] + (src[i11 + c] - src[i01 + c]) * tx
        dst[o + c] = top + (bottom - top) * ty
      }
      dst[o + 3] = 255
    }
    if ((y + 1) % 128 === 0) {
      onProgress?.((y + 1) / H)
      await nextTick()
    }
  }
  throwIfAborted(signal)
  ctx.putImageData(out, 0, 0)
  onProgress?.(1)
  return output
}
