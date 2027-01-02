import { describe, expect, it } from 'vitest'
import { browseLocationFromQuery, browseQuery } from '../../src/utils/filesLayout'

describe('文件浏览 URL', () => {
  it('没有 source 时不是浏览视图', () => {
    expect(browseLocationFromQuery({})).toBeNull()
    expect(browseLocationFromQuery({ source: 'abc' })).toBeNull()
  })

  it('本地媒体源：source + path 往返', () => {
    const query = browseQuery({ layout: 'single' }, { sourceId: 3, path: '/电影/2024' })
    expect(query).toEqual({ layout: 'single', source: '3', path: '/电影/2024' })
    expect(browseLocationFromQuery(query)).toEqual({ sourceId: 3, path: '/电影/2024', stack: [] })
  })

  it('115 媒体源：trail 还原面包屑，根目录不写 path', () => {
    const stack = [{ name: '剧集', cid: '111' }, { name: '某剧', cid: '222' }]
    const query = browseQuery({}, { sourceId: 7, path: '222', stack })
    expect(browseLocationFromQuery(query)).toEqual({ sourceId: 7, path: '222', stack })
    expect(browseQuery({ panel: 'strm' }, { sourceId: 7, path: '/' })).toEqual({ panel: 'strm', source: '7' })
  })

  it('损坏的 trail 按空处理；location 为空时清掉浏览参数', () => {
    expect(browseLocationFromQuery({ source: '2', trail: '[{bad' }).stack).toEqual([])
    expect(browseQuery({ source: '2', path: '/a', trail: '[]', layout: 'single' }, null)).toEqual({ layout: 'single' })
  })
})
