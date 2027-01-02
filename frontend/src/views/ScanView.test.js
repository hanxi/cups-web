import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { parse, compileScript } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { i18n } from '../i18n.js'

// 组件夹具的 localStorage 是空实现,这里换成每个测试独立的可持久化存储,
// 这样能验证「提交后记住 / 刷新后恢复」,又不会让测试互相影响。
function createStorage() {
  const data = new Map()
  return {
    data,
    getItem: key => data.get(key) ?? null,
    setItem: (key, value) => { data.set(key, String(value)) },
    removeItem: key => { data.delete(key) },
    clear: () => { data.clear() }
  }
}

function setupScanView(apiFetch, localStorage = createStorage(), options = {}) {
  const { descriptor } = parse(readFileSync(new URL('./ScanView.vue', import.meta.url), 'utf8'))
  const script = compileScript(descriptor, { id: 'scan-view-test' }).content
  const imports = Object.fromEntries([...script.matchAll(/^import (.+?) from .+$/gm)].flatMap(([, names]) => {
    if (names.startsWith('{')) return names.slice(1, -1).split(',').map(s => [s.trim().split(' as ').at(-1), () => {}])
    return [[names, {}]]
  }))
  const mounted = []
  const beforeUnmount = []
  const toastCalls = []
  const context = {
    ...imports, ...vue,
    useI18n: () => i18n.global,
    useToast: () => ({ add(call) { toastCalls.push(call) }, clear() {} }),
    onMounted: options.runLifecycle ? fn => mounted.push(fn) : () => {},
    onUnmounted: options.runLifecycle ? fn => beforeUnmount.push(fn) : () => {},
    onBeforeUnmount: options.runLifecycle ? fn => beforeUnmount.push(fn) : () => {},
    localStorage,
    window: { innerWidth: 1024 },
    document: options.document,
    URL, File, Blob, FormData, setTimeout, clearTimeout,
    setInterval: options.setInterval || setInterval,
    clearInterval: options.clearInterval || clearInterval,
    apiFetch
  }
  const component = runInNewContext(
    script.replace(/^import .*$/gm, '').replace('export default', 'const component =') + '\ncomponent',
    context
  )
  const props = vue.reactive(Object.fromEntries(Object.entries(component.props || {}).map(([k, v]) => [k, typeof v.default === 'function' ? v.default() : v.default])))
  const scope = vue.effectScope()
  const state = scope.run(() => component.setup(props, { expose() {}, emit() {} }))
  return { state, scope, mounted, beforeUnmount, toastCalls }
}

