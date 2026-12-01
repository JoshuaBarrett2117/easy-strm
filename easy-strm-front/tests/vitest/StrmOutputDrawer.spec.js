import { describe, expect, it, vi, beforeEach } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NDialogProvider, NMessageProvider } from 'naive-ui'

const api = vi.hoisted(() => ({
  getStrmOutputs: vi.fn(),
  createStrmOutput: vi.fn(),
  updateStrmOutput: vi.fn(),
  setStrmOutputMediaSource: vi.fn(),
  deleteStrmOutput: vi.fn(),
  generateFullStrmOutput: vi.fn(),
  push: vi.fn()
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: api.push }) }))
vi.mock('../../src/utils/api/strm', () => api)
vi.mock('../../src/utils/api/media', () => ({ getMediaSources: () => Promise.resolve({ data: { data: [
  { id: 1, name: '电影库', source_type: 'cloud115', cloud115_id: 2, path: '/待整理', organize_target_path: '/已整理/电影' },
  { id: 4, name: '本地', source_type: 'local', path: '/data' }
] } }) }))
vi.mock('../../src/utils/api/cloud115', () => ({ getCloud115List: () => Promise.resolve({ data: { data: [{ id: 2, name: '主账号' }] } }) }))
vi.mock('../../src/utils/api/cron', () => ({ runCronTask: vi.fn(), updateCronTask: vi.fn() }))
vi.mock('../../src/components/resource/TargetFolderPicker.vue', () => ({ default: { props: ['defaultPath'], render() { return h('span', { 'data-testid': 'picker' }, this.defaultPath) } } }))
vi.mock('../../src/utils/ui/taskToast', () => ({ notifyTaskSubmitted: vi.fn() }))

const { default: StrmOutputDrawer } = await import('../../src/components/media/StrmOutputDrawer.vue')

const outputs = [
  { id: 11, media_source_id: 1, media_source_name: '电影库', cloud115_id: 2, net_disk_path: '/已整理/电影', local_path: '/strm/movie', file_count: 3,
    schedules: [{ id: 7, task_name: 'STRM全量生成-11', handler: 'full_generate', cron_expr: '0 0 3 * * *', status: 'enabled' }] },
  { id: 12, media_source_id: null, cloud115_id: 2, net_disk_path: '/其他', local_path: '/strm/other', file_count: 0, schedules: [] }
]

const mountDrawer = async (props) => {
  const Host = defineComponent({ render: () => h(NDialogProvider, null, { default: () => h(NMessageProvider, null, { default: () => h(StrmOutputDrawer, { show: true, ...props }) }) }) })
  const wrapper = mount(Host, { attachTo: document.body })
  await flushPromises()
  return wrapper
}

describe('STRM 输出抽屉', () => {
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset?.())
    api.getStrmOutputs.mockImplementation((params) => Promise.resolve({ data: { data: params?.media_source_id ? outputs.filter(o => o.media_source_id === params.media_source_id) : outputs } }))
    document.body.innerHTML = ''
  })

  it('全部媒体源：按媒体源分组并单列“未关联媒体源”，显示定时摘要与“去定时任务中添加”', async () => {
    const wrapper = await mountDrawer({ mediaSourceId: null })
    const text = document.body.textContent
    expect(api.getStrmOutputs).toHaveBeenCalledWith({})
    expect(text).toContain('电影库')
    expect(text).toContain('未关联媒体源')
    expect(text).toContain('全量生成 · 0 0 3 * * * · 启用')
    expect(text).toContain('去定时任务中添加')
    const link = [...document.querySelectorAll('[data-testid="strm-output-12"] button')].find(button => button.textContent.includes('去定时任务中添加'))
    link.click()
    expect(api.push).toHaveBeenCalledWith({ path: '/dashboard/scheduled-tasks', query: { create: 'full_generate', strm_config_id: '12', cloud115_id: '2' } })
    wrapper.unmount()
  })

  it('单个媒体源：新增表单默认整理目标目录，保存不提交 cron', async () => {
    api.createStrmOutput.mockResolvedValue({ data: { data: { id: 20 } } })
    const wrapper = await mountDrawer({ mediaSourceId: 1 })
    expect(api.getStrmOutputs).toHaveBeenCalledWith({ media_source_id: 1 })
    expect(document.body.textContent).toContain('整理目标：/已整理/电影')
    document.querySelector('[data-testid="strm-output-add"]').click()
    await flushPromises()
    expect(document.querySelector('[data-testid="picker"]').textContent).toBe('/已整理/电影')
    const local = [...document.querySelectorAll('input')].find(input => input.placeholder?.includes('/media/strm'))
    local.value = '/strm/new'
    local.dispatchEvent(new Event('input'))
    await flushPromises()
    document.querySelector('[data-testid="strm-output-save"]').click()
    await flushPromises()
    expect(api.createStrmOutput).toHaveBeenCalledTimes(1)
    const payload = api.createStrmOutput.mock.calls[0][0]
    expect(payload).toMatchObject({ media_source_id: 1, cloud115_id: 2, net_disk_path: '/已整理/电影', local_path: '/strm/new' })
    expect('cron' in payload).toBe(false)
    wrapper.unmount()
  })
})
