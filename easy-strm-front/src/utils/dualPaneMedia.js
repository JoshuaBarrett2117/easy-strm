// 双栏文件管理器里的“识别 / 整理”：把某一栏当前所在位置映射到一个媒体源。
// 识别、整理接口都按媒体源工作，而双栏的位置可以是任意 115 账号，所以采取保守规则：
//   - 本地位置本身就是本地媒体源，直接使用；
//   - 115 位置只有当前目录位于同一 115 账号某个媒体源的目录（或其子目录）下才启用，取目录最长（最具体）的那个；
//   - 其余情况禁用，并给出原因。

/** 规范化 115 文本路径：统一斜杠、去掉重复与末尾斜杠，根目录为 '/'。 */
export function normalizeCloudPath(path) {
  const text = String(path || '').trim().replace(/\\/g, '/').replace(/\/{2,}/g, '/')
  if (!text || text === '/') return '/'
  const withLead = text.startsWith('/') ? text : `/${text}`
  return withLead.replace(/\/+$/, '') || '/'
}

/** 由面包屑（第一项是账号根）拼出 115 当前目录的文本路径。 */
export function cloudDisplayPathFromHistory(history) {
  const names = (Array.isArray(history) ? history : []).slice(1).map(item => String(item?.name || '').trim()).filter(Boolean)
  return normalizeCloudPath(`/${names.join('/')}`)
}

const isUnder = (path, root) => root === '/' || path === root || path.startsWith(`${root}/`)

/**
 * @param {object} args
 * @param {{type: string, id: number, name?: string} | null} args.location 当前栏的位置
 * @param {string} args.path 当前栏的目录（本地为相对媒体源根的路径，115 为目录 CID）
 * @param {Array<{name: string, path: string}>} args.history 当前栏面包屑
 * @param {Array<object>} args.mediaSources 全部媒体源
 * @returns {{enabled: boolean, reason: string, source: object|null, sourcePath: string, displayPath: string, isCloud115: boolean}}
 */
export function resolvePaneMediaSource({ location, path, history, mediaSources }) {
  const sources = Array.isArray(mediaSources) ? mediaSources : []
  const disabled = (reason, extra = {}) => ({ enabled: false, reason, source: null, sourcePath: '/', displayPath: '/', isCloud115: false, ...extra })
  if (!location) return disabled('请先选择位置')

  if (location.type === 'local') {
    const source = sources.find(item => item.source_type === 'local' && Number(item.id) === Number(location.id))
    const rel = String(path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
    const sourcePath = rel ? `/${rel}` : '/'
    if (!source) return disabled('找不到这个本地位置对应的媒体源，请刷新页面后重试', { displayPath: sourcePath })
    return { enabled: true, reason: '', source, sourcePath, displayPath: sourcePath, isCloud115: false }
  }

  if (location.type === 'cloud115') {
    const displayPath = cloudDisplayPathFromHistory(history)
    const candidates = sources.filter(item => item.source_type === 'cloud115' && Number(item.cloud115_id) === Number(location.id))
    if (!candidates.length) {
      return disabled('该 115 账号还没有媒体源，识别和整理需要先在单栏新增一个 115 媒体源', { displayPath, isCloud115: true })
    }
    const matched = candidates
      .map(item => ({ item, root: normalizeCloudPath(item.path) }))
      .filter(({ root }) => isUnder(displayPath, root))
      .sort((a, b) => b.root.length - a.root.length)[0]
    if (!matched) {
      const roots = candidates.map(item => normalizeCloudPath(item.path)).join('、')
      return disabled(`当前目录 ${displayPath} 不在该账号任何媒体源目录（${roots}）下`, { displayPath, isCloud115: true })
    }
    // 与单栏文件浏览一致：位于媒体源根目录时传媒体源路径，进入子目录后传目录 CID。
    const sourcePath = displayPath === matched.root ? (matched.item.path || '/') : String(path || matched.item.path || '/')
    return { enabled: true, reason: '', source: matched.item, sourcePath, displayPath, isCloud115: true }
  }

  return disabled(`不支持的位置类型：${location.type}`)
}

/** 双栏条目 → 媒体源文件接口使用的文件 ID（本地为相对路径，115 为文件 ID / 目录 CID）。 */
export function paneItemFileId(location, item) {
  if (!item) return ''
  return location?.type === 'local' ? String(item.path || item.id || '').replace(/^\/+/, '') : String(item.id || '')
}
