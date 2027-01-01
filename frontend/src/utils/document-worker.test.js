import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

const script = readFileSync(new URL('../../public/docconvert-worker.js', import.meta.url), 'utf8')
const bytes = new Uint8Array([0, 1, 0, 0, 1])

function createWorker(methods, catalog = [], asset = () => new Response(bytes)) {
  const requests = []
  const registered = []
  const self = {
    location: { search: '?v=test' },
    fs: { stat() {}, open() {}, fstat() {}, read() {}, close() {} },
    cupsWebDOCXStyleFonts: () => ({ bold: bytes, italic: bytes }),
    cupsWebRegisterOfficeFonts: (...args) => { registered.push(...args) },
    ...methods,
  }
  async function fetch(url) {
    requests.push(url)
    if (url === './api/document-fonts') return Response.json(catalog)
    return asset(url)
  }
  const context = { self, fetch, Uint8Array }
  runInNewContext(script, context)
  return { requests, registered, load: context.loadDocumentFonts, loadBold: self.cupsWebLoadCJKBold }
}

test('CJK bold loads on demand and resumes conversion when the optional asset is unavailable', async () => {
  const { requests, loadBold } = createWorker({})
  assert.deepEqual(requests, [])
  assert.deepEqual(await new Promise(loadBold), bytes)
  assert.deepEqual(requests, ['./docconvert/docx-fonts/NotoSansSC/Bold.ttf.gz?v=test'])
  for (const asset of [() => new Response(null, { status: 404 }), () => { throw new Error('offline') }]) {
    const worker = createWorker({}, [], asset)
    assert.equal(await new Promise(worker.loadBold), null)
  }
})

test('Legacy Office, PPTX and XLSX share packaged fonts without reading the DOCX catalog or local files', async () => {
  const seen = []
  function plan(input) {
    seen.push(input[0])
    return { families: ['calibri'], substitutes: ['Carlito'] }
  }
  const { load, registered, requests } = createWorker({
    cupsWebOfficeFontPlan: plan,
  })
  const files = ['doc', 'xls', 'ppt', 'pptx', 'xlsx', 'pdf'].map((format, i) => ({ format, bytes: new Uint8Array([i]).buffer }))
  await load(bytes, files, [bytes])
  assert.deepEqual(seen, [0, 1, 2, 3, 4])
  assert.deepEqual(requests, ['Regular', 'Bold', 'Italic', 'BoldItalic'].map(style =>
    './docconvert/docx-fonts/Carlito/' + style + '.ttf?v=test'))
  assert.deepEqual(registered.map(fonts => fonts.length), [0, 4])
})

test('mixed printing keeps local and catalog fonts separate from bundled substitutes', async () => {
  const { load, registered, requests } = createWorker({
    cupsWebOfficeFontPlan: (_, format) => format === 'docx'
      ? { families: ['cambria'], substitutes: ['Caladea'] }
      : { families: ['calibri'], substitutes: ['Carlito'] },
  }, [
    { families: ['calibri'], name: 'slides.ttf', size: 5 },
    { families: ['cambria'], name: 'body font.ttf', size: 5 },
    { families: ['cambria'], name: 'oversize.ttf', size: 48 * 1024 * 1024 },
  ])
  await load(bytes, [{ format: 'docx', bytes }, { format: 'pptx', bytes }], [bytes])
  assert.deepEqual(requests.filter(url => url.startsWith('./api/')), [
    './api/document-fonts', './api/document-fonts/body%20font.ttf',
  ])
  assert.deepEqual(registered.map(fonts => fonts.length), [2, 8])
})

test('password errors reach the caller before any catalog requests or font registration', async () => {
  const { load, registered, requests } = createWorker({
    cupsWebOfficeFontPlan: (_, format, password) => {
      assert.equal(format, 'ods')
      assert.equal(password, 'retry')
      return { error: 'password required or incorrect', code: 'ODF_PASSWORD' }
    },
  })
  await assert.rejects(load(bytes, [{ format: 'ods', bytes, password: 'retry' }]), { code: 'ODF_PASSWORD' })
  assert.deepEqual(requests, [])
  assert.deepEqual(registered, [])
})

