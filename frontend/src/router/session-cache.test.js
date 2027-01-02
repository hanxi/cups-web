import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

// 路由模块直接依赖 .vue 组件，这里剥掉 import 后用轻量 router stub 只验证
// /api/session 的共享缓存语义（App 首屏与路由守卫共用一次请求）。
const source = readFileSync(new URL('./index.js', import.meta.url), 'utf8')
const code = source
  .replace(/^import .*$/gm, '')
  .replace(/export function /g, 'function ')
  .replace(/export default router\s*$/, '')
  + '\n;({ loadSession, clearSessionCache, updateSessionCache, getCachedSession })'

function loadRouterModule(fetchImpl) {
  const fetchCalls = []
  const api = runInNewContext(code, {
    fetch: async (url, options) => {
      fetchCalls.push({ url, options })
      return fetchImpl(url, options)
    },
    createRouter: () => ({ beforeEach() {}, isReady: async () => {}, push: async () => {} }),
    createWebHashHistory: () => ({}),
    capabilities: {},
    LoginView: {},
    PrintView: {},
    AdminView: {}
  })
  return { api, fetchCalls }
}

test('route guard and app share one in-flight /api/session request and cache the result', async () => {
  let resolveFetch
  const { api, fetchCalls } = loadRouterModule(() => new Promise(resolve => { resolveFetch = resolve }))
  const first = api.loadSession()
  const second = api.loadSession()
  assert.equal(fetchCalls.length, 1)
  assert.equal(fetchCalls[0].url, '/api/session')
  resolveFetch({ ok: true, json: async () => ({ username: 'alice', role: 'user' }) })
  const [a, b] = await Promise.all([first, second])
  assert.deepEqual(a, { username: 'alice', role: 'user' })
  assert.equal(b, a)
  const third = await api.loadSession()
  assert.equal(third, a)
  assert.equal(fetchCalls.length, 1)
})

test('force reload after login replaces the cached session and late stale responses cannot win', async () => {
  const resolvers = []
  const { api, fetchCalls } = loadRouterModule(() => new Promise(resolve => { resolvers.push(resolve) }))
  const stale = api.loadSession()
  const fresh = api.loadSession({ force: true })
  assert.equal(fetchCalls.length, 2)
  resolvers[1]({ ok: true, json: async () => ({ username: 'alice' }) })
  assert.deepEqual(await fresh, { username: 'alice' })
  resolvers[0]({ ok: false })
  await stale
  assert.deepEqual(api.getCachedSession(), { username: 'alice' })
  const again = await api.loadSession()
  assert.deepEqual(again, { username: 'alice' })
  assert.equal(fetchCalls.length, 2)
})

test('logout clears the cache so the next check fetches again', async () => {
  let calls = 0
  const { api, fetchCalls } = loadRouterModule(async () => {
    calls += 1
    return calls === 1
      ? { ok: true, json: async () => ({ username: 'alice' }) }
      : { ok: false }
  })
  assert.deepEqual(await api.loadSession(), { username: 'alice' })
  api.clearSessionCache()
  assert.equal(api.getCachedSession(), null)
  assert.equal(await api.loadSession(), null)
  assert.equal(fetchCalls.length, 2)
})
