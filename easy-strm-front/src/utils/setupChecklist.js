// 首页“快速开始”配置清单：按 115 账号 → 媒体源 → TMDB → STRM 输出 → 定时任务 → Emby 的顺序检查。
// 数据全部来自已有接口（首页概览、TMDB 配置、STRM 输出、定时任务、Emby 实例），每项独立加载，失败不影响其他项。

const listOf = (response) => {
  const payload = response?.data?.data ?? response?.data
  if (Array.isArray(payload)) return payload
  if (Array.isArray(payload?.data)) return payload.data
  if (Array.isArray(payload?.list)) return payload.list
  return []
}

const totalOf = (response) => {
  const payload = response?.data?.data ?? response?.data
  const total = Number(payload?.total)
  return Number.isFinite(total) ? total : listOf(response).length
}

export const SETUP_STEPS = [
  { key: 'cloud115', title: '添加 115 账号', desc: '扫码登录一个 115 账号，用于取直链和整理', to: '/dashboard/cloud115', action: '去添加' },
  { key: 'source', title: '添加媒体源', desc: '选择要生成 STRM 的本地或 115 目录', to: '/dashboard/files', action: '去添加' },
  { key: 'tmdb', title: '配置 TMDB', desc: '填写 TMDB API Key，用于识别影视信息', to: { path: '/dashboard/recognition', query: { tab: 'tmdb' } }, action: '去配置' },
  { key: 'strm', title: '创建 STRM 输出', desc: '为媒体源指定 STRM 输出目录并生成', to: { path: '/dashboard/files', query: { panel: 'strm' } }, action: '去创建' },
  { key: 'cron', title: '开启定时任务', desc: '让增量同步按计划自动运行', to: '/dashboard/scheduled-tasks', action: '去设置' },
  { key: 'emby', title: '连接 Emby', desc: '添加 Emby 服务器，生成后自动刷新媒体库', to: '/dashboard/emby-management', action: '去连接' }
]

/**
 * 把各接口结果（Promise.allSettled 的 settled 项）换算成每一步的完成状态。
 * done: true 完成 / false 未完成 / null 未知（接口失败）。
 * @param {object} overview 首页概览数据（含 stats.accounts / stats.media_sources），可为空
 * @param {{tmdb?:object, strm?:object, cron?:object, emby?:object}} settled
 */
export const buildSetupChecklist = (overview, settled = {}) => {
  const stats = overview?.stats || null
  const value = (key, read) => {
    const item = settled[key]
    if (!item || item.status !== 'fulfilled') return null
    try { return read(item.value) } catch { return null }
  }
  const state = {
    cloud115: stats ? Number(stats.accounts?.total || 0) > 0 : null,
    source: stats ? Number(stats.media_sources?.total || 0) > 0 : null,
    tmdb: value('tmdb', response => Boolean((response?.data?.data || {}).has_key)),
    strm: value('strm', response => listOf(response).length > 0),
    cron: value('cron', response => totalOf(response) > 0),
    emby: value('emby', response => listOf(response).length > 0)
  }
  const steps = SETUP_STEPS.map(step => ({ ...step, done: state[step.key] }))
  const doneCount = steps.filter(step => step.done === true).length
  const next = steps.find(step => step.done === false) || null
  return { steps, doneCount, total: steps.length, complete: doneCount === steps.length, nextKey: next?.key || null }
}
