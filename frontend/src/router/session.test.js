import assert from 'node:assert/strict'
import test from 'node:test'
import { createMemoryHistory, createRouter } from 'vue-router'
import { navigateAfterSessionLoad } from './session.js'

function makeRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', redirect: '/login' },
      { path: '/login', name: 'login', component: {} },
      { path: '/print', name: 'print', component: {} }
    ]
  })
}

const guest = { username: 'guest', role: 'user' }
const user = { username: 'alice', role: 'user' }
const admin = { username: 'admin', role: 'admin' }
const localLogin = '/login?local=1'
const oidcError = '/login?oidc_error=access_denied'

for (const [session, initial, expected] of [
  [guest, localLogin, localLogin],
  [guest, oidcError, oidcError],
  [guest, '/', '/print'],
  [guest, '/login', '/print'],
  [guest, '/login?local=0', '/print'],
  [null, localLogin, localLogin],
  [null, oidcError, oidcError],
  [null, '/print', '/login'],
  [user, oidcError, '/print'],
  [admin, localLogin, '/print']
]) {
  test(`initial session ${session?.username ?? 'anonymous'} on ${initial} lands on ${expected}`, async () => {
    const router = makeRouter()
    // Simulate a session response arriving before the first navigation completes.
    const sessionNavigation = navigateAfterSessionLoad(router, session)
    await router.push(initial)
    await sessionNavigation
    assert.equal(router.currentRoute.value.fullPath, expected)
  })
}

test('successful local login replaces the guest session on the fallback page', async () => {
  const router = makeRouter()
  await router.push(localLogin)
  await navigateAfterSessionLoad(router, guest)
  assert.equal(router.currentRoute.value.fullPath, localLogin)
  await navigateAfterSessionLoad(router, admin)
  assert.equal(router.currentRoute.value.fullPath, '/print')
})
