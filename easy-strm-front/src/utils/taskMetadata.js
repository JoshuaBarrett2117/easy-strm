// 任务详情“任务元数据”区：字段中文名与取值格式化。

export const TASK_METADATA_LABELS = {
  exported_files: '已生成 STRM 文件数',
  output_path: '服务器导出目录',
  errors: '失败详情',
  source_id: '来源ID',
  source_name: '来源媒体源',
  source_type: '来源类型',
  source_path: '来源路径',
  organize_target_path: '整理目标',
  media_type: '媒体类型',
  conflict_policy: '冲突策略',
  operation_mode: '整理方式',
  watch_interval: '监控间隔',
  trigger_mode: '触发方式',
  detected_files: '检测文件数',
  success_files: '成功数',
  failed_files: '失败数',
  skipped_files: '跳过数',
  result_summary: '结果概览',
  failure_category: '失败分类',
  failure_reason: '失败原因',
  failed_item_count: '失败文件数',
  server_id: 'Emby 实例 ID',
  server_name: 'Emby 实例',
  operation: '操作类型',
  record_ids: '目标分享', file_id: '目标文件', blocking_task_ids: '等待任务', cancellable: '允许取消等待', result: '执行结果', recoverable_operation: '重启自动恢复',
  target: '操作目标',
  origin: '发起方式',
  current_step: '当前步骤',
  remote_task_id: 'Emby 任务 ID',
  success_count: '成功数量',
  failed_count: '失败数量',
  submitted_count: '已提交数量',
  library_id: 'Emby 媒体库 ID',
  library_name: 'Emby 媒体库',
  strm_count: 'STRM 视频数量',
  covered_before: '执行前已有主图',
  covered_after: '执行后已有主图',
  generated_cover_count: '本次新增主图',
  missing_cover_count: '仍缺少主图',
  conclusion: '执行结论'
}
export const TASK_METADATA_LABELS_EXTRA = {
  credentials_redacted: '凭据已脱敏',
  cron_handler: '定时任务处理器'
}
Object.assign(TASK_METADATA_LABELS, TASK_METADATA_LABELS_EXTRA)

const HIDDEN_KEYS = new Set(['failed_items', 'steps', 'preview_path'])

/** 把 metadata 转成 [{ key, label, value }] 展示行。 */
export const taskMetadataRows = (metadata) => {
  if (!metadata || typeof metadata !== 'object' || Array.isArray(metadata)) return []
  return Object.entries(metadata)
    .filter(([key, value]) => !HIDDEN_KEYS.has(key) && value !== null && value !== undefined && value !== '')
    .map(([key, value]) => {
      let formatted = value
      if (key === 'trigger_mode') {
        formatted = value === 'polling' ? '115 轮询监控' : value === 'fsnotify' ? '本地实时监控' : value
      } else if (key === 'media_type') {
        formatted = ({ all: '全部', movie: '电影', tv: '剧集' })[value] || value
      } else if (key === 'conflict_policy') {
        formatted = ({ skip: '跳过', overwrite: '覆盖', suffix: '追加序号' })[value] || value
      } else if (key === 'operation_mode') {
        formatted = ({ move: '移动', copy: '复制', hardlink: '硬链接', symlink: '软链接' })[value] || value
      } else if (key === 'operation') {
        formatted = ({ share_delete: '删除分享', share_clear: '清空分享文件记录', share_media_delete: '删除分享文件记录', strm_scan_capture: '扫描 STRM 并生成视频封面', media_info: '媒体信息提取', subtitle_scan: '外挂字幕扫描', metadata_refresh: '元数据刷新' })[value] || value
      } else if (key === 'watch_interval' && Number.isFinite(Number(value))) {
        formatted = `${value} 秒`
      } else if (key === 'errors' && Array.isArray(value)) {
        formatted = value.join('\n') || '无'
      } else if (['record_ids','blocking_task_ids'].includes(key) && Array.isArray(value)) {
        formatted = value.join('、') || '无'
      } else if (Array.isArray(value)) {
        formatted = `${value.length} 项`
      } else if (typeof value === 'object') {
        formatted = JSON.stringify(value)
      }

      return {
        key,
        label: TASK_METADATA_LABELS[key] || key,
        value: String(formatted)
      }
    })
}
