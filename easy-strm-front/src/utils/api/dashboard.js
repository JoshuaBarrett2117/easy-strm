import { api } from './request'

/**
 * Dashboard 数据概览 API
 */

// 获取 Dashboard 首页总览
export const getDashboardOverview = () => api.get('/dashboard/overview')

// 获取 Dashboard 资源监控
export const getDashboardResourceMonitor = () => api.get('/dashboard/resource-monitor')

// 获取 Dashboard 趋势
export const getDashboardTrend = (kind, days = 7) => {
  return api.get(`/dashboard/trends/${kind}`, { params: { days } })
}

// 首页“待处理”区：失败任务（近 24h）、待核对媒体、冷却中的 115 账号、失败的定时任务
export const getDashboardPending = () => api.get('/dashboard/pending')
