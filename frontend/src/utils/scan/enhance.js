// 扫描增强：color 用粗网格背景光照归一化（Zhang & He 2004），bw 用 Sauvola 积分图二值化，
// original 原样返回。三通道共用同一亮度背景，避免红章/蓝字被拆成色块。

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

// 相对亮度 → 输出灰阶的 gamma 表（t 已归一到 0..1）
const GAMMA_STEPS = 4095
const GAMMA_LUT = new Uint8Array(GAMMA_STEPS + 1)
for (let i = 0; i <= GAMMA_STEPS; i++) {
  GAMMA_LUT[i] = Math.round(255 * Math.pow(i / GAMMA_STEPS, 1.2))
}

// 纸白相对亮度（1 附近）压到 255；lo/hi 拉对比，gamma≈1.2
function levels(value, lo, hi) {
  const t = (value - lo) / (hi - lo)
  if (t <= 0) return 0
  if (t >= 1) return 255
  return GAMMA_LUT[(t * GAMMA_STEPS) | 0]
}

function makeBackgroundSampler(grid, gw, gh, block) {
  return (x, y) => {
    let gx = (x + 0.5) / block - 0.5
    let gy = (y + 0.5) / block - 0.5
    gx = gx < 0 ? 0 : gx > gw - 1 ? gw - 1 : gx
    gy = gy < 0 ? 0 : gy > gh - 1 ? gh - 1 : gy
    const x0 = gx | 0
    const y0 = gy | 0
    const x1 = x0 + 1 < gw ? x0 + 1 : gw - 1
    const y1 = y0 + 1 < gh ? y0 + 1 : gh - 1
    const fx = gx - x0
    const fy = gy - y0
    const top = grid[y0 * gw + x0] + (grid[y0 * gw + x1] - grid[y0 * gw + x0]) * fx
    const bottom = grid[y1 * gw + x0] + (grid[y1 * gw + x1] - grid[y1 * gw + x0]) * fx
    return top + (bottom - top) * fy
  }
}

// 每格取亮度 p90 → 5×5 取最大（膨胀 2 格，压掉文字/印章）→ 两次 3×3 均值模糊
async function buildBackgroundGrid(gray, width, height, block, signal) {
  const gw = Math.ceil(width / block)
  const gh = Math.ceil(height / block)
  const hist = new Uint32Array(gw * gh * 256)
  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    const cellRow = ((y / block) | 0) * gw
    const row = y * width
    for (let x = 0; x < width; x++) {
      const i = row + x
      hist[(cellRow + ((x / block) | 0)) * 256 + gray[i]]++
    }
    if ((y + 1) % 128 === 0) await nextTick()
  }
  const grid = new Float32Array(gw * gh)
  for (let c = 0; c < gw * gh; c++) {
    const base = c * 256
    let total = 0
    for (let v = 0; v < 256; v++) total += hist[base + v]
    if (!total) continue
    const need = Math.max(1, total * 0.1)
    let acc = 0
    for (let v = 255; v >= 0; v--) {
      acc += hist[base + v]
      if (acc >= need) {
        grid[c] = v
        break
      }
    }
  }
  const dilated = new Float32Array(grid.length)
  for (let y = 0; y < gh; y++) {
    for (let x = 0; x < gw; x++) {
      let max = 0
      for (let dy = -2; dy <= 2; dy++) {
        const yy = y + dy
        if (yy < 0 || yy >= gh) continue
        for (let dx = -2; dx <= 2; dx++) {
          const xx = x + dx
          if (xx < 0 || xx >= gw) continue
          const v = grid[yy * gw + xx]
          if (v > max) max = v
        }
      }
      dilated[y * gw + x] = max
    }
  }
  let cur = dilated
  for (let pass = 0; pass < 2; pass++) {
    const next = new Float32Array(cur.length)
    for (let y = 0; y < gh; y++) {
      for (let x = 0; x < gw; x++) {
        let sum = 0
        let count = 0
        for (let dy = -1; dy <= 1; dy++) {
          const yy = y + dy
          if (yy < 0 || yy >= gh) continue
          for (let dx = -1; dx <= 1; dx++) {
            const xx = x + dx
            if (xx < 0 || xx >= gw) continue
            sum += cur[yy * gw + xx]
            count++
          }
        }
        next[y * gw + x] = sum / count
      }
    }
    cur = next
  }
  return makeBackgroundSampler(cur, gw, gh, block)
}

