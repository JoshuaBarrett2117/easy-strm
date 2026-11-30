import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NDialogProvider, NMessageProvider, NSelect } from 'naive-ui'

const api = vi.hoisted(() => ({
  getUnifiedTaskList: vi.fn(),
  getTaskDetail: vi.fn(),
  cancelTask: vi.fn(),
  resumeTask: vi.fn(),
  batchCancelTasks: vi.fn(),
  batchRetryTasks: vi.fn(),
  cleanupTasks: vi.fn(),
  getTaskTypes: vi.fn()
}))
vi.mock('../../src/utils/api/task', () => api)
vi.mock('../../src/utils/api/emby', () => ({ getEmbyServers: vi.fn().mockResolvedValue({ data: { data: [{ id: 1, name: '家里' }] } }) }))
const confirm = vi.hoisted(() => ({ showConfirmDialog: vi.fn().mockResolvedValue('confirm') }))
vi.mock('../../src/utils/ui/messageBox', () => confirm)
const nav = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn(), route: { path: '/dashboard/tasks', query: {} } }))
vi.mock('vue-router', () => ({ useRoute: () => nav.route, useRouter: () => ({ push: nav.push, replace: nav.replace }) }))

const { default: TaskCenter } = await import('../../src/views/dashboard/TaskCenter.vue')

const TASKS = [
  { task_id: 'strm_run', task_type: 'strm_generate', task_name: 'STRM 运行中', status: 'running', active: true, progress: 30, create_time: '2026-11-25 10:00:00', update_time: '2026-11-25 10:00:05', start_time: '2026-11-25 10:00:01', metadata: {} },
  { task_id: 'strm_fail', task_type: 'strm_generate', task_name: 'STRM 失败', status: 'failed', active: false, retryable: true, failed_item_count: 2, create_time: '2026-11-25 09:00:00', update_time: '2026-11-25 09:01:30', metadata: {} },
  { task_id: 'emby_ok', task_type: 'emby_refresh', task_name: 'Emby 刷新', status: 'success', active: false, retryable: false, create_time: '2026-11-25 08:00:00', update_time: '2026-11-25 08:00:10', metadata: { server_id: 1, server_name: '家里' } }
]
const page = (tasks, extra = {}) => ({
  data: { data: { data: tasks, total: tasks.length, page: 1, page_size: 20, active_count: tasks.filter(task => task.active).length, status_counts: { running: 1, failed: 1, success: 1 }, ...extra } }
})

const mountCenter = async () => {
  const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(NDialogProvider, null, { default: () => h(TaskCenter) }) }) })
  const wrapper = mount(Host, { attachTo: document.body })
  await flushPromises()
  return wrapper
}
const statValue = (wrapper, key) => wrapper.find(`[data-testid="stat-${key}"]`).text()
const rowNames = (wrapper) => wrapper.findAll('[data-testid="task-row-name"]').map(row => row.text())
const lastParams = () => api.getUnifiedTaskList.mock.calls.at(-1)[0]

