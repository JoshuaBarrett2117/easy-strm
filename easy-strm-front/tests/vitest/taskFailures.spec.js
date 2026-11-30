import { describe, expect, it } from 'vitest'
import { failedItemsToCSV, failedItemsToText, groupFailedItems } from '../../src/utils/taskFailures'
import { summarizeStatusCounts, isTaskActive, taskDuration } from '../../src/utils/tasks'

describe('失败项分组与导出', () => {
  const items = [
    { file_name: 'a.mkv', reason: 'x' },
    { fileName: 'b,"q".mkv', reason: 'TMDB miss', category: 'identify_failed' },
    { file_name: 'c.mkv', reason: 'TMDB miss', category: 'identify_failed' },
    { file_name: 'd.mkv', failure_reason: '其他原因', category: 'identify_failed' },
    { file_id: '', file_name: '' }
  ]

  it('按分组→原因折叠，原因按数量倒序，空项忽略', () => {
    const groups = groupFailedItems(items)
    expect(groups.map(group => group.key)).toEqual(['identify_failed', 'other'])
    expect(groups[0].count).toBe(3)
    expect(groups[0].reasons.map(reason => [reason.reason, reason.items.length])).toEqual([['TMDB miss', 2], ['其他原因', 1]])
  })

  it('CSV 带 BOM 并正确转义', () => {
    const csv = failedItemsToCSV(items)
    expect(csv.startsWith('\uFEFF文件名,文件ID,分组,原因')).toBe(true)
    expect(csv).toContain('"b,""q"".mkv",,识别失败,TMDB miss')
    expect(failedItemsToText(items).split('\n')).toHaveLength(4)
  })
})

describe('状态计数与活跃判断', () => {
  it('按统计卡分组汇总', () => {
    expect(summarizeStatusCounts({ running: 2, transferring: 1, failed: 3, partial_success: 1, cancelled: 4, weird: 1 }))
      .toEqual({ all: 12, active: 4, failed: 3, done: 1, cancelled: 4 })
  })
  it('业务自定义的进行中状态（如 transferring）视为活跃', () => {
    expect(isTaskActive({ status: 'transferring' })).toBe(true)
    expect(isTaskActive({ status: 'completed' })).toBe(false)
    expect(isTaskActive({ status: 'running', active: false })).toBe(false)
  })
  it('有真实开始/结束时间时用它们计算耗时', () => {
    expect(taskDuration({ status: 'completed', create_time: '2026-11-25 10:00:00', start_time: '2026-11-25 10:05:00', end_time: '2026-11-25 10:05:20', update_time: '2026-11-25 11:00:00' })).toBe('20 秒')
    expect(taskDuration({ status: 'pending', create_time: '2026-11-25 10:00:00' })).toBe('-')
  })
})
