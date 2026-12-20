// 分享目录树：懒加载、加载更多、按文件定位（展开祖先目录 + 高亮），以及节点构造纯函数。
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { buildShareTreeNodes, revealPageSize, shareTreeMediaText, shareTreeStatus } from '../../src/utils/shareTree'

// jsdom 没有 matchMedia（n-tree 虚拟列表需要）
window.matchMedia ||= () => ({ matches: false, addListener () {}, removeListener () {}, addEventListener () {}, removeEventListener () {} })

const api = vi.hoisted(() => ({ getShareTree: vi.fn(), revealShareTree: vi.fn() }))
vi.mock('../../src/utils/api/media', () => api)

const { default: ShareTreeBrowser } = await import('../../src/components/share-hub/ShareTreeBrowser.vue')

const pages = {
  '': { path: '', dirs: [{ name: '剧集', path: '剧集', file_count: 3, total_size: 3 * 1024 ** 3 }], dir_total: 1, files: [{ id: 1, name: '电影.mkv', path: '电影.mkv', file_size: 1024, available: true, status: 'pending', episodes: [] }], file_total: 1 },
  剧集: { path: '剧集', dirs: [{ name: 'Season 1', path: '剧集/Season 1', file_count: 3, total_size: 3 }], dir_total: 1, files: [], file_total: 0 },
  '剧集/Season 1': { path: '剧集/Season 1', dirs: [], dir_total: 0, file_total: 3, files: [
    { id: 11, name: 'E01.mkv', path: '剧集/Season 1/E01.mkv', file_size: 1, available: true, status: 'identified', title: '绝命毒师', year: 2008, episodes: [{ season_number: 1, episode_number: 1 }] },
    { id: 12, name: 'E02.mkv', path: '剧集/Season 1/E02.mkv', file_size: 1, available: true, status: 'failed', episodes: [] },
    { id: 13, name: 'E03.mkv', path: '剧集/Season 1/E03.mkv', file_size: 1, available: false, status: 'identified', episodes: [] }
  ] }
}

const serve = (pageSize) => (shareId, { path, offset, limit }) => {
  const page = pages[path]
  const size = Math.min(limit, pageSize)
  return Promise.resolve({ data: { data: { ...page, files: page.files.slice(offset, offset + size), offset, limit } } })
}

describe('shareTree 纯函数', () => {
  it('目录在前、文件在后，未加载完追加“加载更多”，子目录被截断时提示', () => {
    const nodes = buildShareTreeNodes({ path: 'a', dirs: [{ name: 'b', path: 'a/b', file_count: 1, total_size: 1 }], dir_total: 3, files: [{ id: 9, name: 'x.mkv' }], file_total: 5 })
    expect(nodes.map(n => n.key)).toEqual(['d:a/b', 'f:9', 'more:a', 'more:a:dirs'])
    expect(nodes[2]).toMatchObject({ kind: 'more', dirPath: 'a', offset: 1 })
    expect(nodes[3].label).toContain('1 / 3')
  })
  it('定位页大小覆盖目标下标，且不超过后端上限', () => {
    expect(revealPageSize(0)).toBe(500)
    expect(revealPageSize(499)).toBe(500)
    expect(revealPageSize(500)).toBe(1000)
    expect(revealPageSize(99999)).toBe(2000)
  })
  it('状态与识别摘要', () => {
    expect(shareTreeStatus({ available: false, status: 'identified' }).label).toBe('文件已失效')
    expect(shareTreeStatus({ available: true, status: 'failed' }).type).toBe('error')
    expect(shareTreeMediaText({ title: 'T', year: 2020, episodes: [{ season_number: 1, episode_number: 2 }] })).toBe('T (2020) · S01E02')
    expect(shareTreeMediaText({})).toBe('')
  })
})

