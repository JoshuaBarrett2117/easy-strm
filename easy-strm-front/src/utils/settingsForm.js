// 设置分块：快照比较（是否有未保存修改）与系统配置字段的读写转换。

/** 深拷贝普通表单对象（只含 JSON 可表示的值）。 */
export const cloneForm = (value) => (value === undefined ? undefined : JSON.parse(JSON.stringify(value)))

/** 当前值与已保存快照是否不同。忽略 undefined 键，字符串首尾空白视为修改。 */
export const isFormDirty = (current, saved) => JSON.stringify(normalize(current)) !== JSON.stringify(normalize(saved))

const normalize = (value) => {
  if (Array.isArray(value)) return value.map(normalize)
  if (value && typeof value === 'object') {
    return Object.keys(value).sort().reduce((out, key) => {
      if (value[key] !== undefined) out[key] = normalize(value[key])
      return out
    }, {})
  }
  return value
}

/** 系统配置里布尔值的读取：仅 'false' / '0' 视为关闭，其余（含缺省）用 fallback。 */
export const parseBoolSetting = (raw, fallback = true) => {
  if (raw === undefined || raw === null || raw === '') return fallback
  return !(raw === 'false' || raw === '0' || raw === false)
}

/** 严格布尔：仅 'true' / '1' 为开启。 */
export const parseStrictBool = (raw) => raw === 'true' || raw === '1' || raw === true

export const parseIntSetting = (raw, fallback) => {
  const value = parseInt(raw, 10)
  return Number.isFinite(value) ? value : fallback
}

/**
 * 字段定义：{ key, default, parse(raw) → 表单值, serialize(value) → 字符串 }。
 * readFields：系统配置 map → 表单对象；writeFields：表单对象 → 只含本块字段的提交 map。
 */
export const readFields = (fields, data = {}) => Object.fromEntries(fields.map(field => [
  field.key,
  field.parse ? field.parse(data[field.key], field.default) : (data[field.key] ?? field.default)
]))

export const writeFields = (fields, form = {}) => Object.fromEntries(fields.map(field => [
  field.key,
  field.serialize ? field.serialize(form[field.key]) : String(form[field.key] ?? '')
]))

export const boolField = (key, fallback = true) => ({ key, default: fallback, parse: (raw) => parseBoolSetting(raw, fallback), serialize: (value) => (value ? 'true' : 'false') })
// 与旧设置页一致：解析失败或为 0 时使用默认值
export const intField = (key, fallback) => ({ key, default: fallback, parse: (raw) => parseIntSetting(raw, fallback) || fallback, serialize: (value) => String(value || fallback) })
export const textField = (key, fallback = '') => ({ key, default: fallback, parse: (raw) => (raw === undefined || raw === null || raw === '' ? fallback : String(raw)), serialize: (value) => String(value ?? '') })

// ---- 各分块字段（只提交本块的键） ----
export const GENERAL_FIELDS = [intField('log_save_day_limit', 1), intField('task_history_retention_days', 30)]
export const SHARE_TASK_FIELDS = [intField('share_sync_workers', 3), intField('share_identify_workers', 3), textField('share_transfer_dir', '/EmbyCache')]
export const PROXY_FIELDS = [textField('proxy_url', ''), textField('proxy_domains', '')]
export const SCRAPE_FIELDS = [
  boolField('scrape_enabled_on_organize'),
  boolField('scrape_write_nfo'),
  boolField('scrape_write_poster'),
  boolField('scrape_write_fanart'),
  boolField('scrape_write_thumb')
]
export const NAMING_FIELDS = [textField('movie_naming_template', ''), textField('tv_naming_template', '')]
