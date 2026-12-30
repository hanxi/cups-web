// 文档四角自动检测：缩图灰度 → Sobel 梯度 → 梯度方向 Hough 找长直边 → 候选四边形
// （亮区凸包 + 直线交点）→ 边缘连续性/L 型角打分 → 边线重拟合。
// 算法思路参考 @quannqit/doc-scanner 0.2.3（MIT），按本项目固定接口重写。

const MAX_WORK = 480 // 工作分辨率上限（输入约定 360–480px）
const MIN_DETECT_AREA = 0.05 // 候选四边形至少占工作图 5%
const MIN_VALID_AREA = 0.01 // isQuadValid 的面积下限（1%）
const EDGE_TOLERANCE = 0.03 // 角点允许超出画面的比例
const ANGLE_MIN = 30
const ANGLE_MAX = 150

const cross = (o, a, b) => (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x)

function polygonArea(p) {
  let s = 0
  for (let i = 0; i < p.length; i++) {
    const a = p[i]
    const b = p[(i + 1) % p.length]
    s += a.x * b.y - b.x * a.y
  }
  return s / 2
}

// Andrew 单调链凸包，去掉共线点
function convexHull(points) {
  const pts = [...points].sort((a, b) => a.x - b.x || a.y - b.y)
  if (pts.length < 3) return pts
  const lower = []
  for (const p of pts) {
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], p) <= 0) lower.pop()
    lower.push(p)
  }
  const upper = []
  for (let i = pts.length - 1; i >= 0; i--) {
    const p = pts[i]
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], p) <= 0) upper.pop()
    upper.push(p)
  }
  return lower.slice(0, -1).concat(upper.slice(0, -1))
}

function lineIntersection(a1, a2, b1, b2) {
  const d = (a2.x - a1.x) * (b2.y - b1.y) - (a2.y - a1.y) * (b2.x - b1.x)
  if (Math.abs(d) < 1e-9) return null
  const t = ((b1.x - a1.x) * (b2.y - b1.y) - (b1.y - a1.y) * (b2.x - b1.x)) / d
  return { x: a1.x + t * (a2.x - a1.x), y: a1.y + t * (a2.y - a1.y) }
}

// 反复去掉代价最小的顶点（把相邻两边延长相交），得到包住凸包的最小四边形
function enclosingQuad(hull) {
  let p = hull.slice()
  if (p.length < 4) return null
  while (p.length > 4) {
    const n = p.length
    let best = -1
    let bestCost = Infinity
    let bestPoint = null
    for (let i = 0; i < n; i++) {
      const a = p[(i - 1 + n) % n]
      const b = p[i]
      const c = p[(i + 1) % n]
      const d = p[(i + 2) % n]
      const x = lineIntersection(a, b, c, d)
      if (!x || cross(b, c, x) > 0) continue
      const cost = Math.abs(cross(b, x, c)) / 2
      if (cost < bestCost) {
        bestCost = cost
        best = i
        bestPoint = x
      }
    }
    if (best < 0 || !bestPoint) {
      let k = 0
      let min = Infinity
      for (let i = 0; i < n; i++) {
        const a = Math.abs(cross(p[(i - 1 + n) % n], p[i], p[(i + 1) % n]))
        if (a < min) {
          min = a
          k = i
        }
      }
      p.splice(k, 1)
    } else {
      const next = (best + 1) % n
      p[best] = bestPoint
      p.splice(next, 1)
    }
  }
  return p
}

// 顺时针 TL,TR,BR,BL
function orderQuad(pts) {
  const cx = pts.reduce((s, p) => s + p.x, 0) / 4
  const cy = pts.reduce((s, p) => s + p.y, 0) / 4
  const sorted = [...pts].sort((a, b) => Math.atan2(a.y - cy, a.x - cx) - Math.atan2(b.y - cy, b.x - cx))
  let start = 0
  for (let i = 1; i < 4; i++) {
    if (sorted[i].x + sorted[i].y < sorted[start].x + sorted[start].y) start = i
  }
  return [0, 1, 2, 3].map((i) => sorted[(start + i) % 4])
}

function quadAngles(q) {
  return q.map((p, i) => {
    const a = q[(i + 3) % 4]
    const b = q[(i + 1) % 4]
    const v1 = { x: a.x - p.x, y: a.y - p.y }
    const v2 = { x: b.x - p.x, y: b.y - p.y }
    const cos = (v1.x * v2.x + v1.y * v2.y) / (Math.hypot(v1.x, v1.y) * Math.hypot(v2.x, v2.y) || 1)
    return (Math.acos(Math.max(-1, Math.min(1, cos))) * 180) / Math.PI
  })
}