function scanner(t, { storage = createStorage(), jobStatus = 409 } = {}) {
  const requests = []
  const jobs = []
  const { state, scope } = setupScanView(async (url, init) => {
    if (url.startsWith('/api/scan/options')) {
      const pending = Promise.withResolvers()
      requests.push(pending)
      return pending.promise
    }
    if (url === '/api/scan/jobs') {
      jobs.push(JSON.parse(init.body))
      // 非 2xx 模拟提交失败;2xx 返回 jobId,测试结束前用 clearTimer 停掉轮询。
      if (jobStatus < 200 || jobStatus >= 300) return { ok: false, status: jobStatus }
      return {
        ok: true,
        status: jobStatus,
        json: async () => ({ jobId: `job-${jobs.length}`, filename: 'scan.pdf' })
      }
    }
    return { ok: true, json: async () => ({ healthy: true }) }
  }, storage)
  t.after(() => {
    state.clearTimer?.()
    scope.stop()
  })
  const form = state.form.value
  form.format = 'pdf'
  return { state, form, requests, jobs, storage }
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

// bootstrap 响应里的 options 字段就是 /api/scan/options 响应里的 options 对象。
const optionsPayload = (sources = ['Flatbed'], dpi = '300', formats = ['png']) => ({
  source: { type: 'list', values: sources, default: sources[0] },
  resolution: { type: 'list', values: [dpi], default: dpi },
  format: { type: 'list', values: formats }
})

// 记忆功能的设备选项:包含来源默认值、分辨率档位默认值、模式和亮度/对比度。
const fullOptions = ({
  sources = ['ADF', 'Flatbed'],
  sourceDefault = 'ADF',
  resolutions = ['150', '300'],
  resolutionDefault = '150',
  modes = ['Color', 'Gray'],
  modeDefault = 'Color',
  formats = ['png', 'jpeg', 'pdf'],
  adfValues,
  brightness = level('brightness'),
  contrast = level('contrast')
} = {}) => ({
  ok: true,
  json: async () => ({ options: {
    source: { type: 'list', values: sources, default: sourceDefault },
    resolution: { type: 'list', values: resolutions, default: resolutionDefault },
    format: { type: 'list', values: formats, ...(adfValues ? { adfValues } : {}) },
    mode: modeList(modes, modeDefault),
    brightness,
    contrast
  } })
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

test('a successful scan remembers its settings and restores them after a reload (7.1-1)', async t => {
  const storage = createStorage()
  const first = scanner(t, { storage, jobStatus: 202 })
  first.form.device = 'A'
  first.requests[0].resolve(fullOptions())
  await ready()
  first.form.mode = 'Gray'
  first.form.resolution = '150'
  first.form.source = 'Flatbed'
  first.form.format = 'pdf'
  first.form.manualPages = true
  first.state.setLevel('brightness', 8)
  first.state.setLevel('contrast', 3)
  await first.state.startScan()
  assert.equal(first.jobs.length, 1)
  assert.deepEqual({
    mode: first.jobs[0].mode,
    resolution: first.jobs[0].resolution,
    source: first.jobs[0].source,
    format: first.jobs[0].format,
    manual: first.jobs[0].manual,
    brightness: first.jobs[0].brightness,
    contrast: first.jobs[0].contrast
  }, {
    mode: 'Gray',
    resolution: '150',
    source: 'Flatbed',
    format: 'pdf',
    manual: true,
    brightness: 8,
    contrast: 3
  })

  const reloaded = scanner(t, { storage, jobStatus: 409 })
  reloaded.form.mode = 'Color'
  reloaded.form.resolution = '300'
  reloaded.form.source = 'ADF'
  reloaded.form.format = 'png'
  reloaded.form.manualPages = false
  reloaded.form.device = 'A'
  reloaded.requests[0].resolve(fullOptions())
  await ready()
  assert.equal(reloaded.form.mode, 'Gray')
  assert.equal(reloaded.form.resolution, '150')
  assert.equal(reloaded.form.source, 'Flatbed')
  assert.equal(reloaded.form.format, 'pdf')
  assert.equal(reloaded.form.manualPages, true)
  assert.equal(reloaded.form.brightness, 8)
  assert.equal(reloaded.form.contrast, 3)
})

test('each device keeps its own remembered settings (7.1-2)', async t => {
  const storage = createStorage()
  const deviceA = scanner(t, { storage, jobStatus: 202 })
  deviceA.form.device = 'A'
  deviceA.requests[0].resolve(fullOptions())
  await ready()
  deviceA.form.mode = 'Gray'
  deviceA.form.resolution = '150'
  deviceA.form.source = 'Flatbed'
  deviceA.form.format = 'pdf'
  deviceA.form.manualPages = true
  deviceA.state.setLevel('brightness', 8)
  deviceA.state.setLevel('contrast', 3)
  await deviceA.state.startScan()

  const deviceB = scanner(t, { storage, jobStatus: 202 })
  deviceB.form.device = 'B'
  deviceB.requests[0].resolve(fullOptions())
  await ready()
  deviceB.form.mode = 'Color'
  deviceB.form.resolution = '300'
  deviceB.form.source = 'ADF'
  deviceB.form.format = 'jpeg'
  deviceB.form.manualPages = false
  deviceB.state.setLevel('brightness', 6)
  deviceB.state.setLevel('contrast', 7)
  await deviceB.state.startScan()

  const reloaded = scanner(t, { storage, jobStatus: 409 })
  reloaded.form.device = 'A'
  reloaded.requests[0].resolve(fullOptions())
  await ready()
  assert.equal(reloaded.form.mode, 'Gray')
  assert.equal(reloaded.form.resolution, '150')
  assert.equal(reloaded.form.source, 'Flatbed')
  assert.equal(reloaded.form.format, 'pdf')
  assert.equal(reloaded.form.manualPages, true)
  assert.equal(reloaded.form.brightness, 8)
  assert.equal(reloaded.form.contrast, 3)

  reloaded.form.device = 'B'
  reloaded.requests[1].resolve(fullOptions())
  await ready()
  assert.equal(reloaded.form.mode, 'Color')
  assert.equal(reloaded.form.resolution, '300')
  assert.equal(reloaded.form.source, 'ADF')
  assert.equal(reloaded.form.format, 'jpeg')
  assert.equal(reloaded.form.manualPages, false)
  assert.equal(reloaded.form.brightness, 6)
  assert.equal(reloaded.form.contrast, 7)
})

test('remembered values outside the current device capabilities use device defaults (7.1-3)', async t => {
  const storage = createStorage()
  const first = scanner(t, { storage, jobStatus: 202 })
  first.form.device = 'A'
  first.requests[0].resolve(fullOptions({ modes: ['Color', 'Gray', 'Lineart'], modeDefault: 'Color' }))
  await ready()
  first.form.mode = 'Lineart'
  first.form.source = 'Flatbed'
  first.form.resolution = '300'
  first.state.setLevel('brightness', 10)
  first.state.setLevel('contrast', 10)
  await first.state.startScan()
  assert.equal(first.jobs[0].brightness, 10)

  const reloaded = scanner(t, { storage, jobStatus: 409 })
  reloaded.form.device = 'A'
  reloaded.requests[0].resolve(fullOptions({
    sources: ['ADF'],
    sourceDefault: 'ADF',
    resolutions: ['150'],
    resolutionDefault: '150',
    modes: ['Color', 'Gray'],
    modeDefault: 'Color',
    brightness: { name: 'brightness', type: 'range', min: '1', max: '5', step: '1', default: '3' },
    contrast: { name: 'contrast', type: 'range', min: '1', max: '5', step: '1', default: '4' }
  }))
  await ready()
  assert.equal(reloaded.form.mode, 'Color')
  assert.equal(reloaded.form.source, 'ADF')
  assert.equal(reloaded.form.brightness, 3)
  assert.equal(reloaded.form.contrast, 4)
})

test('settings are not written when the job request does not return 202 (7.1-4)', async t => {
  for (const jobStatus of [409, 200]) {
    const storage = createStorage()
    const view = scanner(t, { storage, jobStatus })
    view.form.device = 'A'
    view.requests[0].resolve(fullOptions())
    await ready()
    view.form.mode = 'Gray'
    view.form.resolution = '150'
    view.form.source = 'Flatbed'
    view.state.setLevel('brightness', 8)
    await view.state.startScan()
    assert.equal(view.jobs.length, 1)
    assert.equal(
      Array.from(storage.data.keys()).some(key => key.startsWith('scan_settings_last:')),
      false,
      `status ${jobStatus} must not remember settings`
    )
  }
})

test('a custom resolution is remembered and restored as a custom value (7.1-1)', async t => {
  const storage = createStorage()
  const first = scanner(t, { storage, jobStatus: 202 })
  first.form.device = 'A'
  first.requests[0].resolve(fullOptions({ resolutions: ['150'], resolutionDefault: '150' }))
  await ready()
  first.form.resolution = 'custom'
  first.state.customResolution.value = '250'
  await first.state.startScan()
  assert.equal(first.jobs[0].resolution, '250')

  const reloaded = scanner(t, { storage, jobStatus: 409 })
  reloaded.form.device = 'A'
  reloaded.requests[0].resolve(fullOptions({ resolutions: ['150'], resolutionDefault: '150' }))
  await ready()
  assert.equal(reloaded.form.resolution, 'custom')
  assert.equal(reloaded.state.customResolution.value, '250')
})

test('a remembered format still has to be allowed for the current source (7.1-1)', async t => {
  const storage = createStorage()
  const first = scanner(t, { storage, jobStatus: 202 })
  first.form.device = 'A'
  first.requests[0].resolve(fullOptions())
  await ready()
  first.form.source = 'Flatbed'
  first.form.format = 'jpeg'
  first.form.manualPages = true
  await first.state.startScan()

  const reloaded = scanner(t, { storage, jobStatus: 409 })
  reloaded.form.device = 'A'
  reloaded.requests[0].resolve(fullOptions({
    sources: ['ADF'],
    sourceDefault: 'ADF',
    adfValues: ['png', 'jpeg']
  }))
  await ready()
  assert.equal(reloaded.form.source, 'ADF')
  assert.equal(reloaded.form.format, 'jpeg')
  assert.equal(reloaded.form.manualPages, true)
})

function createVisibilityDocument(visibilityState = 'visible') {
  const listeners = new Map()
  return {
    visibilityState,
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, [])
      listeners.get(type).push(fn)
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type) || []
      listeners.set(type, list.filter(item => item !== fn))
    },
    dispatch(type) {
      for (const fn of [...(listeners.get(type) || [])]) fn({ type })
    }
  }
}

