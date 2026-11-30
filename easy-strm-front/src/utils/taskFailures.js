// 任务失败项：按原因分组、复制文本、导出 CSV。任务中心详情抽屉使用。

export const FAILURE_GROUP_META = {
  emby_library_refresh_failed: { label: 'Emby 媒体库刷新失败', tagType: 'error' },
  identify_failed: { label: '识别失败', tagType: 'warning' },
  organize_failed: { label: '整理失败', tagType: 'error' },
  cloud115_auth_failed: { label: '115 账号失效', tagType: 'error' },
  cloud115_failed: { label: '115 操作失败', tagType: 'error' },
  scan_failed: { label: '扫描失败', tagType: 'warning' },
  target_path: { label: '目标路径异常', tagType: 'warning' },
  partial_failed: { label: '部分失败', tagType: 'warning' },
  conflict_skipped: { label: '冲突跳过', tagType: 'warning' },
  panic: { label: '异常中断', tagType: 'error' },
  other: { label: '其他失败', tagType: 'info' }
}

const GROUP_ORDER = Object.keys(FAILURE_GROUP_META)

/** 统一失败项字段（兼容 fileName / fileID 等旧写法）。 */
export const normalizeFailedItems = (items) => {
  if (!Array.isArray(items)) return []
  return items
    .map(item => ({
      file_id: item?.file_id || item?.fileID || '',
      file_name: item?.file_name || item?.fileName || item?.file_id || '',
      category: item?.category || '',
      reason: item?.failure_reason || item?.reason || '',
      ai_used: Boolean(item?.ai_used),
      ai_scene: item?.ai_scene || '',
      metadata_source: item?.metadata_source || ''
    }))
    .filter(item => item.file_id || item.file_name)
}

/** 由分类或原因文本推断分组键。 */
export const failureGroupKey = (category, reason) => {
  const normalized = String(category || '').trim()
  if (normalized) return FAILURE_GROUP_META[normalized] ? normalized : 'other'
  const text = String(reason || '').toLowerCase()
  if (text.includes('identify') || text.includes('tmdb') || text.includes('recogniz') || text.includes('识别')) return 'identify_failed'
  if (text.includes('organize') || text.includes('move') || text.includes('copy') || text.includes('整理')) return 'organize_failed'
  if (text.includes('cookie') || text.includes('auth') || text.includes('unauthorized')) return 'cloud115_auth_failed'
  if (text.includes('cloud115') || text.includes('115')) return 'cloud115_failed'
  if (text.includes('scan') || text.includes('list') || text.includes('扫描')) return 'scan_failed'
  if (text.includes('target') && text.includes('path')) return 'target_path'
  if (text.includes('partial') || text.includes('部分')) return 'partial_failed'
  if (text.includes('conflict') || text.includes('冲突')) return 'conflict_skipped'
  if (text.includes('panic') || text.includes('exception')) return 'panic'
  return 'other'
}

/**
 * 按分组 → 原因两级归并：每组下按相同原因折叠，原因按数量倒序。
 * 返回 [{ key, label, tagType, count, reasons: [{ reason, items }] }]
 */
export const groupFailedItems = (items) => {
  const groups = new Map()
  for (const item of normalizeFailedItems(items)) {
    const key = failureGroupKey(item.category, item.reason)
    if (!groups.has(key)) groups.set(key, { key, ...FAILURE_GROUP_META[key], count: 0, reasonMap: new Map() })
    const group = groups.get(key)
    group.count += 1
    const reason = item.reason || '未提供失败原因'
    if (!group.reasonMap.has(reason)) group.reasonMap.set(reason, [])
    group.reasonMap.get(reason).push(item)
  }
  return GROUP_ORDER.filter(key => groups.has(key)).map(key => {
    const { reasonMap, ...group } = groups.get(key)
    return { ...group, reasons: [...reasonMap.entries()].map(([reason, list]) => ({ reason, items: list })).sort((a, b) => b.items.length - a.items.length) }
  })
}

/** 复制用纯文本：每行“文件名\t原因”。 */
export const failedItemsToText = (items) => normalizeFailedItems(items).map(item => `${item.file_name}\t${item.reason || ''}`).join('\n')

const csvCell = (value) => {
  const text = String(value ?? '')
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text
}

/** 导出 CSV（带 BOM，Excel 直接打开不乱码）。 */
export const failedItemsToCSV = (items) => {
  const header = ['文件名', '文件ID', '分组', '原因']
  const rows = normalizeFailedItems(items).map(item => [item.file_name, item.file_id, FAILURE_GROUP_META[failureGroupKey(item.category, item.reason)].label, item.reason])
  return '\uFEFF' + [header, ...rows].map(row => row.map(csvCell).join(',')).join('\r\n')
}

/** 浏览器下载文本文件。 */
export const downloadTextFile = (filename, content, type = 'text/csv;charset=utf-8') => {
  const blob = new Blob([content], { type })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
