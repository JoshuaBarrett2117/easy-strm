import { describe, expect, it } from 'vitest'
import { cronPreview, formatWallClock, nextCronRuns, parseCron } from '../../src/utils/cronPreview'

const from = new Date(Date.UTC(2027, 0, 2, 9, 18, 30)) // 2027-01-02 09:18:30 周六（墙上时间）
const runs = (expr, n = 3) => nextCronRuns(expr, from, n).map(formatWallClock)

describe('Cron 预览', () => {
  it('六段与五段表达式都能算出下次运行时间', () => {
    expect(runs('0 0 3 * * *', 2)).toEqual(['2027-01-03 03:00:00 周日', '2027-01-04 03:00:00 周一'])
    expect(runs('*/15 * * * *', 2)).toEqual(['2027-01-02 09:30:00 周六', '2027-01-02 09:45:00 周六'])
    expect(runs('0 0 */6 * * *', 2)).toEqual(['2027-01-02 12:00:00 周六', '2027-01-02 18:00:00 周六'])
  })
  it('周与日同时限定时任一匹配即可（与 robfig/cron 一致），支持英文周名', () => {
    expect(runs('0 0 3 13 * FRI', 3)).toEqual(['2027-01-08 03:00:00 周五', '2027-01-13 03:00:00 周三', '2027-01-15 03:00:00 周五'])
  })
  it('非法表达式与时区给出中文错误', () => {
    expect(() => parseCron('0 0 25 * * *')).toThrow('时字段超出范围')
    expect(cronPreview('bad', 'Local').error).toBe('Cron 需要五段或六段')
    expect(cronPreview('0 0 3 * * *', 'Nope/X').ok).toBe(false)
  })
  it('指定时区时按该时区墙上时间预览', () => {
    const now = new Date(Date.UTC(2027, 0, 2, 1, 18, 30)) // 上海 09:18:30
    const result = cronPreview('0 0 12 * * *', 'Asia/Shanghai', 1, now)
    expect(result.runs).toEqual(['2027-01-02 12:00:00 周六'])
    expect(result.zoneHint).toBe('Asia/Shanghai 时间')
  })
})
