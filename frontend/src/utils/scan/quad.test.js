import { test } from 'node:test'
import assert from 'node:assert/strict'
import { detectDocumentQuad, defaultQuad, isQuadValid } from './quad.js'

function makeImage(width, height, background = 40) {
  const data = new Uint8ClampedArray(width * height * 4)
  for (let i = 0; i < width * height; i++) {
    const j = i * 4
    data[j] = background
    data[j + 1] = background
    data[j + 2] = background
    data[j + 3] = 255
  }
  return { data, width, height }
}

function pointInQuad(quad, x, y) {
  let inside = false
  for (let i = 0, j = 3; i < 4; j = i++) {
    const xi = quad[i].x
    const yi = quad[i].y
    const xj = quad[j].x
    const yj = quad[j].y
    const hit = yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi
    if (hit) inside = !inside
  }
  return inside
}

function paintQuad(image, quad, value) {
  for (let y = 0; y < image.height; y++) {
    for (let x = 0; x < image.width; x++) {
      if (!pointInQuad(quad, x + 0.5, y + 0.5)) continue
      const j = (y * image.width + x) * 4
      image.data[j] = value
      image.data[j + 1] = value
      image.data[j + 2] = value
      image.data[j + 3] = 255
    }
  }
}

function makePaperEdgeImage(width = 400, height = 300) {
  const truth = [
    { x: 70, y: 50 },
    { x: 330, y: 70 },
    { x: 310, y: 250 },
    { x: 50, y: 230 },
  ]
  const image = makeImage(width, height, 35)
  paintQuad(image, truth, 230)
  return { image, truth }
}

function maxCornerError(found, truth) {
  let worst = 0
  for (let i = 0; i < 4; i++) {
    worst = Math.max(worst, Math.hypot(found[i].x - truth[i].x, found[i].y - truth[i].y))
  }
  return worst
}

test('detectDocumentQuad finds the corners of a tilted paper on a plain background', () => {
  const { image, truth } = makePaperEdgeImage()
  const quad = detectDocumentQuad(image)
  assert.ok(quad, '应检出文档四角')
  assert.equal(quad.length, 4)
  // 顺时针 TL,TR,BR,BL
  assert.ok(quad[0].x + quad[0].y < quad[2].x + quad[2].y)
  assert.ok(quad[0].x < quad[1].x && quad[2].x > quad[3].x)
  const error = maxCornerError(quad, truth)
  assert.ok(error < 6, `四角误差应小于 6px，实际 ${error.toFixed(2)}px: ${JSON.stringify(quad)}`)
})

test('detectDocumentQuad finds a larger perspective quad in 480px input', () => {
  const truth = [
    { x: 80, y: 60 },
    { x: 400, y: 30 },
    { x: 440, y: 400 },
    { x: 40, y: 430 },
  ]
  const image = makeImage(480, 480, 45)
  paintQuad(image, truth, 235)
  const quad = detectDocumentQuad(image)
  assert.ok(quad, '应检出文档四角')
  const error = maxCornerError(quad, truth)
  assert.ok(error < 8, `四角误差应小于 8px，实际 ${error.toFixed(2)}px`)
})

test('detectDocumentQuad returns null for blank and low-contrast images', () => {
  assert.equal(detectDocumentQuad(makeImage(400, 300, 128)), null)
  const low = makeImage(400, 300, 120)
  paintQuad(
    low,
    [
      { x: 80, y: 60 },
      { x: 320, y: 60 },
      { x: 320, y: 240 },
      { x: 80, y: 240 },
    ],
    124,
  )
  assert.equal(detectDocumentQuad(low), null)
})

test('isQuadValid rejects non-convex, tiny and far-out quads', () => {
  assert.equal(
    isQuadValid(
      [
        { x: 0, y: 0 },
        { x: 100, y: 0 },
        { x: 40, y: 40 },
        { x: 0, y: 100 },
      ],
      200,
      200,
    ),
    false,
    '凹四边形应被拒绝',
  )
  assert.equal(
    isQuadValid(
      [
        { x: 10, y: 10 },
        { x: 15, y: 10 },
        { x: 15, y: 15 },
        { x: 10, y: 15 },
      ],
      400,
      300,
    ),
    false,
    '面积过小应被拒绝',
  )
  assert.equal(
    isQuadValid(
      [
        { x: -100, y: 20 },
        { x: 300, y: 20 },
        { x: 300, y: 280 },
        { x: -100, y: 280 },
      ],
      400,
      300,
    ),
    false,
    '明显越界应被拒绝',
  )
  // 角点在边缘容差内仍算有效
  const nearEdge = defaultQuad(400, 300).map((p) => ({ x: p.x - 3, y: p.y }))
  assert.equal(isQuadValid(nearEdge, 400, 300), true)
})

test('defaultQuad insets every corner by 8%', () => {
  const q = defaultQuad(200, 100)
  assert.deepEqual(q, [
    { x: 16, y: 8 },
    { x: 184, y: 8 },
    { x: 184, y: 92 },
    { x: 16, y: 92 },
  ])
  assert.equal(isQuadValid(q, 200, 100), true)
})
