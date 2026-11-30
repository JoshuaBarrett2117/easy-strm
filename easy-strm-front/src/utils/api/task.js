import { api } from './request'

/**
 * 任务管理 API
 */

/**
 * 任务中心分页列表（服务端分页 + 筛选，活跃任务置顶）。
 * @param {object} params page、page_size、type（逗号分隔）、status（有效状态，逗号分隔）、keyword、from、to（毫秒时间戳）、server_id、origin
 * 返回 data: { data: 摘要[], total, page, page_size, active_count, status_counts }
 */
export const getUnifiedTaskList = (params = {}) => {
  return api.get('/tasks/unified', { params })
}

// 获取任务详情（含完整 metadata 与失败项）
export const getTaskDetail = (taskId) => {
  return api.get(`/tasks/${taskId}`)
}

// 取消运行中的任务
export const cancelTask = (taskId) => {
  return api.post(`/tasks/${taskId}/cancel`)
}

// 恢复已取消或失败的任务
export const resumeTask = (taskId) => {
  return api.post(`/tasks/${taskId}/resume`)
}

// 批量取消
export const batchCancelTasks = (taskIds) => api.post('/tasks/batch/cancel', { task_ids: taskIds })

// 批量重试（仅支持真实重试的类型）
export const batchRetryTasks = (taskIds) => api.post('/tasks/batch/retry', { task_ids: taskIds })

/**
 * 清理已结束任务：{ task_ids } 勾选 / { finished_before } 早于某时间 / { statuses } 按状态 / { all: true } 全部。
 * 执行中与等待中的任务不会被删除。
 */
export const cleanupTasks = (payload) => api.post('/tasks/cleanup', payload)

// 任务类型目录（值、中文名、分组），后端 domain.TaskTypeCatalog
export const getTaskTypes = () => {
  return api.get('/tasks/types')
}
