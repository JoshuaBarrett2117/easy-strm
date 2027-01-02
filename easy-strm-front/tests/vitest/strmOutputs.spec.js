import { describe, expect, it } from 'vitest'
import {
  DEFAULT_STRM_EXTENSION, buildOutputPayload, countOutputsBySource, defaultOutputForm, formFromOutput,
  groupOutputsBySource, isStrmCapableSource, parseSchedulePrefill, scheduleLink, scheduleSummary, validateOutputForm
} from '../../src/utils/strmOutputs'
import { strmPanelFromQuery, strmPanelQuery } from '../../src/utils/filesLayout'

const sources = [
  { id: 1, name: '电影', source_type: 'cloud115', cloud115_id: 2, path: '/待整理/电影', organize_target_path: '/已整理/电影' },
  { id: 2, name: '剧集', source_type: 'cloud115', cloud115_id: 2, path: '/待整理/剧集', organize_target_path: '' },
  { id: 3, name: '本地', source_type: 'local', path: '/data' }
]

describe('STRM 输出：媒体源分组', () => {
  it('按媒体源分组，未关联与媒体源已删除的输出归入最后一组', () => {
    const outputs = [{ id: 11, media_source_id: 1 }, { id: 12, media_source_id: null }, { id: 13, media_source_id: 1 }, { id: 14, media_source_id: 99 }]
    const groups = groupOutputsBySource(outputs, sources)
    expect(groups.map(group => group.source?.id ?? null)).toEqual([1, null])
    expect(groups[0].outputs.map(item => item.id)).toEqual([11, 13])
    expect(groups[1].outputs.map(item => item.id)).toEqual([12, 14])
    expect(countOutputsBySource(outputs)).toEqual({ 1: 2, 0: 1, 99: 1 })
    expect(groupOutputsBySource([], sources)).toEqual([])
  })

  it('只有关联了账号的 115 媒体源能挂 STRM 输出', () => {
    expect(sources.map(isStrmCapableSource)).toEqual([true, true, false])
    expect(isStrmCapableSource({ source_type: 'cloud115' })).toBe(false)
  })
})

describe('STRM 输出：表单', () => {
  it('新建默认取媒体源账号与整理目标目录，未配置整理目标时用来源目录', () => {
    expect(defaultOutputForm(sources[0])).toMatchObject({ media_source_id: 1, cloud115_id: 2, net_disk_path: '/已整理/电影', extension: DEFAULT_STRM_EXTENSION })
    expect(defaultOutputForm(sources[1]).net_disk_path).toBe('/待整理/剧集')
    expect(defaultOutputForm()).toMatchObject({ media_source_id: null, cloud115_id: null, net_disk_path: '' })
  })

  it('提交体不含 cron，编辑回填保留增量周期', () => {
    const form = formFromOutput({ id: 5, media_source_id: 1, cloud115_id: 2, net_disk_path: '/a', local_path: ' /strm ', extension: '.mkv', behavior_sync_enabled: true, behavior_sync_interval: 120, cron: '0 0 * * *' })
    const payload = buildOutputPayload(form)
    expect(payload).toEqual({ media_source_id: 1, cloud115_id: 2, net_disk_path: '/a', local_path: '/strm', extension: '.mkv', behavior_sync_enabled: true, behavior_sync_interval: 120, subtitle_sync_enabled: true })
    expect('cron' in payload).toBe(false)
    expect(buildOutputPayload({ ...form, media_source_id: undefined, behavior_sync_interval: 0 })).toMatchObject({ media_source_id: null, behavior_sync_interval: 600 })
  })

  it('同步字幕默认开启，编辑回填与提交保留开关', () => {
    expect(defaultOutputForm().subtitle_sync_enabled).toBe(true)
    expect(formFromOutput({ id: 1 }).subtitle_sync_enabled).toBe(true)
    const off = formFromOutput({ id: 1, subtitle_sync_enabled: false })
    expect(off.subtitle_sync_enabled).toBe(false)
    expect(buildOutputPayload(off).subtitle_sync_enabled).toBe(false)
  })

  it('校验：账号必须与媒体源一致，目录和后缀必填', () => {
    const base = { cloud115_id: 2, net_disk_path: '/a', local_path: '/strm', extension: '.mkv' }
    expect(validateOutputForm(base, sources[0])).toBe('')
    expect(validateOutputForm({ ...base, cloud115_id: 3 }, sources[0])).toContain('必须与媒体源一致')
    expect(validateOutputForm({ ...base, cloud115_id: null })).toBe('请选择 115 账号')
    expect(validateOutputForm({ ...base, net_disk_path: ' ' })).toBe('请选择网盘目录')
    expect(validateOutputForm({ ...base, local_path: '' })).toBe('请输入本地输出目录')
    expect(validateOutputForm({ ...base, extension: '' })).toBe('请输入视频后缀名')
  })
})

describe('STRM 输出：定时只在定时任务中配置', () => {
  it('摘要与跳转', () => {
    const schedule = { id: 9, task_name: 'STRM全量生成-5', handler: 'full_generate', cron_expr: '0 0 3 * * *', status: 'enabled' }
    expect(scheduleSummary(schedule)).toBe('全量生成 · 0 0 3 * * * · 启用')
    expect(scheduleSummary({ ...schedule, handler: 'incremental_sync', status: 'disabled' })).toBe('目录树增量同步 · 0 0 3 * * * · 停用')
    expect(scheduleLink({ id: 5, cloud115_id: 2 }, schedule)).toEqual({ path: '/dashboard/scheduled-tasks', query: { keyword: 'STRM全量生成-5' } })
    expect(scheduleLink({ id: 5, cloud115_id: 2 })).toEqual({ path: '/dashboard/scheduled-tasks', query: { create: 'full_generate', strm_config_id: '5', cloud115_id: '2' } })
  })

  it('定时任务页预填参数解析', () => {
    expect(parseSchedulePrefill({ create: 'full_generate', strm_config_id: '5', cloud115_id: '2' })).toEqual({ handler: 'full_generate', params: { strm_config_id: 5, cloud115_id: 2 }, task_name: '全量生成-5' })
    expect(parseSchedulePrefill({ create: 'incremental_sync', strm_config_id: '7' })).toMatchObject({ handler: 'incremental_sync', params: { strm_config_id: 7, cloud115_id: null } })
    expect(parseSchedulePrefill({ create: 'log_cleanup', strm_config_id: '5' })).toBeNull()
    expect(parseSchedulePrefill({ create: 'full_generate', strm_config_id: 'x' })).toBeNull()
    expect(parseSchedulePrefill({})).toBeNull()
  })
})

describe('文件页 STRM 抽屉查询参数', () => {
  it('panel=strm 打开，media_source_id 限定媒体源，关闭时清除且保留其他参数', () => {
    expect(strmPanelFromQuery({ panel: 'strm', media_source_id: '3' })).toEqual({ open: true, mediaSourceId: 3 })
    expect(strmPanelFromQuery({ panel: 'strm' })).toEqual({ open: true, mediaSourceId: null })
    expect(strmPanelFromQuery({ media_source_id: '3' })).toEqual({ open: false, mediaSourceId: null })
    expect(strmPanelQuery({ layout: 'dual' }, 4, true)).toEqual({ layout: 'dual', panel: 'strm', media_source_id: '4' })
    expect(strmPanelQuery({ layout: 'dual', panel: 'strm', media_source_id: '4' }, null, false)).toEqual({ layout: 'dual' })
  })
})
