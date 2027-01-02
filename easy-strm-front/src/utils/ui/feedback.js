import { createDiscreteApi } from 'naive-ui'
import { computed, ref } from 'vue'
import { darkTheme } from '../../themeDark'
import { themeOverridesDark, themeOverridesLight } from '../../theme'

/**
 * UI 反馈桥接层(基于 Naive UI 离散 API)
 * 供组件外部代码(如 axios 拦截器)调用 message / dialog / notification / loadingBar
 * 与主题状态联动,深浅色自动切换。
 * App.vue 把这里的 message 注入为 useMessage() 的实现，全站只有一个消息容器。
 */

export const isDarkRef = ref(
  typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
)

export const setDiscreteTheme = (isDark) => {
  isDarkRef.value = isDark
}

const configProviderProps = computed(() => ({
  theme: isDarkRef.value ? darkTheme : null,
  themeOverrides: isDarkRef.value ? themeOverridesDark : themeOverridesLight
}))

const discrete = createDiscreteApi(
  ['message', 'dialog', 'notification', 'loadingBar'],
  { configProviderProps }
)

// 请求失败时全局拦截器先弹出后端原因，组件 catch 里紧接着又弹一条通用文案。
// 拦截器弹过之后的短时间内，组件再弹的错误视为同一次失败，不再重复；相同文案短时间内也只弹一次。
export const REQUEST_ERROR_WINDOW_MS = 800
export const SAME_ERROR_WINDOW_MS = 3000
const silent = { destroy() {}, type: 'error' }

export const createErrorDeduper = (now = () => Date.now()) => {
  let requestErrorAt = -Infinity
  const recent = new Map()
  return {
    markRequestError() { requestErrorAt = now() },
    shouldShow(content, { fromRequest = false } = {}) {
      const at = now()
      if (!fromRequest && at - requestErrorAt < REQUEST_ERROR_WINDOW_MS) return false
      if (typeof content === 'string') {
        const last = recent.get(content)
        if (last !== undefined && at - last < SAME_ERROR_WINDOW_MS) return false
        recent.set(content, at)
        if (recent.size > 50) recent.delete(recent.keys().next().value)
      }
      return true
    }
  }
}

const deduper = createErrorDeduper()

export const message = Object.assign(Object.create(discrete.message), {
  error(content, options) {
    if (!deduper.shouldShow(content)) return silent
    return discrete.message.error(content, options)
  }
})

/** 仅供请求拦截器使用：弹出请求错误并开启去重窗口。 */
export const notifyRequestError = (content) => {
  if (deduper.shouldShow(content, { fromRequest: true })) discrete.message.error(content)
  deduper.markRequestError()
}

export const { dialog, notification, loadingBar } = discrete
