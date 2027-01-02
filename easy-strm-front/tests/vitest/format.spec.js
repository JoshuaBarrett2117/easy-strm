import { describe, expect, it } from 'vitest'
import { formatBytes } from '../../src/utils/format'

describe('formatBytes', () => {
  it('按 1024 进位并保留一位小数', () => {
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(5 * 1024 ** 3)).toBe('5.0 GB')
  })
  it('空值与非法值使用 empty 文案', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(null, { empty: '-' })).toBe('-')
    expect(formatBytes('abc', { empty: '—' })).toBe('—')
  })
})
