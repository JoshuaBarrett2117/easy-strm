// 整理预览的纯函数：行主键、汇总统计、本地应用手动识别与重命名覆盖。

/** 预览/候选行的覆盖键（云盘文件 ID 或本地文件 ID）。 */
export function getOverrideKey(row) {
  if (!row) return ''
  return row.cloud_id || row.file_id || row.cloudID || row.fileID || row.id || ''
}

/** 预览汇总：识别失败的不计入可执行，冲突的仍计入可执行。 */
export function summarizePreview(items) {
  const summary = { total: items.length, conflicts: 0, failed: 0, processable: 0 }
  for (const item of items) {
    if (item.identify_error) {
      summary.failed += 1
      continue
    }
    if (item.conflict) summary.conflicts += 1
    summary.processable += 1
  }
  return summary
}

/** 把手动识别结果合到预览行上；override 为空表示撤销修正。 */
export function mergeManualOverride(baseRow, override) {
  const nextRow = { ...baseRow, ...(override || {}) }
  if (override) {
    nextRow.identify_error = ''
    nextRow.manual_override = true
  } else {
    nextRow.manual_override = false
  }
  return nextRow
}

/** 用户改过新文件名时，同步替换目标路径的最后一段。 */
export function applyRenameOverride(row, renameOverrides) {
  const key = getOverrideKey(row)
  const renameOverride = key ? renameOverrides?.[key] : null
  if (!renameOverride?.new_name) return row
  const nextRow = { ...row, new_name: renameOverride.new_name.trim() }
  if (nextRow.new_path) {
    const lastSep = Math.max(nextRow.new_path.lastIndexOf('/'), nextRow.new_path.lastIndexOf('\\'))
    nextRow.new_path = lastSep >= 0 ? `${nextRow.new_path.substring(0, lastSep + 1)}${nextRow.new_name}` : nextRow.new_name
  }
  return nextRow
}
