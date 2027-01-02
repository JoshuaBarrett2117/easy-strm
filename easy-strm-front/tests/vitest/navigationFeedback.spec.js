import { describe, expect, it, vi } from 'vitest'
import { isChunkLoadError, pageTitle, reloadForChunkError } from '../../src/router/navigationFeedback'

const memoryStorage = () => {
  const data = new Map()
  return { getItem: key => (data.has(key) ? data.get(key) : null), setItem: (key, value) => data.set(key, String(value)) }
}

describe('路由反馈', () => {
  it('识别各浏览器的动态 chunk 加载失败', () => {
    expect(isChunkLoadError(new TypeError('Failed to fetch dynamically imported module: https://x/assets/A-1.js'))).toBe(true)
    expect(isChunkLoadError(new Error('error loading dynamically imported module'))).toBe(true)
    expect(isChunkLoadError(new Error('Importing a module script failed.'))).toBe(true)
    expect(isChunkLoadError(new Error('Request failed with status code 500'))).toBe(false)
  })

  it('页面标题带产品名，没有 meta.title 时只显示产品名', () => {
    expect(pageTitle({ meta: { title: '任务中心' } })).toBe('任务中心 · Easy Stream')
    expect(pageTitle({ meta: {} })).toBe('Easy Stream')
  })

  it('chunk 失败时跳到目标页，15 秒内不重复刷新（防循环）', () => {
    const storage = memoryStorage()
    const location = { assign: vi.fn(), reload: vi.fn() }
    expect(reloadForChunkError({ target: '/dashboard/tasks', storage, now: 100000, location })).toBe(true)
    expect(location.assign).toHaveBeenCalledWith('/dashboard/tasks')
    expect(reloadForChunkError({ storage, now: 105000, location })).toBe(false)
    expect(location.reload).not.toHaveBeenCalled()
    expect(reloadForChunkError({ storage, now: 120001, location })).toBe(true)
    expect(location.reload).toHaveBeenCalledTimes(1)
  })
})