function isConvex(q) {
  let sign = 0
  for (let i = 0; i < q.length; i++) {
    const c = cross(q[i], q[(i + 1) % q.length], q[(i + 2) % q.length])
    if (c === 0) return false
    if (sign === 0) sign = Math.sign(c)
    else if (Math.sign(c) !== sign) return false
  }
  return true
}

function scaleQuad(q, sx, sy = sx) {
  return q.map((p) => ({ x: p.x * sx, y: p.y * sy }))
}

/** 内缩 8% 的四角（顺时针 TL,TR,BR,BL） */
export function defaultQuad(width, height) {
  const dx = width * 0.08
  const dy = height * 0.08
  return [
    { x: dx, y: dy },
    { x: width - dx, y: dy },
    { x: width - dx, y: height - dy },
    { x: dx, y: height - dy },
  ]
}

/** 凹、面积过小、明显越界、非有限坐标等返回 false */
export function isQuadValid(quad, width, height) {
  if (!Array.isArray(quad) || quad.length !== 4) return false
  if (!(width > 0) || !(height > 0)) return false
  for (const p of quad) {
    if (!p || !Number.isFinite(p.x) || !Number.isFinite(p.y)) return false
  }
  if (!isConvex(quad)) return false
  const area = Math.abs(polygonArea(quad))
  if (area < width * height * MIN_VALID_AREA) return false
  const margin = Math.max(width, height) * EDGE_TOLERANCE
  for (const p of quad) {
    if (p.x < -margin || p.y < -margin || p.x > width + margin || p.y > height + margin) return false
  }
  return true
}

function scaledImage(image, maxSide) {
  const { width: w, height: h, data } = image
  const scale = Math.min(1, maxSide / Math.max(w, h))
  if (scale >= 1) return { image, scale: 1 }
  const W = Math.max(1, Math.round(w * scale))
  const H = Math.max(1, Math.round(h * scale))
  const out = new Uint8ClampedArray(W * H * 4)
  for (let y = 0; y < H; y++) {
    const sy = ((y + 0.5) * h) / H - 0.5
    const y0 = Math.max(0, Math.min(h - 1, Math.floor(sy)))
    const y1 = Math.min(h - 1, y0 + 1)
    const ty = Math.max(0, sy - y0)
    for (let x = 0; x < W; x++) {
      const sx = ((x + 0.5) * w) / W - 0.5
      const x0 = Math.max(0, Math.min(w - 1, Math.floor(sx)))
      const x1 = Math.min(w - 1, x0 + 1)
      const tx = Math.max(0, sx - x0)
      const o = (y * W + x) * 4
      for (let c = 0; c < 3; c++) {
        const a = data[(y0 * w + x0) * 4 + c]
        const b = data[(y0 * w + x1) * 4 + c]
        const d = data[(y1 * w + x0) * 4 + c]
        const e = data[(y1 * w + x1) * 4 + c]
        out[o + c] = (a + (b - a) * tx + ((d + (e - d) * tx) - (a + (b - a) * tx)) * ty) | 0
      }
      out[o + 3] = 255
    }
  }
  return { image: { data: out, width: W, height: H }, scale: W / w }
}

function grayscale(image) {
  const { width: w, height: h, data } = image
  const n = w * h
  const gray = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    const j = i * 4
    gray[i] = 0.299 * data[j] + 0.587 * data[j + 1] + 0.114 * data[j + 2]
  }
  return gray
}

function luminanceContrast(gray) {
  const hist = new Uint32Array(256)
  for (let i = 0; i < gray.length; i++) {
    const v = Math.round(gray[i])
    hist[v < 0 ? 0 : v > 255 ? 255 : v]++
  }
  const total = gray.length
  const pick = (fraction) => {
    let target = Math.max(1, total * fraction)
    let acc = 0
    for (let v = 0; v < 256; v++) {
      acc += hist[v]
      if (acc >= target) return v
    }
    return 255
  }
  return pick(0.98) - pick(0.02)
}

