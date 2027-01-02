// 公开配置（自定义 CSS / 访客模式 / 上传预处理可用性 / 版本 / 登录方式）合并为
// 一次 GET /api/public-settings。首屏 main.js、App.vue、LoginView、PrintView 共用
// 同一份响应与在途请求，避免同一份公开配置被重复拉取。
//
// 缓存的是成功响应；请求失败不缓存，下一次调用会重试。
let cachedSettings = null
let pendingRequest = null

export function loadPublicSettings({ force = false } = {}) {
  if (force) clearPublicSettingsCache()
  if (cachedSettings) return Promise.resolve(cachedSettings)
  if (!pendingRequest) {
    pendingRequest = fetch('/api/public-settings', {
      credentials: 'include',
      signal: AbortSignal.timeout?.(8000)
    })
      .then(async resp => {
        if (!resp.ok) throw new Error(`public settings request failed: ${resp.status}`)
        const data = await resp.json()
        cachedSettings = data
        return data
      })
      .finally(() => {
        pendingRequest = null
      })
  }
  return pendingRequest
}

export function clearPublicSettingsCache() {
  cachedSettings = null
  pendingRequest = null
}
