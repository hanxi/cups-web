import { test } from 'node:test'
import assert from 'node:assert/strict'
import { processScanImage, jpegFromCanvas } from './pipeline.js'

function fakeCanvas(width, height) {
  const canvas = {
    width,
    height,
    getContext() {
      return {
        drawImage() {},
        getImageData(x, y, w, h) {
          return { data: new Uint8ClampedArray(w * h * 4), width: w, height: h }
        },
        putImageData() {},
        createImageData(w, h) {
          return { data: new Uint8ClampedArray(w * h * 4), width: w, height: h }
        },
      }
    },
  }
  return canvas
}

function makeDeps(overrides = {}) {
  const calls = { detect: [], warp: [], enhance: [], encode: [], canvases: [] }
  const jpeg = new Blob(['jpeg-bytes'], { type: 'image/jpeg' })
  const deps = {
    createCanvas: (w, h) => {
      calls.canvases.push({ width: w, height: h })
      return fakeCanvas(w, h)
    },
    detect: (imageData) => {
      calls.detect.push(imageData)
      return null
    },
    warp: async (source, quad, opts) => {
      calls.warp.push({ source, quad, opts })
      opts.onProgress?.(0.5)
      return fakeCanvas(opts.width, opts.height)
    },
    enhance: async (canvas, opts) => {
      calls.enhance.push({ canvas, opts })
      opts.onProgress?.(0.5)
      return canvas
    },
    encode: async (canvas, quality) => {
      calls.encode.push({ canvas, quality })
      return jpeg
    },
    ...overrides,
  }
  return { deps, calls, jpeg }
}

test('processScanImage scales a detected thumbnail quad back to working coordinates', async () => {
  const source = fakeCanvas(1600, 1200)
  const thumbnailQuad = [
    { x: 40, y: 30 },
    { x: 360, y: 30 },
    { x: 360, y: 270 },
    { x: 40, y: 270 },
  ]
  const { deps, calls, jpeg } = makeDeps({
    decode: async () => source,
    detect: (imageData) => {
      calls.detect.push(imageData)
      return thumbnailQuad
    },
  })
  const progress = []
  const result = await processScanImage(new Blob(['photo']), {
    mode: 'color',
    deps,
    onProgress: (p) => progress.push(p),
  })

  assert.equal(result.width, 1600)
  assert.equal(result.height, 1200)
  assert.deepEqual(result.quad, [
    { x: 160, y: 120 },
    { x: 1440, y: 120 },
    { x: 1440, y: 1080 },
    { x: 160, y: 1080 },
  ])
  assert.equal(calls.detect.length, 1)
  assert.equal(calls.detect[0].width, 400)
  assert.equal(calls.detect[0].height, 300)
  assert.equal(calls.warp.length, 1)
  assert.equal(calls.warp[0].source, source)
  assert.deepEqual(calls.warp[0].quad, result.quad)
  assert.equal(calls.warp[0].opts.width, 1600)
  assert.equal(calls.warp[0].opts.height, 1200)
  assert.equal(calls.enhance.length, 1)
  assert.equal(calls.enhance[0].opts.mode, 'color')
  assert.equal(calls.encode.length, 1)
  assert.equal(calls.encode[0].quality, 0.88)
  assert.equal(result.rectified, calls.encode[0].canvas)
  assert.equal(result.jpeg, jpeg)
  assert.equal(progress[progress.length - 1], 1)
  assert.ok(progress.every((p) => p >= 0 && p <= 1))
})

test('detection failure falls back to defaultQuad but keeps the whole image uncropped', async () => {
  const source = fakeCanvas(800, 600)
  const { deps, calls } = makeDeps({
    decode: async () => source,
    detect: () => null,
  })
  const result = await processScanImage(new Blob(['photo']), { deps })
  assert.deepEqual(result.quad, [
    { x: 64, y: 48 },
    { x: 736, y: 48 },
    { x: 736, y: 552 },
    { x: 64, y: 552 },
  ])
  // warp 拿到的应是整图四角，而不是 8% 内缩的 defaultQuad
  assert.deepEqual(calls.warp[0].quad, [
    { x: 0, y: 0 },
    { x: 800, y: 0 },
    { x: 800, y: 600 },
    { x: 0, y: 600 },
  ])
  assert.equal(result.width, 800)
  assert.equal(result.height, 600)
  assert.equal(calls.warp[0].opts.width, 1600)
  assert.equal(calls.warp[0].opts.height, 1200)
  assert.equal(result.rectified.width, 1600)
  assert.equal(result.rectified.height, 1200)
})

