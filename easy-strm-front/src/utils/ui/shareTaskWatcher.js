import { cancelVisibleTimeout, visibleTimeout } from '../../composables/usePolling.js'

// 终态与 utils/tasks.js TERMINAL_TASK_STATUSES、后端 domain.TerminalTaskStatuses 一致（此处不引入 tasks.js，保持可在 node 测试中直接加载）。
// 批量识别部分成功时原始状态为 partial_success，必须视为结束，否则会一直轮询。
const TERMINAL_STATUSES = ['completed', 'success', 'failed', 'cancelled', 'partial_success', 'partial_failed', 'skipped', 'unknown']

// 每个任务独立轮询，同一任务的重复订阅共享结果，卸载后忽略在途响应。
export function createShareTaskWatcher(fetchTask, onState, onComplete, interval = 1000, onError = () => {}) {
  const watchers = new Map()
  let disposed = false
  const watch = id => {
    if (disposed) return Promise.resolve(null)
    if (watchers.has(id)) return watchers.get(id).promise
    let resolve
    const promise = new Promise(res => { resolve = res })
    const entry = { promise, resolve, timer: null, errors: 0 }
    watchers.set(id, entry)
    const poll = async () => {
      try {
        const task = await fetchTask(id)
        if (disposed) return
        entry.errors = 0
        onState(task)
        if (TERMINAL_STATUSES.includes(task.status)) {
          watchers.delete(id)
          resolve(task)
          onComplete(task)
        } else {
          entry.timer = visibleTimeout(poll, interval)
        }
      } catch (error) {
        if (disposed) return
        if (entry.errors++ === 0) onError(error)
        entry.timer = visibleTimeout(poll, Math.min(interval * entry.errors, 5000))
      }
    }
    void poll()
    return promise
  }
  const dispose = () => {
    disposed = true
    for (const entry of watchers.values()) {
      cancelVisibleTimeout(entry.timer)
      entry.resolve(null)
    }
    watchers.clear()
  }
  return { watch, dispose }
}