async function enhanceColor(imageData, { signal, onProgress }) {
  const { width, height, data } = imageData
  const n = width * height
  const block = Math.max(8, Math.min(255, Math.round(Math.max(width, height) / 60)))
  const gray = new Float32Array(n)
  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    const row = y * width
    for (let x = 0; x < width; x++) {
      const j = (row + x) * 4
      gray[row + x] = (0.299 * data[j] + 0.587 * data[j + 1] + 0.114 * data[j + 2]) | 0
    }
    if ((y + 1) % 128 === 0) await nextTick()
  }
  onProgress?.(0.2)
  const bg = await buildBackgroundGrid(gray, width, height, block, signal)
  throwIfAborted(signal)
  onProgress?.(0.3)

  // 用看起来是纸面的像素估白平衡增益（每 2 像素采样一次）
  const sums = [0, 0, 0]
  let count = 0
  for (let y = 0; y < height; y += 2) {
    throwIfAborted(signal)
    for (let x = 0; x < width; x += 2) {
      const i = y * width + x
      if (gray[i] > 0.92 * bg(x, y)) {
        const j = i * 4
        sums[0] += data[j]
        sums[1] += data[j + 1]
        sums[2] += data[j + 2]
        count++
      }
    }
    if (y % 128 === 0) await nextTick()
  }
  const gains = [1, 1, 1]
  if (count) {
    const paperLum = (0.299 * sums[0] + 0.587 * sums[1] + 0.114 * sums[2]) / count
    for (let c = 0; c < 3; c++) {
      const mean = sums[c] / count
      if (mean > 0) {
        const gain = paperLum / mean
        gains[c] = gain < 0.5 ? 0.5 : gain > 2 ? 2 : gain
      }
    }
  }
  throwIfAborted(signal)
  onProgress?.(0.35)

  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    const row = y * width
    for (let x = 0; x < width; x++) {
      const i = row + x
      const j = i * 4
      let b = bg(x, y)
      if (b < 1) b = 1
      const r = (data[j] * gains[0]) / b
      const g = (data[j + 1] * gains[1]) / b
      const bl = (data[j + 2] * gains[2]) / b
      data[j] = levels(r, 0.25, 0.9)
      data[j + 1] = levels(g, 0.25, 0.9)
      data[j + 2] = levels(bl, 0.25, 0.9)
      data[j + 3] = 255
    }
    if ((y + 1) % 128 === 0) {
      onProgress?.(0.35 + (0.45 * (y + 1)) / height)
      await nextTick()
    }
  }
  await sharpen(imageData, { signal, onProgress: p => onProgress?.(0.8 + 0.2 * p) })
}

// 轻度非锐化掩模：3x3 均值作低频，增强笔画边缘、平坦纸面不变
export async function sharpen(imageData, { signal, onProgress, amount = 0.35 }) {
  const { width, height, data } = imageData
  if (width < 3 || height < 3) {
    onProgress?.(1)
    return
  }
  const src = new Uint8ClampedArray(data)
  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    for (let x = 0; x < width; x++) {
      const j = (y * width + x) * 4
      let sr = 0
      let sg = 0
      let sb = 0
      let cnt = 0
      for (let dy = -1; dy <= 1; dy++) {
        const yy = y + dy
        if (yy < 0 || yy >= height) continue
        for (let dx = -1; dx <= 1; dx++) {
          const xx = x + dx
          if (xx < 0 || xx >= width) continue
          const k = (yy * width + xx) * 4
          sr += src[k]
          sg += src[k + 1]
          sb += src[k + 2]
          cnt++
        }
      }
      for (let c = 0; c < 3; c++) {
        const blur = c === 0 ? sr / cnt : c === 1 ? sg / cnt : sb / cnt
        const v = src[j + c] + amount * (src[j + c] - blur)
        data[j + c] = v < 0 ? 0 : v > 255 ? 255 : v
      }
    }
    if ((y + 1) % 128 === 0) {
      onProgress?.((y + 1) / height)
      await nextTick()
    }
  }
  onProgress?.(1)
}

