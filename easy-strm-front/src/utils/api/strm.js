import { api } from './request'

export const getPlaybackRecords = (params, signal) => api.get('/playback-records', { params, signal, skipGlobalErrorMessage: true })

// 第 5 阶段：STRM 输出挂在媒体源下（原 STRM 配置），定时只在定时任务中配置。
// 旧接口 /strm/config 后端保留一个版本兼容，前端已不再调用。
export const getStrmOutputs = (params = {}) => api.get('/strm/outputs', { params })
export const createStrmOutput = (data) => api.post('/strm/outputs', data)
export const updateStrmOutput = (id, data) => api.put(`/strm/outputs/${id}`, data)
export const setStrmOutputMediaSource = (id, mediaSourceId) => api.put(`/strm/outputs/${id}/media-source`, { media_source_id: mediaSourceId ?? null })
export const deleteStrmOutput = (id) => api.delete(`/strm/outputs/${id}`)
export const generateFullStrmOutput = (id, clearBeforeGenerate = false) => api.post(`/strm/outputs/${id}/generate/full`, { clear_before_generate: clearBeforeGenerate })

/**
 * 从整理结果生成 STRM 文件
 * 整理完成后触发，根据媒体源和目标路径自动匹配 STRM 配置并异步生成
 * @param {Object} data - 请求参数
 * @param {number} data.source_id - 媒体源 ID
 * @param {string[]} data.target_paths - 整理后的目标路径列表
 * @param {number} [data.strm_config_id=0] - STRM 配置 ID，0 表示自动匹配
 * @returns {Promise} 生成结果
 */
export const generateStrmFromOrganize = (data) => {
  return api.post('/strm/config/generate/from-organize', data)
}

export const getLogFiles = () => {
  return api.get('/logs')
}

// filters: { level: 'INFO'|'WARN'|'ERROR'|'', q: '关键字，空格分隔需全部命中' }
export const getLogFileContent = (filename, lines = 500, filters = {}) => {
  const params = { lines }
  if (filters.level) params.level = filters.level
  if (filters.q) params.q = filters.q
  return api.get(`/logs/${filename}`, { params })
}

export const getLogConfig = () => {
  return api.get('/logs/config')
}

export const updateLogConfig = (value) => {
  return api.put('/logs/config', { value })
}