function createFakeIntervals() {
  const entries = new Map()
  let nextId = 1
  return {
    entries,
    setInterval(fn, ms) {
      const id = nextId++
      entries.set(id, { fn, ms })
      return id
    },
    clearInterval(id) {
      entries.delete(id)
    },
    tick() {
      for (const { fn } of [...entries.values()]) fn()
    }
  }
}

test('start scan is disabled for the selected unavailable device (7.2-8)', async t => {
  const { state, form, requests } = scanner(t)
  state.devices.value = [
    { name: 'A', status: 'unavailable' },
    { name: 'B', status: 'available' }
  ]
  form.device = 'A'
  requests[0].resolve(options(['Flatbed'], '300'))
  await ready()
  assert.equal(state.currentDeviceUnavailable.value, true)
  assert.equal(state.startDisabled.value, true)
  assert.equal(state.currentDeviceStatusLabel.value, i18n.global.t('ui.scan_device_status_unavailable'))
  assert.equal(state.currentDeviceStatusIcon.value, '')
  assert.equal(state.currentDeviceStatusVisible.value, true)

  form.device = 'B'
  requests[1].resolve(options(['Flatbed'], '300'))
  await ready()
  assert.equal(state.currentDeviceUnavailable.value, false)
  assert.equal(state.startDisabled.value, false)
})

