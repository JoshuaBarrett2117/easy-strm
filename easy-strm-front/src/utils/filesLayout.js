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
