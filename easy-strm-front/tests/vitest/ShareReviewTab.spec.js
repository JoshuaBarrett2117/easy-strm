import { describe, expect, it, vi, beforeEach } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NMessageProvider } from 'naive-ui'

const api = vi.hoisted(() => ({
  getShareRecords: vi.fn(),
  getShareReviewItems: vi.fn(),
  manualIdentifyShareMedia: vi.fn(),
  searchTmdb: vi.fn(),
  aiIdentifyShareReview: vi.fn()
}))
const aiApi = vi.hoisted(() => ({ getAIConfig: vi.fn() }))
const router = vi.hoisted(() => ({ push: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => router }))
vi.mock('../../src/utils/api/media', () => api)
vi.mock('../../src/utils/api/ai', () => aiApi)

const { default: ShareReviewTab } = await import('../../src/views/share-hub/ShareReviewTab.vue')

const item = { id: 10, share_id: 3, version: 1, share_name: '黑镜全集', file_name: '剧集/黑镜/Season 1/Black.Mirror.S01E01.mkv', status: 'failed', media_type: 'tv', parsed_title: 'Black Mirror', episodes: [{ season_number: 1, episode_number: 1 }] }
const candidate = { tmdb_id: 42009, title: '黑镜', original_title: 'Black Mirror', year: 2011, media_type: 'tv' }

const syncBox = () => [...document.body.querySelectorAll('.n-checkbox')].find(b => b.textContent.includes('同步核对'))
const buttonByText = text => [...document.body.querySelectorAll('button')].find(b => b.textContent.trim() === text || (text !== '核对' && b.textContent.includes(text)))

describe('手动核对：同剧其他季集同步', () => {
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset())
    aiApi.getAIConfig.mockReset()
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: true, model: 'm', base_url: 'https://ai.example/v1' } } })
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
    const box = syncBox()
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
    syncBox().click(); await flushPromises()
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

describe('手动核对：AI 核对按钮', () => {
  const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
  const aiButton = () => [...document.body.querySelectorAll('button')].find(b => b.textContent.includes('AI 核对'))
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset())
    aiApi.getAIConfig.mockReset()
    document.body.innerHTML = ''
    api.getShareRecords.mockResolvedValue({ data: { data: { data: [] } } })
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: [item, { ...item, id: 11 }], total: 1234 } } })
    api.aiIdentifyShareReview.mockResolvedValue({ data: { data: { task_id: 'share_identify_1', total: 1000, truncated: true } } })
  })

  it('AI 未启用时按钮禁用', async () => {
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: false, model: 'm', base_url: 'x' } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    expect(aiButton().disabled).toBe(true)
    wrapper.unmount()
  })

  it('未选中时确认对话框显示筛选数量，确认后按当前筛选创建任务', async () => {
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: true, model: 'm', base_url: 'x' } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    expect(aiButton().disabled).toBe(false)
    aiButton().click(); await flushPromises()
    expect(document.body.textContent).toContain('当前筛选的全部 1000 条')
    expect(document.body.textContent).toContain('本次只处理前 1000 条')
    expect(api.aiIdentifyShareReview).not.toHaveBeenCalled()
    buttonByText('开始 AI 核对').click(); await flushPromises()
    expect(api.aiIdentifyShareReview).toHaveBeenCalledWith({ status: 'failed,pending', keyword: '', share_id: 0 })
    expect(document.body.textContent).toContain('AI 核对任务已创建（1000 项')
    buttonByText('任务中心').click()
    expect(router.push).toHaveBeenCalledWith({ path: '/dashboard/tasks', query: { task_id: 'share_identify_1' } })
    wrapper.unmount()
  })

  it('选中行时只核对选中项', async () => {
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: true, model: 'm', base_url: 'x' } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    const boxes = document.body.querySelectorAll('.n-data-table-tbody .n-checkbox')
    boxes[1].click(); await flushPromises()
    expect(aiButton().textContent).toContain('已选 1')
    aiButton().click(); await flushPromises()
    expect(document.body.textContent).toContain('选中的 1 条')
    buttonByText('开始 AI 核对').click(); await flushPromises()
    expect(api.aiIdentifyShareReview).toHaveBeenCalledWith({ ids: [11] })
    wrapper.unmount()
  })
})