function blur3(src, w, h) {
  const tmp = new Float32Array(w * h)
  if (w === 1) {
    for (let y = 0; y < h; y++) tmp[y] = src[y]
  } else {
    for (let y = 0; y < h; y++) {
      const row = y * w
      tmp[row] = (src[row] + src[row + 1]) / 2
      for (let x = 1; x < w - 1; x++) tmp[row + x] = (src[row + x - 1] + src[row + x] + src[row + x + 1]) / 3
      tmp[row + w - 1] = (src[row + w - 2] + src[row + w - 1]) / 2
    }
  }
  const out = new Float32Array(w * h)
  if (h === 1) {
    out.set(tmp)
    return out
  }
  for (let x = 0; x < w; x++) {
    out[x] = (tmp[x] + tmp[w + x]) / 2
    out[(h - 1) * w + x] = (tmp[(h - 2) * w + x] + tmp[(h - 1) * w + x]) / 2
  }
  for (let y = 1; y < h - 1; y++) {
    const row = y * w
    for (let x = 0; x < w; x++) out[row + x] = (tmp[row - w + x] + tmp[row + x] + tmp[row + w + x]) / 3
  }
  return out
}

function gradients(gray, w, h) {
  let g = gray
  for (let pass = 0; pass < 2; pass++) g = blur3(g, w, h)
  const n = w * h
  const gx = new Float32Array(n)
  const gy = new Float32Array(n)
  const mag = new Float32Array(n)
  for (let y = 1; y < h - 1; y++) {
    for (let x = 1; x < w - 1; x++) {
      const i = y * w + x
      const a = g[i - w - 1]
      const b = g[i - w]
      const c = g[i - w + 1]
      const d = g[i - 1]
      const f = g[i + 1]
      const p = g[i + w - 1]
      const q = g[i + w]
      const r = g[i + w + 1]
      const sx = c + 2 * f + r - a - 2 * d - p
      const sy = p + 2 * q + r - a - 2 * b - c
      gx[i] = sx
      gy[i] = sy
      mag[i] = Math.hypot(sx, sy)
    }
  }
  return { w, h, gx, gy, mag }
}

function gradientFloor(mag) {
  let max = 0
  for (let i = 0; i < mag.length; i++) if (mag[i] > max) max = mag[i]
  if (max < 16) return 0
  const bins = new Uint32Array(512)
  const k = 511 / max
  for (let i = 0; i < mag.length; i++) bins[Math.min(511, (mag[i] * k) | 0)]++
  const target = mag.length * 0.9
  let acc = 0
  let p90 = 0
  for (let i = 0; i < 512; i++) {
    acc += bins[i]
    if (acc >= target) {
      p90 = i / k
      break
    }
  }
  return Math.max(24, p90 * 0.35)
}

function angleDiff(a, b) {
  const d = Math.abs(a - b) % Math.PI
  return Math.min(d, Math.PI - d)
}

function linesClose(a, b, w, h, tol) {
  if (angleDiff(a.theta, b.theta) > 0.2) return false
  const ca = Math.cos(a.theta)
  const sa = Math.sin(a.theta)
  const cb = Math.cos(b.theta)
  const sb = Math.sin(b.theta)
  const vertical = Math.abs(ca) > Math.abs(sa)
  for (const t of [0, 0.5, 1]) {
    const x = vertical ? (a.rho - t * h * sa) / ca : t * w
    const y = vertical ? t * h : (a.rho - t * w * ca) / sa
    if (Math.abs(x * cb + y * sb - b.rho) > tol) return false
  }
  return true
}

function intersectLines(a, b) {
  const ca = Math.cos(a.theta)
  const sa = Math.sin(a.theta)
  const cb = Math.cos(b.theta)
  const sb = Math.sin(b.theta)
  const d = ca * sb - sa * cb
  if (Math.abs(d) < 1e-6) return null
  return { x: (a.rho * sb - b.rho * sa) / d, y: (ca * b.rho - cb * a.rho) / d }
}

