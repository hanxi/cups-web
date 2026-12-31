import { test } from 'node:test'
import assert from 'node:assert/strict'
import { setupComponent } from '../component-fixture.js'

function scanner(t) {
  const requests = []
  const jobs = []
  const { state, scope } = setupComponent('views/ScanView.vue', async (url, init) => {
    if (url.startsWith('/api/scan/options')) {
      const pending = Promise.withResolvers()
      requests.push(pending)
      return pending.promise
    }
    if (url === '/api/scan/jobs') {
      jobs.push(JSON.parse(init.body))
      // Stop before polling so each submission can be tested independently.
      return { ok: false, status: 409 }
    }
    return { ok: true, json: async () => ({ healthy: true }) }
  })
  t.after(() => scope.stop())
  const form = state.form.value
  form.format = 'pdf'
  return { state, form, requests, jobs }
}

const ready = () => new Promise(resolve => setImmediate(resolve))
const options = (sources, dpi, formats = ['png'], extra = {}) => ({
  ok: true,
  json: async () => ({ options: {
    source: { type: 'list', values: sources },
    resolution: { type: 'list', values: [dpi] },
    format: { type: 'list', values: formats },
    ...extra
  } })
})

const level = (name) => ({ name, type: 'range', min: '1', max: '11', step: '1', default: '5' })

const modeList = (values, defaultValue) => ({
  name: 'mode', type: 'list', values, ...(defaultValue ? { default: defaultValue } : {})
})

test('only the latest options apply after A → B → A, including late failures', async t => {
  const { state, form, requests, jobs } = scanner(t)
  form.device = 'A'
  form.device = 'B'
  form.device = 'A'
  requests[1].reject(new Error('offline'))
  await ready()
  assert.equal(state.loadingOptions.value, true)
  await state.startScan()
  assert.equal(jobs.length, 0)
  requests[2].resolve(options(['ADF'], '1200'))
  await ready()
  requests[0].resolve(options(['Flatbed'], '150'))
  await ready()
  assert.equal(form.source, 'ADF')
  assert.equal(form.resolution, '1200')
  form.pages = 5
  form.device = 'C'
  requests[3].resolve({ ok: false })
  await ready()
  assert.equal(form.source, '')
  assert.equal(form.resolution, '300')
  assert.equal(form.pages, 1)
  assert.equal(state.deviceResolutionItems.value, null)
  assert.equal(state.loadingOptions.value, false)
})

test('feeder PDF validates page count, flatbed and images ignore hidden values', async t => {
  const { state, form, requests, jobs } = scanner(t)
  form.device = 'A'
  requests[0].resolve(options(['Automatic Document Feeder', 'Flatbed'], '300'))
  await ready()
  assert.equal(state.needsPageCount.value, true)
  form.manualPages = true
  for (const pages of [0, -1, 51, 2.5, '', 1, 3, 50]) {
    form.pages = pages
    await state.startScan()
  }
  form.format = 'jpeg'
  await state.startScan()
  form.format = 'pdf'
  form.source = 'Flatbed'
  await state.startScan()
  assert.deepEqual(jobs.map(j => [j.pages, j.manual]), [[1, false], [3, false], [50, false], [1, false], [1, true]])
})

test('native PDF uses a single backend call and ignores the feeder count', async t => {
  const { state, form, requests, jobs } = scanner(t)
  form.device = 'A'
  requests[0].resolve(options(['ADF'], '300', ['png', 'PDF']))
  await ready()
  assert.equal(state.needsPageCount.value, false)
  form.pages = 10
  await state.startScan()
  assert.equal(jobs[0].pages, 1)
  assert.equal(jobs[0].source, 'ADF')
})

test('feeder formats apply only to the selected source and device', async t => {
  const { state, form, requests, jobs } = scanner(t)
  const formats = () => Array.from(state.formatItems.value, item => item.value)
  form.device = 'A'
  form.format = 'png'
  requests[0].resolve({
    ok: true,
    json: async () => ({ options: {
      source: { type: 'list', values: ['Flatbed', 'ADF'] },
      format: { type: 'list', values: ['png', 'jpeg', 'pdf'], adfValues: ['pdf'] }
    } })
  })
  await ready()
  assert.equal(form.format, 'png')
  form.source = 'ADF'
  await ready()
  assert.deepEqual(formats(), ['pdf'])
  await state.startScan()
  assert.equal(jobs[0].format, 'pdf')
  form.source = 'Flatbed'
  assert.deepEqual(formats(), ['png', 'jpeg', 'pdf'])
  form.device = 'B'
  requests[1].resolve(options(['ADF'], '300'))
  await ready()
  assert.deepEqual(formats(), ['png', 'jpeg', 'pdf'])
})

