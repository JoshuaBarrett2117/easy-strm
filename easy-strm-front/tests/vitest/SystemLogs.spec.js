import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NMessageProvider } from 'naive-ui'

const api = vi.hoisted(() => ({
  getLogFiles: vi.fn(),
  getLogFileContent: vi.fn(),
  getLogConfig: vi.fn(),
  updateLogConfig: vi.fn()
}))
vi.mock('../../src/utils/api/strm', () => api)
const routeState = vi.hoisted(() => ({ route: { path: '/dashboard/home', query: {} } }))
vi.mock('vue-router', () => ({ useRoute: () => routeState.route }))

const { default: SystemLogs } = await import('../../src/views/dashboard/SystemLogs.vue')

const LINES = [
  '[2026-11-25 10:00:01][ERROR][req=req-0001][task=-][module=db][trace=-] 数据库迁移失败',
  '[2026-11-25 10:00:00][INFO][req=-][task=77][module=cron][trace=-] 任务完成',
  'raw stderr line'
].join('\n')

const mountLogs = async () => {
  const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(SystemLogs) }) })
  const wrapper = mount(Host, { attachTo: document.body })
  await flushPromises()
  return wrapper
}

describe('SystemLogs 过滤', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeState.route = { path: '/dashboard/home', query: {} }
    api.getLogFiles.mockResolvedValue({ data: { data: [
      { name: 'info_2026-11-24.log', type: 'info', size: 10 },
      { name: 'info_2026-11-25.log', type: 'info', size: 20 },
      { name: 'debug_2026-11-25.log', type: 'debug', size: 30 }
    ] } })
    api.getLogFileContent.mockResolvedValue({ data: { data: { content: LINES, matched: 3, truncated: false } } })
    api.getLogConfig.mockResolvedValue({ data: { data: { value: 7 } } })
  })

  it('默认打开最新日期的 debug 文件并按级别渲染行', async () => {
    const wrapper = await mountLogs()
    expect(api.getLogFileContent).toHaveBeenCalledWith('debug_2026-11-25.log', 500, { level: '', q: '' })
    const text = wrapper.text()
    expect(text).toContain('数据库迁移失败')
    expect(text).toContain('raw stderr line')
    expect(text).toContain('显示最近 3 条匹配日志')
    wrapper.unmount()
  })

  it('点击 req / task / module 标记按该值重新查询并显示筛选标签', async () => {
    const wrapper = await mountLogs()
    const tokens = wrapper.findAll('.log-token')
    const reqToken = tokens.find(token => token.text().startsWith('req='))
    await reqToken.trigger('click')
    await flushPromises()
    expect(api.getLogFileContent).toHaveBeenLastCalledWith('debug_2026-11-25.log', 500, { level: '', q: 'req=req-0001' })
    expect(wrapper.text()).toContain('筛选：req=req-0001')

    const taskToken = wrapper.findAll('.log-token').find(token => token.text().startsWith('task='))
    await taskToken.trigger('click')
    await flushPromises()
    expect(api.getLogFileContent).toHaveBeenLastCalledWith('debug_2026-11-25.log', 500, { level: '', q: 'task=77' })

    const moduleToken = wrapper.findAll('.log-token').find(token => token.text().includes('[cron]'))
    await moduleToken.trigger('click')
    await flushPromises()
    expect(api.getLogFileContent).toHaveBeenLastCalledWith('debug_2026-11-25.log', 500, { level: '', q: 'module=cron' })
    wrapper.unmount()
  })

  it('无匹配时显示空状态', async () => {
    api.getLogFileContent.mockResolvedValue({ data: { data: { content: '', matched: 0 } } })
    const wrapper = await mountLogs()
    expect(wrapper.text()).toContain('暂无日志内容')
    wrapper.unmount()
  })

  it('作为系统日志页面时用路由 ?q= 预填关键字（任务中心“查看日志”）', async () => {
    routeState.route = { path: '/dashboard/system-logs', query: { q: 'task=share_strm_1' } }
    const wrapper = await mountLogs()
    expect(api.getLogFileContent).toHaveBeenCalledWith('debug_2026-11-25.log', 500, { level: '', q: 'task=share_strm_1' })
    expect(wrapper.text()).toContain('筛选：task=share_strm_1')
    wrapper.unmount()
  })

  it('在弹窗中使用（非日志页路由）时忽略路由 q', async () => {
    routeState.route = { path: '/dashboard/tasks', query: { q: 'task=x' } }
    const wrapper = await mountLogs()
    expect(api.getLogFileContent).toHaveBeenCalledWith('debug_2026-11-25.log', 500, { level: '', q: '' })
    wrapper.unmount()
  })

  it('超过 300 行时改用虚拟滚动，只渲染可见部分', async () => {
    globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} }
    window.matchMedia ||= () => ({ matches: false, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })
    const many = Array.from({ length: 2000 }, (_, i) => `[2026-11-25 10:00:00][INFO][req=-][task=-][module=m][trace=-] 第 ${i} 行`).join('\n')
    api.getLogFileContent.mockResolvedValue({ data: { data: { content: many, matched: 2000, truncated: false } } })
    const wrapper = await mountLogs()
    expect(wrapper.find('[data-testid="system-logs-virtual"]').exists()).toBe(true)
    expect(wrapper.findAll('.log-token').length).toBeLessThan(2000)
    wrapper.unmount()
  })
})
