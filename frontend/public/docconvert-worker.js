// Font mounting adapted from hanxi/pdf-workbench (MIT). See docconvert/LICENSE-PDF-Workbench.
// docx2pdf-go takes a font path. Expose the packaged font within this Worker.
let nextFontDescriptor = 3;
const revision = self.location.search

function documentAsset(name) {
  if (name === 'docconvert.wasm') {
    const digest = new URLSearchParams(revision).get('wasm')
    if (digest) return './docconvert/docconvert.wasm?sha256=' + digest
  }
  return './docconvert/' + name + revision
}

function mountFont(bytes, name) {
  const fs = self.fs;
  const descriptors = new Map();
  const stat = {
    isDirectory: () => false,
    dev: 0, ino: 1, mode: 0o100444, nlink: 1, uid: 0, gid: 0, rdev: 0, size: bytes.length,
    blksize: 4096, blocks: Math.ceil(bytes.length / 512), atimeMs: 0, mtimeMs: 0, ctimeMs: 0,
  };
  function replace(method, resolves, run) {
    const original = fs[method].bind(fs);
    fs[method] = (first, ...args) => {
      if (resolves(first)) run(first, ...args);
      else original(first, ...args);
    };
  }
  replace("stat", (path) => path === name, (_, callback) => callback(null, stat));
  replace("open", (path) => path === name, (_, flags, _mode, callback) => {
    if (flags !== 0) {
      callback(Object.assign(new Error("Read-only font"), { code: "EROFS" }));
      return;
    }
    const fd = nextFontDescriptor++;
    descriptors.set(fd, 0);
    callback(null, fd);
  });
  const fontDescriptor = (fd) => descriptors.has(fd);
  replace("fstat", fontDescriptor, (_, callback) => callback(null, stat));
  replace("read", fontDescriptor, (fd, target, offset, length, position, callback) => {
    const start = position ?? descriptors.get(fd);
    const chunk = bytes.subarray(start, start + length);
    target.set(chunk, offset);
    if (position === null) descriptors.set(fd, start + chunk.length);
    callback(null, chunk.length);
  });
  replace("close", fontDescriptor, (fd, callback) => {
    descriptors.delete(fd);
    callback(null);
  });
}


async function loadOfficeFont() {
  const response = await fetch(documentAsset('NotoSansSC.ttf'))
  if (!response.ok) throw new Error('Office conversion font is unavailable')
  return new Uint8Array(await response.arrayBuffer())
}

// Only the renderer knows whether a bold run actually needs a CJK fallback.
// WASM requests this once per job, including across mixed documents.
self.cupsWebLoadCJKBold = async function (done) {
  if (self.cupsWebMinimalFonts) return done(null)
  let bytes = null
  try {
    const response = await fetch(documentAsset('docx-fonts/NotoSansSC/Bold.ttf.gz'))
    if (response.ok) bytes = new Uint8Array(await response.arrayBuffer())
  } catch {
    // The regular face remains available when this optional asset is offline.
  }
  done(bytes)
}

async function mountDOCXFonts(regular) {
  mountFont(regular, "/cups-web-office.ttf")
  if (self.cupsWebMinimalFonts) return
  const response = await fetch(documentAsset('DejaVuSans.ttf'))
  if (!response.ok) throw new Error('Office fallback font is unavailable')
  const fallback = new Uint8Array(await response.arrayBuffer())
  if (fallback.length < 4 || new DataView(fallback.buffer).getUint32(0) !== 0x00010000) {
    throw new Error('Office fallback font is invalid')
  }
  // 不同构建版本可能不提供可选样式字体接口，不能让它阻断转换。
  const { bold, italic } = typeof self.cupsWebDOCXStyleFonts === 'function'
    ? self.cupsWebDOCXStyleFonts() : {}
  mountFont(fallback, "/cups-web-fallback.ttf")
  if (bold?.length) mountFont(bold, "/cups-web-bold.ttf")
  if (italic?.length) mountFont(italic, "/cups-web-italic.ttf")
}

const isOfficeDocument = format => /^(od[tsp]|docx?|xlsx?|pptx?)$/.test(format)