test('checking devices show a loading icon instead of text (7.2)', async t => {
  const { state, form, requests } = scanner(t)
  state.devices.value = [
    { name: 'A', status: 'checking' },
    { name: 'B', status: 'checking' },
    { name: 'C', status: 'available' },
    { name: 'D', status: 'unavailable' }
  ]
  form.device = 'A'
  requests[0].resolve(options(['Flatbed'], '300'))
  await ready()

  const groups = state.deviceGroups.value
  assert.deepEqual(Array.from(groups, g => Array.from(g.slice(1), item => item.value)), [['C'], ['A', 'B'], ['D']])
  assert.equal(groups[0][0].label, i18n.global.t('ui.scan_device_status_available') + ' (1)')
  assert.equal(groups[1][0].type, 'label')
  assert.equal(groups[1][1].statusIcon, 'i-lucide-loader-circle')
  assert.equal(groups[1][2].statusIcon, 'i-lucide-loader-circle')
  assert.equal(groups[2][0].label, i18n.global.t('ui.scan_device_status_unavailable') + ' (1)')

  // 当前选中设备的徽标同样用加载图标，而不是「正在检查」文字。
  assert.equal(state.currentDeviceStatus.value, 'checking')
  assert.equal(state.currentDeviceStatusIcon.value, 'i-lucide-loader-circle')
  assert.equal(state.currentDeviceStatusLabel.value, '')
  assert.equal(state.currentDeviceStatusVisible.value, true)
})

test('device polling stops while hidden and resumes when visible (7.2-8)', async t => {
  const doc = createVisibilityDocument('visible')
  const intervals = createFakeIntervals()
  const bootstrapRequests = []
  const deviceRequests = []
  const otherRequests = []
  const storage = createStorage()
  const fetchMock = async (url) => {
    if (url === '/api/scan/bootstrap') {
      bootstrapRequests.push(url)
      return {
        ok: true,
        json: async () => ({
          devices: [
            { name: 'A', model: 'M1005', status: 'available' },
            { name: 'B', model: 'M1005', status: 'unavailable' }
          ],
          records: [],
          options: optionsPayload(['Flatbed'], '300'),
          activeJob: null
        })
      }
    }
    if (url === '/api/scan/devices' || url === '/api/scan/devices?force=1') {
      deviceRequests.push(url)
      return {
        ok: true,
        json: async () => ({ devices: [
          { name: 'A', model: 'M1005', status: 'available' },
          { name: 'B', model: 'M1005', status: 'unavailable' }
        ] })
      }
    }
    if (url.startsWith('/api/scan/options')) {
      otherRequests.push(url)
      return options(['Flatbed'], '300')
    }
    if (url === '/api/scan/records') {
      otherRequests.push(url)
      return { ok: true, json: async () => ({ records: [] }) }
    }
    otherRequests.push(url)
    return { ok: true, json: async () => ({}) }
  }
  const { state, scope, mounted } = setupScanView(fetchMock, storage, {
    runLifecycle: true,
    document: doc,
    setInterval: intervals.setInterval,
    clearInterval: intervals.clearInterval
  })
  t.after(() => {
    state.stopDevicePolling?.()
    scope.stop()
  })

  for (const hook of mounted) await hook()
  await ready()
  // 首屏只发一次 bootstrap，默认设备的选项直接应用，不触发 watch 再拉 options。
  assert.equal(bootstrapRequests.length, 1)
  assert.equal(deviceRequests.length, 0)
  assert.equal(otherRequests.length, 0)
  assert.equal(state.form.value.device, 'A')
  assert.equal(state.form.value.source, 'Flatbed')
  assert.equal(state.deviceSources.value.includes('Flatbed'), true)
  assert.equal(state.loadingOptions.value, false)
  assert.equal(intervals.entries.size, 1)
  assert.equal([...intervals.entries.values()][0].ms, 5000)

  intervals.tick()
  await ready()
  assert.equal(deviceRequests.length, 1)

  doc.visibilityState = 'hidden'
  doc.dispatch('visibilitychange')
  assert.equal(intervals.entries.size, 0)
  intervals.tick()
  await ready()
  assert.equal(deviceRequests.length, 1)

  doc.visibilityState = 'visible'
  doc.dispatch('visibilitychange')
  await ready()
  assert.equal(intervals.entries.size, 1)
  assert.equal(deviceRequests.length, 2)
  intervals.tick()
  await ready()
  assert.equal(deviceRequests.length, 3)
})

