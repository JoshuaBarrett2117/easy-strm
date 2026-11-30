import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { mapPendingItems, pendingTotal, unwrapPending } from '../../src/utils/pending'

const api = vi.hoisted(() => ({ getDashboardPending: vi.fn() }))
vi.mock('../../src/utils/api/dashboard', () => api)
const { default: PendingPanel } = await import('../../src/components/dashboard/PendingPanel.vue')

const payload = {
  since: 1000,
  generated_at: 87401000,
  items: [
    { key: 'cooling_accounts', count: 4, samples: [{ id: 1, name: '主号' }, { id: 2, name: '副号' }, { id: 3, name: '三号' }, { id: 4, name: '四号' }] },
    { key: 'failed_tasks', count: 3 },
    { key: 'failed_cron_tasks', count: 0, error: '读取失败' },
    { key: 'unknown_key', count: 9 }
  ]
}

describe('首页待处理数据映射', () => {
  it('固定四项与顺序，未知键忽略，缺项计 0', () => {
    const items = mapPendingItems(payload)
    expect(items.map(item => item.key)).toEqual(['failed_tasks', 'review_media', 'cooling_accounts', 'failed_cron_tasks'])
    expect(items.map(item => item.count)).toEqual([3, 0, 4, null])
    expect(pendingTotal(items)).toBe(7)
  })

  it('跳转目标带筛选参数', () => {
    const [tasks, review, cooling, cron] = mapPendingItems(payload)
    expect(tasks.to).toEqual({ path: '/dashboard/tasks', query: { group: 'failed', from: '1000', to: '87401000' } })
    expect(review.to).toEqual({ path: '/dashboard/share-hub', query: { tab: 'review', status: 'failed' } })
    expect(cooling.to).toEqual({ path: '/dashboard/cloud115', query: { status: 'cooling' } })
    expect(cron.to).toEqual({ path: '/dashboard/scheduled-tasks', query: { last_run_status: 'failed,interrupted' } })
  })

  it('样例最多 3 个并提示“等”，读取失败显示错误', () => {
    const items = mapPendingItems(payload)
    expect(items[2].hint).toBe('主号、副号、三号 等')
    expect(items[3].error).toBe('读取失败')
    expect(items[3].hint).toBe('读取失败')
    expect(items[0].hint).toContain('24 小时')
  })

  it('缺少时间窗时任务链接只带分组；兼容各种响应包装', () => {
    expect(mapPendingItems({})[0].to).toEqual({ path: '/dashboard/tasks', query: { group: 'failed' } })
    expect(unwrapPending({ data: { data: { items: [] } } })).toEqual({ items: [] })
    expect(unwrapPending({ data: { items: [1] } })).toEqual({ items: [1] })
    expect(unwrapPending(null)).toEqual({})
  })

  it('PendingPanel 渲染数量与链接，接口失败时全部标为读取失败', { timeout: 30000 }, async () => {
    const RouterLink = defineComponent({ props: ['to'], setup: (props, { slots }) => () => h('a', { 'data-to': JSON.stringify(props.to) }, slots.default?.()) })
    api.getDashboardPending.mockResolvedValueOnce({ data: { data: payload } })
    const wrapper = mount(PendingPanel, { global: { stubs: { RouterLink, 'router-link': RouterLink } } })
    await flushPromises()
    const tasks = wrapper.find('[data-testid="pending-failed_tasks"]')
    expect(tasks.text()).toContain('失败任务')
    expect(tasks.text()).toContain('3')
    expect(JSON.parse(tasks.attributes('data-to')).query.group).toBe('failed')
    expect(wrapper.find('[data-testid="pending-failed_cron_tasks"]').text()).toContain('—')

    api.getDashboardPending.mockRejectedValueOnce(new Error('down'))
    await wrapper.vm.load()
    await flushPromises()
    expect(wrapper.findAll('[data-testid^="pending-"]').every(node => node.text().includes('读取失败'))).toBe(true)
    wrapper.unmount()
  })
})
