import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NDialogProvider, NMessageProvider } from 'naive-ui'

const nav = vi.hoisted(() => ({ push: vi.fn(), route: { path: '/dashboard/system-logs', query: {}, meta: { title: '系统日志' } } }))
vi.mock('vue-router', () => ({ useRoute: () => nav.route, useRouter: () => ({ push: nav.push }) }))
vi.mock('../../src/views/dashboard/SystemLogs.vue', () => ({ default: { render: () => null } }))
vi.mock('../../src/components/dashboard/PlaybackRecordsDrawer.vue', () => ({ default: { render: () => null } }))
vi.mock('../../src/utils/api/auth', () => ({ logout: vi.fn(), changePassword: vi.fn(), MUST_CHANGE_PASSWORD_KEY: 'must_change_password' }))

const { default: Dashboard } = await import('../../src/views/Dashboard.vue')
const { clearUserRole, setUserRole } = await import('../../src/utils/auth/role')

const mountDashboard = async () => {
  const Host = defineComponent({ render: () => h(NDialogProvider, null, { default: () => h(NMessageProvider, null, { default: () => h(Dashboard) }) }) })
  const wrapper = mount(Host, { global: { stubs: { 'router-view': true, RouterView: true } } })
  await flushPromises()
  return wrapper
}

describe('Dashboard 侧栏', () => {
  beforeEach(() => {
    localStorage.clear()
    nav.push.mockClear()
  })

  it('五组菜单，系统日志在“系统”组并高亮，点击菜单跳转', async () => {
    setUserRole('admin')
    const wrapper = await mountDashboard()
    const text = wrapper.find('[data-testid="sidebar"]').text()
    for (const title of ['总览', '媒体整理', '115 与分享', 'STRM 与 Emby', '系统', '系统日志']) expect(text).toContain(title)
    expect(wrapper.text()).toContain('系统')
    const taskButton = wrapper.findAll('button[aria-label="任务中心"]')[0]
    await taskButton.trigger('click')
    expect(nav.push).toHaveBeenCalledWith('/dashboard/tasks')
    wrapper.unmount()
  })

  it('普通用户角色看不到管理员菜单（Emby、系统设置、系统日志、网络测试、缓存管理）与顶栏日志按钮', async () => {
    setUserRole('user')
    const wrapper = await mountDashboard()
    const text = wrapper.find('[data-testid="sidebar"]').text()
    for (const label of ['Emby 管理', 'Emby 监控', '系统设置', '系统日志', '网络测试', '缓存管理']) expect(text).not.toContain(label)
    for (const label of ['任务中心', '文件', 'STRM 输出']) expect(text).toContain(label)
    expect(wrapper.find('button[aria-label="查看系统日志"]').exists()).toBe(false)
    clearUserRole()
    wrapper.unmount()
  })

  it('管理员可见顶栏日志按钮；状态卡按 /api/system/status 显示，接口失败变红', async () => {
    setUserRole('admin')
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ data: { checks: { postgres: { status: 'ok' }, redis: { status: 'error' } }, accounts: [] } }) })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = await mountDashboard()
    await flushPromises()
    expect(wrapper.find('button[aria-label="查看系统日志"]').exists()).toBe(true)
    const card = wrapper.find('[data-testid="system-status-card"]')
    expect(fetchMock).toHaveBeenCalledWith('/api/system/status', expect.anything())
    expect(card.attributes('data-level')).toBe('error')
    expect(card.text()).toContain('Redis 不可用')
    vi.unstubAllGlobals()
    clearUserRole()
    wrapper.unmount()
  })

  it('仍是初始密码时登录后强制弹出修改密码', async () => {
    localStorage.setItem('must_change_password', '1')
    const wrapper = await mountDashboard()
    expect(document.body.querySelector('[data-testid="change-password-dialog"]')).not.toBeNull()
    wrapper.unmount()
  })

  it('折叠状态写入 localStorage，重新挂载后保持', async () => {
    const wrapper = await mountDashboard()
    const sidebar = () => wrapper.find('[data-testid="sidebar"]')
    expect(sidebar().classes()).not.toContain('lg:w-[4.75rem]')
    await wrapper.find('[data-testid="sidebar-toggle"]').trigger('click')
    expect(sidebar().classes()).toContain('lg:w-[4.75rem]')
    expect(localStorage.getItem('easy-strm:sidebar-collapsed')).toBe('1')
    wrapper.unmount()

    const again = await mountDashboard()
    expect(again.find('[data-testid="sidebar"]').classes()).toContain('lg:w-[4.75rem]')
    await again.find('[data-testid="sidebar-toggle"]').trigger('click')
    expect(localStorage.getItem('easy-strm:sidebar-collapsed')).toBe('0')
    again.unmount()
  })
})