test('mode options follow the device and fall back to its default or first entry', async t => {
  const { state, form, requests } = scanner(t)
  form.device = 'A'
  form.mode = 'Lineart'
  requests[0].resolve(options(['Flatbed'], '300', ['png'], { mode: modeList(['Gray', 'Color'], 'Gray') }))
  await ready()
  assert.deepEqual(Array.from(state.modeItems.value, item => item.value), ['Gray', 'Color'])
  assert.equal(form.mode, 'Gray')

  form.device = 'B'
  form.mode = 'Lineart'
  requests[1].resolve(options(['Flatbed'], '300', ['png'], { mode: modeList(['Gray', 'Color']) }))
  await ready()
  assert.deepEqual(Array.from(state.modeItems.value, item => item.value), ['Gray', 'Color'])
  assert.equal(form.mode, 'Gray')

  form.device = 'C'
  requests[2].resolve(options(['Flatbed'], '300', ['png']))
  await ready()
  assert.deepEqual(Array.from(state.modeItems.value, item => item.value), ['Color', 'Gray', 'Lineart'])
})

test('brightness and contrast rows only appear when the device reports them', async t => {
  const { state, form, requests } = scanner(t)
  form.device = 'A'
  requests[0].resolve(options(['Flatbed'], '300', ['png'], { brightness: level('brightness'), contrast: level('contrast') }))
  await ready()
  assert.equal(state.advancedOptions.value.brightness?.type, 'range')
  assert.equal(state.advancedOptions.value.brightness?.min, 1)
  assert.equal(state.advancedOptions.value.brightness?.max, 11)
  assert.equal(state.advancedOptions.value.contrast?.type, 'range')
  assert.equal(form.brightness, 5)
  assert.equal(form.contrast, 5)
  assert.equal(state.hasDeviceAdjustments.value, true)
  assert.deepEqual(Array.from(state.adjustmentItems.value, item => item.key), ['brightness', 'contrast'])

  form.device = 'B'
  requests[1].resolve(options(['Flatbed'], '300', ['png'], { contrast: level('contrast') }))
  await ready()
  assert.equal(state.advancedOptions.value.brightness, null)
  assert.equal(state.advancedOptions.value.contrast?.type, 'range')
  assert.deepEqual(Array.from(state.adjustmentItems.value, item => item.key), ['contrast'])
  assert.equal(form.brightness, null)

  form.device = 'C'
  requests[2].resolve(options(['Flatbed'], '300', ['png']))
  await ready()
  assert.equal(state.advancedOptions.value.brightness, null)
  assert.equal(state.advancedOptions.value.contrast, null)
  assert.equal(state.hasDeviceAdjustments.value, false)
  assert.equal(state.adjustmentItems.value.length, 0)
})

test('contrast is disabled in line art mode', async t => {
  const { state, form, requests } = scanner(t)
  form.device = 'A'
  requests[0].resolve(options(['Flatbed'], '300', ['png'], {
    mode: modeList(['Color', 'Gray', 'Lineart'], 'Color'),
    contrast: level('contrast')
  }))
  await ready()
  form.mode = 'Color'
  assert.equal(state.contrastDisabled.value, false)
  assert.equal(state.adjustmentItems.value.find(item => item.key === 'contrast').disabled, false)
  form.mode = 'Lineart'
  assert.equal(state.contrastDisabled.value, true)
  assert.equal(state.adjustmentItems.value.find(item => item.key === 'contrast').disabled, true)
})

test('level values are sent only when changed, and contrast is skipped for line art', async t => {
  const { state, form, requests, jobs } = scanner(t)
  form.device = 'A'
  requests[0].resolve(options(['Flatbed'], '300', ['png'], {
    mode: modeList(['Color', 'Gray', 'Lineart'], 'Color'),
    brightness: level('brightness'),
    contrast: level('contrast')
  }))
  await ready()
  await state.startScan()
  assert.equal('brightness' in jobs[0], false)
  assert.equal('contrast' in jobs[0], false)

  state.setLevel('brightness', 8)
  state.setLevel('contrast', 3)
  await state.startScan()
  assert.equal(jobs[1].brightness, 8)
  assert.equal(jobs[1].contrast, 3)

  form.mode = 'Lineart'
  await state.startScan()
  assert.equal(jobs[2].brightness, 8)
  assert.equal('contrast' in jobs[2], false)
})
