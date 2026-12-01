import { onBeforeUnmount, onMounted, ref } from 'vue'

// 窄屏断点：与 Tailwind md(768px) 一致，<768px 时表格页改用卡片视图。
export const MOBILE_QUERY = '(max-width: 767px)'

const matches = () => typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia(MOBILE_QUERY).matches

/**
 * 当前视口是否为窄屏（<768px）；随窗口尺寸变化更新，组件卸载时解除监听。
 */
export function useIsMobile() {
  const isMobile = ref(matches())
  let media = null
  const update = () => { isMobile.value = matches() }
  onMounted(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    media = window.matchMedia(MOBILE_QUERY)
    update()
    media.addEventListener?.('change', update)
  })
  onBeforeUnmount(() => { media?.removeEventListener?.('change', update) })
  return isMobile
}