// 梯度方向 Hough：每个边缘像素只在自己梯度法线附近投票
function houghLines(G, maxLines, floor) {
  const { w, h, gx, gy, mag } = G
  const T = 120
  const diag = Math.ceil(Math.hypot(w, h))
  const R = 2 * diag + 1
  const acc = new Float32Array(T * R)
  const cos = new Float32Array(T)
  const sin = new Float32Array(T)
  const theta0 = -Math.PI / 4
  for (let t = 0; t < T; t++) {
    const angle = theta0 + (t * Math.PI) / T
    cos[t] = Math.cos(angle)
    sin[t] = Math.sin(angle)
  }
  for (let y = 1; y < h - 1; y++) {
    for (let x = 1; x < w - 1; x++) {
      const i = y * w + x
      const m = mag[i]
      if (m < floor) continue
      const ux = gx[i] / m
      const uy = gy[i] / m
      const fx = Math.round(ux)
      const fy = Math.round(uy)
      if (m < mag[i + fy * w + fx] || m < mag[i - fy * w - fx]) continue
      let phi = Math.atan2(uy, ux)
      while (phi < theta0) phi += Math.PI
      while (phi >= theta0 + Math.PI) phi -= Math.PI
      const tc = Math.round(((phi - theta0) * T) / Math.PI) % T
      const wgt = Math.min(1, m / 50)
      for (let dt = -4; dt <= 4; dt++) {
        const t = (tc + dt + T) % T
        const rho = Math.round(x * cos[t] + y * sin[t]) + diag
        acc[t * R + rho] += wgt
        if (rho > 0) acc[t * R + rho - 1] += wgt * 0.5
        if (rho < R - 1) acc[t * R + rho + 1] += wgt * 0.5
      }
    }
  }
  const peaks = []
  for (let t = 0; t < T; t++) {
    for (let r = 1; r < R - 1; r++) {
      const v = acc[t * R + r]
      if (v < 8) continue
      let isMax = true
      for (let dt = -2; dt <= 2 && isMax; dt++) {
        const tt = t + dt
        if (tt < 0 || tt >= T) continue
        for (let dr = -2; dr <= 2; dr++) {
          const rr = r + dr
          if ((!dt && !dr) || rr < 0 || rr >= R) continue
          const u = acc[tt * R + rr]
          if (u > v || (u === v && (dt < 0 || (dt === 0 && dr < 0)))) {
            isMax = false
            break
          }
        }
      }
      if (isMax) peaks.push({ theta: theta0 + (t * Math.PI) / T, rho: r - diag, votes: v })
    }
  }
  peaks.sort((a, b) => b.votes - a.votes)
  const out = []
  for (const p of peaks) {
    const tol = Math.max(4, Math.max(w, h) * 0.015)
    if (out.some((q) => linesClose(p, q, w, h, tol))) continue
    out.push(p)
    if (out.length >= maxLines) break
  }
  return out
}

// 沿整条直线的前缀和，用于 O(1) 估算线段边缘支持
function profileLine(G, line, full = 40) {
  const { w, h, gx, gy, mag } = G
  const diag = Math.ceil(Math.hypot(w, h))
  const c = Math.cos(line.theta)
  const sn = Math.sin(line.theta)
  const n = diag + 1
  const pos = new Float32Array(n + 1)
  const neg = new Float32Array(n + 1)
  for (let k = 0; k < n; k++) {
    const sp = -diag + 2 * k
    const px = line.rho * c - sp * sn
    const py = line.rho * sn + sp * c
    let best = 0
    for (let o = -1.5; o <= 1.5; o += 0.75) {
      const x = Math.round(px + c * o)
      const y = Math.round(py + sn * o)
      if (x < 1 || y < 1 || x >= w - 1 || y >= h - 1) continue
      const i = y * w + x
      const v = gx[i] * c + gy[i] * sn
      if (Math.abs(v) >= 0.75 * mag[i] && Math.abs(v) > Math.abs(best)) best = v
    }
    const v = Math.min(1, Math.abs(best) / full)
    pos[k + 1] = pos[k] + (best > 0 ? v : 0)
    neg[k + 1] = neg[k] + (best < 0 ? v : 0)
  }
  return { line, pos, neg, diag }
}

function segmentSupport(P, a, b) {
  const c = Math.cos(P.line.theta)
  const sn = Math.sin(P.line.theta)
  let sa = -a.x * sn + a.y * c
  let sb = -b.x * sn + b.y * c
  if (sa > sb) {
    const tmp = sa
    sa = sb
    sb = tmp
  }
  const trim = (sb - sa) * 0.03
  const n = P.pos.length - 1
  const ka = Math.max(0, Math.min(n, Math.round((sa + trim + P.diag) / 2)))
  const kb = Math.max(0, Math.min(n, Math.round((sb - trim + P.diag) / 2)))
  if (kb <= ka) return 0
  return Math.max(P.pos[kb] - P.pos[ka], P.neg[kb] - P.neg[ka]) / (kb - ka)
}

