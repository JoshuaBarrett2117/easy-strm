// 路由切换反馈：顶部加载条、浏览器标签页标题、发版后旧 chunk 失效时自动刷新（带防循环标记）。

export const APP_NAME = 'Easy Stream'
const RELOAD_KEY = 'easy-strm:chunk-reload-at'
const RELOAD_COOLDOWN_MS = 15000

const CHUNK_ERROR_PATTERNS = [
  /Failed to fetch dynamically imported module/i,
  /error loading dynamically imported module/i,
  /Importing a module script failed/i,
  /Unable to preload CSS/i,
  /Loading (CSS )?chunk [\w-]+ failed/i
]

export const isChunkLoadError = (error) => {
  const text = String(error?.message || error || '')
  return CHUNK_ERROR_PATTERNS.some((pattern) => pattern.test(text))
}

export const pageTitle = (route) => {
  const title = route?.meta?.title
  return title ? `${title} · ${APP_NAME}` : APP_NAME
}

/**
 * 同一会话 15 秒内只自动刷新一次：刷新后还失败（例如服务端真的缺文件）就不再循环，交给页面提示。
 * 返回是否已触发刷新。
 */
export const reloadForChunkError = ({ target, storage = sessionStorage, now = Date.now(), location = window.location } = {}) => {
  let last = 0
  try { last = Number(storage.getItem(RELOAD_KEY)) || 0 } catch { /* 存储不可用时按未刷新处理 */ }
  if (now - last < RELOAD_COOLDOWN_MS) return false
  try { storage.setItem(RELOAD_KEY, String(now)) } catch { /* 忽略 */ }
  if (target) location.assign(target)
  else location.reload()
  return true
}

export const installNavigationFeedback = (router, { loadingBar, message, win = typeof window !== 'undefined' ? window : null } = {}) => {
  router.beforeEach((to, from) => {
    if (to.path !== from.path) loadingBar?.start()
    return true
  })
  router.afterEach((to, from, failure) => {
    if (failure) loadingBar?.error()
    else loadingBar?.finish()
    if (typeof document !== 'undefined') document.title = pageTitle(to)
  })
  router.onError((error, to) => {
    loadingBar?.error()
    if (isChunkLoadError(error)) {
      if (!reloadForChunkError({ target: to?.fullPath })) message?.error('页面资源加载失败，请检查网络后刷新页面')
    }
  })
  win?.addEventListener?.('vite:preloadError', (event) => {
    if (reloadForChunkError()) event.preventDefault?.()
  })
}