test('detector exceptions also degrade to the uncropped fallback', async () => {
  const source = fakeCanvas(800, 600)
  const { deps, calls } = makeDeps({
    decode: async () => source,
    detect: () => {
      throw new Error('detector exploded')
    },
  })
  const result = await processScanImage(new Blob(['photo']), { deps })
  assert.equal(result.width, 800)
  assert.equal(calls.warp.length, 1)
  assert.equal(calls.warp[0].quad[2].x, 800)
  assert.equal(calls.warp[0].quad[2].y, 600)
})

test('an explicit quad is used directly and skips detection', async () => {
  const source = fakeCanvas(800, 600)
  const quad = [
    { x: 100, y: 100 },
    { x: 700, y: 100 },
    { x: 700, y: 500 },
    { x: 100, y: 500 },
  ]
  const { deps, calls } = makeDeps({ decode: async () => source, detect: () => null })
  const result = await processScanImage(new Blob(['photo']), { quad, mode: 'bw', deps })
  assert.equal(calls.detect.length, 0)
  assert.deepEqual(calls.warp[0].quad, quad)
  assert.deepEqual(result.quad, quad)
  assert.notEqual(result.quad, quad)
  assert.equal(calls.enhance[0].opts.mode, 'bw')
})

test('sources longer than 3000px are pre-scaled and quad coordinates stay in working space', async () => {
  const source = fakeCanvas(4000, 3000)
  const { deps, calls } = makeDeps({
    decode: async () => source,
    detect: () => null,
  })
  const result = await processScanImage(new Blob(['photo']), { deps })
  assert.equal(result.width, 3000)
  assert.equal(result.height, 2250)
  assert.deepEqual(calls.canvases[0], { width: 3000, height: 2250 })
  assert.notEqual(calls.warp[0].source, source)
  assert.equal(calls.warp[0].source.width, 3000)
  assert.equal(calls.warp[0].source.height, 2250)
  assert.deepEqual(calls.warp[0].quad, [
    { x: 0, y: 0 },
    { x: 3000, y: 0 },
    { x: 3000, y: 2250 },
    { x: 0, y: 2250 },
  ])
  assert.equal(calls.warp[0].opts.width, 2000)
  assert.equal(calls.warp[0].opts.height, 1500)
  assert.deepEqual(result.quad, [
    { x: 240, y: 180 },
    { x: 2760, y: 180 },
    { x: 2760, y: 2070 },
    { x: 240, y: 2070 },
  ])
})

test('processScanImage rejects with AbortError before decoding and after detection', async () => {
  const pre = new AbortController()
  pre.abort()
  let decoded = false
  await assert.rejects(
    processScanImage(new Blob(['photo']), {
      signal: pre.signal,
      deps: {
        decode: async () => {
          decoded = true
          return fakeCanvas(10, 10)
        },
      },
    }),
    (err) => err.name === 'AbortError',
  )
  assert.equal(decoded, false)

  const midway = new AbortController()
  const { deps, calls } = makeDeps({
    decode: async () => fakeCanvas(800, 600),
    detect: () => {
      midway.abort()
      return null
    },
  })
  await assert.rejects(
    processScanImage(new Blob(['photo']), { signal: midway.signal, deps }),
    (err) => err.name === 'AbortError',
  )
  assert.equal(calls.warp.length, 0)
})

test('jpegFromCanvas uses toBlob with the requested quality and falls back to convertToBlob', async () => {
  const seen = []
  const canvas = {
    toBlob(callback, type, quality) {
      seen.push({ type, quality })
      callback(new Blob(['x'], { type: type || 'image/png' }))
    },
  }
  const blob = await jpegFromCanvas(canvas)
  assert.equal(blob.type, 'image/jpeg')
  assert.deepEqual(seen[0], { type: 'image/jpeg', quality: 0.88 })
  await jpegFromCanvas(canvas, 0.5)
  assert.equal(seen[1].quality, 0.5)

  const offscreen = {
    convertToBlob: async (opts) => {
      seen.push({ convert: opts })
      return new Blob(['y'], { type: 'image/jpeg' })
    },
  }
  const offscreenBlob = await jpegFromCanvas(offscreen, 0.7)
  assert.equal(offscreenBlob.type, 'image/jpeg')
  assert.deepEqual(seen[2].convert, { type: 'image/jpeg', quality: 0.7 })

  await assert.rejects(jpegFromCanvas({ toBlob: (cb) => cb(null) }), /JPEG/)
  await assert.rejects(jpegFromCanvas({}), /JPEG/)
})
