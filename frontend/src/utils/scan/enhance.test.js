import { test } from 'node:test'
import assert from 'node:assert/strict'
import { enhanceBackground, sharpen } from './enhance.js'

function fakeCanvas(width, height, paint) {
  const data = new Uint8ClampedArray(width * height * 4)
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const [r, g, b, a = 255] = paint(x, y)
      const i = (y * width + x) * 4
      data[i] = r
      data[i + 1] = g
      data[i + 2] = b
      data[i + 3] = a
    }
  }
  const canvas = {
    width,
    height,
    data,
    getContext() {
      return {
        getImageData() {
          return { data: new Uint8ClampedArray(canvas.data), width, height }
        },
        putImageData(imageData) {
          canvas.data.set(imageData.data)
        },
      }
    },
  }
  return canvas
}

function pixel(canvas, x, y) {
  const i = (y * canvas.width + x) * 4
  return Array.from(canvas.data.slice(i, i + 4))
}

test('color mode flattens uneven lighting to paper white and keeps colored ink', async () => {
  const width = 160
  const height = 120
  const canvas = fakeCanvas(width, height, (x, y) => {
    // 从左到右的照明渐变（纸面亮度 140–229），模拟阴影
    const light = 0.55 + 0.35 * (x / (width - 1))
    let v = Math.round(255 * light)
    let r = v
    let g = v
    let b = v
    if (y >= 30 && y < 34 && x >= 40 && x < 120) {
      r = g = b = 40 // 一行深色文字
    }
    if (x >= 20 && x < 36 && y >= 70 && y < 86) {
      r = 220
      g = 30
      b = 30 // 红色印章
    }
    return [r, g, b]
  })
  const beforeDark = pixel(canvas, 10, 10)[0]
  const beforeBright = pixel(canvas, 150, 10)[0]
  assert.ok(beforeBright - beforeDark > 60, '测试图应存在明显不均匀光照')

  const result = await enhanceBackground(canvas, { mode: 'color' })
  assert.equal(result, canvas)

  const paperPoints = [
    [10, 10],
    [60, 10],
    [110, 10],
    [150, 10],
    [10, 110],
    [150, 110],
  ]
  const whites = paperPoints.map(([x, y]) => pixel(canvas, x, y)[0])
  for (const w of whites) assert.ok(w >= 245, `纸白被拉平到 255，实际 ${w}`)
  assert.ok(Math.max(...whites) - Math.min(...whites) <= 8, '不同光照位置的纸白应基本一致')

  const ink = pixel(canvas, 60, 32)
  assert.ok(ink[0] < 128, `文字应保持深色，实际 ${ink[0]}`)

  const red = pixel(canvas, 28, 78)
  assert.ok(red[0] > 180 && red[1] < 80 && red[2] < 80, `红章应保留红色，实际 ${red}`)
})

test('bw mode outputs only 0/255 and separates ink from paper', async () => {
  const width = 120
  const height = 90
  const canvas = fakeCanvas(width, height, (x, y) => {
    let v = Math.round(160 + (50 * x) / (width - 1))
    if (y >= 30 && y < 36 && x >= 20 && x < 100) v = 40
    if (x >= 85 && x < 88 && y >= 10 && y < 80) v = 50
    return [v, v, v]
  })
  await enhanceBackground(canvas, { mode: 'bw' })
  let black = 0
  let white = 0
  for (let i = 0; i < canvas.data.length; i += 4) {
    const r = canvas.data[i]
    assert.ok(r === 0 || r === 255, `二值像素应为 0 或 255，实际 ${r}`)
    assert.equal(canvas.data[i + 1], r)
    assert.equal(canvas.data[i + 2], r)
    assert.equal(canvas.data[i + 3], 255)
    if (r === 0) black++
    else white++
  }
  assert.ok(black > 0 && white > 0, '应同时出现文字与纸面')
  assert.equal(pixel(canvas, 60, 33)[0], 0)
  assert.equal(pixel(canvas, 10, 10)[0], 255)
})

test('original mode returns the same canvas untouched', async () => {
  const canvas = fakeCanvas(16, 8, (x, y) => [x * 10, y * 20, 7])
  const original = new Uint8ClampedArray(canvas.data)
  const result = await enhanceBackground(canvas, { mode: 'original' })
  assert.equal(result, canvas)
  assert.deepEqual(Array.from(canvas.data), Array.from(original))
})

test('enhanceBackground rejects with AbortError when the signal is aborted', async () => {
  const canvas = fakeCanvas(32, 32, () => [200, 200, 200])
  const controller = new AbortController()
  controller.abort()
  await assert.rejects(
    enhanceBackground(canvas, { mode: 'color', signal: controller.signal }),
    (err) => err.name === 'AbortError',
  )
})

test('enhanceBackground aborts between row blocks and reports progress up to 1', async () => {
  const canvas = fakeCanvas(20, 300, () => [200, 200, 200])
  const controller = new AbortController()
  const progress = []
  await assert.rejects(
    enhanceBackground(canvas, {
      mode: 'color',
      signal: controller.signal,
      onProgress: (p) => {
        progress.push(p)
        if (p > 0.36 && p < 1) controller.abort()
      },
    }),
    (err) => err.name === 'AbortError',
  )
  assert.ok(progress.some((p) => p > 0 && p < 1))
})

test('sharpen boosts edge contrast while leaving flat paper unchanged', async () => {
  const width = 24
  const height = 24
  const data = new Uint8ClampedArray(width * height * 4)
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const v = x === 12 ? 120 : 200
      const i = (y * width + x) * 4
      data[i] = data[i + 1] = data[i + 2] = v
      data[i + 3] = 255
    }
  }
  const imageData = { width, height, data }
  await sharpen(imageData, { amount: 0.5 })
  const at = (x, y) => data[(y * width + x) * 4]
  assert.equal(at(2, 12), 200, '平坦纸面不应被改变')
  assert.ok(at(12, 12) < 120, `笔画边缘应更深，实际 ${at(12, 12)}`)
  assert.ok(at(11, 12) > 200, `笔画旁应出现过冲，实际 ${at(11, 12)}`)
})
