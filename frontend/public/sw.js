/* CUPS 打印 PWA 壳 Service Worker（经典脚本，不用 importScripts / eval） */
// 发布新壳时换版本号（构建时可注入 git sha），旧缓存会在 activate 清掉
const CACHE_VERSION = 'v1'
const CACHE_NAME = `cups-shell-${CACHE_VERSION}`

const SHELL_FILES = [
  '/',
  '/index.html',
  '/manifest.json',
  '/icons/icon-192.png'
]
const SAME_ORIGIN = self.location.origin
const OFFLINE_TEXT = '无法连接 cups-web 服务器'

self.addEventListener('install', event => {
  // 预缓存失败不阻塞安装，缺的壳资源下次访问再补
  event.waitUntil(
    caches.open(CACHE_NAME)
      .then(cache => cache.addAll(SHELL_FILES))
      .catch(() => {})
  )
})

self.addEventListener('activate', event => {
  event.waitUntil(
    caches.keys()
      .then(keys => Promise.all(keys.filter(key => key !== CACHE_NAME).map(key => caches.delete(key))))
      .then(() => self.clients.claim())
  )
})

// 页面提示新版本后发 SKIP_WAITING，这里才跳过等待，避免新旧 SW 混用同一页面
self.addEventListener('message', event => {
  const data = event.data
  if (data === 'SKIP_WAITING' || (data && data.type === 'SKIP_WAITING')) self.skipWaiting()
})

self.addEventListener('fetch', event => {
  const request = event.request
  if (request.method !== 'GET') return

  const url = new URL(request.url)
  if (url.origin !== SAME_ORIGIN) return

  // /api/ 只走网络，不缓存、不回退
  if (url.pathname.startsWith('/api/')) return

  if (request.mode === 'navigate') {
    event.respondWith(networkFirstShell(request))
    return
  }

  // 静态资源走 Cache-First
  if (url.pathname.startsWith('/assets/') || url.pathname.startsWith('/icons/') || url.pathname === '/manifest.json') {
    event.respondWith(cacheFirst(request))
  }
  // 其他请求直接交给浏览器
})

async function networkFirstShell(request) {
  try {
    const response = await fetch(request)
    if (response.ok && response.type === 'basic') {
      const cache = await caches.open(CACHE_NAME)
      // 拿到最新壳就更新，离线时回退用
      await cache.put('/index.html', response.clone())
    }
    return response
  } catch (error) {
    const cache = await caches.open(CACHE_NAME)
    const cached = (await cache.match('/index.html')) || (await cache.match('/'))
    if (cached) return cached
    return new Response(OFFLINE_TEXT, {
      status: 503,
      statusText: 'Offline',
      headers: { 'Content-Type': 'text/plain; charset=utf-8' }
    })
  }
}

async function cacheFirst(request) {
  const cache = await caches.open(CACHE_NAME)
  const cached = await cache.match(request)
  if (cached) return cached
  const response = await fetch(request)
  // 只缓存状态 200 的同源响应
  if (response.status === 200 && response.type === 'basic') {
    await cache.put(request, response.clone())
  }
  return response
}
