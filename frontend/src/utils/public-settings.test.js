import { test } from 'node:test'
import assert from 'node:assert/strict'
import { clearPublicSettingsCache, loadPublicSettings } from './public-settings.js'
import { capabilities, fetchAuthConfig } from './auth-config.js'

function stubFetch(handler) {
  const original = globalThis.fetch
  const calls = []
  globalThis.fetch = async (url, options) => {
    calls.push({ url, options })
    return handler(url, options)
  }
  return {
    calls,
    restore() {
      globalThis.fetch = original
    }
  }
}

test('public settings are fetched once and shared by concurrent and later callers', async () => {
  clearPublicSettingsCache()
  const payload = { version: 'v1.2.3', customCss: 'body{}', preprocessAvailable: true, authConfig: {} }
  const stub = stubFetch(async () => new Response(JSON.stringify(payload), { status: 200 }))
  try {
    const [first, second] = await Promise.all([loadPublicSettings(), loadPublicSettings()])
    const third = await loadPublicSettings()
    assert.equal(stub.calls.length, 1)
    assert.equal(stub.calls[0].url, '/api/public-settings')
    assert.deepEqual(first, payload)
    assert.equal(second, first)
    assert.equal(third, first)
  } finally {
    stub.restore()
    clearPublicSettingsCache()
  }
})

test('failed public settings requests are not cached', async () => {
  clearPublicSettingsCache()
  let calls = 0
  const stub = stubFetch(async () => {
    calls += 1
    return calls === 1
      ? new Response('unavailable', { status: 503 })
      : new Response(JSON.stringify({ version: 'dev' }), { status: 200 })
  })
  try {
    await assert.rejects(loadPublicSettings())
    const retried = await loadPublicSettings()
    assert.equal(calls, 2)
    assert.equal(retried.version, 'dev')
  } finally {
    stub.restore()
    clearPublicSettingsCache()
  }
})

test('auth config and capabilities come from the shared public settings response', async () => {
  clearPublicSettingsCache()
  const payload = {
    version: 'v9',
    authConfig: {
      passkeyEnabled: true,
      oidcEnabled: true,
      localLogin: 'admin-only',
      oidcButtonText: 'Company SSO',
      localDevices: false,
      capabilities: { nativeConversion: true, scheduledPrinting: true, scanning: false, driverManagement: true }
    }
  }
  const stub = stubFetch(async () => new Response(JSON.stringify(payload), { status: 200 }))
  try {
    const first = await fetchAuthConfig()
    const second = await fetchAuthConfig()
    assert.equal(stub.calls.length, 1)
    assert.equal(stub.calls[0].url, '/api/public-settings')
    assert.deepEqual(first, {
      passkeyEnabled: true,
      oidcEnabled: true,
      localLogin: 'admin-only',
      oidcButtonText: 'Company SSO',
      localDevices: false
    })
    assert.deepEqual(second, first)
    assert.equal(capabilities.nativeConversion, true)
    assert.equal(capabilities.scheduledPrinting, true)
    assert.equal(capabilities.scanning, false)
    assert.equal(capabilities.driverManagement, true)
  } finally {
    stub.restore()
    clearPublicSettingsCache()
  }
})
