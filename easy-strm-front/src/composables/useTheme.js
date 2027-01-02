import { computed, ref } from 'vue'
import { setDiscreteTheme } from '../utils/ui/feedback'

/**
 * 全局主题状态(深浅双主题)
 * 单例共享:所有组件引用同一个 ref
 * localStorage.theme 为 'dark' / 'light' 时使用用户选择；没有选择过时跟随系统（prefers-color-scheme）。
 */

const THEME_KEY = 'theme'
const hasDom = typeof document !== 'undefined'
const media = hasDom && typeof window.matchMedia === 'function'
  ? window.matchMedia('(prefers-color-scheme: dark)')
  : null

const readStored = () => {
  if (!hasDom) return null
  const value = localStorage.getItem(THEME_KEY)
  return value === 'dark' || value === 'light' ? value : null
}

const storedMode = ref(readStored())
const systemDark = ref(media ? media.matches : true)
const isDark = computed(() => (storedMode.value ? storedMode.value === 'dark' : systemDark.value))

const applyTheme = () => {
  document.documentElement.classList.toggle('dark', isDark.value)
  setDiscreteTheme(isDark.value)
}

if (hasDom) {
  applyTheme()
  media?.addEventListener?.('change', (event) => {
    systemDark.value = event.matches
    if (!storedMode.value) applyTheme()
  })
}

export const useTheme = () => {
  const setThemeMode = (mode) => {
    storedMode.value = mode === 'dark' || mode === 'light' ? mode : null
    if (storedMode.value) localStorage.setItem(THEME_KEY, storedMode.value)
    else localStorage.removeItem(THEME_KEY)
    applyTheme()
  }
  const toggleTheme = () => setThemeMode(isDark.value ? 'light' : 'dark')

  return {
    isDark,
    themeMode: computed(() => storedMode.value || 'system'),
    setThemeMode,
    toggleTheme
  }
}
