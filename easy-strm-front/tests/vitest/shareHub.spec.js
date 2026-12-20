import { describe, expect, it } from 'vitest'
import { SHARE_HUB_TABS, episodeTextFor, parseEpisodeNumbers, resolveShareHubTab, shareHubBadges, shareHubLocation } from '../../src/utils/shareHub'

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

describe('手动核对集号解析', () => {
  it('集号 0 合法，去重保序，支持中文逗号与空白分隔', () => {
    expect(parseEpisodeNumbers('0')).toEqual({ episodes: [0], valid: true })
    expect(parseEpisodeNumbers('00')).toEqual({ episodes: [0], valid: true })
    expect(parseEpisodeNumbers(' 0，1 2,1 ')).toEqual({ episodes: [0, 1, 2], valid: true })
  })

  it('空文本得到空列表，负数、小数和非数字无效', () => {
    expect(parseEpisodeNumbers('')).toEqual({ episodes: [], valid: true })
    expect(parseEpisodeNumbers(undefined)).toEqual({ episodes: [], valid: true })
    for (const text of ['-1', '1.5', '1,a', 'E01']) expect(parseEpisodeNumbers(text).valid).toBe(false)
  })

  it('回填：已保存映射中的第 0 集原样回填，识别结果里缺省的 0 视为未知', () => {
    expect(episodeTextFor({ episodes: [{ season_number: 1, episode_number: 0 }, { season_number: 1, episode_number: 1 }] })).toBe('0,1')
    expect(episodeTextFor({ episodes: [], result: { episode_number: 0 } })).toBe('')
    expect(episodeTextFor({ result: { episode_number: 3 } })).toBe('3')
    expect(episodeTextFor(null)).toBe('')
  })
})

describe('查看该分享跳转参数', async () => {
  const { shareTreeQuery } = await import('../../src/utils/shareHub')
  it('带文件时定位到文件，否则只打开目录树', () => {
    expect(shareTreeQuery(5, 42)).toEqual({ share_id: '5', tree_share: '5', tree_file: '42' })
    expect(shareTreeQuery(5)).toEqual({ share_id: '5', tree_share: '5' })
  })
})
