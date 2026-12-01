import { describe, expect, it, vi } from 'vitest'
import { authGuard, createAuthGuard, resolveAuthRedirect } from '../../src/router/guard'

const storageWith = (values) => ({ getItem: key => (key in values ? values[key] : null) })

describe('resolveAuthRedirect', () => {
  it('未登录访问业务页跳转登录页', () => {
    expect(resolveAuthRedirect({ path: '/dashboard/home', meta: {} }, storageWith({}))).toBe('/login')
  })

  it('未登录访问登录页放行', () => {
    expect(resolveAuthRedirect({ path: '/login', meta: {} }, storageWith({}))).toBeNull()
  })

  it('已登录访问登录页回首页', () => {
    expect(resolveAuthRedirect({ path: '/login', meta: {} }, storageWith({ token: 't' }))).toBe('/dashboard/home')
  })

  it('adminOnly 页面只看角色，不再看用户名', () => {
    const to = { path: '/emby', meta: { adminOnly: true } }
    expect(resolveAuthRedirect(to, storageWith({ token: 't', user_role: 'user' }))).toBe('/dashboard/home')
    expect(resolveAuthRedirect(to, storageWith({ token: 't', user_role: 'admin' }))).toBeNull()
    // 用户名叫 admin 但角色不是管理员：拒绝；改名后的管理员：放行
    expect(resolveAuthRedirect(to, storageWith({ token: 't', user_name: 'admin' }))).toBe('/dashboard/home')
    expect(resolveAuthRedirect(to, storageWith({ token: 't', user_name: 'ops', user_role: 'admin' }))).toBeNull()
    expect(resolveAuthRedirect(to, storageWith({ token: 't', user_role: 'root' }))).toBe('/dashboard/home')
  })

  it('路由缺少 meta 时不报错', () => {
    expect(resolveAuthRedirect({ path: '/dashboard/home' }, storageWith({ token: 't' }))).toBeNull()
  })
})

describe('authGuard', () => {
  it('读取 localStorage 并调用 next', () => {
    localStorage.clear()
    const next = vi.fn()
    authGuard({ path: '/dashboard/home', meta: {} }, {}, next)
    expect(next).toHaveBeenCalledWith('/login')

    localStorage.setItem('token', 't')
    const allow = vi.fn()
    authGuard({ path: '/dashboard/home', meta: {} }, {}, allow)
    expect(allow).toHaveBeenCalledWith()
    localStorage.clear()
  })
})

const memoryStorage = (values = {}) => {
  const data = { ...values }
  return { getItem: key => (key in data ? data[key] : null), setItem: (key, value) => { data[key] = String(value) }, removeItem: key => { delete data[key] }, data }
}

describe('createAuthGuard', () => {
  it('升级前登录的会话没有角色：先读一次用户信息补齐，再判断 adminOnly', async () => {
    const storage = memoryStorage({ token: 't' })
    const fetchInfo = vi.fn().mockResolvedValue({ data: { data: { id: 1, name: 'admin', role: 'admin' } } })
    const guard = createAuthGuard(fetchInfo, storage)
    expect(await guard({ path: '/dashboard/emby-management', meta: { adminOnly: true } })).toBe(true)
    expect(storage.data.user_role).toBe('admin')
    expect(await guard({ path: '/dashboard/settings', meta: { adminOnly: true } })).toBe(true)
    expect(fetchInfo).toHaveBeenCalledTimes(1)
  })

  it('读取失败或普通用户：adminOnly 回首页，普通页面放行', async () => {
    const failing = createAuthGuard(vi.fn().mockRejectedValue(new Error('boom')), memoryStorage({ token: 't' }))
    expect(await failing({ path: '/dashboard/settings', meta: { adminOnly: true } })).toBe('/dashboard/home')
    const storage = memoryStorage({ token: 't' })
    const user = createAuthGuard(vi.fn().mockResolvedValue({ data: { data: { role: 'user' } } }), storage)
    expect(await user({ path: '/dashboard/settings', meta: { adminOnly: true } })).toBe('/dashboard/home')
    expect(await user({ path: '/dashboard/files', meta: {} })).toBe(true)
  })

  it('未登录不请求用户信息', async () => {
    const fetchInfo = vi.fn()
    const guard = createAuthGuard(fetchInfo, memoryStorage())
    expect(await guard({ path: '/dashboard/home', meta: {} })).toBe('/login')
    expect(await guard({ path: '/login', meta: {} })).toBe(true)
    expect(fetchInfo).not.toHaveBeenCalled()
  })
})
