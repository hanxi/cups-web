import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { parse, compileScript } from '@vue/compiler-sfc'
import { baseParse, compile } from '@vue/compiler-dom'
import * as vue from 'vue'
import { renderToString } from 'vue/server-renderer'
import { i18n, setLanguage } from '../../i18n.js'
import { samePrintSettings } from '../../utils/print-settings.js'

const { descriptor } = parse(readFileSync(new URL('./PrintPresets.vue', import.meta.url), 'utf8'))

// 模板里的单条预置行；渲染真实模板，避免在测试里重复抄写操作按钮。
function presetRow() {
  let source
  function visit(node) {
    if (node.tag === 'li' && node.loc.source.includes('p.isDefault')) source = node.loc.source
    for (const child of node.children || []) visit(child)
  }
  visit(baseParse(descriptor.template.content))
  assert.ok(source, 'Missing preset row')
  const { code } = compile(source, { mode: 'function' })
  return runInNewContext(`(function () { ${code} })()`, { Vue: vue })
}

const UBadge = { inheritAttrs: false, render() { return vue.h('span', this.$attrs, this.$slots.default?.()) } }
const UInput = { inheritAttrs: false, render() { return vue.h('input', this.$attrs) } }

const noop = () => {}

function buttonStub(buttons) {
  return {
    inheritAttrs: false,
    render() {
      const attrs = this.$attrs
      buttons.push({
        label: attrs['aria-label'],
        title: attrs.title,
        icon: attrs.icon,
        disabled: attrs.disabled,
        onClick: attrs.onClick
      })
      return vue.h('button', attrs)
    }
  }
}

async function renderRow(render, { canManage, preset, canSetDefault = false, defaultPreset = null, handlers = {} }) {
  const buttons = []
  const app = vue.createSSRApp({
    render: () => render({
      presets: [preset],
      canManage,
      canSetDefault,
      defaultPreset,
      renamingId: 0,
      renameValue: '',
      busyId: 0,
      savingDefault: false,
      savingMyDefault: false,
      t: i18n.global.t,
      setMyDefault: noop,
      setDefault: noop,
      startRename: noop,
      renamePreset: noop,
      overwritePreset: noop,
      deletePreset: noop,
      ...handlers
    }, [])
  })
  app.component('UButton', buttonStub(buttons))
  app.component('UBadge', UBadge)
  app.component('UInput', UInput)
  return { html: await renderToString(app), buttons }
}

async function click(button) {
  const handler = Array.isArray(button.onClick) ? button.onClick[0] : button.onClick
  assert.equal(typeof handler, 'function', `button ${button.label} has no click handler`)
  await handler()
}

function presetsComponent() {
  const script = compileScript(descriptor, { id: 'presets-script-test' }).content
  return runInNewContext(script.replace(/^import .*$/gm, '').replace('export default', 'const component =') + '\ncomponent', {
    ref: vue.ref,
    computed: vue.computed,
    watch: vue.watch,
    onMounted: () => {},
    useI18n: () => ({ t: i18n.global.t }),
    useToast: () => ({ add: () => {} }),
    apiFetch: async () => ({ ok: true, json: async () => [] }),
    readError: async () => 'error',
    samePrintSettings
  })
}

function createPresetState(props = {}, onEmit = noop) {
  const emitted = []
  const scope = vue.effectScope()
  const state = scope.run(() => presetsComponent().setup({
    canManage: true,
    canSetDefault: false,
    defaultPreset: null,
    snapshot: () => ({}),
    ...props
  }, { expose: () => {}, emit: (...args) => { emitted.push(args); onEmit(...args) } }))
  return { state, emitted, scope }
}

test('preset rows hide the personal default action from guests', async () => {
  const render = presetRow()
  const preset = { id: 1, name: 'Office', isDefault: false }
  try {
    setLanguage('en', {})
    const guest = await renderRow(render, { canManage: false, preset })
    assert.ok(!guest.html.includes('Use as my default'), 'guest must not see the personal default action')
    assert.ok(!guest.html.includes('My default'), 'guest must not see the personal default label')

    const user = await renderRow(render, { canManage: true, preset })
    assert.ok(user.html.includes('aria-label="Use as my default"'), 'own preset can be set as the personal default')

    const presetDefault = await renderRow(render, { canManage: true, preset: { ...preset, isDefault: true } })
    assert.ok(presetDefault.html.includes('My default'), 'default preset shows its label')
    assert.ok(presetDefault.html.includes('aria-label="Clear my default"'), 'default preset can be cleared')
    assert.ok(!presetDefault.html.includes('aria-label="Use as my default"'), 'default preset does not offer setting again')
  } finally {
    setLanguage('en', {})
  }
})

test('the active site default can be cleared from its preset row', async () => {
  const render = presetRow()
  const calls = []
  try {
    setLanguage('en', {})
    const preset = { id: 1, name: 'Office', isDefault: false }
    const active = await renderRow(render, {
      canManage: true,
      canSetDefault: true,
      preset,
      defaultPreset: { id: 1, name: 'Office' },
      handlers: { setDefault: id => calls.push(id) }
    })
    const clear = active.buttons.find(button => button.label === 'Clear site default')
    assert.ok(clear, 'active site default row shows the clear action')
    assert.equal(clear.icon, 'i-lucide-globe-off')
    assert.ok(!clear.disabled, 'active site default is not disabled')
    await click(clear)
    assert.deepEqual(calls, [0], 'clicking the active site default clears it')

    const inactive = await renderRow(render, {
      canManage: true,
      canSetDefault: true,
      preset,
      defaultPreset: { id: 99, name: 'Other' },
      handlers: { setDefault: id => calls.push(id) }
    })
    const set = inactive.buttons.find(button => button.label === 'Use as site default')
    assert.ok(set, 'inactive site default row shows the set action')
    assert.equal(set.icon, 'i-lucide-globe')
    await click(set)
    assert.deepEqual(calls, [0, 1], 'clicking an inactive site default sets that preset')
  } finally {
    setLanguage('en', {})
  }
})