function edgeQuads(G, floor, minAreaRatio, keep = 24) {
  const { w, h } = G
  const lines = houghLines(G, 24, floor)
  const hor = lines
    .filter((l) => Math.abs(l.theta - Math.PI / 2) < Math.PI / 4)
    .slice(0, 12)
    .map((l) => profileLine(G, l))
  const ver = lines
    .filter((l) => Math.abs(l.theta - Math.PI / 2) >= Math.PI / 4)
    .slice(0, 12)
    .map((l) => profileLine(G, l))
  const found = []
  const mx = w * 0.04
  const my = h * 0.04
  for (let i = 0; i < hor.length; i++) {
    for (let j = i + 1; j < hor.length; j++) {
      if (angleDiff(hor[i].line.theta, hor[j].line.theta) > 0.6) continue
      for (let k = 0; k < ver.length; k++) {
        for (let l = k + 1; l < ver.length; l++) {
          if (angleDiff(ver[k].line.theta, ver[l].line.theta) > 0.6) continue
          const pts = [
            intersectLines(hor[i].line, ver[k].line),
            intersectLines(hor[i].line, ver[l].line),
            intersectLines(hor[j].line, ver[l].line),
            intersectLines(hor[j].line, ver[k].line),
          ]
          if (pts.some((p) => !p || p.x < -mx || p.y < -my || p.x > w + mx || p.y > h + my)) continue
          const area = Math.abs(polygonArea(pts))
          if (area < minAreaRatio * w * h) continue
          const sides = [
            segmentSupport(hor[i], pts[0], pts[1]),
            segmentSupport(ver[l], pts[1], pts[2]),
            segmentSupport(hor[j], pts[2], pts[3]),
            segmentSupport(ver[k], pts[3], pts[0]),
          ]
          const mean = (sides[0] + sides[1] + sides[2] + sides[3]) / 4
          found.push({ q: pts, s: mean * mean * Math.min(...sides) * Math.sqrt(area) })
        }
      }
    }
  }
  found.sort((a, b) => b.s - a.s)
  const out = []
  for (const f of found) {
    const q = orderQuad(f.q)
    if (!isConvex(q) || quadAngles(q).some((a) => a < 40 || a > 140)) continue
    out.push(q)
    if (out.length >= keep) break
  }
  return out
}

function otsu(hist) {
  let total = 0
  let sum = 0
  for (let i = 0; i < 256; i++) {
    total += hist[i]
    sum += i * hist[i]
  }
  let wB = 0
  let sumB = 0
  let best = -1
  let t = 128
  for (let i = 0; i < 256; i++) {
    wB += hist[i]
    if (!wB) continue
    const wF = total - wB
    if (!wF) break
    sumB += i * hist[i]
    const mB = sumB / wB
    const mF = (sum - sumB) / wF
    const between = wB * wF * (mB - mF) * (mB - mF)
    if (between > best) {
      best = between
      t = i
    }
  }
  return t
}

function boxMorph(mask, w, h, r, erode) {
  const wp = w + 1
  const s = new Int32Array(wp * (h + 1))
  for (let y = 0; y < h; y++) {
    let row = 0
    for (let x = 0; x < w; x++) {
      row += mask[y * w + x]
      s[(y + 1) * wp + x + 1] = s[y * wp + x + 1] + row
    }
  }
  const out = new Uint8Array(w * h)
  for (let y = 0; y < h; y++) {
    const y0 = Math.max(0, y - r)
    const y1 = Math.min(h, y + r + 1)
    for (let x = 0; x < w; x++) {
      const x0 = Math.max(0, x - r)
      const x1 = Math.min(w, x + r + 1)
      const sum = s[y1 * wp + x1] - s[y0 * wp + x1] - s[y1 * wp + x0] + s[y0 * wp + x0]
      out[y * w + x] = erode ? (sum === (x1 - x0) * (y1 - y0) ? 1 : 0) : sum > 0 ? 1 : 0
    }
  }
  return out
}

