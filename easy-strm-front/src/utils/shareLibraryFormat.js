// 分享资源库展示用的纯函数（海报地址、季集标签、文件大小、文件状态）。

export const tmdbImage = (path, size = 'w300') => (path?.startsWith('/') ? `https://image.tmdb.org/t/p/${size}${path}` : path)
export const poster = (item) => tmdbImage(item?.poster_path, 'w500')
export const episodeImage = (episode) => tmdbImage(episode?.still_path, 'w300')
export const safeURL = (url) => (/^https?:\/\//i.test(url || '') ? url : undefined)
export const seasonLabel = (season) => (Number(season) === 0 ? '特别篇' : `第 ${season} 季`)
export const padEpisode = (episode) => String(episode).padStart(2, '0')

export const formatSize = (size) => {
  const value = Number(size)
  if (!Number.isFinite(value) || value <= 0) return ''
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1)
  return `${(value / 1024 ** index).toFixed(index > 1 ? 2 : 0)} ${units[index]}`
}

export const fileStatus = (file) => {
  if (file?.share_cancelled) return { type: 'error', label: '分享已失效' }
  if (!file?.available) return { type: 'warning', label: '文件已失效' }
  return { type: 'success', label: '可用' }
}

export const errorText = (e) => e?.response?.data?.error || e?.response?.data?.message || e?.message || '请求失败'
