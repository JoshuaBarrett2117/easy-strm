// 文件页布局：single（默认，媒体源 + 浏览/识别/整理）或 dual（双栏复制/剪切/粘贴）。
// 优先级：URL ?layout= > 本地记忆 > 默认单栏。
export const FILES_LAYOUT_KEY = 'easy-strm:files-layout'
export const FILES_LAYOUTS = ['single', 'dual']

export const normalizeFilesLayout = (value) => (FILES_LAYOUTS.includes(value) ? value : null)

export const resolveFilesLayout = (queryValue, storage = globalThis.localStorage) => {
  const fromQuery = normalizeFilesLayout(Array.isArray(queryValue) ? queryValue[0] : queryValue)
  if (fromQuery) return fromQuery
  try {
    return normalizeFilesLayout(storage?.getItem?.(FILES_LAYOUT_KEY)) || 'single'
  } catch {
    return 'single'
  }
}

export const rememberFilesLayout = (layout, storage = globalThis.localStorage) => {
  try { storage?.setItem?.(FILES_LAYOUT_KEY, layout) } catch { /* 隐私模式等无法写入时忽略 */ }
}

// STRM 输出抽屉（第 5 阶段）：?panel=strm 打开，&media_source_id= 限定到某个媒体源，缺省为全部媒体源。
export const strmPanelFromQuery = (query = {}) => {
  const open = query.panel === 'strm'
  const id = Number(Array.isArray(query.media_source_id) ? query.media_source_id[0] : query.media_source_id)
  return { open, mediaSourceId: open && Number.isInteger(id) && id > 0 ? id : null }
}

export const strmPanelQuery = (query = {}, mediaSourceId = null, open = true) => {
  const next = { ...query }
  delete next.panel
  delete next.media_source_id
  if (open) {
    next.panel = 'strm'
    if (mediaSourceId) next.media_source_id = String(mediaSourceId)
  }
  return next
}

// 文件浏览（F-1 路由化）：?source=<媒体源ID>&path=<目录> 打开某个媒体源的文件浏览；
// 115 媒体源的 path 是目录 cid，另带 trail=<JSON [{name,cid}]> 还原面包屑。去掉 source 回到媒体源列表。
const first = (value) => (Array.isArray(value) ? value[0] : value)

export const browseLocationFromQuery = (query = {}) => {
  const id = Number(first(query.source))
  if (!Number.isInteger(id) || id <= 0) return null
  let stack = []
  const rawTrail = first(query.trail)
  if (rawTrail) {
    try {
      const parsed = JSON.parse(rawTrail)
      if (Array.isArray(parsed)) stack = parsed.filter(item => item && item.cid).map(item => ({ name: String(item.name ?? ''), cid: String(item.cid) }))
    } catch { /* 链接被截断等情况按根目录处理 */ }
  }
  return { sourceId: id, path: first(query.path) || '', stack }
}

export const browseQuery = (query = {}, location = null) => {
  const next = { ...query }
  delete next.source
  delete next.path
  delete next.trail
  if (!location?.sourceId) return next
  next.source = String(location.sourceId)
  if (location.path && location.path !== '/') next.path = location.path
  if (location.stack?.length) next.trail = JSON.stringify(location.stack.map(item => ({ name: item.name, cid: item.cid })))
  return next
}
