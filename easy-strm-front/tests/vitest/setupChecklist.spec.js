import { describe, expect, it } from 'vitest'
import { buildSetupChecklist, SETUP_STEPS } from '../../src/utils/setupChecklist'

const ok = data => ({ status: 'fulfilled', value: { data: { data } } })
const fail = { status: 'rejected', reason: new Error('x') }

describe('首页快速开始清单', () => {
  it('按 115 → 媒体源 → TMDB → STRM → 定时 → Emby 排序', () => {
    expect(SETUP_STEPS.map(step => step.key)).toEqual(['cloud115', 'source', 'tmdb', 'strm', 'cron', 'emby'])
  })

  it('全部配置好时标记完成', () => {
    const result = buildSetupChecklist(
      { stats: { accounts: { total: 1 }, media_sources: { total: 2 } } },
      { tmdb: ok({ has_key: true }), strm: ok([{ id: 1 }]), cron: ok({ data: [{ id: 1 }], total: 3 }), emby: ok([{ id: 1 }]) }
    )
    expect(result.complete).toBe(true)
    expect(result.doneCount).toBe(6)
    expect(result.nextKey).toBeNull()
  })

  it('未完成项给出下一步，接口失败记为未知而不是未完成', () => {
    const result = buildSetupChecklist(
      { stats: { accounts: { total: 1 }, media_sources: { total: 0 } } },
      { tmdb: fail, strm: ok([]), cron: ok({ data: [], total: 0 }), emby: ok({ data: [] }) }
    )
    const done = Object.fromEntries(result.steps.map(step => [step.key, step.done]))
    expect(done).toEqual({ cloud115: true, source: false, tmdb: null, strm: false, cron: false, emby: false })
    expect(result.nextKey).toBe('source')
    expect(result.complete).toBe(false)
  })

  it('概览未加载时 115 与媒体源为未知', () => {
    const result = buildSetupChecklist(null, {})
    expect(result.steps.every(step => step.done === null)).toBe(true)
    expect(result.nextKey).toBeNull()
  })
})
