// 公开的登录方式配置：来自 GET /api/public-settings 的 authConfig 字段
// （与 /api/auth/config 返回一致，由 utils/public-settings.js 统一缓存）。
// 请求失败时按「未启用 passkey」处理，保证旧后端或网络异常下登录页仍可用。
import { loadPublicSettings } from './public-settings.js'

const DEFAULT = { passkeyEnabled: false, oidcEnabled: false, localLogin: 'true', oidcButtonText: '', localDevices: true }

// Read once before mounting the shared UI. Never assume the server can
// receive source documents when capability discovery fails.
export const capabilities = {
  nativeConversion: false, scheduledPrinting: false, scanning: false, driverManagement: false
}

export async function fetchAuthConfig() {
  try {
    const data = await loadPublicSettings()
    const config = data?.authConfig || {}
    for (const key of Object.keys(capabilities)) capabilities[key] = config.capabilities?.[key] === true
    return {
      passkeyEnabled: !!config.passkeyEnabled,
      oidcEnabled: !!config.oidcEnabled,
      localLogin: config.localLogin || 'true',
      oidcButtonText: config.oidcButtonText || '',
      localDevices: config.localDevices !== false
    }
  } catch {
    return DEFAULT
  }
}
