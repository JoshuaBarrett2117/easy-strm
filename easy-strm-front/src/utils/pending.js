// 首页“待处理”区：把 GET /dashboard/pending 的条目映射为标题、说明、跳转目标（带筛选）。
// 跳转目标与各页面读取的 URL 参数保持一致：
//   任务中心   group=failed&from&to（毫秒时间戳，近 24h）
//   分享库     tab=review&status=failed
//   115 云管理 status=cooling
//   定时任务   last_run_status=failed,interrupted

export const PENDING_DEFINITIONS = {
  failed_tasks: {
    label: '失败任务',
    hint: '近 24 小时内失败或部分失败',
    tone: 'red',
    to: (payload) => ({
      path: '/dashboard/tasks',
      query: { group: 'failed', ...(payload.since && payload.generated_at ? { from: String(payload.since), to: String(payload.generated_at) } : {}) }
    })
  },
  review_media: {
    label: '待核对媒体',
    hint: '分享文件识别失败，需手动核对',
    tone: 'amber',
    to: () => ({ path: '/dashboard/share-hub', query: { tab: 'review', status: 'failed' } })
  },
  cooling_accounts: {
    label: '冷却中的 115 账号',
    hint: '冷却结束后自动恢复',
    tone: 'cyan',
    to: () => ({ path: '/dashboard/cloud115', query: { status: 'cooling' } })
  },
  failed_cron_tasks: {
    label: '失败的定时任务',
    hint: '最近一次执行失败或被中断',
    tone: 'violet',
    to: () => ({ path: '/dashboard/scheduled-tasks', query: { last_run_status: 'failed,interrupted' } })
  }
}

export const PENDING_ORDER = Object.keys(PENDING_DEFINITIONS)

/** 解包 axios 响应（兼容 {data:{data}} 与直接对象）。 */
export const unwrapPending = (response) => {
  const body = response?.data?.data ?? response?.data ?? response ?? {}
  return body && typeof body === 'object' ? body : {}
}

/**
 * 映射为展示条目：固定四项、固定顺序；后端缺项时数量为 0，后端标记 error 时 count=null 并带错误说明。
 * 样例（账号名、任务名）只保留前 3 个用于副标题。
 */
export const mapPendingItems = (payload = {}) => {
  const byKey = new Map((Array.isArray(payload.items) ? payload.items : []).map(item => [item?.key, item]))
  return PENDING_ORDER.map((key) => {
    const definition = PENDING_DEFINITIONS[key]
    const item = byKey.get(key) || {}
    const failed = Boolean(item.error)
    const count = failed ? null : Math.max(0, Number(item.count) || 0)
    const samples = (Array.isArray(item.samples) ? item.samples : []).map(sample => sample?.name).filter(Boolean).slice(0, 3)
    return {
      key,
      label: definition.label,
      hint: failed ? item.error : (samples.length ? samples.join('、') + (count > samples.length ? ' 等' : '') : definition.hint),
      tone: definition.tone,
      count,
      error: failed ? item.error : '',
      to: definition.to(payload)
    }
  })
}

/** 有待处理（数量>0）的条目数，用于标题徽标。 */
export const pendingTotal = (items) => items.reduce((sum, item) => sum + (item.count || 0), 0)
