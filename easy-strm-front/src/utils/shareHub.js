// 分享库页面：标签定义、待处理数映射。
// 流程顺序：导入 → 识别 → 核对 → 资源库 → STRM。

export const SHARE_HUB_PATH = '/dashboard/share-hub'

export const SHARE_HUB_TABS = [
  { name: 'import', label: '导入', summaryKey: 'unsynced_shares', badgeTitle: '尚未同步文件的分享' },
  { name: 'identify', label: '识别', summaryKey: 'pending_files', badgeTitle: '待识别的分享文件' },
  { name: 'review', label: '核对', summaryKey: 'failed_files', badgeTitle: '识别失败、待手动核对的文件' },
  { name: 'library', label: '资源库', summaryKey: '', badgeTitle: '' },
  { name: 'strm', label: 'STRM', summaryKey: 'unapplied_selections', badgeTitle: '已改选、尚未应用的来源' }
]

export const DEFAULT_SHARE_HUB_TAB = 'import'

/** 规范化 ?tab=，未知值回到默认标签。 */
export const resolveShareHubTab = (value) => {
  const name = Array.isArray(value) ? value[0] : value
  return SHARE_HUB_TABS.some(tab => tab.name === name) ? name : DEFAULT_SHARE_HUB_TAB
}

/** 汇总接口 → { tabName: count }，只保留大于 0 的数量。 */
export const shareHubBadges = (summary = {}) => {
  const badges = {}
  for (const tab of SHARE_HUB_TABS) {
    const count = tab.summaryKey ? Number(summary?.[tab.summaryKey]) || 0 : 0
    if (count > 0) badges[tab.name] = count
  }
  return badges
}

/** 切换标签时的 URL：只保留 tab，丢弃上一个标签自己的筛选参数（share_id、status、media_id 等）。 */
export const shareHubLocation = (tab, query = {}) => ({ path: SHARE_HUB_PATH, query: { ...query, tab: resolveShareHubTab(tab) } })

/**
 * 解析手动核对填写的集号文本（逗号/中文逗号/空白分隔），集号 0（SxxE00、第0集）合法。
 * 返回 { episodes, valid }：valid=false 表示存在非整数或负数等无效片段；空文本得到空列表（由调用方提示必填）。
 * 只按分隔符切分后的非空片段计算，避免首尾空白被 Number('') 误当成第 0 集。
 */
export const parseEpisodeNumbers = (text) => {
  const tokens = String(text ?? '').split(/[,，\s]+/).filter(Boolean)
  const valid = tokens.every(token => /^\d+$/.test(token))
  const episodes = valid ? [...new Set(tokens.map(Number))] : []
  return { episodes, valid }
}

/** 回填手动核对的集号文本：优先已保存的季集映射（含第 0 集）；只有识别结果里的正集号才回填，缺省的 0 视为未知。 */
export const episodeTextFor = (item) => {
  const mapped = (item?.episodes || []).map(value => value.episode_number).filter(Number.isInteger)
  if (mapped.length) return mapped.join(',')
  const fallback = Number(item?.result?.episode_number)
  return Number.isInteger(fallback) && fallback > 0 ? String(fallback) : ''
}

/** “查看该分享”跳转参数：按分享筛选列表，并打开目录树定位到文件（fileId 可缺省，仅打开目录树）。 */
export const shareTreeQuery = (shareId, fileId) => {
  const query = { share_id: String(shareId), tree_share: String(shareId) }
  if (Number(fileId) > 0) query.tree_file = String(fileId)
  return query
}