test('initial selection prefers available scanners and regrouping preserves selection', t => {
  const { state, form } = scanner(t)
  state.applyScanDevices([{ name: 'A', status: 'unavailable' }, { name: 'B' }, { name: 'C', status: 'available' }])
  assert.equal(form.device, 'C')
  assert.equal(state.deviceGroups.value[1][1].value, 'B')
  state.applyScanDevices([{ name: 'A', status: 'available' }, { name: 'C', status: 'unavailable' }])
  assert.equal(form.device, 'C')
  assert.equal(state.startDisabled.value, true)
})

test('first screen uses one bootstrap request and resumes the saved active job', async t => {
  const storage = createStorage()
  storage.setItem('scan_active_job_id', 'savedJob1')
  const intervals = createFakeIntervals()
  const requests = []
  const fetchMock = async (url) => {
    requests.push(url)
    if (url === '/api/scan/bootstrap?resume=savedJob1') {
      return {
        ok: true,
        json: async () => ({
          devices: [
            { name: 'A', model: 'M1005', status: 'available' },
            { name: 'B', model: 'M1005', status: 'unavailable' }
          ],
          records: [{ id: 1, filename: 'history.pdf', status: 'succeeded', format: 'pdf' }],
          options: optionsPayload(['ADF', 'Flatbed'], '300', ['png', 'pdf']),
          activeJob: {
            id: 'savedJob1',
            device: 'A',
            mode: 'Color',
            resolution: 300,
            format: 'pdf',
            status: 'awaiting_page',
            pageCount: 2,
            token: 'token1',
            startedAt: '2027-01-01T00:00:00Z'
          }
        })
      }
    }
    return { ok: true, json: async () => ({}) }
  }
  const { state, scope, mounted, toastCalls } = setupScanView(fetchMock, storage, {
    runLifecycle: true,
    setInterval: intervals.setInterval,
    clearInterval: intervals.clearInterval
  })
  t.after(() => {
    state.clearTimer?.()
    state.stopDevicePolling?.()
    scope.stop()
  })

  for (const hook of mounted) await hook()
  await ready()

  assert.deepEqual(requests, ['/api/scan/bootstrap?resume=savedJob1'])
  assert.equal(state.devices.value.length, 2)
  assert.equal(state.form.value.device, 'A')
  assert.equal(state.records.value.length, 1)
  assert.equal(state.records.value[0].filename, 'history.pdf')
  assert.deepEqual(Array.from(state.deviceSources.value), ['ADF', 'Flatbed'])
  assert.equal(state.form.value.source, 'ADF')
  assert.equal(state.currentJob.value.id, 'savedJob1')
  assert.equal(state.currentJob.value.status, 'awaiting_page')
  assert.equal(state.currentJob.value.pageCount, 2)
  assert.equal(storage.getItem('scan_active_job_id'), 'savedJob1')
  assert.equal(toastCalls.some(call => call.title === i18n.global.t('ui.scan_resumed')), true)
})

