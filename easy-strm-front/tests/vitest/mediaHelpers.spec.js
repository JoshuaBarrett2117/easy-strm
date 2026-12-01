import { describe, expect, it } from 'vitest'
import { buildMediaSourceForm, cloud115FeatureStatusOf, getOrganizeDefaultsSummary, getWatchStatusDescription, getWatchStatusLabel } from '../../src/utils/mediaSourceFormat'
import { applyRenameOverride, getOverrideKey, mergeManualOverride, summarizePreview } from '../../src/utils/organizePreview'

describe('媒体源表单与展示', () => {
  it('新建默认值与编辑回填', () => {
    expect(buildMediaSourceForm()).toMatchObject({ id: null, source_type: 'local', watch_interval: 1800, enabled: true, emby_library_id: '' })
    const form = buildMediaSourceForm({ id: 3, name: 'A', source_type: 'cloud115', path: '/影视', enabled: false })
    expect(form).toMatchObject({ id: 3, watch_path: '/影视', enabled: false, operation_mode: 'move', metadata_source: 'auto' })
  })

  it('监控状态文案与整理默认摘要', () => {
    expect(getWatchStatusLabel({ enabled: false })).toBe('媒体源已停用')
    expect(getWatchStatusLabel({ enabled: true, watch_enabled: true, source_type: 'local' })).toBe('自动监控中')
    expect(getWatchStatusDescription({ enabled: true, watch_enabled: true, source_type: 'cloud115', watch_interval: 1800, auto_organize: true })).toBe('每 30 分钟扫描新增文件并自动整理')
    expect(getWatchStatusDescription({ enabled: true, watch_enabled: true, source_type: 'cloud115', watch_interval: 7200 })).toBe('每 2 小时扫描新增文件，仅监控不整理')
    expect(getWatchStatusDescription({ enabled: true, watch_enabled: true, source_type: 'cloud115', watch_interval: 90 })).toBe('每 90 秒扫描新增文件，仅监控不整理')
    expect(getOrganizeDefaultsSummary({ media_type: 'tv', metadata_source: 'tmdb', conflict_policy: 'suffix', operation_mode: 'copy' })).toBe('剧集 / TMDB / 追加序号 / 复制')
    expect(cloud115FeatureStatusOf({ watch_enabled: true })).toEqual({ type: 'warning', label: '仅监控' })
  })
})

describe('整理预览纯函数', () => {
  it('覆盖键、汇总、手动修正与重命名', () => {
    expect(getOverrideKey({ cloud_id: 'c1', file_id: 'f1' })).toBe('c1')
    expect(getOverrideKey(null)).toBe('')
    expect(summarizePreview([{ identify_error: 'x' }, { conflict: true }, {}])).toEqual({ total: 3, conflicts: 1, failed: 1, processable: 2 })
    expect(mergeManualOverride({ title: 'a', identify_error: 'e' }, { title: 'b' })).toMatchObject({ title: 'b', identify_error: '', manual_override: true })
    expect(mergeManualOverride({ title: 'a' }, null)).toMatchObject({ title: 'a', manual_override: false })
    const row = { file_id: 'f1', new_name: 'old.mkv', new_path: '/电影/A (2020)/old.mkv' }
    expect(applyRenameOverride(row, { f1: { new_name: ' new.mkv ' } })).toMatchObject({ new_name: 'new.mkv', new_path: '/电影/A (2020)/new.mkv' })
    expect(applyRenameOverride(row, {})).toBe(row)
    expect(applyRenameOverride({ file_id: 'f1', new_path: 'C:\\x\\old.mkv' }, { f1: { new_name: 'n.mkv' } }).new_path).toBe('C:\\x\\n.mkv')
  })
})
