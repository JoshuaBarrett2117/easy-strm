import { describe, expect, it, vi } from 'vitest'
import { clearUserRole, currentRole, ensureUserRole, getUserRole, isAdmin, setUserRole } from '../../src/utils/auth/role'

const memoryStorage = (values = {}) => {
  const data = { ...values }
  return { getItem: key => (key in data ? data[key] : null), setItem: (key, value) => { data[key] = String(value) }, removeItem: key => { delete data[key] }, data }
}

describe('用户角色', () => {
  it('只认 admin，未知角色视为普通用户', () => {
    expect(getUserRole(memoryStorage({ user_role: 'admin' }))).toBe('admin')
    expect(getUserRole(memoryStorage({ user_role: 'root' }))).toBe('user')
    expect(getUserRole(memoryStorage())).toBe('')
    expect(isAdmin(memoryStorage({ user_name: 'admin' }))).toBe(false)
  })

  it('设置与清除同步更新响应式角色', () => {
    const storage = memoryStorage()
    setUserRole('admin', storage)
    expect(storage.data.user_role).toBe('admin')
    expect(currentRole.value).toBe('admin')
    setUserRole(undefined, storage)
    expect(currentRole.value).toBe('user')
    clearUserRole(storage)
    expect(storage.data.user_role).toBeUndefined()
    expect(currentRole.value).toBe('')
  })

  it('ensureUserRole：已有角色不请求，并发只请求一次，失败返回空', async () => {
    const fetchInfo = vi.fn().mockResolvedValue({ data: { data: { role: 'admin' } } })
    expect(await ensureUserRole(fetchInfo, memoryStorage({ token: 't', user_role: 'user' }))).toBe('user')
    expect(fetchInfo).not.toHaveBeenCalled()
    const storage = memoryStorage({ token: 't' })
    const [a, b] = await Promise.all([ensureUserRole(fetchInfo, storage), ensureUserRole(fetchInfo, storage)])
    expect([a, b]).toEqual(['admin', 'admin'])
    expect(fetchInfo).toHaveBeenCalledTimes(1)
    expect(await ensureUserRole(vi.fn().mockRejectedValue(new Error('x')), memoryStorage({ token: 't' }))).toBe('')
    expect(await ensureUserRole(fetchInfo, memoryStorage())).toBe('')
  })
})
