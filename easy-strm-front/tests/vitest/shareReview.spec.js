import { describe, expect, it } from 'vitest'
import { batchReviewPlan, episodeRange, groupReviewItems, reviewFiltersFromQuery, reviewFiltersQuery, seriesDirectory } from '../../src/utils/shareReview'

const tv = (id, file, season, episode, extra = {}) => ({ id, share_id: 1, share_name: 'S', file_name: file, parsed_title: '黑镜', media_type: 'tv', status: 'failed', episodes: [{ season_number: season, episode_number: episode }], ...extra })

describe('核对中心：分组与筛选', () => {
  it('季目录不参与分组，同一部剧各季落在同一组', () => {
    expect(seriesDirectory('剧集/黑镜/Season 1/a.mkv')).toBe('剧集/黑镜')
    expect(seriesDirectory('剧集/黑镜/第2季/b.mkv')).toBe('剧集/黑镜')
    expect(seriesDirectory('电影/盗梦空间 (2010)/x.mkv')).toBe('电影/盗梦空间 (2010)')
    const groups = groupReviewItems([
      tv(1, '剧集/黑镜/Season 1/a.mkv', 1, 1),
      tv(2, '剧集/黑镜/Season 1/b.mkv', 1, 2),
      tv(3, '剧集/黑镜/Season 2/c.mkv', 2, 1),
      { id: 4, share_id: 1, file_name: '电影/盗梦空间/x.mkv', parsed_title: 'Inception', media_type: 'movie', status: 'pending' }
    ])
    expect(groups).toHaveLength(2)
    expect(groups[0]).toMatchObject({ count: 3, failed: 3, mediaType: 'tv', episodeRange: 'S01E01–E02、S02E01' })
    expect(groups[1]).toMatchObject({ count: 1, title: 'Inception', episodeRange: '' })
  })

  it('季集范围去重排序', () => {
    expect(episodeRange([tv(1, 'a', 1, 3), tv(2, 'b', 1, 1), tv(3, 'c', 1, 3)])).toBe('S01E01–E03')
  })

  it('筛选 ⇄ URL：默认值不写，保留 tab 等其他参数，非法值回退默认', () => {
    const query = reviewFiltersQuery({ tab: 'review' }, { status: 'failed', shareID: 8, keyword: '黑镜', page: 3, view: 'group' })
    expect(query).toEqual({ tab: 'review', status: 'failed', share_id: '8', q: '黑镜', page: '3', view: 'group' })
    expect(reviewFiltersFromQuery(query)).toEqual({ status: 'failed', shareID: 8, keyword: '黑镜', page: 3, view: 'group' })
    expect(reviewFiltersQuery({ tab: 'review', page: '2' }, { status: 'failed,pending', page: 1, view: 'file' })).toEqual({ tab: 'review' })
    expect(reviewFiltersFromQuery({ status: 'x', share_id: '-1', page: 'a' })).toEqual({ status: 'failed,pending', shareID: null, keyword: '', page: 1, view: 'file' })
  })

  it('批量核对：电视剧第一条用表单季集，其余用自己的季集，没有季集的跳过；电影不需要季集', () => {
    const rows = [tv(1, 'a', 1, 1), tv(2, 'b', 1, 5), { ...tv(3, 'c', 1, 1), episodes: [] }]
    const { plan, skipped } = batchReviewPlan(rows, { type: 'tv', season: 2, episodes: [7] })
    expect(plan.map(p => [p.row.id, p.episodes])).toEqual([[1, [{ season_number: 2, episode_number: 7 }]], [2, [{ season_number: 1, episode_number: 5 }]]])
    expect(skipped.map(r => r.id)).toEqual([3])
    expect(batchReviewPlan(rows, { type: 'movie' }).plan).toHaveLength(3)
  })
})
