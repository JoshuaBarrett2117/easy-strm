import { describe, expect, it, vi } from 'vitest'
import { fetchSystemStatus, summarizeSystemStatus } from '../../src/utils/systemStatus'

const healthy = { checks: { postgres: { status: 'ok' }, redis: { status: 'ok' } }, accounts: [{ id: 2, name: '主号', ok: true }] }

describe('侧栏状态卡', () => {
  it('全部正常为绿色', () => {
    expect(summarizeSystemStatus(healthy)).toMatchObject({ level: 'ok' })
  })
  it('Redis 断开变红', () => {
    const data = { ...healthy, checks: { postgres: { status: 'ok' }, redis: { status: 'error' } } }
    expect(summarizeSystemStatus(data)).toMatchObject({ level: 'error', detail: 'Redis 不可用' })
  })
  it('115 账号异常为黄色', () => {
    const data = { ...healthy, accounts: [{ id: 3, name: '小号', ok: false }] }
    expect(summarizeSystemStatus(data)).toMatchObject({ level: 'warn' })
  })
  it('接口失败（含 Redis 断开导致的 401）变红且不跳转登录', async () => {
    const fetchImpl = vi.fn().mockResolvedValue({ ok: false, status: 401 })
    const result = await fetchSystemStatus(fetchImpl, { getItem: () => 'tok' })
    expect(fetchImpl.mock.calls[0][1].headers.Authorization).toBe('Bearer tok')
    expect(summarizeSystemStatus(result.data, result.failure)).toMatchObject({ level: 'error' })
    const offline = await fetchSystemStatus(vi.fn().mockRejectedValue(new Error('x')), { getItem: () => null })
    expect(offline.failure).toBe('无法连接后端')
  })
  it('正常响应取 data', async () => {
    const fetchImpl = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ data: healthy }) })
    expect((await fetchSystemStatus(fetchImpl, { getItem: () => null })).data).toEqual(healthy)
  })
})
