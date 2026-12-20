// 深浅色令牌回归：图表配色随 html.dark 切换；指定组件不再写死十六进制颜色；分享库标签按需加载。
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it, beforeEach } from 'vitest'
import { useChartTheme } from '../../src/composables/useChartTheme'
import { useTheme } from '../../src/composables/useTheme'

// vitest 以 easy-strm-front 为根目录运行
const read = (path) => readFileSync(resolve(process.cwd(), path), 'utf8')

describe('useChartTheme', () => {
  beforeEach(() => {
    // jsdom 不解析 style.css，这里用内联样式模拟 :root 与 html.dark 两套令牌
    const style = document.getElementById('test-tokens') || document.head.appendChild(Object.assign(document.createElement('style'), { id: 'test-tokens' }))
    style.textContent = ':root{--chart-line:#111111;--text-muted:#222222} html.dark{--chart-line:#eeeeee;--text-muted:#dddddd}'
  })

  it('主题切换后重新读取设计令牌', () => {
    const { isDark, toggleTheme } = useTheme()
    const { palette } = useChartTheme()
    const before = palette.value.lineColor
    expect(before).toBe(isDark.value ? '#eeeeee' : '#111111')
    toggleTheme()
    expect(palette.value.lineColor).toBe(isDark.value ? '#eeeeee' : '#111111')
    expect(palette.value.lineColor).not.toBe(before)
    expect(palette.value.text).toBe(isDark.value ? '#dddddd' : '#222222')
    toggleTheme()
  })
})

describe('组件颜色使用设计令牌', () => {
  const files = [
    'src/components/emby-monitor/HeatmapPanel.vue',
    'src/components/emby-monitor/OverviewPanel.vue',
    'src/components/emby-monitor/RankingPanel.vue',
    'src/components/resource/ConflictPreviewModal.vue',
    'src/components/resource/FileSelector.vue',
    'src/components/resource/ShareLinkInput.vue',
    'src/components/resource/TransferProgress.vue',
    'src/components/share-hub/ShareTreeBrowser.vue',
    'src/views/Settings.vue',
    'src/views/files/DualPaneManager.vue',
    'src/views/resources/OfflineDownload.vue',
    'src/views/resources/ResourceTransfer.vue',
    'src/views/share-hub/ShareLibraryTab.vue'
  ]
  it.each(files)('%s 不含写死的十六进制颜色或 rgba', (file) => {
    const source = read(file)
    expect(source).not.toMatch(/#[0-9a-fA-F]{3,8}\b/)
    expect(source).not.toMatch(/rgba?\(/)
  })

  it('深浅两套主题都定义了新增的语义与图表令牌', () => {
    const css = read('src/style.css')
    const rootBlock = css.slice(css.indexOf(':root {'), css.indexOf('html.dark {'))
    const darkBlock = css.slice(css.indexOf('html.dark {'), css.indexOf('}', css.indexOf('html.dark {')))
    for (const token of ['--success', '--warning', '--danger', '--info', '--folder', '--chart-line', '--chart-bar', '--chart-heat-empty', '--chart-cell-gap']) {
      expect(rootBlock).toContain(`${token}:`)
      expect(darkBlock).toContain(`${token}:`)
    }
  })
})

describe('分享库标签按需加载', () => {
  it('ShareHub 不再静态引入各标签组件', () => {
    const source = read('src/views/share-hub/ShareHub.vue')
    expect(source).not.toMatch(/^import \w+ from '\.\/Share\w+Tab\.vue'/m)
    for (const tab of ['ShareRecordsTab', 'ShareReviewTab', 'ShareLibraryTab', 'ShareSelectionTab']) {
      expect(source).toContain(`import('./${tab}.vue')`)
    }
  })
})