describe('任务中心', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    nav.route = { path: '/dashboard/tasks', query: {} }
    api.getUnifiedTaskList.mockResolvedValue(page(TASKS))
    api.getTaskTypes.mockRejectedValue(new Error('offline'))
  })
  afterEach(() => {
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('类型筛选覆盖全部后端类型，不只 Emby；页头没有开发备注', async () => {
    const wrapper = await mountCenter()
    const select = wrapper.findAllComponents(NSelect).find(item => item.attributes('data-testid') === 'task-type-filter')
    const values = select.props('options').flatMap(group => group.children.map(option => option.value))
    expect(values).toEqual(expect.arrayContaining(['strm_generate', 'organize', 'share_sync', 'offline_download', 'emby_refresh']))
    expect(values.length).toBeGreaterThan(7)
    expect(wrapper.text()).not.toContain('保留现有任务取消')
    wrapper.unmount()
  })

  it('紧凑行式列表；统计卡来自服务端计数；筛选走服务端并写入地址栏', async () => {
    const wrapper = await mountCenter()
    expect(rowNames(wrapper)).toEqual(['STRM 运行中', 'STRM 失败', 'Emby 刷新'])
    expect(lastParams()).toEqual({ page: 1, page_size: 20 })
    expect(statValue(wrapper, 'all')).toContain('3')
    expect(statValue(wrapper, 'active')).toContain('1')
    expect(statValue(wrapper, 'failed')).toContain('1')
    expect(statValue(wrapper, 'done')).toContain('1')

    api.getUnifiedTaskList.mockResolvedValue(page(TASKS.slice(0, 2), { status_counts: { running: 1, failed: 1 } }))
    const select = wrapper.findAllComponents(NSelect).find(item => item.attributes('data-testid') === 'task-type-filter')
    select.vm.$emit('update:value', 'strm_generate')
    await flushPromises()
    expect(lastParams()).toMatchObject({ type: 'strm_generate', page: 1 })
    expect(statValue(wrapper, 'all')).toContain('2')
    expect(statValue(wrapper, 'done')).toContain('0')
    expect(nav.replace).toHaveBeenLastCalledWith({ path: '/dashboard/tasks', query: { task_type: 'strm_generate' } })

    await wrapper.find('[data-testid="stat-failed"]').trigger('click')
    await flushPromises()
    expect(lastParams().status).toBe('failed,partial_failed,unknown')
    expect(nav.replace).toHaveBeenLastCalledWith({ path: '/dashboard/tasks', query: { task_type: 'strm_generate', group: 'failed' } })
    expect(wrapper.find('[data-testid="stat-failed"]').attributes('aria-pressed')).toBe('true')

    const keyword = wrapper.find('[data-testid="task-keyword"] input')
    await keyword.setValue('Movie.mkv')
    await keyword.trigger('keyup', { key: 'Enter' })
    await flushPromises()
    expect(lastParams()).toMatchObject({ keyword: 'Movie.mkv', type: 'strm_generate' })
    wrapper.unmount()
  })

  it('地址栏中的筛选在进入页面时恢复', async () => {
    nav.route = { path: '/dashboard/tasks', query: { task_type: 'organize', group: 'active', q: 'abc', page: '2' } }
    const wrapper = await mountCenter()
    expect(api.getUnifiedTaskList).toHaveBeenCalledTimes(1)
    expect(lastParams()).toMatchObject({ type: 'organize', keyword: 'abc', page: 2, status: expect.stringContaining('running') })
    wrapper.unmount()
  })

  it('详情状态中文化、显示耗时，“查看日志”跳到系统日志并带 task 筛选', async () => {
    api.getTaskDetail.mockResolvedValue({ data: { data: { ...TASKS[1], display_status: 'partial_success' } } })
    const wrapper = await mountCenter()
    const row = wrapper.findAll('[data-testid="task-row-name"]').find(item => item.text().includes('STRM 失败'))
    await row.trigger('click')
    await flushPromises()
    expect(document.body.querySelector('[data-testid="task-detail-status"]').textContent).toBe('部分成功')
    expect(document.body.querySelector('[data-testid="task-detail-duration"]').textContent).toBe('1 分 30 秒')
    document.body.querySelector('[data-testid="task-view-logs"]').click()
    await flushPromises()
    expect(nav.push).toHaveBeenCalledWith({ path: '/dashboard/system-logs', query: { q: 'task=strm_fail' } })
    wrapper.unmount()
  })

  it('失败文件按原因分组折叠，可复制与导出', async () => {
    const failed_items = [
      { file_name: 'a.mkv', reason: 'TMDB 未匹配', category: 'identify_failed' },
      { file_name: 'b.mkv', reason: 'TMDB 未匹配', category: 'identify_failed' },
      { file_name: 'c.mkv', reason: '115 空间不足', category: 'cloud115_failed' }
    ]
    api.getTaskDetail.mockResolvedValue({ data: { data: { ...TASKS[1], metadata: { failed_items } } } })
    const wrapper = await mountCenter()
    await wrapper.findAll('[data-testid="task-row-name"]')[1].trigger('click')
    await flushPromises()
    const groups = document.body.querySelectorAll('[data-testid="failure-group"]')
    expect(groups).toHaveLength(2)
    expect(groups[0].textContent).toContain('识别失败')
    expect(groups[0].textContent).toContain('2 个文件 · 1 种原因')
    const writeText = vi.fn().mockResolvedValue()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    document.body.querySelector('[data-testid="failures-copy"]').click()
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith('a.mkv\tTMDB 未匹配\nb.mkv\tTMDB 未匹配\nc.mkv\t115 空间不足')
    wrapper.unmount()
  })

  it('批量重试只提交支持重试的任务；批量取消只提交执行中任务', async () => {
    api.batchRetryTasks.mockResolvedValue({ data: { data: { items: [{ task_id: 'strm_fail', success: true }], succeeded: 1, failed: 0 } } })
    api.batchCancelTasks.mockResolvedValue({ data: { data: { items: [{ task_id: 'strm_run', success: true }], succeeded: 1, failed: 0 } } })
    const wrapper = await mountCenter()
    await wrapper.find('[data-testid="task-select-page"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="batch-retry"]').text()).toContain('1')
    await wrapper.find('[data-testid="batch-retry"]').trigger('click')
    await flushPromises()
    expect(api.batchRetryTasks).toHaveBeenCalledWith(['strm_fail'])

    await wrapper.find('[data-testid="task-select-page"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="batch-cancel"]').trigger('click')
    await flushPromises()
    expect(api.batchCancelTasks).toHaveBeenCalledWith(['strm_run'])
    // 不支持重试的类型不显示行内重试按钮
    expect(wrapper.findAll('[data-testid="task-row-retry"]')).toHaveLength(1)
    wrapper.unmount()
  })

  it('只有存在排队/执行中任务时才自动刷新列表', async () => {
    vi.useFakeTimers()
    api.getUnifiedTaskList.mockResolvedValue(page(TASKS.slice(1)))
    const idle = await mountCenter()
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.getUnifiedTaskList).toHaveBeenCalledTimes(1)
    idle.unmount()

    api.getUnifiedTaskList.mockClear()
    api.getUnifiedTaskList.mockResolvedValue(page(TASKS))
    const busy = await mountCenter()
    await vi.advanceTimersByTimeAsync(6500)
    expect(api.getUnifiedTaskList.mock.calls.length).toBeGreaterThanOrEqual(3)
    busy.unmount()
  })
})
