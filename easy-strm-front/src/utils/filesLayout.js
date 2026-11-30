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
