// 媒体源列表与表单共用的选项、默认值和展示文案（纯函数，便于单测）。

export const mediaTypeOptions = [
  { label: '全部', value: 'all' },
  { label: '电影', value: 'movie' },
  { label: '剧集', value: 'tv' }
]

export const metadataSourceOptions = [
  { label: '自动（跟随系统设置）', value: 'auto' },
  { label: 'TMDB', value: 'tmdb' },
  { label: 'MetaTube', value: 'metatube' }
]

export const conflictPolicyOptions = [
  { label: '跳过', value: 'skip' },
  { label: '覆盖', value: 'overwrite' },
  { label: '追加序号', value: 'suffix' }
]

/** 新建（不传 row）或编辑（传入列表行）时的表单初始值。 */
export function buildMediaSourceForm(row = null) {
  if (!row) {
    return {
      id: null,
      name: '',
      source_type: 'local',
      path: '',
      cloud115_id: null,
      watch_path: '',
      organize_target_path: '',
      media_type: 'all',
      metadata_source: 'auto',
      conflict_policy: 'skip',
      operation_mode: 'move',
      enabled: true,
      auto_organize: false,
      watch_enabled: false,
      watch_interval: 1800,
      emby_library_id: ''
    }
  }
  return {
    id: row.id,
    name: row.name || '',
    source_type: row.source_type || 'local',
    path: row.path || '',
    cloud115_id: row.cloud115_id || null,
    watch_path: row.watch_path || row.path || '',
    organize_target_path: row.organize_target_path || '',
    media_type: row.media_type || 'all',
    metadata_source: row.metadata_source || 'auto',
    conflict_policy: row.conflict_policy || 'skip',
    operation_mode: row.operation_mode || 'move',
    enabled: row.enabled !== false,
    auto_organize: row.auto_organize || false,
    watch_enabled: row.watch_enabled || false,
    watch_interval: row.watch_interval || 1800,
    emby_library_id: row.emby_library_id || ''
  }
}

export function cloud115FeatureStatusOf(form) {
  if (!form?.watch_enabled) return { type: 'info', label: '未开启' }
  if (form.auto_organize) return { type: 'success', label: '自动整理中' }
  return { type: 'warning', label: '仅监控' }
}

export function getWatchStatusType(source) {
  if (!source?.enabled) return 'default'
  if (!source?.watch_enabled) return 'info'
  if (source.watch_running === false) return 'error'
  if (source.auto_organize) return 'success'
  return 'warning'
}

export function getWatchStatusLabel(source) {
  if (!source?.enabled) return '媒体源已停用'
  if (!source?.watch_enabled) return '未开启'
  if (source.watch_running === false) return '监控未运行'
  if (source.auto_organize) return '自动整理中'
  return source?.source_type === 'local' ? '自动监控中' : '仅监控'
}

const formatInterval = interval => {
  if (interval >= 3600 && interval % 3600 === 0) return `${interval / 3600} 小时`
  if (interval >= 60 && interval % 60 === 0) return `${interval / 60} 分钟`
  return `${interval} 秒`
}

export function getWatchStatusDescription(source) {
  if (!source?.enabled) return '停用状态下不会启动监控'
  if (!source?.watch_enabled) return '未监控新增文件'
  if (source.watch_running === false) return '配置已保存，但后台监听启动失败'
  if (source?.source_type === 'local') {
    return source.auto_organize ? '本地目录实时监控并自动整理' : '本地目录实时监控，当前仅监控不整理'
  }
  const every = `每 ${formatInterval(source.watch_interval || 1800)}扫描新增文件`
  return source.auto_organize ? `${every}并自动整理` : `${every}，仅监控不整理`
}

const MEDIA_TYPE_NAMES = { all: '全部', movie: '电影', tv: '剧集' }
const CONFLICT_POLICY_NAMES = { skip: '跳过', overwrite: '覆盖', suffix: '追加序号' }
const OPERATION_MODE_NAMES = { move: '移动', copy: '复制', hardlink: '硬链接', symlink: '软链接' }
const METADATA_SOURCE_NAMES = { auto: '自动数据源', tmdb: 'TMDB', metatube: 'MetaTube' }

export function getOrganizeDefaultsSummary(source) {
  if (!source) return '未配置'
  return [
    MEDIA_TYPE_NAMES[source.media_type] || '全部',
    METADATA_SOURCE_NAMES[source.metadata_source] || '自动数据源',
    CONFLICT_POLICY_NAMES[source.conflict_policy] || '跳过',
    OPERATION_MODE_NAMES[source.operation_mode] || '移动'
  ].join(' / ')
}
