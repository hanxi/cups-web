// 纯前端多页 PDF：每页嵌入一张 JPEG，按 ISO 32000-1 §7.4.8 用 /DCTDecode 直接引用原始字节（不重编码）。

const PAPER_SIZES = {
  A4: [595.28, 841.89],
  A5: [419.53, 595.28],
}

// 扫描 JPEG 段，找到 SOF 段读取宽高与分量数
function parseJpegInfo(bytes) {
  if (!(bytes.length > 4) || bytes[0] !== 0xff || bytes[1] !== 0xd8) throw new Error('不是 JPEG 数据（缺少 SOI）')
  let i = 2
  while (i < bytes.length) {
    if (bytes[i] !== 0xff) {
      i++
      continue
    }
    while (i < bytes.length && bytes[i] === 0xff) i++
    if (i >= bytes.length) break
    const marker = bytes[i++]
    // 无长度字段的标记
    if (marker === 0xd8 || marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) continue
    if (marker === 0xd9) break
    if (i + 1 >= bytes.length) break
    const length = (bytes[i] << 8) | bytes[i + 1]
    if (length < 2) throw new Error('JPEG 段长度非法')
    const isSOF = marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc
    if (isSOF) {
      if (i + 7 >= bytes.length) throw new Error('JPEG SOF 段不完整')
      const height = (bytes[i + 3] << 8) | bytes[i + 4]
      const width = (bytes[i + 5] << 8) | bytes[i + 6]
      const components = bytes[i + 7]
      if (!(width > 0) || !(height > 0)) throw new Error('JPEG 宽高非法')
      return { width, height, components }
    }
    i += length
  }
  throw new Error('JPEG 中未找到 SOF 段')
}

function colorSpaceFor(components) {
  if (components === 1) return '/DeviceGray'
  if (components === 4) return '/DeviceCMYK'
  return '/DeviceRGB'
}

/**
 * 把一组 JPEG Blob 按纸型封装成多页 PDF。
 * options: { paper: 'A4'|'A5', orientation: 'auto'|'portrait'|'landscape' }
 * 返回 Promise<Blob>（application/pdf），每页按图像比例缩放居中。
 */
export async function pagesToPdf(jpegBlobs, options = {}) {
  const blobs = Array.from(jpegBlobs || [])
  const paper = String(options.paper || 'A4').toUpperCase()
  const base = PAPER_SIZES[paper] || PAPER_SIZES.A4
  const orientation = options.orientation || 'auto'
  if (!['auto', 'portrait', 'landscape'].includes(orientation)) throw new Error('不支持的纸张方向')

  const pages = []
  for (const blob of blobs) {
    if (!blob || typeof blob.arrayBuffer !== 'function') throw new TypeError('需要 Blob[] 作为输入')
    const bytes = new Uint8Array(await blob.arrayBuffer())
    pages.push({ bytes, ...parseJpegInfo(bytes) })
  }

  const encoder = new TextEncoder()
  const chunks = []
  let length = 0
  const offsets = []
  const push = (part) => {
    const bytes = typeof part === 'string' ? encoder.encode(part) : part
    chunks.push(bytes)
    length += bytes.length
  }
  const object = (id, dict, stream) => {
    offsets[id] = length
    push(`${id} 0 obj\n${dict}\n`)
    if (stream) {
      push('stream\n')
      push(stream)
      push('\nendstream\n')
    }
    push('endobj\n')
  }
  const fmt = (value) => value.toFixed(2)

  push('%PDF-1.4\n')
  push(new Uint8Array([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a])) // 二进制注释行

  const count = 3 + pages.length * 3 // 1 Catalog, 2 Pages, 每页 page/image/content
  object(1, '<< /Type /Catalog /Pages 2 0 R >>')
  const kids = pages.map((_, i) => `${3 + i * 3} 0 R`).join(' ')
  object(2, `<< /Type /Pages /Kids [${kids}] /Count ${pages.length} >>`)

  pages.forEach((page, i) => {
    const pageId = 3 + i * 3
    const imageId = pageId + 1
    const contentId = pageId + 2
    const landscape = orientation === 'auto' ? page.width > page.height : orientation === 'landscape'
    const pageWidth = landscape ? base[1] : base[0]
    const pageHeight = landscape ? base[0] : base[1]
    const scale = Math.min(pageWidth / page.width, pageHeight / page.height)
    const drawWidth = page.width * scale
    const drawHeight = page.height * scale
    const drawX = (pageWidth - drawWidth) / 2
    const drawY = (pageHeight - drawHeight) / 2
    const content = encoder.encode(
      `q ${fmt(drawWidth)} 0 0 ${fmt(drawHeight)} ${fmt(drawX)} ${fmt(drawY)} cm /Im0 Do Q`,
    )
    const colorSpace = colorSpaceFor(page.components)
    const decode = page.components === 4 ? ' /Decode [1 0 1 0 1 0 1 0]' : ''
    object(
      pageId,
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${fmt(pageWidth)} ${fmt(pageHeight)}] ` +
        `/Resources << /XObject << /Im0 ${imageId} 0 R >> >> /Contents ${contentId} 0 R >>`,
    )
    object(
      imageId,
      `<< /Type /XObject /Subtype /Image /Width ${page.width} /Height ${page.height} ` +
        `/ColorSpace ${colorSpace} /BitsPerComponent 8 /Filter /DCTDecode${decode} /Length ${page.bytes.length} >>`,
      page.bytes,
    )
    object(contentId, `<< /Length ${content.length} >>`, content)
  })

  const xrefOffset = length
  let table = `xref\n0 ${count}\n0000000000 65535 f \n`
  for (let id = 1; id < count; id++) table += `${String(offsets[id]).padStart(10, '0')} 00000 n \n`
  push(table)
  push(`trailer\n<< /Size ${count} /Root 1 0 R >>\nstartxref\n${xrefOffset}\n%%EOF\n`)

  return new Blob(chunks, { type: 'application/pdf' })
}