async function enhanceBw(imageData, { signal, onProgress }) {
  const { width, height, data } = imageData
  const n = width * height
  const wp = width + 1
  const gray = new Float32Array(n)
  const wide = n * 255 > 0xffffffff
  const sum = wide ? new Float64Array(wp * (height + 1)) : new Uint32Array(wp * (height + 1))
  const sq = new Float64Array(wp * (height + 1))

  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    let rowSum = 0
    let rowSq = 0
    for (let x = 0; x < width; x++) {
      const i = y * width + x
      const j = i * 4
      const lum = (0.299 * data[j] + 0.587 * data[j + 1] + 0.114 * data[j + 2]) | 0
      gray[i] = lum
      rowSum += lum
      rowSq += lum * lum
      sum[(y + 1) * wp + x + 1] = sum[y * wp + x + 1] + rowSum
      sq[(y + 1) * wp + x + 1] = sq[y * wp + x + 1] + rowSq
    }
    if ((y + 1) % 128 === 0) {
      onProgress?.(0.1 + (0.4 * (y + 1)) / height)
      await nextTick()
    }
  }
  throwIfAborted(signal)

  const long = Math.max(width, height)
  let win = Math.max(9, Math.min(51, Math.round(long / 80) | 1))
  if (win % 2 === 0) win++
  const radius = (win - 1) >> 1
  const k = 0.2
  const R = 128
  for (let y = 0; y < height; y++) {
    throwIfAborted(signal)
    const y0 = y - radius > 0 ? y - radius : 0
    const y1 = y + radius + 1 < height ? y + radius + 1 : height
    for (let x = 0; x < width; x++) {
      const x0 = x - radius > 0 ? x - radius : 0
      const x1 = x + radius + 1 < width ? x + radius + 1 : width
      const count = (x1 - x0) * (y1 - y0)
      const a = y1 * wp + x1
      const b = y0 * wp + x1
      const c = y1 * wp + x0
      const d = y0 * wp + x0
      const s = sum[a] - sum[b] - sum[c] + sum[d]
      const s2 = sq[a] - sq[b] - sq[c] + sq[d]
      const mean = s / count
      const variance = s2 / count - mean * mean
      const std = Math.sqrt(variance > 0 ? variance : 0)
      const threshold = mean * (1 + k * (std / R - 1))
      const i = y * width + x
      const value = gray[i] > threshold ? 255 : 0
      const j = i * 4
      data[j] = value
      data[j + 1] = value
      data[j + 2] = value
      data[j + 3] = 255
    }
    if ((y + 1) % 128 === 0) {
      onProgress?.(0.5 + (0.5 * (y + 1)) / height)
      await nextTick()
    }
  }
}

/**
 * 增强扫描图（原地处理 canvas 并返回）。
 * options: { mode: 'color'|'bw'|'original', signal, onProgress }
 */
export async function enhanceBackground(canvas, options = {}) {
  const { mode = 'color', signal, onProgress } = options
  throwIfAborted(signal)
  if (!canvas || typeof canvas.getContext !== 'function') throw new TypeError('需要可用的 canvas')
  if (mode === 'original') {
    onProgress?.(1)
    return canvas
  }
  const width = canvas.width
  const height = canvas.height
  if (!(width > 0) || !(height > 0)) throw new Error('canvas 尺寸无效')
  const ctx = canvas.getContext('2d', { willReadFrequently: true })
  const imageData = ctx.getImageData(0, 0, width, height)
  onProgress?.(0)
  if (mode === 'bw') {
    // 黑白增强 = 去阴影 + 锐化 + 自适应二值化
    await enhanceColor(imageData, { signal, onProgress: p => onProgress?.(p * 0.5) })
    await enhanceBw(imageData, { signal, onProgress: p => onProgress?.(0.5 + p * 0.5) })
  } else {
    // 彩色增强 = 去阴影 + 白平衡 + 锐化
    await enhanceColor(imageData, { signal, onProgress })
  }
  throwIfAborted(signal)
  ctx.putImageData(imageData, 0, 0)
  onProgress?.(1)
  return canvas
}