function regionQuads(raw, w, h, minAreaRatio) {
  const long = Math.max(w, h)
  const rc = Math.max(2, Math.round(long * 0.015))
  const ro = Math.max(1, Math.round(long * 0.008))
  let mask = boxMorph(boxMorph(raw, w, h, rc, false), w, h, rc, true)
  mask = boxMorph(boxMorph(mask, w, h, ro, true), w, h, ro, false)
  const n = w * h
  const labels = new Int32Array(n)
  const areas = [0]
  const stack = new Int32Array(n)
  for (let start = 0; start < n; start++) {
    if (!mask[start] || labels[start]) continue
    const id = areas.length
    let sp = 0
    let area = 0
    stack[sp++] = start
    labels[start] = id
    while (sp) {
      const p = stack[--sp]
      area++
      const x = p % w
      if (x > 0 && mask[p - 1] && !labels[p - 1]) {
        labels[p - 1] = id
        stack[sp++] = p - 1
      }
      if (x < w - 1 && mask[p + 1] && !labels[p + 1]) {
        labels[p + 1] = id
        stack[sp++] = p + 1
      }
      if (p >= w && mask[p - w] && !labels[p - w]) {
        labels[p - w] = id
        stack[sp++] = p - w
      }
      if (p < n - w && mask[p + w] && !labels[p + w]) {
        labels[p + w] = id
        stack[sp++] = p + w
      }
    }
    areas.push(area)
  }
  const minPx = minAreaRatio * w * h
  const bigs = []
  for (let id = 1; id < areas.length; id++) if (areas[id] >= minPx) bigs.push(id)
  if (!bigs.length) return []
  const rowMin = new Map()
  const rowMax = new Map()
  for (const id of bigs) {
    rowMin.set(id, new Int32Array(h).fill(-1))
    rowMax.set(id, new Int32Array(h).fill(-1))
  }
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const id = labels[y * w + x]
      if (!id) continue
      const mn = rowMin.get(id)
      if (!mn) continue
      if (mn[y] < 0 || x < mn[y]) mn[y] = x
      const mx = rowMax.get(id)
      if (x > mx[y]) mx[y] = x
    }
  }
  const out = []
  for (const id of bigs) {
    const mn = rowMin.get(id)
    const mx = rowMax.get(id)
    const pts = []
    for (let y = 0; y < h; y++) {
      if (mn[y] >= 0) {
        pts.push({ x: mn[y], y }, { x: mx[y] + 1, y }, { x: mn[y], y: y + 1 }, { x: mx[y] + 1, y: y + 1 })
      }
    }
    const hull = convexHull(pts)
    const quad = enclosingQuad(hull)
    if (!quad || !isConvex(quad)) continue
    const ordered = orderQuad(quad)
    const quadArea = Math.abs(polygonArea(ordered))
    if (areas[id] / quadArea < 0.8) continue
    if (quadArea > w * h * 1.02) continue
    if (quadAngles(ordered).some((a) => a < 40 || a > 140)) continue
    const cx = (ordered[0].x + ordered[1].x + ordered[2].x + ordered[3].x) / 4
    const cy = (ordered[0].y + ordered[1].y + ordered[2].y + ordered[3].y) / 4
    out.push(
      ordered.map((p) => {
        const d = Math.hypot(p.x - cx, p.y - cy) || 1
        const k = Math.min(1, d * 0.1) / d
        return { x: p.x - (p.x - cx) * k, y: p.y - (p.y - cy) * k }
      }),
    )
  }
  return out
}

function colorQuads(image, minAreaRatio) {
  // 亮区候选只用于给评分提供初始轮廓，缩到 200px 处理后由边线重拟合补回精度
  const { image: small, scale } = scaledImage(image, 200)
  const { width: w, height: h, data } = small
  const n = w * h
  const val = new Uint8Array(n)
  const sat = new Uint8Array(n)
  const hist = new Uint32Array(256)
  for (let i = 0, j = 0; i < n; i++, j += 4) {
    const r = data[j]
    const g = data[j + 1]
    const b = data[j + 2]
    const max = r > g ? (r > b ? r : b) : g > b ? g : b
    const min = r < g ? (r < b ? r : b) : g < b ? g : b
    val[i] = max
    sat[i] = max ? ((max - min) * 255) / max : 0
    hist[max]++
  }
  const t = otsu(hist)
  const vMins = [Math.max(90, Math.min(200, t)), Math.min(230, Math.round((Math.max(t, 90) + 255) / 2))]
  const out = []
  for (const vMin of vMins) {
    for (const sMax of [45, 75]) {
      const mask = new Uint8Array(n)
      for (let i = 0; i < n; i++) mask[i] = val[i] >= vMin && sat[i] <= sMax ? 1 : 0
      for (const q of regionQuads(mask, w, h, minAreaRatio)) out.push(scaleQuad(q, 1 / scale))
    }
  }
  return out
}

