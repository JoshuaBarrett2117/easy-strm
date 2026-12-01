import { describe, expect, it, vi } from 'vitest'
import { h } from 'vue'
import { mount } from '@vue/test-utils'
import ResponsiveTable from '../../src/components/common/ResponsiveTable.vue'

const columns = [
  { type: 'selection' },
  { title: 'ID', key: 'id' },
  { title: '名称', key: 'name' },
  { title: '状态', key: 'status', render: row => h('b', row.status === 1 ? '启用' : '停用') },
  { title: '内部', key: 'secret', mobileHidden: true },
  { title: '操作', key: 'actions', render: row => h('button', { class: 'act' }, `编辑${row.id}`) }
]
const data = [{ id: 1, name: '甲', status: 1, secret: 'x' }, { id: 2, name: '乙', status: 0, secret: 'y' }]

describe('ResponsiveTable 窄屏卡片', () => {
  it('卡片：标题取第一个非 ID 列，隐藏 mobileHidden，操作放底部，勾选走 update:checked-row-keys', async () => {
    const onChecked = vi.fn()
    const wrapper = mount(ResponsiveTable, { props: { columns, data, forceMobile: true, checkedRowKeys: [2], 'onUpdate:checkedRowKeys': onChecked } })
    const cards = wrapper.findAll('[data-testid="responsive-card"]')
    expect(cards).toHaveLength(2)
    expect(cards[0].text()).toContain('甲')
    expect(cards[0].text()).toContain('启用')
    expect(cards[0].text()).toContain('ID')
    expect(cards[0].text()).not.toContain('内部')
    expect(cards[1].find('.act').text()).toBe('编辑2')
    expect(wrapper.text()).toContain('已选 1 项')
    await cards[0].find('.n-checkbox').trigger('click')
    expect(onChecked).toHaveBeenCalledWith([2, 1])
  })

  it('空数据显示空状态；宽屏渲染 n-data-table', () => {
    expect(mount(ResponsiveTable, { props: { columns, data: [], forceMobile: true } }).text()).toContain('暂无数据')
    expect(mount(ResponsiveTable, { props: { columns, data } }).find('.n-data-table').exists()).toBe(true)
  })
})
