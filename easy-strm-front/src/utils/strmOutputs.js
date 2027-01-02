// STRM 输出（第 5 阶段）：媒体源 = 来源，下挂“整理目标”和“STRM 输出”。这里只放纯函数，便于单测。

export const DEFAULT_STRM_EXTENSION = '.mp4,.avi,.mkv,.mov,.wmv,.flv,.webm,.m4v,.mpeg,.mpg,.3gp,.rmvb,.rm,.vob,.ts,.m2ts,.divx,.asf'

export const STRM_HANDLER_LABELS = {
  full_generate: '全量生成',
  incremental_sync: '目录树增量同步'
}

/** 能挂 STRM 输出的媒体源：115 类型且已关联账号。 */
export const isStrmCapableSource = source => source?.source_type === 'cloud115' && !!source?.cloud115_id

/** 按媒体源分组：返回 [{ source, outputs }]，未关联的输出在最后一组（source 为 null）。 */
export const groupOutputsBySource = (outputs = [], sources = []) => {
  const byId = new Map(sources.map(source => [source.id, { source, outputs: [] }]))
  const unattached = { source: null, outputs: [] }
  for (const output of outputs) {
    const group = output.media_source_id != null ? byId.get(output.media_source_id) : null
    if (group) group.outputs.push(output)
    else unattached.outputs.push(output)
  }
  const groups = [...byId.values()].filter(group => group.outputs.length > 0)
  if (unattached.outputs.length) groups.push(unattached)
  return groups
}

/** 每个媒体源的输出数量；key 0 为未关联。 */
export const countOutputsBySource = (outputs = []) => outputs.reduce((counts, output) => {
  const key = output.media_source_id ?? 0
  counts[key] = (counts[key] || 0) + 1
  return counts
}, {})

/** 新建表单默认值：账号取媒体源账号，网盘目录默认整理目标目录（未配置时用媒体源目录）。 */
export const defaultOutputForm = (source = null) => ({
  id: 0,
  media_source_id: source?.id ?? null,
  cloud115_id: source?.cloud115_id || null,
  net_disk_path: source ? (source.organize_target_path || source.path || '') : '',
  local_path: '',
  extension: DEFAULT_STRM_EXTENSION,
  behavior_sync_enabled: false,
  behavior_sync_interval: 600,
  subtitle_sync_enabled: true
})

export const formFromOutput = output => ({
  id: output.id,
  media_source_id: output.media_source_id ?? null,
  cloud115_id: output.cloud115_id || null,
  net_disk_path: output.net_disk_path || '',
  local_path: output.local_path || '',
  extension: output.extension || DEFAULT_STRM_EXTENSION,
  behavior_sync_enabled: !!output.behavior_sync_enabled,
  behavior_sync_interval: output.behavior_sync_interval || 600,
  subtitle_sync_enabled: output.subtitle_sync_enabled !== false
})

/** 提交体：不含 cron（定时只在定时任务中配置）。 */
export const buildOutputPayload = form => ({
  media_source_id: form.media_source_id ?? null,
  cloud115_id: Number(form.cloud115_id) || 0,
  net_disk_path: String(form.net_disk_path || '').trim(),
  local_path: String(form.local_path || '').trim(),
  extension: String(form.extension || '').trim(),
  behavior_sync_enabled: !!form.behavior_sync_enabled,
  behavior_sync_interval: Math.max(1, Number(form.behavior_sync_interval) || 600),
  subtitle_sync_enabled: form.subtitle_sync_enabled !== false
})

/** 表单校验，返回第一条错误；通过返回空串。 */
export const validateOutputForm = (form, source = null) => {
  if (!form.cloud115_id) return '请选择 115 账号'
  if (source && source.cloud115_id && Number(form.cloud115_id) !== Number(source.cloud115_id)) return 'STRM 输出的 115 账号必须与媒体源一致'
  if (!String(form.net_disk_path || '').trim()) return '请选择网盘目录'
  if (!String(form.local_path || '').trim()) return '请输入本地输出目录'
  if (!String(form.extension || '').trim()) return '请输入视频后缀名'
  return ''
}

/** 定时任务一行摘要，如“全量生成 · 0 0 3 * * * · 启用”。 */
export const scheduleSummary = schedule => {
  const label = STRM_HANDLER_LABELS[schedule?.handler] || schedule?.task_name || '定时任务'
  const state = schedule?.status === 'enabled' ? '启用' : '停用'
  return [label, schedule?.cron_expr, state].filter(Boolean).join(' · ')
}

/** 去定时任务页：已有任务按名称搜索；没有时带参数打开“新建全量生成”。 */
export const scheduleLink = (output, schedule = null) => {
  if (schedule) return { path: '/dashboard/scheduled-tasks', query: { keyword: schedule.task_name } }
  return {
    path: '/dashboard/scheduled-tasks',
    query: { create: 'full_generate', strm_config_id: String(output.id), cloud115_id: String(output.cloud115_id || '') }
  }
}

/** 解析定时任务页的预填参数（?create=full_generate&strm_config_id=&cloud115_id=）。不合法返回 null。 */
export const parseSchedulePrefill = query => {
  const handler = query?.create
  if (handler !== 'full_generate' && handler !== 'incremental_sync') return null
  const strmConfigId = Number(query.strm_config_id)
  const cloud115Id = Number(query.cloud115_id)
  if (!Number.isInteger(strmConfigId) || strmConfigId <= 0) return null
  return {
    handler,
    params: { strm_config_id: strmConfigId, cloud115_id: Number.isInteger(cloud115Id) && cloud115Id > 0 ? cloud115Id : null },
    task_name: `${STRM_HANDLER_LABELS[handler]}-${strmConfigId}`
  }
}
