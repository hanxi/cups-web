import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pagesToPdf } from './pdf.js'

function makeJpegBytes(width, height, components = 3, tag = 0) {
  const sofLen = 8 + 3 * components
  const bytes = [
    0xff,
    0xd8, // SOI
    0xff,
    0xe0,
    0x00,
    0x10, // APP0
    0x4a,
    0x46,
    0x49,
    0x46,
    0x00,
    0x01,
    0x01,
    0x00,
    0x00,
    0x01,
    0x00,
    0x01,
    0x00,
    0x00,
    0xff,
    0xc0,
    (sofLen >> 8) & 255,
    sofLen & 255,
    8,
    (height >> 8) & 255,
    height & 255,
    (width >> 8) & 255,
    width & 255,
    components,
  ]
  for (let c = 0; c < components; c++) bytes.push(c + 1, 0x11, c === 0 ? 0 : 1)
  // 假熵数据 + EOI（测试只需解析 SOF 和按字节嵌入）
  bytes.push(0xff, 0xda, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3f, 0x00, tag, 0xaa, 0xbb, 0xff, 0xd9)
  return Uint8Array.from(bytes)
}

function jpegBlob(width, height, tag = 0, components = 3) {
  return new Blob([makeJpegBytes(width, height, components, tag)], { type: 'image/jpeg' })
}

function findBytes(haystack, needle) {
  outer: for (let i = 0; i <= haystack.length - needle.length; i++) {
    for (let j = 0; j < needle.length; j++) {
      if (haystack[i + j] !== needle[j]) continue outer
    }
    return i
  }
  return -1
}

function latin1(bytes) {
  return Buffer.from(bytes).toString('latin1')
}

test('pagesToPdf writes a valid PDF header, page count, and one DCTDecode image per page', async () => {
  const jpegs = [makeJpegBytes(400, 300, 3, 1), makeJpegBytes(300, 500, 3, 2), makeJpegBytes(200, 200, 1, 3)]
  const blobs = jpegs.map((bytes) => new Blob([bytes], { type: 'image/jpeg' }))
  const blob = await pagesToPdf(blobs, { paper: 'A4' })
  assert.equal(blob.type, 'application/pdf')
  const bytes = new Uint8Array(await blob.arrayBuffer())
  const text = latin1(bytes)
  assert.ok(text.startsWith('%PDF-1.4'))
  assert.equal((text.match(/\/Type\s+\/Page\b/g) || []).length, 3)
  assert.equal((text.match(/\/Filter\s+\/DCTDecode/g) || []).length, 3)
  assert.equal((text.match(/\/Subtype\s+\/Image/g) || []).length, 3)
  assert.ok(text.includes('/Count 3'))
  assert.ok(text.includes('/Root 1 0 R'))
  assert.equal(text.match(/\/ColorSpace \/DeviceGray/g)?.length || 0, 1)
  assert.equal(text.match(/\/ColorSpace \/DeviceRGB/g)?.length || 0, 2)
  // JPEG 原始字节原样嵌入，不重编码
  for (const jpeg of jpegs) assert.ok(findBytes(bytes, jpeg) >= 0, '应原样包含 JPEG 字节')
  assert.ok(text.trimEnd().endsWith('%%EOF'))
})

test('xref table offsets point at each object header and startxref points at xref', async () => {
  const pages = 2
  const blob = await pagesToPdf([jpegBlob(400, 300, 1), jpegBlob(300, 400, 2)], { paper: 'A4' })
  const bytes = new Uint8Array(await blob.arrayBuffer())
  const text = latin1(bytes)

  const startxref = /startxref\n(\d+)\n%%EOF/.exec(text)
  assert.ok(startxref, '应包含 startxref 与 %%EOF')
  const xrefOffset = Number(startxref[1])
  assert.equal(text.slice(xrefOffset, xrefOffset + 4), 'xref')

  const head = /^xref\n0 (\d+)\n/.exec(text.slice(xrefOffset))
  assert.ok(head, 'xref 头格式应正确')
  const size = Number(head[1])
  // /Size = 对象数 + 1 条自由项；对象 id 从 1 开始
  assert.equal(size, 3 + pages * 3)

  const lines = text.slice(xrefOffset + head[0].length).split('\n')
  assert.equal(lines[0], '0000000000 65535 f ')
  for (let id = 1; id < size; id++) {
    const line = lines[id]
    assert.match(line, /^\d{10} 00000 n $/)
    const offset = Number(line.slice(0, 10))
    assert.equal(text.slice(offset, offset + `${id} 0 obj`.length), `${id} 0 obj`, `对象 ${id} 的偏移`)
  }
  // /Size 与对象数一致
  assert.match(text, new RegExp(`/Size ${size}\\b`))
})

test('A4/A5 MediaBox and proportional centered placement use the JPEG SOF size', async () => {
  // 400×300 横图，A4 自动 → 横向页
  const landscape = latin1(
    new Uint8Array(await (await pagesToPdf([jpegBlob(400, 300)], { paper: 'A4', orientation: 'auto' })).arrayBuffer()),
  )
  assert.ok(landscape.includes('/MediaBox [0 0 841.89 595.28]'))
  assert.ok(landscape.includes('/Width 400 /Height 300'))
  {
    const k = Math.min(841.89 / 400, 595.28 / 300)
    const content = `q ${(400 * k).toFixed(2)} 0 0 ${(300 * k).toFixed(2)} ${((841.89 - 400 * k) / 2).toFixed(2)} ${((595.28 - 300 * k) / 2).toFixed(2)} cm /Im0 Do Q`
    assert.ok(landscape.includes(content), content)
  }

  // 强制纵向
  const portrait = latin1(
    new Uint8Array(await (await pagesToPdf([jpegBlob(400, 300)], { orientation: 'portrait' })).arrayBuffer()),
  )
  assert.ok(portrait.includes('/MediaBox [0 0 595.28 841.89]'))
  {
    const k = Math.min(595.28 / 400, 841.89 / 300)
    const content = `q ${(400 * k).toFixed(2)} 0 0 ${(300 * k).toFixed(2)} ${((595.28 - 400 * k) / 2).toFixed(2)} ${((841.89 - 300 * k) / 2).toFixed(2)} cm /Im0 Do Q`
    assert.ok(portrait.includes(content), content)
  }

  // A5 自动；200×400 竖图 → 纵向页
  const a5 = latin1(
    new Uint8Array(await (await pagesToPdf([jpegBlob(200, 400)], { paper: 'A5' })).arrayBuffer()),
  )
  assert.ok(a5.includes('/MediaBox [0 0 419.53 595.28]'))
  assert.ok(a5.includes('/Width 200 /Height 400'))
})

test('pagesToPdf rejects non-JPEG input and invalid orientation', async () => {
  await assert.rejects(pagesToPdf([new Blob([Uint8Array.from([1, 2, 3, 4, 5])])]), /JPEG/)
  await assert.rejects(pagesToPdf([jpegBlob(10, 10)], { orientation: 'sideways' }), /方向/)
})
