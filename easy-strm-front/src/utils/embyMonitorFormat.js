// Emby 观影监控页面共用的响应解包与格式化。
export const payload = response => response?.data?.data || response?.data || {}

export const formatDateTime = value => (value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '--')

export const formatDuration = seconds => {
  const value = Math.max(0, Number(seconds || 0))
  const hours = Math.floor(value / 3600)
  const minutes = Math.floor((value % 3600) / 60)
  return hours ? `${hours}小时${minutes}分` : `${minutes}分`
}

// 释放 URL.createObjectURL 生成的图片地址。
export const revokeObjectURLs = urls => {
  Object.values(urls || {}).forEach(URL.revokeObjectURL)
}

// 页面右上“刷新”按钮对非概览标签广播的事件名（detail 为标签名）。
export const EMBY_MONITOR_REFRESH_EVENT = 'emby-monitor-refresh'
