// 未保存提示：切换分块、离开路由、关闭/刷新页面时，如有未保存修改先确认。
import { onBeforeUnmount, onMounted } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { showConfirmDialog } from '../utils/ui/messageBox'

export const UNSAVED_MESSAGE = '当前分块有未保存的修改，离开后修改将丢失。确定放弃修改吗？'

/** 默认确认框：确认返回 true，取消/关闭返回 false。 */
export const confirmDiscard = async (text = UNSAVED_MESSAGE) => {
  try {
    await showConfirmDialog(text, '放弃未保存的修改？', { type: 'warning', confirmButtonText: '放弃修改', cancelButtonText: '继续编辑' })
    return true
  } catch {
    return false
  }
}

/**
 * 纯逻辑部分（便于测试）：isDirty() 为真时调用 confirm()；beforeUnload 设置 returnValue 让浏览器弹原生提示。
 */
export const createUnsavedGuard = ({ isDirty, confirm = confirmDiscard }) => ({
  async allowLeave () {
    if (!isDirty()) return true
    return Boolean(await confirm())
  },
  beforeUnload (event) {
    if (!isDirty()) return undefined
    event.preventDefault()
    event.returnValue = ''
    return ''
  }
})

/** 组件内使用：注册路由离开守卫与 beforeunload；返回 guard 供切换分块时调用 allowLeave()。 */
export function useUnsavedGuard (isDirty, options = {}) {
  const guard = createUnsavedGuard({ isDirty, ...options })
  onBeforeRouteLeave(() => guard.allowLeave())
  const handler = (event) => guard.beforeUnload(event)
  onMounted(() => window.addEventListener('beforeunload', handler))
  onBeforeUnmount(() => window.removeEventListener('beforeunload', handler))
  return guard
}