// 每条边沿线的边缘强度（跨边法向投影）及两端/延长线的 L 型角证据
function sideSupport(G, q) {
  const { w, h, gx, gy, mag } = G
  const full = 40
  const sides = []
  const ends = []
  const beyond = []
  for (let i = 0; i < 4; i++) {
    const a = q[i]
    const b = q[(i + 1) % 4]
    const len = Math.hypot(b.x - a.x, b.y - a.y)
    const nx = -(b.y - a.y) / (len || 1)
    const ny = (b.x - a.x) / (len || 1)
    const sample = (t) => {
      const px = a.x + (b.x - a.x) * t
      const py = a.y + (b.y - a.y) * t
      const at = (o) => {
        const x = Math.round(px + nx * o)
        const y = Math.round(py + ny * o)
        if (x < 1 || y < 1 || x >= w - 1 || y >= h - 1) return { v: 0, ok: false }
        const k = y * w + x
        const v = gx[k] * nx + gy[k] * ny
        return { v, ok: Math.abs(v) >= 0.75 * mag[k] }
      }
      let best = 0
      let bestO = 0
      for (let o = -1.5; o <= 1.5; o += 0.75) {
        const { v, ok } = at(o)
        if (ok && Math.abs(v) > Math.abs(best)) {
          best = v
          bestO = o
        }
      }
      if (!best) return 0
      // 薄线（砖缝、印刷边框）两侧有反向边缘，打折
      let opposite = 0
      for (let o = bestO - 5; o <= bestO + 5; o += 1) {
        if (Math.abs(o - bestO) < 1.5) continue
        const v = -Math.sign(best) * at(o).v
        if (v > opposite) opposite = v
      }
      const ratio = opposite / Math.abs(best)
      const step = ratio < 0.5 ? 1 : Math.max(0, 1 - (ratio - 0.5) / 0.4)
      return Math.sign(best) * Math.min(1, Math.abs(best) / full) * step
    }
    const mean = (values) => values.reduce((s, v) => s + v, 0) / (values.length || 1)
    const steps = Math.max(10, Math.round(len / 2))
    const raw = []
    for (let s = 0; s <= steps; s++) raw.push(sample(0.03 + (0.94 * s) / steps))
    const pos = raw.map((v) => Math.max(0, v))
    const neg = raw.map((v) => Math.max(0, -v))
    const sign = mean(pos) >= mean(neg) ? 1 : -1
    const vals = sign > 0 ? pos : neg
    const end = Math.max(2, Math.round(vals.length * 0.12))
    sides.push(mean(vals))
    ends.push(mean(vals.slice(0, end)), mean(vals.slice(-end)))
    const ext = Math.max(4, Math.round(steps * 0.12))
    const before = []
    const after = []
    for (let s = 0; s < ext; s++) {
      const d = 0.04 + (0.12 * s) / ext
      before.push(Math.max(0, sign * sample(-d)))
      after.push(Math.max(0, sign * sample(1 + d)))
    }
    beyond.push(mean(before), mean(after))
  }
  return { sides, ends, beyond }
}

function fitLine(pts) {
  if (pts.length < 6) return null
  let mx = 0
  let my = 0
  for (const p of pts) {
    mx += p.x
    my += p.y
  }
  mx /= pts.length
  my /= pts.length
  let sxx = 0
  let sxy = 0
  let syy = 0
  for (const p of pts) {
    sxx += (p.x - mx) ** 2
    sxy += (p.x - mx) * (p.y - my)
    syy += (p.y - my) ** 2
  }
  const angle = 0.5 * Math.atan2(2 * sxy, sxx - syy)
  return { p: { x: mx, y: my }, d: { x: Math.cos(angle), y: Math.sin(angle) } }
}

function lineIntersectionFit(a, b) {
  const den = a.d.x * b.d.y - a.d.y * b.d.x
  if (Math.abs(den) < 1e-9) return null
  const t = ((b.p.x - a.p.x) * b.d.y - (b.p.y - a.p.y) * b.d.x) / den
  return { x: a.p.x + a.d.x * t, y: a.p.y + a.d.y * t }
}

function refineQuad(G, q, radius) {
  const { w, h, gx, gy } = G
  const lines = q.map((a, i) => {
    const b = q[(i + 1) % 4]
    const len = Math.hypot(b.x - a.x, b.y - a.y) || 1
    const nx = -(b.y - a.y) / len
    const ny = (b.x - a.x) / len
    const signed = (x, y) => {
      const xi = Math.round(x)
      const yi = Math.round(y)
      if (xi < 1 || yi < 1 || xi >= w - 1 || yi >= h - 1) return 0
      const k = yi * w + xi
      return gx[k] * nx + gy[k] * ny
    }
    const samples = 48
    const found = []
    for (let s = 0; s < samples; s++) {
      const t = 0.08 + (0.84 * s) / (samples - 1)
      const px = a.x + (b.x - a.x) * t
      const py = a.y + (b.y - a.y) * t
      let best = 0
      let bestO = 0
      for (let o = -radius; o <= radius; o += 0.5) {
        const v = signed(px + nx * o, py + ny * o)
        if (Math.abs(v) > Math.abs(best)) {
          best = v
          bestO = o
        }
      }
      if (Math.abs(best) > 24) found.push({ p: { x: px + nx * bestO, y: py + ny * bestO }, v: best })
    }
    const sign = found.reduce((s, f) => s + f.v, 0) >= 0 ? 1 : -1
    let pts = found.filter((f) => Math.sign(f.v) === sign).map((f) => f.p)
    if (pts.length < samples * 0.3) return null
    let line = fitLine(pts)
    for (let pass = 0; pass < 2 && line; pass++) {
      const l = line
      const dist = (p) => Math.abs((p.x - l.p.x) * l.d.y - (p.y - l.p.y) * l.d.x)
      const sorted = pts.map(dist).sort((x, y) => x - y)
      const cut = Math.max(1, sorted[Math.floor(sorted.length * 0.7)] * 1.5)
      pts = pts.filter((p) => dist(p) <= cut)
      line = fitLine(pts)
    }
    return line
  })
  return q.map((p, i) => {
    const before = lines[(i + 3) % 4]
    const after = lines[i]
    if (!before || !after) return p
    const x = lineIntersectionFit(before, after)
    return x && Math.hypot(x.x - p.x, x.y - p.y) <= radius * 2 ? x : p
  })
}

