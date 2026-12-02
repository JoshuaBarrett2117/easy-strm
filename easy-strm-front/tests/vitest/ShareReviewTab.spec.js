import { describe, expect, it, vi, beforeEach } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NMessageProvider } from 'naive-ui'

const api = vi.hoisted(() => ({
  getShareRecords: vi.fn(),
  getShareReviewItems: vi.fn(),
  manualIdentifyShareMedia: vi.fn(),
  searchTmdb: vi.fn()
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))
vi.mock('../../src/utils/api/media', () => api)

const { default: ShareReviewTab } = await import('../../src/views/share-hub/ShareReviewTab.vue')

const item = { id: 10, share_id: 3, version: 1, share_name: '黑镜全集', file_name: '剧集/黑镜/Season 1/Black.Mirror.S01E01.mkv', status: 'failed', media_type: 'tv', parsed_title: 'Black Mirror', episodes: [{ season_number: 1, episode_number: 1 }] }
const candidate = { tmdb_id: 42009, title: '黑镜', original_title: 'Black Mirror', year: 2011, media_type: 'tv' }

const buttonByText = text => [...document.body.querySelectorAll('button')].find(b => b.textContent.includes(text))

describe('手动核对：同剧其他季集同步', () => {
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset())
    document.body.innerHTML = ''
    api.getShareRecords.mockResolvedValue({ data: { data: { data: [] } } })
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: [item], total: 1 } } })
    api.searchTmdb.mockResolvedValue({ data: { data: { data: [candidate] } } })
    api.manualIdentifyShareMedia.mockResolvedValue({ data: { data: { identified_count: 5 } } })
  })

  it('电视剧默认勾选同步，保存时带 apply_to_series 并刷新核对队列', async () => {
    const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    buttonByText('搜索 TMDB').click(); await flushPromises()
    buttonByText('选择候选').click(); await flushPromises()
    expect(document.body.textContent).toContain('同步核对同一分享链接下同剧的其他季、集')
    const box = document.body.querySelector('.n-checkbox')
    expect(box.getAttribute('aria-checked')).toBe('true')
    const loadsBefore = api.getShareReviewItems.mock.calls.length
    buttonByText('保存核对结果').click(); await flushPromises()
    const [id, payload] = api.manualIdentifyShareMedia.mock.calls[0]
    expect(id).toBe(10)
    expect(payload.apply_to_series).toBe(true)
    expect(payload.episodes).toEqual([{ season_number: 1, episode_number: 1 }])
    expect(api.getShareReviewItems.mock.calls.length).toBeGreaterThan(loadsBefore)
    expect(document.body.textContent).toContain('含同剧其他季集 4 个')
    wrapper.unmount()
  })

  it('取消勾选后只核对当前文件', async () => {
    api.manualIdentifyShareMedia.mockResolvedValue({ data: { data: { identified_count: 1 } } })
    const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    buttonByText('搜索 TMDB').click(); await flushPromises()
    buttonByText('选择候选').click(); await flushPromises()
    document.body.querySelector('.n-checkbox').click(); await flushPromises()
    buttonByText('保存核对结果').click(); await flushPromises()
    expect(api.manualIdentifyShareMedia.mock.calls[0][1].apply_to_series).toBe(false)
    wrapper.unmount()
  })

  it('勾选同步但未找到同剧文件时明确提示', async () => {
    api.manualIdentifyShareMedia.mockResolvedValue({ data: { data: { identified_count: 1 } } })
    const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    buttonByText('搜索 TMDB').click(); await flushPromises()
    buttonByText('选择候选').click(); await flushPromises()
    buttonByText('保存核对结果').click(); await flushPromises()
    expect(document.body.textContent).toContain('未找到可同步的同剧其他季集')
    wrapper.unmount()
  })
})
