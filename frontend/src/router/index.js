import { createRouter, createWebHashHistory } from 'vue-router'
import { capabilities } from '../utils/auth-config.js'
import LoginView from '../views/LoginView.vue'
import PrintView from '../views/PrintView.vue'
import AdminView from '../views/AdminView.vue'

const routes = [
  { path: '/', redirect: '/login' },
  { path: '/login', name: 'login', component: LoginView, meta: { requiresAuth: false } },
  { path: '/print', name: 'print', component: PrintView, meta: { requiresAuth: true } },
  { path: '/admin', name: 'admin', component: AdminView, meta: { requiresAuth: true, requiresAdmin: true } },
  {
    path: '/admin/fonts',
    name: 'fonts',
    component: () => import('../views/FontsView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true }
  },
  {
    path: '/admin/drivers',
    name: 'drivers',
    component: () => import('../views/DriversView.vue'),
    meta: { requiresAuth: true, requiresAdmin: true }
  },
  {
    path: '/scheduled',
    name: 'scheduled',
    component: () => import('../views/ScheduledView.vue'),
    meta: { requiresAuth: true }
  },
  {
    path: '/scan',
    name: 'scan',
    component: () => import('../views/ScanView.vue'),
    meta: { requiresAuth: true }
  },
  {
    path: '/passkeys',
    name: 'passkeys',
    component: () => import('../views/PasskeysView.vue'),
    meta: { requiresAuth: true }
  },
  {
    path: '/admin/api-keys',
    name: 'api-keys',
    component: () => import('../views/ApiKeysView.vue'),
    meta: { requiresAuth: true }
  }
]

const router = createRouter({
  history: createWebHashHistory(),
  routes
})

// 缓存 session 信息，避免每次路由切换都请求 API
let cachedSession = null
let sessionChecked = false
let sessionPromise = null
// 每次清空/强制刷新缓存都递增，晚到的旧响应不能覆盖新状态。
let sessionGeneration = 0

// 提供方法清除缓存（登出时调用）
export function clearSessionCache() {
  cachedSession = null
  sessionChecked = false
  sessionPromise = null
  sessionGeneration += 1
}

// 提供方法更新缓存（登录成功时调用）
export function updateSessionCache(session) {
  cachedSession = session
  sessionChecked = true
  sessionPromise = null
  sessionGeneration += 1
}

// 提供方法获取缓存的 session
export function getCachedSession() {
  return cachedSession
}

// 首屏（App.vue）与路由守卫共用同一次 /api/session 请求：查过就直接复用缓存，
// 正在查则复用同一个 promise，避免两边各发一次。force=true 用于登录后刷新。
export function loadSession({ force = false } = {}) {
  if (force) clearSessionCache()
  if (sessionChecked) return Promise.resolve(cachedSession)
  if (!sessionPromise) {
    const generation = sessionGeneration
    sessionPromise = fetch('/api/session', { credentials: 'include' })
      .then(async resp => {
        const data = resp.ok ? await resp.json() : null
        if (generation !== sessionGeneration) return cachedSession
        cachedSession = data
        sessionChecked = true
        return data
      })
      .catch(() => {
        if (generation !== sessionGeneration) return cachedSession
        cachedSession = null
        sessionChecked = true
        return null
      })
      .finally(() => {
        if (generation === sessionGeneration) sessionPromise = null
      })
  }
  return sessionPromise
}

router.beforeEach(async (to, from, next) => {
  // 不需要认证的路由直接放行
  if (to.meta.requiresAuth === false) {
    next()
    return
  }

  // 检查 session
  if (!sessionChecked) {
    await loadSession()
  }

  // 未登录，跳转到登录页
  if (!cachedSession) {
    if (to.path !== '/login') {
      next('/login')
    } else {
      next()
    }
    return
  }

  const required = { scheduled: 'scheduledPrinting', drivers: 'driverManagement', scan: 'scanning' }[to.name]
  if (required && !capabilities[required]) return next('/print')

  if (to.name === 'api-keys' && cachedSession.username === 'guest') return next('/print')
  if (to.name === 'admin' && cachedSession.role !== 'admin') {
    return next(cachedSession.username === 'guest' ? '/print' : { name: 'api-keys' })
  }

  // 需要管理员权限但不是管理员
  if (to.meta.requiresAdmin && cachedSession.role !== 'admin') {
    next('/print')
    return
  }

  next()
})

export default router