function candidateOk(q, w, h, minAreaRatio) {
  if (!Array.isArray(q) || q.length !== 4) return false
  if (q.some((p) => !p || !Number.isFinite(p.x) || !Number.isFinite(p.y))) return false
  if (!isConvex(q)) return false
  if (quadAngles(q).some((a) => a < ANGLE_MIN || a > ANGLE_MAX)) return false
  const ratio = Math.abs(polygonArea(q)) / (w * h)
  if (ratio < minAreaRatio || ratio > 1.02) return false
  const margin = Math.max(w, h) * EDGE_TOLERANCE
  if (q.some((p) => p.x < -margin || p.y < -margin || p.x > w + margin || p.y > h + margin)) return false
  return true
}

/**
 * 在 360–480px 的 ImageData 中找文档四角。
 * 返回 [{x,y} × 4]（顺时针 TL,TR,BR,BL，坐标为 imageData 像素）；找不到则返回 null。
 */
export function detectDocumentQuad(imageData) {
  if (!imageData || !(imageData.width > 0) || !(imageData.height > 0)) return null
  if (!imageData.data || imageData.data.length < imageData.width * imageData.height * 4) return null
  const original = { data: imageData.data, width: imageData.width, height: imageData.height }
  const { image, scale } = scaledImage(original, MAX_WORK)
  const { width: w, height: h } = image
  if (w < 32 || h < 32) return null
  const gray = grayscale(image)
  if (luminanceContrast(gray) < 16) return null
  const G = gradients(gray, w, h)
  const floor = gradientFloor(G.mag)
  if (!floor) return null

  const candidates = [...colorQuads(image, MIN_DETECT_AREA), ...edgeQuads(G, floor, MIN_DETECT_AREA)]
  if (!candidates.length) return null

  const edgeMargin = Math.max(w, h) * 0.01
  let best = null
  for (const quad of candidates) {
    if (!candidateOk(quad, w, h, MIN_DETECT_AREA)) continue
    const { sides, ends, beyond } = sideSupport(G, quad)
    const mean = (sides[0] + sides[1] + sides[2] + sides[3]) / 4
    const min = Math.min(...sides)
    const corners = [0, 1, 2, 3].map((i) => {
      const into = (ends[i * 2] + ends[(i * 2 + 7) % 8]) / 2
      const past = (beyond[i * 2] + beyond[(i * 2 + 7) % 8]) / 2
      return into * (1 - 0.7 * past)
    })
    const corner = Math.min(...corners)
    if (mean < 0.4 || min < 0.15 || corner < 0.2) continue
    const ratio = Math.abs(polygonArea(quad)) / (w * h)
    const touching = quad.some(
      (p) => p.x <= edgeMargin || p.y <= edgeMargin || p.x >= w - edgeMargin || p.y >= h - edgeMargin,
    )
    const score = mean * mean * min * corner * Math.sqrt(ratio) * (touching ? 0.6 : 1)
    if (!best || score > best.score) best = { quad, score }
  }
  if (!best) return null

  const radius = Math.max(3, Math.round(Math.max(w, h) * 0.008))
  let refined = refineQuad(G, best.quad, radius)
  if (!candidateOk(refined, w, h, MIN_DETECT_AREA)) refined = best.quad
  const result = orderQuad(scaleQuad(refined, 1 / scale))
  if (!isQuadValid(result, original.width, original.height)) return null
  return result
}
