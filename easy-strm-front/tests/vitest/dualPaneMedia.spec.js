import { describe, expect, it, vi, beforeEach } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { NDialogProvider, NMessageProvider } from 'naive-ui'
import { cloudDisplayPathFromHistory, normalizeCloudPath, paneItemFileId, resolvePaneMediaSource } from '../../src/utils/dualPaneMedia'

const sources = [
  { id: 1, name: '电影库', source_type: 'cloud115', cloud115_id: 2, path: '/影视' },
  { id: 2, name: '电影-4K', source_type: 'cloud115', cloud115_id: 2, path: '/影视/4K/' },
  { id: 3, name: '副账号', source_type: 'cloud115', cloud115_id: 9, path: '/' },
  { id: 4, name: '本地', source_type: 'local', path: '/data' }
]
const crumbs = (...names) => [{ name: '主账号', path: '0' }, ...names.map((name, i) => ({ name, path: String(100 + i) }))]

describe('双栏识别/整理：位置 → 媒体源', () => {
  it('路径规范化与面包屑拼路径', () => {
    expect(normalizeCloudPath('')).toBe('/')
    expect(normalizeCloudPath('影视//4K/')).toBe('/影视/4K')
    expect(normalizeCloudPath('\\影视\\')).toBe('/影视')
    expect(cloudDisplayPathFromHistory(crumbs())).toBe('/')
    expect(cloudDisplayPathFromHistory(crumbs('影视', '4K'))).toBe('/影视/4K')
  })

  it('本地位置直接按同 ID 的本地媒体源，源目录转成单栏的 / 开头格式', () => {
    const ctx = resolvePaneMediaSource({ location: { type: 'local', id: 4 }, path: 'movies/2024', history: [], mediaSources: sources })
    expect(ctx.enabled).toBe(true)
    expect(ctx.source.id).toBe(4)
    expect(ctx.sourcePath).toBe('/movies/2024')
    expect(resolvePaneMediaSource({ location: { type: 'local', id: 4 }, path: '', history: [], mediaSources: sources }).sourcePath).toBe('/')
    const missing = resolvePaneMediaSource({ location: { type: 'local', id: 99 }, path: '', history: [], mediaSources: sources })
    expect(missing.enabled).toBe(false)
    expect(missing.reason).toContain('找不到')
  })

  it('115：只在同账号媒体源目录下启用，取最具体的媒体源；根目录传媒体源路径，子目录传 CID', () => {
    const root = resolvePaneMediaSource({ location: { type: 'cloud115', id: 2 }, path: '100', history: crumbs('影视'), mediaSources: sources })
    expect(root).toMatchObject({ enabled: true, sourcePath: '/影视', displayPath: '/影视', isCloud115: true })
    expect(root.source.id).toBe(1)

    const nested = resolvePaneMediaSource({ location: { type: 'cloud115', id: 2 }, path: '102', history: crumbs('影视', '4K', '沙丘'), mediaSources: sources })
    expect(nested.source.id).toBe(2)
    expect(nested.sourcePath).toBe('102')
    expect(nested.displayPath).toBe('/影视/4K/沙丘')

    const sibling = resolvePaneMediaSource({ location: { type: 'cloud115', id: 2 }, path: '100', history: crumbs('影视资料'), mediaSources: sources })
    expect(sibling.enabled).toBe(false)
    expect(sibling.reason).toContain('/影视资料')

    const above = resolvePaneMediaSource({ location: { type: 'cloud115', id: 2 }, path: '0', history: crumbs(), mediaSources: sources })
    expect(above.enabled).toBe(false)

    // 媒体源目录是 / 时，账号下任何目录都在其下
    expect(resolvePaneMediaSource({ location: { type: 'cloud115', id: 9 }, path: '0', history: crumbs(), mediaSources: sources }).source.id).toBe(3)

    const otherAccount = resolvePaneMediaSource({ location: { type: 'cloud115', id: 5 }, path: '0', history: crumbs(), mediaSources: sources })
    expect(otherAccount.enabled).toBe(false)
    expect(otherAccount.reason).toContain('还没有媒体源')

    expect(resolvePaneMediaSource({ location: null, path: '', history: [], mediaSources: sources }).enabled).toBe(false)
  })

  it('条目文件 ID：本地用相对路径，115 用文件 ID / 目录 CID', () => {
    expect(paneItemFileId({ type: 'local' }, { id: 'a/b.mkv', path: 'a/b.mkv' })).toBe('a/b.mkv')
    expect(paneItemFileId({ type: 'local' }, { id: '/a/b.mkv', path: '/a/b.mkv' })).toBe('a/b.mkv')
    expect(paneItemFileId({ type: 'cloud115' }, { id: '123', path: '123' })).toBe('123')
  })
})

const fm = vi.hoisted(() => ({ browseFileManager: vi.fn() }))
vi.mock('../../src/utils/api/fileManager', () => fm)

const { default: FileManagerPane } = await import('../../src/components/file-manager/FileManagerPane.vue')

const mountPane = async (props, listeners = {}) => {
  const Host = defineComponent({ render: () => h(NDialogProvider, null, { default: () => h(NMessageProvider, null, { default: () => h(FileManagerPane, { title: '左侧', ...props, ...listeners }) }) }) })
  const wrapper = mount(Host, { attachTo: document.body })
  await flushPromises()
  return wrapper
}

describe('双栏文件栏：识别 / 整理按钮', () => {
  beforeEach(() => {
    fm.browseFileManager.mockReset()
    fm.browseFileManager.mockResolvedValue({ data: { data: { entries: [
      { id: '201', name: '沙丘.mkv', path: '201', is_directory: false, size: 10 },
      { id: '300', name: '子目录', path: '300', is_directory: true }
    ] } } })
    document.body.innerHTML = ''
  })

  it('账号根目录不在媒体源目录下：按钮禁用并提示原因', async () => {
    const wrapper = await mountPane({ locations: [{ type: 'cloud115', id: 2, name: '主账号' }], mediaSources: sources })
    expect(document.querySelector('[data-testid="pane-media-context"]').textContent).toContain('不可用')
    expect(document.querySelector('[data-testid="pane-organize"]').disabled).toBe(true)
    wrapper.unmount()
  })

  it('本地媒体源：勾选后可整理，事件带媒体源上下文与文件 ID', async () => {
    fm.browseFileManager.mockResolvedValue({ data: { data: { entries: [{ id: 'a.mkv', name: 'a.mkv', path: 'a.mkv', is_directory: false, size: 1 }] } } })
    const onOrganize = vi.fn()
    const wrapper = await mountPane({ locations: [{ type: 'local', id: 4, name: '本地' }], mediaSources: sources }, { onOrganize })
    expect(document.querySelector('[data-testid="pane-media-context"]').textContent).toContain('本地')
    const organize = document.querySelector('[data-testid="pane-organize"]')
    expect(organize.disabled).toBe(true)
    document.querySelector('.n-data-table-td--selection .n-checkbox').click()
    await flushPromises()
    expect(organize.disabled).toBe(false)
    organize.click()
    expect(onOrganize).toHaveBeenCalledTimes(1)
    const payload = onOrganize.mock.calls[0][0]
    expect(payload.context.source.id).toBe(4)
    expect(payload.context.sourcePath).toBe('/')
    expect(payload.fileIds).toEqual(['a.mkv'])
    wrapper.unmount()
  })
})
