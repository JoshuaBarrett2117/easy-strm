import { describe, expect, it } from 'vitest'
import { createErrorDeduper, REQUEST_ERROR_WINDOW_MS, SAME_ERROR_WINDOW_MS } from '../../src/utils/ui/feedback'

describe('错误提示去重', () => {
  it('拦截器弹过请求错误后，组件紧接着的通用错误不再重复', () => {
    let t = 1000
    const d = createErrorDeduper(() => t)
    expect(d.shouldShow('TMDB API Key 未配置', { fromRequest: true })).toBe(true)
    d.markRequestError()
    t += 5
    expect(d.shouldShow('TMDB 搜索失败')).toBe(false)
    t += REQUEST_ERROR_WINDOW_MS
    expect(d.shouldShow('另一个无关错误')).toBe(true)
  })

  it('相同文案短时间内只弹一次，过了窗口再弹', () => {
    let t = 0
    const d = createErrorDeduper(() => t)
    expect(d.shouldShow('加载失败')).toBe(true)
    t += 100
    expect(d.shouldShow('加载失败')).toBe(false)
    t += SAME_ERROR_WINDOW_MS
    expect(d.shouldShow('加载失败')).toBe(true)
  })
})