test('bootstrap restores remembered settings for the default device (7.1-1)', async t => {
  const storage = createStorage()
  storage.setItem('scan_settings_last:A', JSON.stringify({
    mode: 'Gray',
    resolution: '150',
    source: 'Flatbed',
    format: 'pdf',
    manualPages: true,
    brightness: 8,
    contrast: 3
  }))
  const intervals = createFakeIntervals()
  const requests = []
  const fetchMock = async (url) => {
    requests.push(url)
    if (url === '/api/scan/bootstrap') {
      const payload = await fullOptions().json()
      return {
        ok: true,
        json: async () => ({
          devices: [{ name: 'A', model: 'M1005', status: 'available' }],
          records: [],
          options: payload.options,
          activeJob: null
        })
      }
    }
    return { ok: true, json: async () => ({}) }
  }
  const { state, scope, mounted } = setupScanView(fetchMock, storage, {
    runLifecycle: true,
    setInterval: intervals.setInterval,
    clearInterval: intervals.clearInterval
  })
  t.after(() => {
    state.clearTimer?.()
    state.stopDevicePolling?.()
    scope.stop()
  })

  for (const hook of mounted) await hook()
  await ready()

  assert.deepEqual(requests, ['/api/scan/bootstrap'])
  assert.equal(state.form.value.device, 'A')
  assert.equal(state.form.value.mode, 'Gray')
  assert.equal(state.form.value.resolution, '150')
  assert.equal(state.form.value.source, 'Flatbed')
  assert.equal(state.form.value.format, 'pdf')
  assert.equal(state.form.value.manualPages, true)
  assert.equal(state.form.value.brightness, 8)
  assert.equal(state.form.value.contrast, 3)
  assert.equal(state.loadingOptions.value, false)
})

test('bootstrap uses the available default device options without a second request (#173)', async t => {
  const intervals = createFakeIntervals()
  const requests = []
  const fetchMock = async (url) => {
    requests.push(url)
    if (url === '/api/scan/bootstrap') {
      return {
        ok: true,
        json: async () => ({
          devices: [
            { name: 'A', model: 'M1005', status: 'unavailable' },
            { name: 'B', model: 'M1005', status: 'available' }
          ],
          records: [],
          options: optionsPayload(['Flatbed'], '300'),
          activeJob: null
        })
      }
    }
    return { ok: true, json: async () => ({}) }
  }
  const { state, scope, mounted } = setupScanView(fetchMock, createStorage(), {
    runLifecycle: true,
    setInterval: intervals.setInterval,
    clearInterval: intervals.clearInterval
  })
  t.after(() => {
    state.clearTimer?.()
    state.stopDevicePolling?.()
    scope.stop()
  })

  for (const hook of mounted) await hook()
  await ready()

  assert.deepEqual(requests, ['/api/scan/bootstrap'])
  assert.equal(state.form.value.device, 'B')
  assert.equal(state.form.value.source, 'Flatbed')
  assert.equal(state.loadingOptions.value, false)
  assert.deepEqual(
    Array.from(state.deviceGroups.value, group => Array.from(group.slice(1), item => item.value)),
    [['B'], ['A']]
  )
  assert.equal(state.startDisabled.value, false)
})

test('bootstrap without options falls back to the options endpoint for an unavailable device', async t => {
  const intervals = createFakeIntervals()
  const requests = []
  const fetchMock = async (url) => {
    requests.push(url)
    if (url === '/api/scan/bootstrap') {
      return {
        ok: true,
        json: async () => ({
          devices: [{ name: 'A', model: 'M1005', status: 'unavailable' }],
          records: [],
          options: null,
          activeJob: null
        })
      }
    }
    if (url.startsWith('/api/scan/options')) return options(['Flatbed'], '300')
    return { ok: true, json: async () => ({}) }
  }
  const { state, scope, mounted } = setupScanView(fetchMock, createStorage(), {
    runLifecycle: true,
    setInterval: intervals.setInterval,
    clearInterval: intervals.clearInterval
  })
  t.after(() => {
    state.clearTimer?.()
    state.stopDevicePolling?.()
    scope.stop()
  })

  for (const hook of mounted) await hook()
  await ready()

  assert.deepEqual(requests, ['/api/scan/bootstrap', '/api/scan/options?device=A'])
  assert.equal(state.form.value.device, 'A')
  assert.equal(state.form.value.source, 'Flatbed')
  assert.equal(state.currentDeviceUnavailable.value, true)
  assert.equal(state.loadingOptions.value, false)
})