test('one preset can be both the personal and site default', async () => {
  const render = presetRow()
  try {
    setLanguage('en', {})
    const preset = { id: 1, name: 'Office', isDefault: true }
    const row = await renderRow(render, {
      canManage: true,
      canSetDefault: true,
      preset,
      defaultPreset: { id: 1, name: 'Office' }
    })
    const personal = row.buttons.find(button => button.label === 'Clear my default')
    const shared = row.buttons.find(button => button.label === 'Clear site default')
    assert.ok(personal, 'personal default action is shown')
    assert.ok(shared, 'site default action is shown')
    assert.equal(personal.icon, 'i-lucide-star-off')
    assert.equal(shared.icon, 'i-lucide-globe-off')
    assert.ok(!personal.disabled && !shared.disabled, 'both default actions stay available')
    assert.ok(row.html.includes('i-lucide-star-off') && row.html.includes('i-lucide-globe-off'))
  } finally {
    setLanguage('en', {})
  }
})

test('the presets button shows the matching preset and drops it after settings change', async () => {
  try {
    setLanguage('en', {})
    const form = vue.ref({ printerUri: 'ipp://h/printers/a', copies: 2, isColor: false })
    const { state, scope } = createPresetState({ snapshot: () => form.value })
    try {
      state.presets.value = [
        { id: 1, name: 'Office', isDefault: false, settings: { copies: 2, isColor: false, printerUri: 'ipp://h/printers/a' } },
        { id: 2, name: 'Photo', isDefault: false, settings: { copies: 3, printerUri: 'ipp://h/printers/a' } }
      ]
      await vue.nextTick()
      assert.equal(state.matchedPresetName.value, 'Office', 'missing defaults do not stop a match')
      assert.equal(state.presetsButtonLabel.value, 'Presets · Office')

      form.value = { ...form.value, copies: 4 }
      await vue.nextTick()
      assert.equal(state.matchedPresetName.value, '')
      assert.equal(state.presetsButtonLabel.value, 'Presets', 'changed settings no longer match')

      form.value = { ...form.value, copies: 2 }
      state.onMenuOpenChange(true)
      assert.equal(state.matchedPresetName.value, 'Office', 'opening the menu still refreshes the match')
    } finally {
      scope.stop()
    }
  } finally {
    setLanguage('en', {})
  }
})

test('applying a preset updates the button and changing settings clears it without opening the menu', async () => {
  try {
    setLanguage('en', {})
    const preset = {
      id: 1,
      name: 'Office',
      isDefault: false,
      settings: { copies: 2, isColor: false, printerUri: 'ipp://h/printers/a' }
    }
    const form = vue.ref({ printerUri: 'ipp://h/printers/a', copies: 1, isColor: true })
    const { state, scope } = createPresetState({ snapshot: () => form.value }, (event, payload) => {
      if (event === 'apply') form.value = { ...payload }
    })
    try {
      state.presets.value = [preset]
      await vue.nextTick()
      assert.equal(state.presetsButtonLabel.value, 'Presets')
      state.applyPreset(preset)
      await vue.nextTick()
      assert.equal(state.presetsButtonLabel.value, 'Presets · Office', 'applied preset is shown without opening the menu')

      form.value = { ...form.value, copies: 5 }
      await vue.nextTick()
      assert.equal(state.presetsButtonLabel.value, 'Presets', 'changing print settings clears the preset name')
    } finally {
      scope.stop()
    }
  } finally {
    setLanguage('en', {})
  }
})

// 首屏聚合（/api/print/bootstrap）直接带回预置列表时跳过组件自己的首次请求。
function setupInitialPresets(props) {
  const mounted = []
  const requests = []
  const compiled = compileScript(descriptor, { id: 'presets-initial-test' }).content
  const component = runInNewContext(compiled
    .replace(/^import .*$/gm, '')
    .replace('export default', 'const component =') + '\ncomponent', {
    ref: vue.ref,
    computed: vue.computed,
    watch: vue.watch,
    onMounted: fn => mounted.push(fn),
    useI18n: () => ({ t: i18n.global.t }),
    useToast: () => ({ add: () => {} }),
    apiFetch: async url => {
      requests.push(url)
      return { ok: true, json: async () => [] }
    },
    readError: async () => 'error',
    samePrintSettings
  })
  const scope = vue.effectScope()
  const state = scope.run(() => component.setup(vue.reactive(props), { expose: () => {}, emit: () => {} }))
  return { state, mounted, requests, scope }
}

test('initial presets from bootstrap skip the first print-presets request', async () => {
  const { state, mounted, requests, scope } = setupInitialPresets({
    canManage: true,
    canSetDefault: false,
    defaultPreset: null,
    initialPresets: [{ id: 1, name: 'Office', settings: {} }],
    snapshot: () => ({})
  })
  try {
    assert.equal(requests.length, 0)
    assert.equal(state.presets.value.length, 1)
    await mounted[0]()
    assert.equal(requests.length, 0)
  } finally {
    scope.stop()
  }
})

test('presets still load from the API when no initial list is supplied', async () => {
  const { state, mounted, requests, scope } = setupInitialPresets({
    canManage: true,
    canSetDefault: false,
    defaultPreset: null,
    initialPresets: null,
    snapshot: () => ({})
  })
  try {
    await mounted[0]()
    assert.deepEqual(requests, ['/api/print-presets'])
    assert.equal(state.presets.value.length, 0)
  } finally {
    scope.stop()
  }
})
