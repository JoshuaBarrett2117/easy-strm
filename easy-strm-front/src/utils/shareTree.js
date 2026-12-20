// 分享目录树（ShareTreeBrowser）的节点构造与定位参数，纯函数便于测试。
// 后端 GET /media/share-records/:id/tree 返回某目录的 dirs（全部子目录）与按页的 files。

export const SHARE_TREE_PAGE_SIZE = 500
export const SHARE_TREE_MAX_PAGE_SIZE = 2000

export const dirKey = (path) => `d:${path}`
export const fileKey = (id) => `f:${id}`
export const moreKey = (dir) => `more:${dir}`

const STATUS = {
  identified: { type: 'success', label: '已识别' },
  failed: { type: 'error', label: '识别失败' },
  pending: { type: 'default', label: '待识别' },
  ignored: { type: 'warning', label: '已屏蔽' }
}

/** 文件识别状态标签；文件在网盘已失效时优先显示失效。 */
export const shareTreeStatus = (file) => {
  if (file && file.available === false) return { type: 'warning', label: '文件已失效' }
  return STATUS[file?.status] || { type: 'default', label: file?.status || '未知' }
}

/** 识别结果摘要：标题 (年份) · S01E02/E03。 */
export const shareTreeMediaText = (file) => {
  if (!file?.title) return ''
  const year = file.year ? ` (${file.year})` : ''
  const episodes = (file.episodes || []).map(e => `S${String(e.season_number).padStart(2, '0')}E${String(e.episode_number).padStart(2, '0')}`)
  return `${file.title}${year}${episodes.length ? ' · ' + episodes.join('/') : ''}`
}

/** 把一页目录内容转成 n-tree 节点；loaded 为该目录已加载的文件数（含本页），不足 file_total 时追加“加载更多”节点。 */
export const buildShareTreeNodes = (page, loaded = (page?.files || []).length) => {
  const dirs = (page?.dirs || []).map(dir => ({ key: dirKey(dir.path), label: dir.name, kind: 'dir', isLeaf: false, dir }))
  const files = (page?.files || []).map(file => ({ key: fileKey(file.id), label: file.name, kind: 'file', isLeaf: true, file }))
  const nodes = [...dirs, ...files]
  const total = Number(page?.file_total) || 0
  if (loaded < total) nodes.push({ key: moreKey(page?.path || ''), label: `加载更多文件（已显示 ${loaded} / ${total}）`, kind: 'more', isLeaf: true, dirPath: page?.path || '', offset: loaded })
  if ((Number(page?.dir_total) || 0) > dirs.length) nodes.push({ key: `${moreKey(page?.path || '')}:dirs`, label: `子目录过多，仅显示前 ${dirs.length} / ${page.dir_total} 个`, kind: 'note', isLeaf: true, disabled: true })
  return nodes
}

/** 定位文件时首次加载该目录的条数：覆盖到目标下标，按页对齐，不超过后端上限。 */
export const revealPageSize = (index) => {
  const needed = Math.ceil((Math.max(Number(index) || 0, 0) + 1) / SHARE_TREE_PAGE_SIZE) * SHARE_TREE_PAGE_SIZE
  return Math.min(Math.max(needed, SHARE_TREE_PAGE_SIZE), SHARE_TREE_MAX_PAGE_SIZE)
}
