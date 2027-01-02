// Cron 表达式预览：与后端 robfig/cron 一致，支持五段（分 时 日 月 周）或六段（秒 分 时 日 月 周）。
// 只在浏览器里算“下次运行时间”用于预览，真正的调度以后端为准。

const MONTH_NAMES = { JAN: 1, FEB: 2, MAR: 3, APR: 4, MAY: 5, JUN: 6, JUL: 7, AUG: 8, SEP: 9, OCT: 10, NOV: 11, DEC: 12 }
const DOW_NAMES = { SUN: 0, MON: 1, TUE: 2, WED: 3, THU: 4, FRI: 5, SAT: 6 }

const FIELDS = [
  { name: '秒', min: 0, max: 59 },
  { name: '分', min: 0, max: 59 },
  { name: '时', min: 0, max: 23 },
  { name: '日', min: 1, max: 31 },
  { name: '月', min: 1, max: 12, names: MONTH_NAMES },
  { name: '周', min: 0, max: 6, names: DOW_NAMES }
]

export const CRON_PRESETS = [
  { label: '每 30 分钟', value: '0 */30 * * * *' },
  { label: '每小时整点', value: '0 0 * * * *' },
  { label: '每 6 小时', value: '0 0 */6 * * *' },
  { label: '每天 03:00', value: '0 0 3 * * *' },
  { label: '每天 04:30', value: '0 30 4 * * *' },
  { label: '每周日 03:00', value: '0 0 3 * * 0' },
  { label: '每月 1 日 03:00', value: '0 0 3 1 * *' }
]

const toNumber = (text, field) => {
  const upper = String(text).toUpperCase()
  if (field.names && upper in field.names) return field.names[upper]
  if (!/^\d+$/.test(text)) throw new Error(`${field.name}字段无效：${text}`)
  return Number(text)
}

const parseField = (text, field) => {
  const values = new Set()
  const star = text === '*' || text === '?'
  for (const part of text.split(',')) {
    const [range, stepText] = part.split('/')
    const step = stepText === undefined ? 1 : Number(stepText)
    if (!Number.isInteger(step) || step < 1) throw new Error(`${field.name}字段步长无效：${part}`)
    let start
    let end
    if (range === '*' || range === '?') {
      start = field.min
      end = field.max
    } else if (range.includes('-')) {
      const [a, b] = range.split('-')
      start = toNumber(a, field)
      end = toNumber(b, field)
    } else {
      start = toNumber(range, field)
      end = stepText === undefined ? start : field.max
    }
    if (start < field.min || end > field.max || start > end) throw new Error(`${field.name}字段超出范围：${part}`)
    for (let v = start; v <= end; v += step) values.add(v)
  }
  return { values, star }
}

/** 解析表达式；失败抛出带中文说明的错误。 */
export const parseCron = (expr) => {
  const parts = String(expr || '').trim().split(/\s+/).filter(Boolean)
  if (parts.length === 5) parts.unshift('0')
  if (parts.length !== 6) throw new Error('Cron 需要五段或六段')
  const [second, minute, hour, dom, month, dow] = parts.map((text, index) => parseField(text, FIELDS[index]))
  return { second, minute, hour, dom, month, dow }
}

// robfig 规则：日与周都被限定（都不是 * / ?）时任一匹配即可，否则两者都要匹配
const dayMatches = (spec, date) => {
  const domOk = spec.dom.values.has(date.getUTCDate())
  const dowOk = spec.dow.values.has(date.getUTCDay())
  if (spec.dom.star || spec.dow.star) return domOk && dowOk
  return domOk || dowOk
}

/** 某时区当前墙上时间，用 UTC 字段表示的 Date。 */
export const wallClockNow = (timeZone, now = new Date()) => {
  let zone = timeZone
  if (!zone || zone === 'Local') zone = undefined
  try {
    const parts = Object.fromEntries(new Intl.DateTimeFormat('en-US', {
      timeZone: zone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'
    }).formatToParts(now).map(part => [part.type, part.value]))
    return new Date(Date.UTC(+parts.year, +parts.month - 1, +parts.day, +parts.hour, +parts.minute, +parts.second))
  } catch {
    throw new Error(`时区无效：${timeZone}`)
  }
}

/**
 * 从 from（墙上时间，UTC 字段）之后算出接下来 count 次运行时间（同样是墙上时间）。
 * 不处理夏令时切换当天的特殊情况（仅预览）。
 */
export const nextCronRuns = (expr, from, count = 5) => {
  const spec = parseCron(expr)
  const result = []
  const t = new Date(from.getTime())
  t.setUTCMilliseconds(0)
  t.setUTCSeconds(t.getUTCSeconds() + 1)
  const limit = from.getTime() + 5 * 366 * 86400000
  let guard = 0
  while (result.length < count && t.getTime() <= limit && guard++ < 200000) {
    if (!spec.month.values.has(t.getUTCMonth() + 1)) {
      t.setUTCMonth(t.getUTCMonth() + 1, 1)
      t.setUTCHours(0, 0, 0)
      continue
    }
    if (!dayMatches(spec, t)) {
      t.setUTCDate(t.getUTCDate() + 1)
      t.setUTCHours(0, 0, 0)
      continue
    }
    if (!spec.hour.values.has(t.getUTCHours())) {
      t.setUTCHours(t.getUTCHours() + 1, 0, 0)
      continue
    }
    if (!spec.minute.values.has(t.getUTCMinutes())) {
      t.setUTCMinutes(t.getUTCMinutes() + 1, 0)
      continue
    }
    if (!spec.second.values.has(t.getUTCSeconds())) {
      t.setUTCSeconds(t.getUTCSeconds() + 1)
      continue
    }
    result.push(new Date(t.getTime()))
    t.setUTCSeconds(t.getUTCSeconds() + 1)
  }
  return result
}

const pad = value => String(value).padStart(2, '0')
const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

/** 墙上时间 → “2027-01-03 03:00:00 周日”。 */
export const formatWallClock = (date) =>
  `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())} ${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}:${pad(date.getUTCSeconds())} ${WEEKDAYS[date.getUTCDay()]}`

/**
 * 表单用的预览：{ ok, runs: string[], error, zoneHint }。
 * timezone 为 Local 或空时按浏览器时区预览，并提示以服务所在时区为准。
 */
export const cronPreview = (expr, timeZone, count = 5, now = new Date()) => {
  try {
    const runs = nextCronRuns(expr, wallClockNow(timeZone, now), count).map(formatWallClock)
    const local = !timeZone || timeZone === 'Local'
    return { ok: true, runs, error: '', zoneHint: local ? '按本机时区预览；Local 实际使用服务所在时区' : `${timeZone} 时间` }
  } catch (error) {
    return { ok: false, runs: [], error: error.message || 'Cron 无效', zoneHint: '' }
  }
}
