// 用 URL 查询参数（如 ?section= / ?tab=）选择页面内的分块，并在切换前检查未保存修改。
// 当前分块组件通过 dirty-change 事件上报 setDirty(true/false)。
import { computed, ref } from 'vue'
import { onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { useUnsavedGuard } from './useUnsavedGuard'

export function useQuerySection (queryKey, resolve, options = {}) {
  const route = useRoute()
  const router = useRouter()
  const current = computed(() => resolve(route.query[queryKey]))
  const dirty = ref(false)
  const guard = useUnsavedGuard(() => dirty.value, options)

  onBeforeRouteUpdate(async (to) => {
    const next = resolve(to.query[queryKey])
    if (next === current.value) return true
    if (dirty.value && !(await guard.allowLeave())) return false
    dirty.value = false
    return true
  })

  /** 切换分块；extraQuery 为目标分块自己的参数。 */
  const select = (name, extraQuery = {}) => {
    if (name === current.value && !Object.keys(extraQuery).length) return
    router.push({ path: route.path, query: { ...extraQuery, [queryKey]: name } })
  }
  const setDirty = (value) => { dirty.value = Boolean(value) }
  return { current, dirty, select, setDirty, guard }
}