test('a failed font plan stops the batch before registering partial font data', async () => {
  const { load, registered } = createWorker({ cupsWebOfficeFontPlan: () => ({ error: 'invalid document' }) })
  await assert.rejects(load(bytes, [{ format: 'doc', bytes }]), /invalid document/)
  assert.equal(registered.length, 0)
})

test('缺少可选样式字体接口时仍能转换 DOCX', async () => {
  const { load, registered, requests } = createWorker({
    cupsWebDOCXStyleFonts: undefined,
    cupsWebOfficeFontPlan: () => ({ families: [], substitutes: [] }),
  })
  await load(bytes, [{ format: 'docx', bytes }])
  assert.deepEqual(requests, ['./docconvert/DejaVuSans.ttf?v=test'])
  assert.deepEqual(registered.map(fonts => fonts.length), [0, 0])
})

test('minimal fonts use the mounted regular face and still resolve shared DOCX fonts', async () => {
  const { load, loadBold, requests, registered } = createWorker({
    cupsWebMinimalFonts: true,
    cupsWebDOCXStyleFonts: undefined,
    cupsWebOfficeFontPlan: () => ({ families: ['calibri'], substitutes: ['Carlito'] }),
  }, [{ families: ['carlito'], name: 'custom.ttf', size: bytes.length }])
  await load(bytes, [{ format: 'docx', bytes }], [bytes])
  assert.equal(await new Promise(loadBold), null)
  assert.deepEqual(requests, ['./api/document-fonts', './api/document-fonts/custom.ttf'])
  assert.deepEqual(registered.map(fonts => fonts.length), [2, 0])
})

test('ODF uses the shared font catalog without mounting the DOCX runtime', async () => {
  const plan = () => ({ families: ['budget'], substitutes: [] })
  const { load, requests, registered } = createWorker({
    cupsWebOfficeFontPlan: plan,
  }, [{ families: ['budget'], name: 'budget.ttf', size: bytes.length }])
  await load(bytes, ['odt', 'ods', 'odp'].map(format => ({ format, bytes })), [bytes])
  assert.deepEqual(requests, ['./api/document-fonts', './api/document-fonts/budget.ttf'])
  assert.equal(registered[0].length, 2)
})

test('DOCX only requests extra shared faces when glyphs are missing, without sending text', async () => {
  const { load, requests, registered } = createWorker({
    cupsWebMinimalFonts: true,
    cupsWebOfficeFontPlan: () => ({ families: ['body'], substitutes: [] })
  }, [
    { families: ['body'], name: 'body.ttf', size: 5 },
    { families: ['extra'], name: 'extra.ttc', face: 1, size: 5 },
    { families: ['large'], name: 'large.ttf', size: 26 * 1024 * 1024 }
  ])
  const supplement = await load(bytes, [{ format: 'docx', bytes }])
  assert.deepEqual(requests, ['./api/document-fonts', './api/document-fonts/body.ttf'])
  assert.equal(await supplement(), true)
  assert.deepEqual(requests.slice(2), ['./api/document-fonts/extra.ttc?face=1', './api/document-fonts/large.ttf'])
  assert.equal(registered[2].length, 3)
  assert.equal(await supplement(), false)
})

test('a DOCX without declared families can still use a supplemental face', async () => {
  const { load, requests } = createWorker({
    cupsWebMinimalFonts: true,
    cupsWebOfficeFontPlan: () => ({ families: [], substitutes: [] })
  }, [{ name: 'extra.ttf', size: 5 }])
  const supplement = await load(bytes, [{ format: 'docx', bytes }])
  assert.equal(requests.length, 0)
  assert.equal(await supplement(), true)
  assert.deepEqual(requests, ['./api/document-fonts', './api/document-fonts/extra.ttf'])
})

test('WASM cache key follows only the component digest', () => {
  for (const version of ['first', 'second']) {
    const search = `?v=${version}&wasm=abc`
    const context = { self: { location: { search } }, URLSearchParams }
    runInNewContext(script, context)
    assert.equal(context.documentAsset('docconvert.wasm'), './docconvert/docconvert.wasm?sha256=abc')
    assert.equal(context.documentAsset('wasm_exec.js'), './docconvert/wasm_exec.js' + search)
  }
})
