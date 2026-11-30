import { describe, expect, it } from 'vitest'
import { SHARE_HUB_TABS, resolveShareHubTab, shareHubBadges, shareHubLocation } from '../../src/utils/shareHub'

describe('分享库标签', () => {
  it('按流程排列：导入 → 识别 → 核对 → 资源库 → STRM', () => {
    expect(SHARE_HUB_TABS.map(tab => tab.label)).toEqual(['导入', '识别', '核对', '资源库', 'STRM'])
  })

  it('未知或缺省的 tab 回到导入', () => {
    expect(resolveShareHubTab('review')).toBe('review')
    expect(resolveShareHubTab(['strm'])).toBe('strm')
    expect(resolveShareHubTab('bogus')).toBe('import')
    expect(resolveShareHubTab(undefined)).toBe('import')
  })

  it('待处理数映射到标签，0 不显示，资源库没有徽标', () => {
    expect(shareHubBadges({ unsynced_shares: 2, pending_files: 0, failed_files: 5, unapplied_selections: 1 })).toEqual({ import: 2, review: 5, strm: 1 })
    expect(shareHubBadges({})).toEqual({})
    expect(shareHubBadges(null)).toEqual({})
  })

  it('切换标签只保留 tab 与显式筛选', () => {
    expect(shareHubLocation('review', { share_id: '3', status: 'failed' })).toEqual({ path: '/dashboard/share-hub', query: { share_id: '3', status: 'failed', tab: 'review' } })
    expect(shareHubLocation('nope')).toEqual({ path: '/dashboard/share-hub', query: { tab: 'import' } })
  })
})