async function loadDocumentFonts(regular, files, localFiles = []) {
  const documents = files.filter(({ format }) => isOfficeDocument(format))
  if (!documents.length) return
  const usesCatalog = format => ['docx', 'odt', 'ods', 'odp'].includes(format)
  const hasDOCX = documents.some(({ format }) => format === 'docx')
  if (hasDOCX) await mountDOCXFonts(regular)
  const families = new Set()
  const substitutes = new Set()
  for (const { format, bytes, password } of documents) {
    const input = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes)
    const plan = self.cupsWebOfficeFontPlan(input, format, ...(password ? [password] : []))
    if (plan.error) throw Object.assign(new Error(plan.error), { code: plan.code })
    if (usesCatalog(format)) plan.families.forEach(name => families.add(name))
    plan.substitutes.forEach(name => {
      if (!self.cupsWebMinimalFonts) substitutes.add(name)
      if (usesCatalog(format)) families.add(name.toLowerCase())
    })
  }

  const fonts = (documents.some(({ format }) => usesCatalog(format)) ? localFiles : []).map(bytes => new Uint8Array(bytes))
  const bundled = []
  let available = (hasDOCX ? 48 : 24) * 1024 * 1024 - fonts.reduce((total, font) => total + font.byteLength, 0)
  async function appendFont(target, url, expectedSize = available) {
    if (expectedSize > available || available <= 0) return
    const response = await fetch(url)
    if (!response.ok) return
    const data = new Uint8Array(await response.arrayBuffer())
    if (data.length > available || data.length < 4 || new DataView(data.buffer).getUint32(0) !== 0x00010000) return
    target.push(data)
    available -= data.length
  }

  async function sharedCatalog() {
    try {
      const response = await fetch('./api/document-fonts', { credentials: 'same-origin' })
      if (response.ok) {
        const entries = await response.json()
        if (Array.isArray(entries)) return entries
      }
    } catch {
      // Local and bundled fonts also work when sharing is unavailable.
    }
    return []
  }
  const catalog = families.size ? await sharedCatalog() : null
  // Reserve space for the same bundled faces as the native converter.
  // Catalog faces are scoped to DOCX and OpenDocument.
  for (const family of substitutes) {
    for (const style of ['Regular', 'Bold', 'Italic', 'BoldItalic']) {
      await appendFont(bundled, documentAsset('docx-fonts/' + family + '/' + style + '.ttf'))
    }
  }
  const loaded = new Set()
  async function loadFace(entry) {
    const suffix = /\.ttc$/i.test(entry.name) ? '?face=' + (entry.face || 0) : ''
    const url = './api/document-fonts/' + encodeURIComponent(entry.name) + suffix
    if (loaded.has(url)) return
    loaded.add(url)
    await appendFont(fonts, url, entry.size)
  }
  for (const entry of catalog || []) {
    if (Array.isArray(entry.families) && entry.families.some(name => families.has(name))) {
      await loadFace(entry)
    }
  }
  function register() {
    const result = self.cupsWebRegisterOfficeFonts(fonts, bundled)
    if (result?.error) throw new Error(result.error)
  }
  register()
  // Only a missing glyph warrants loading unrelated shared faces. Keep
  // document text local and retry at most once per conversion.
  if (hasDOCX) return async () => {
    const previous = fonts.length
    for (const entry of catalog || await sharedCatalog()) {
      if (available <= 0) break
      try { await loadFace(entry) } catch { /* optional shared font */ }
    }
    if (fonts.length === previous) return false
    register()
    return true
  }
}

self.onmessage = async ({ data }) => {
  try {
    importScripts(documentAsset('wasm_exec.js'))
    const runtime = new Go()
    const response = await fetch(documentAsset('docconvert.wasm'))
    if (!response.ok) throw new Error('Document WASM is unavailable')
    const mime = response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase()
    const { instance } = mime === 'application/wasm' && WebAssembly.instantiateStreaming
      ? await WebAssembly.instantiateStreaming(response, runtime.importObject)
      : await WebAssembly.instantiate(await response.arrayBuffer(), runtime.importObject)
    runtime.run(instance).catch((error) => self.postMessage({ error: error.message, code: error.code }))
    const input = new Uint8Array(data.bytes)
    let result
    if (data.task === 'compose') {
      const needsFont = data.files.some(({ format }) => format === 'ofd' || isOfficeDocument(format))
      const font = needsFont ? await loadOfficeFont() : new Uint8Array()
      await loadDocumentFonts(font, data.files, data.docxFonts)
      const files = data.files.map(({ format, bytes, filename }) => ({ format, bytes: new Uint8Array(bytes), filename }))
      result = await self.cupsWebComposeDocuments(files, data.mode, data.paper, font)
    } else if (data.task === 'office') {
      const font = await loadOfficeFont()
      const supplement = await loadDocumentFonts(font, [{ format: data.format, bytes: input, password: data.password }], data.docxFonts)
      const convert = () => self.cupsWebConvertOffice(input, data.format, font, data.filename || '', ...(data.password ? [data.password] : []))
      result = await convert()
      if (result.code === 'MISSING_GLYPHS' && supplement && await supplement()) {
        result = await convert()
      }
    } else if (data.task === 'preparePDF') {
      result = data.mode === 'repair-fonts'
        ? self.cupsWebPreparePDF(input, data.mode, await loadOfficeFont())
        : self.cupsWebPreparePDF(input, data.mode)
    } else if (data.task === 'scalePDF') {
      result = self.cupsWebScalePDF(input, data.percent)
    } else if (data.task === 'photos') {
      const font = data.options.photoDate ? await loadOfficeFont() : new Uint8Array()
      const files = data.files.map(({ bytes, rotation }) => ({ bytes: new Uint8Array(bytes), rotation }))
      result = self.cupsWebConvertPhotos(files, data.options, font)
    } else if (data.task === 'text') {
      result = self.cupsWebConvertText(input, await loadOfficeFont(), data.width, data.height)
    } else if (data.task === 'renderPDF') {
      result = self.cupsWebRenderPDFPage(input, data.page)
    } else if (data.task === 'reverseEven') {
      result = self.cupsWebReverseEvenPDF(input, data.width, data.height)
    } else if (data.task === 'watermark') {
      result = self.cupsWebWatermarkPDF(input, data.text, await loadOfficeFont())
    } else {
      result = self.cupsWebConvertOFD(input, await loadOfficeFont())
    }
    if (result.error) self.postMessage(result)
    else self.postMessage(result, [result.data.buffer])
  } catch (error) {
    self.postMessage({ error: error.message, code: error.code })
  }
}