describe('手动核对：第 0 集', () => {
  const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
  const zeroItem = { ...item, id: 12, file_name: '剧集/零号剧/Season 1/零号剧.S01E00.mkv', parsed_title: '零号剧', episodes: [{ season_number: 1, episode_number: 0 }], result: { media_type: 'tv', season_number: 1, episode_number: 0 } }
  const episodeInput = () => document.body.querySelector('input[placeholder^="例如 1,2"]')
  const typeEpisodes = async value => {
    const input = episodeInput()
    input.value = value
    input.dispatchEvent(new Event('input'))
    await flushPromises()
  }
  const openAndPick = async () => {
    buttonByText('核对').click(); await flushPromises()
    buttonByText('搜索 TMDB').click(); await flushPromises()
    buttonByText('选择候选').click(); await flushPromises()
  }
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset())
    aiApi.getAIConfig.mockReset()
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: false } } })
    document.body.innerHTML = ''
    api.getShareRecords.mockResolvedValue({ data: { data: { data: [] } } })
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: [zeroItem], total: 1 } } })
    api.searchTmdb.mockResolvedValue({ data: { data: { data: [candidate] } } })
    api.manualIdentifyShareMedia.mockResolvedValue({ data: { data: { identified_count: 1 } } })
  })

  it('列表显示 S01E00，回填集号 0 并原样提交', async () => {
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    expect(document.body.textContent).toContain('S01E00')
    await openAndPick()
    expect(episodeInput().value).toBe('0')
    buttonByText('保存核对结果').click(); await flushPromises()
    expect(api.manualIdentifyShareMedia).toHaveBeenCalledTimes(1)
    expect(api.manualIdentifyShareMedia.mock.calls[0][1].episodes).toEqual([{ season_number: 1, episode_number: 0 }])
    wrapper.unmount()
  })

  it('手动填写 0 与多集 0,1 均可保存，首尾空白不会多出第 0 集', async () => {
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: [item], total: 1 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    await openAndPick()
    await typeEpisodes(' 0, 1 ')
    buttonByText('保存核对结果').click(); await flushPromises()
    expect(api.manualIdentifyShareMedia.mock.calls[0][1].episodes).toEqual([{ season_number: 1, episode_number: 0 }, { season_number: 1, episode_number: 1 }])
    wrapper.unmount()
  })

  it('负数或非数字集号被拒绝，不调用保存接口', async () => {
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    await openAndPick()
    for (const value of ['-1', '1,a', '']) {
      await typeEpisodes(value)
      buttonByText('保存核对结果').click(); await flushPromises()
    }
    expect(api.manualIdentifyShareMedia).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

describe('手动核对：提效', () => {
  const Host = defineComponent({ render: () => h(NMessageProvider, null, { default: () => h(ShareReviewTab) }) })
  const items = [item, { ...item, id: 11, file_name: '剧集/黑镜/Season 1/Black.Mirror.S01E02.mkv', episodes: [{ season_number: 1, episode_number: 2 }] }]
  beforeEach(() => {
    Object.values(api).forEach(fn => fn.mockReset())
    aiApi.getAIConfig.mockReset()
    aiApi.getAIConfig.mockResolvedValue({ data: { data: { enabled: false } } })
    document.body.innerHTML = ''
    api.getShareRecords.mockResolvedValue({ data: { data: { data: [] } } })
    api.searchTmdb.mockResolvedValue({ data: { data: { data: [candidate] } } })
    api.manualIdentifyShareMedia.mockResolvedValue({ data: { data: { identified_count: 1 } } })
  })

  it('打开核对即自动搜索 TMDB', async () => {
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: items, total: 2 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    expect(api.searchTmdb).toHaveBeenCalledTimes(1)
    expect(api.searchTmdb.mock.calls[0][0]).toMatchObject({ keyword: 'Black Mirror', type: 'tv' })
    expect(document.body.textContent).toContain('选用并保存下一个')
    wrapper.unmount()
  })

  it('选用并保存后自动打开下一条', async () => {
    api.getShareReviewItems
      .mockResolvedValueOnce({ data: { data: { data: items, total: 2 } } })
      .mockResolvedValue({ data: { data: { data: [items[1]], total: 1 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    buttonByText('选用并保存下一个').click(); await flushPromises()
    expect(api.manualIdentifyShareMedia.mock.calls[0][0]).toBe(10)
    expect(document.body.textContent).toContain('Black.Mirror.S01E02.mkv')
    expect(api.searchTmdb).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('键盘：Enter 选用当前候选并保存，S 跳到下一条', async () => {
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: items, total: 2 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('核对').click(); await flushPromises()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 's' })); await flushPromises()
    expect(document.body.textContent).toContain('本页第 2 / 2 条')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' })); await flushPromises()
    expect(api.manualIdentifyShareMedia.mock.calls[0][0]).toBe(11)
    wrapper.unmount()
  })

  it('批量核对：同一候选逐条提交，各用自己的季集', async () => {
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: items, total: 2 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    const boxes = document.body.querySelectorAll('.n-data-table-tbody .n-checkbox')
    boxes[0].click(); await flushPromises()
    boxes[1].click(); await flushPromises()
    expect(buttonByText('批量核对').textContent).toContain('已选 2')
    buttonByText('批量核对').click(); await flushPromises()
    buttonByText('选择候选').click(); await flushPromises()
    syncBox().click(); await flushPromises()
    buttonByText('保存核对结果').click(); await flushPromises()
    expect(api.manualIdentifyShareMedia).toHaveBeenCalledTimes(2)
    expect(api.manualIdentifyShareMedia.mock.calls[1][1].episodes).toEqual([{ season_number: 1, episode_number: 2 }])
    expect(api.manualIdentifyShareMedia.mock.calls[1][1].apply_to_series).toBe(false)
    wrapper.unmount()
  })

  it('AI 未配置时给出去「识别与命名」配置的入口', async () => {
    api.getShareReviewItems.mockResolvedValue({ data: { data: { data: items, total: 2 } } })
    const wrapper = mount(Host, { attachTo: document.body })
    await flushPromises()
    buttonByText('去「识别与命名').click()
    expect(router.push).toHaveBeenCalledWith({ path: '/dashboard/recognition', query: { tab: 'ai' } })
    wrapper.unmount()
  })
})
