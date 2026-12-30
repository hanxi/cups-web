import { test } from 'node:test'
import assert from 'node:assert/strict'
import { rectToQuad, estimateAspect, warpPerspective } from './warp.js'

function fakeCanvas(width, height, initial) {
  const canvas = {
    width,
    height,
    data: new Uint8ClampedArray(width * height * 4),
    getContext() {
      return {
        createImageData(w, h) {
          return { data: new Uint8ClampedArray(w * h * 4), width: w, height: h }
        },
        getImageData(x, y, w, h) {
          return { data: new Uint8ClampedArray(canvas.data), width: w, height: h }
        },
        putImageData(imageData) {
          canvas.data.set(imageData.data)
        },
        drawImage() {},
      }
    },
  }
  if (initial) canvas.data.set(initial)
  return canvas
}

function mapPoint(h, x, y) {
  const [h0, h1, h2, h3, h4, h5, h6, h7] = h
  const d = h6 * x + h7 * y + 1
  return { x: (h0 * x + h1 * y + h2) / d, y: (h3 * x + h4 * y + h5) / d }
}

function sourceCanvas(width, height) {
  const data = new Uint8ClampedArray(width * height * 4)
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4
      data[i] = x * 10
      data[i + 1] = y * 10
      data[i + 2] = 50
      data[i + 3] = 255
    }
  }
  return fakeCanvas(width, height, data)
}

test('rectToQuad maps every target corner onto the source quad with sub-pixel error', () => {
  const src = [
    { x: 10, y: 20 },
    { x: 210, y: 30 },
    { x: 190, y: 180 },
    { x: 5, y: 160 },
  ]
  const width = 100
  const height = 150
  const h = rectToQuad(src, width, height)
  const dst = [
    [0, 0],
    [width, 0],
    [width, height],
    [0, height],
  ]
  for (let i = 0; i < 4; i++) {
    const p = mapPoint(h, dst[i][0], dst[i][1])
    assert.ok(Math.hypot(p.x - src[i].x, p.y - src[i].y) < 1e-6, `corner ${i}`)
  }
})

test('rectToQuad reduces to identity for an axis-aligned rectangle', () => {
  const width = 400
  const height = 300
  const h = rectToQuad(
    [
      { x: 0, y: 0 },
      { x: width, y: 0 },
      { x: width, y: height },
      { x: 0, y: height },
    ],
    width,
    height,
  )
  const expected = [1, 0, 0, 0, 1, 0, 0, 0]
  for (let i = 0; i < 8; i++) assert.ok(Math.abs(h[i] - expected[i]) < 1e-9, `h${i}`)
})

test('warpPerspective reproduces the source for a full-frame quad', async () => {
  const source = sourceCanvas(20, 20)
  const outputs = []
  const createCanvas = (w, h) => {
    const c = fakeCanvas(w, h)
    outputs.push(c)
    return c
  }
  const out = await warpPerspective(
    source,
    [
      { x: 0, y: 0 },
      { x: 20, y: 0 },
      { x: 20, y: 20 },
      { x: 0, y: 20 },
    ],
    { width: 20, height: 20, createCanvas },
  )
  assert.equal(out, outputs[0])
  assert.equal(out.width, 20)
  for (const [x, y] of [
    [0, 0],
    [7, 3],
    [19, 19],
  ]) {
    const i = (y * 20 + x) * 4
    assert.equal(out.data[i], x * 10)
    assert.equal(out.data[i + 1], y * 10)
    assert.equal(out.data[i + 2], 50)
    assert.equal(out.data[i + 3], 255)
  }
})

test('warpPerspective crops to an interior quad and samples the right pixels', async () => {
  const source = sourceCanvas(20, 20)
  const createCanvas = (w, h) => fakeCanvas(w, h)
  const out = await warpPerspective(
    source,
    [
      { x: 5, y: 5 },
      { x: 15, y: 5 },
      { x: 15, y: 15 },
      { x: 5, y: 15 },
    ],
    { width: 10, height: 10, createCanvas },
  )
  const i = 0
  assert.equal(out.data[i], 50)
  assert.equal(out.data[i + 1], 50)
  const last = (9 * 10 + 9) * 4
  assert.equal(out.data[last], 140)
  assert.equal(out.data[last + 1], 140)
})

test('warpPerspective fills white when the inverse mapping lands outside the source', async () => {
  const source = sourceCanvas(20, 20)
  const createCanvas = (w, h) => fakeCanvas(w, h)
  const out = await warpPerspective(
    source,
    [
      { x: -5, y: -5 },
      { x: 15, y: -5 },
      { x: 15, y: 15 },
      { x: -5, y: 15 },
    ],
    { width: 20, height: 20, createCanvas },
  )
  assert.deepEqual(Array.from(out.data.slice(0, 4)), [255, 255, 255, 255])
  const center = (10 * 20 + 10) * 4
  assert.equal(out.data[center], 50)
})

test('warpPerspective aborts before work and between row blocks', async () => {
  const source = sourceCanvas(4, 4)
  const quad = [
    { x: 0, y: 0 },
    { x: 4, y: 0 },
    { x: 4, y: 4 },
    { x: 0, y: 4 },
  ]
  const createCanvas = (w, h) => fakeCanvas(w, h)

  const pre = new AbortController()
  pre.abort()
  await assert.rejects(
    warpPerspective(source, quad, { width: 4, height: 4, signal: pre.signal, createCanvas }),
    (err) => err.name === 'AbortError',
  )

  const mid = new AbortController()
  await assert.rejects(
    warpPerspective(source, quad, {
      width: 4,
      height: 300,
      signal: mid.signal,
      createCanvas,
      onProgress: (p) => {
        if (p > 0 && p < 1) mid.abort()
      },
    }),
    (err) => err.name === 'AbortError',
  )
})

test('estimateAspect falls back to edge lengths without perspective', () => {
  const aspect = estimateAspect(
    [
      { x: 40, y: 50 },
      { x: 440, y: 50 },
      { x: 440, y: 250 },
      { x: 40, y: 250 },
    ],
    800,
    600,
  )
  assert.ok(Math.abs(aspect - 2) < 1e-9)
})

test('estimateAspect recovers the known ratio of a synthetic perspective rectangle', () => {
  // 用相机内参 K 和旋转 R 构造 1.5:1 矩形的透视投影
  const theta = 0.4
  const phi = 0.3
  const ct = Math.cos(theta)
  const st = Math.sin(theta)
  const cp = Math.cos(phi)
  const sp = Math.sin(phi)
  // R = Rx(theta) * Ry(phi)
  const R = [
    [cp, 0, sp],
    [st * sp, ct, -st * cp],
    [-ct * sp, st, ct * cp],
  ]
  const r1 = [R[0][0], R[1][0], R[2][0]]
  const r2 = [R[0][1], R[1][1], R[2][1]]
  const a = 1.5
  const b = 1
  const f = 800
  const cx = 400
  const cy = 300
  const t = [0, 0, 5]
  // H = K [a*r1, b*r2, t]
  const columns = [r1.map((v) => v * a), r2.map((v) => v * b), t]
  const project = (X, Y) => {
    const world = [0, 0, 0]
    for (let i = 0; i < 3; i++) world[i] = columns[0][i] * X + columns[1][i] * Y + columns[2][i]
    const x = f * world[0] / world[2] + cx
    const y = f * world[1] / world[2] + cy
    return { x, y }
  }
  const quad = [project(0, 0), project(1, 0), project(1, 1), project(0, 1)]
  const aspect = estimateAspect(quad, 800, 600)
  assert.ok(Math.abs(aspect - a / b) < 0.01, `aspect=${aspect}`)
})
