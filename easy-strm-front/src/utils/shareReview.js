// 手动核对中心的纯函数：按作品分组、季集范围、筛选 ⇄ URL、批量核对的季集来源。

export const REVIEW_STATUS_DEFAULT = 'failed,pending'
const REVIEW_STATUSES = [REVIEW_STATUS_DEFAULT, 'failed', 'pending']

const first = value => (Array.isArray(value) ? value[0] : value)
const positiveInt = value => {
  const n = Number(first(value))
  return Number.isInteger(n) && n > 0 ? n : null
}

/** URL → 筛选条件（status、share_id、keyword、page、view） */
export const reviewFiltersFromQuery = (query = {}) => ({
  status: REVIEW_STATUSES.includes(first(query.status)) ? first(query.status) : REVIEW_STATUS_DEFAULT,
  shareID: positiveInt(query.share_id),
  keyword: String(first(query.q) ?? ''),
  page: positiveInt(query.page) || 1,
  view: first(query.view) === 'group' ? 'group' : 'file'
})

/** 筛选条件 → URL，默认值不写；其他参数（tab、media_id 等）保留 */
export const reviewFiltersQuery = (query = {}, filters = {}) => {
  const next = { ...query }
  for (const key of ['status', 'share_id', 'q', 'page', 'view']) delete next[key]
  if (filters.status && filters.status !== REVIEW_STATUS_DEFAULT) next.status = filters.status
  if (filters.shareID) next.share_id = String(filters.shareID)
  if (filters.keyword) next.q = filters.keyword
  if (filters.page > 1) next.page = String(filters.page)
  if (filters.view === 'group') next.view = 'group'
  return next
}

const pad = n => String(n).padStart(2, '0')
export const episodeLabel = item => (item?.episodes || [])
  .map(e => `S${pad(e.season_number)}E${pad(e.episode_number)}`).join('、')

/** 作品所在目录：去掉文件名和 Season/S01/第1季 这类季目录，同一部剧各季落在同一组 */
export const seriesDirectory = (fileName = '') => {
  const parts = String(fileName).split(/[\\/]/).filter(Boolean)
  parts.pop()
  while (parts.length && /^(season\s*\d+|s\d{1,2}|第\s*[\d一二三四五六七八九十百]+\s*季|specials?)$/i.test(parts[parts.length - 1].trim())) parts.pop()
  return parts.join('/')
}

const normalizeTitle = value => String(value || '').trim().toLowerCase().replace(/[\s._\-·:：]+/g, ' ')

/** 当前页按“分享 + 作品目录 + 解析片名”分组，保持首次出现的顺序 */
export const groupReviewItems = (items = []) => {
  const groups = new Map()
  for (const item of items) {
    const dir = seriesDirectory(item.file_name)
    const title = item.parsed_title || item.result?.title || dir.split('/').pop() || item.file_name
    const key = `${item.share_id}|${dir}|${normalizeTitle(title)}`
    if (!groups.has(key)) groups.set(key, { key, share_id: item.share_id, share_name: item.share_name, directory: dir, title, items: [] })
    groups.get(key).items.push(item)
  }
  return [...groups.values()].map(group => ({
    ...group,
    count: group.items.length,
    failed: group.items.filter(item => item.status === 'failed').length,
    mediaType: group.items.some(item => item.media_type === 'tv' || (item.episodes || []).length) ? 'tv' : (group.items[0]?.media_type || ''),
    episodeRange: episodeRange(group.items)
  }))
}

/** 季集范围摘要：S01E01–E10、S02E01–E08；没有季集时返回空串 */
export const episodeRange = (items = []) => {
  const bySeason = new Map()
  for (const item of items) for (const e of item.episodes || []) {
    if (!bySeason.has(e.season_number)) bySeason.set(e.season_number, [])
    bySeason.get(e.season_number).push(e.episode_number)
  }
  return [...bySeason.entries()].sort((a, b) => a[0] - b[0]).map(([season, eps]) => {
    const sorted = [...new Set(eps)].sort((a, b) => a - b)
    return sorted.length > 1 ? `S${pad(season)}E${pad(sorted[0])}–E${pad(sorted[sorted.length - 1])}` : `S${pad(season)}E${pad(sorted[0])}`
  }).join('、')
}

/**
 * 批量核对：同一个候选应用到多条。电视剧每条用它自己已解析的季集（第一条用弹窗里填写的），
 * 没有季集的电视剧文件无法确定集号，跳过并计数。
 */
export const batchReviewPlan = (rows = [], { type, season, episodes } = {}) => {
  const plan = []
  const skipped = []
  rows.forEach((row, index) => {
    if (type !== 'tv') { plan.push({ row, episodes: [] }); return }
    if (index === 0) { plan.push({ row, episodes: episodes.map(v => ({ season_number: season, episode_number: v })) }); return }
    const own = (row.episodes || []).filter(e => Number.isInteger(e.season_number) && Number.isInteger(e.episode_number))
    if (own.length) plan.push({ row, episodes: own.map(e => ({ season_number: e.season_number, episode_number: e.episode_number })) })
    else skipped.push(row)
  })
  return { plan, skipped }
}
