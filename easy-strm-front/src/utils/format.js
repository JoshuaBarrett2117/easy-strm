// 公共格式化工具：字节大小等。各页面原先各自实现的 formatSize / formatBytes 统一到这里。

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

/**
 * 字节数 → “1.5 GB”。
 * @param {number|string} value 字节数
 * @param {{ empty?: string, digits?: number }} options empty：0、空值或非法值时的显示；digits：KB 及以上保留的小数位
 */
export const formatBytes = (value, { empty = '0 B', digits = 1 } = {}) => {
  let size = Number(value)
  if (!Number.isFinite(size) || size <= 0) return empty
  let unit = 0
  while (size >= 1024 && unit < BYTE_UNITS.length - 1) {
    size /= 1024
    unit += 1
  }
  return `${size.toFixed(unit === 0 ? 0 : digits)} ${BYTE_UNITS[unit]}`
}