describe('ShareTreeBrowser', () => {
  beforeEach(() => {
    api.getShareTree.mockReset()
    api.revealShareTree.mockReset()
    document.body.innerHTML = ''
  })

  it('打开时只加载根目录', async () => {
    api.getShareTree.mockImplementation(serve(500))
    const wrapper = mount(ShareTreeBrowser, { props: { shareId: 3, height: '400px', virtual: false }, attachTo: document.body })
    await flushPromises()
    expect(api.getShareTree).toHaveBeenCalledTimes(1)
    expect(api.getShareTree.mock.calls[0][1]).toEqual({ path: '', offset: 0, limit: 500 })
    expect(api.revealShareTree).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('剧集')
    expect(wrapper.text()).toContain('3 个文件 · 3.00 GB')
    expect(wrapper.text()).toContain('电影.mkv')
    wrapper.unmount()
  })

  it('按文件定位：逐级展开祖先目录、分页加载到目标文件并高亮', async () => {
    api.getShareTree.mockImplementation(serve(2))
    api.revealShareTree.mockResolvedValue({ data: { data: { share_id: 3, dir: '剧集/Season 1', ancestors: ['剧集', '剧集/Season 1'], file_id: 13, file_path: '剧集/Season 1/E03.mkv', file_index: 2 } } })
    const wrapper = mount(ShareTreeBrowser, { props: { shareId: 3, revealFileId: 13, height: '400px', virtual: false }, attachTo: document.body })
    await flushPromises()
    expect(api.revealShareTree).toHaveBeenCalledWith(3, { file_id: 13 }, expect.anything())
    const paths = api.getShareTree.mock.calls.map(call => [call[1].path, call[1].offset])
    // 根、剧集、Season 1 第一页（后端每页只给 2 条），再加载更多拿到第 3 条
    expect(paths).toEqual([['', 0], ['剧集', 0], ['剧集/Season 1', 0], ['剧集/Season 1', 2]])
    expect(wrapper.emitted('revealed')?.[0]?.[0]).toMatchObject({ file_id: 13 })
    expect(wrapper.text()).toContain('/剧集/Season 1/E03.mkv')
    const target = document.querySelector('[data-tree-key="f:13"]')
    expect(target?.className).toContain('share-tree-node--target')
    expect(wrapper.text()).toContain('绝命毒师 (2008) · S01E01')
    expect(wrapper.text()).toContain('文件已失效')
    expect(wrapper.text()).not.toContain('加载更多文件')
    wrapper.unmount()
  })

  it('按目录定位后点击“加载更多”加载下一页，选中项不变', async () => {
    api.getShareTree.mockImplementation(serve(2))
    api.revealShareTree.mockResolvedValue({ data: { data: { share_id: 3, dir: '剧集/Season 1', ancestors: ['剧集', '剧集/Season 1'], file_index: 0 } } })
    const wrapper = mount(ShareTreeBrowser, { props: { shareId: 3, revealPath: '剧集/Season 1', height: '400px', virtual: false }, attachTo: document.body })
    await flushPromises()
    expect(api.revealShareTree).toHaveBeenCalledWith(3, { path: '剧集/Season 1' }, expect.anything())
    expect(document.querySelector('[data-tree-key="d:剧集/Season 1"]')?.className).toContain('share-tree-node--target')
    expect(wrapper.text()).toContain('加载更多文件（已显示 2 / 3）')
    document.querySelector('[data-tree-key="more:剧集/Season 1"]').click()
    await flushPromises()
    expect(api.getShareTree.mock.calls.at(-1)[1]).toEqual({ path: '剧集/Season 1', offset: 2, limit: 500 })
    expect(wrapper.text()).toContain('E03.mkv')
    expect(wrapper.text()).not.toContain('加载更多文件')
    expect(wrapper.text()).toContain('/剧集/Season 1/')
    wrapper.unmount()
  })

  it('目标目录已不存在时给出提示', async () => {
    api.getShareTree.mockImplementation(serve(500))
    api.revealShareTree.mockResolvedValue({ data: { data: { share_id: 3, dir: '旧目录', ancestors: ['旧目录'], file_id: 99, file_index: 0 } } })
    const wrapper = mount(ShareTreeBrowser, { props: { shareId: 3, revealFileId: 99, height: '400px', virtual: false }, attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).toContain('目录 /旧目录 已不在该分享中')
    wrapper.unmount()
  })

  it('根目录加载失败显示可读错误', async () => {
    api.getShareTree.mockRejectedValue({ response: { data: { error: '分享或文件不存在' } } })
    const wrapper = mount(ShareTreeBrowser, { props: { shareId: 3, virtual: false }, attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).toContain('目录加载失败：分享或文件不存在')
    wrapper.unmount()
  })
})
