import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { RouterView, createMemoryHistory, createRouter } from 'vue-router'
import { NDialogProvider, NMessageProvider } from 'naive-ui'
import { createUnsavedGuard } from '../../src/composables/useUnsavedGuard'
import { GENERAL_FIELDS, PROXY_FIELDS, SCRAPE_FIELDS, isFormDirty, readFields, writeFields } from '../../src/utils/settingsForm'
import { resolveRecognitionTab, resolveSettingsSection } from '../../src/utils/settingsNav'

const api = vi.hoisted(() => ({
  getSettings: vi.fn(async () => ({ data: { data: { log_save_day_limit: '7', task_history_retention_days: '30', proxy_url: 'http://p:1', scrape_write_nfo: 'false' } } })),
  updateSettings: vi.fn(async () => ({ data: {} })),
  testMdcConnection: vi.fn()
}))
const confirm = vi.hoisted(() => ({ answer: true, calls: 0 }))
vi.mock('../../src/utils/api/setting', () => api)
vi.mock('../../src/utils/ui/messageBox', () => ({
  showConfirmDialog: vi.fn(() => { confirm.calls++; return confirm.answer ? Promise.resolve('confirm') : Promise.reject(new Error('cancel')) })
}))
vi.mock('../../src/utils/api/notification', () => ({
  getNotificationTaskScope: vi.fn(async () => ({ data: { data: { tasks: [], selected: [] } } })),
  updateNotificationTaskScope: vi.fn(),
  getTelegramConfig: vi.fn(async () => ({ data: { data: {} } })),
  getTelegramStatus: vi.fn(async () => ({ data: { data: {} } })),
  updateTelegramConfig: vi.fn(), testTelegram: vi.fn(),
  getWeComConfig: vi.fn(async () => ({ data: { data: {} } })), updateWeComConfig: vi.fn(), testWeCom: vi.fn()
}))
vi.mock('../../src/utils/api/systemApi', () => ({ getGlobalApiConfig: vi.fn(async () => ({ data: { data: {} } })), updateGlobalApiConfig: vi.fn() }))

describe('设置分块：字段与脏检查', () => {
  it('isFormDirty 忽略键顺序与 undefined，值变化即为脏', () => {
    expect(isFormDirty({ a: 1, b: 'x' }, { b: 'x', a: 1 })).toBe(false)
    expect(isFormDirty({ a: 1, c: undefined }, { a: 1 })).toBe(false)
    expect(isFormDirty({ a: 1 }, { a: 2 })).toBe(true)
    expect(isFormDirty({ list: [1, 2] }, { list: [2, 1] })).toBe(true)
  })

  it('读取沿用旧默认值，提交只含本块字段', () => {
    const general = readFields(GENERAL_FIELDS, { log_save_day_limit: '0', proxy_url: 'x' })
    expect(general).toEqual({ log_save_day_limit: 1, task_history_retention_days: 30 })
    expect(writeFields(GENERAL_FIELDS, { ...general, proxy_url: 'leak' })).toEqual({ log_save_day_limit: '1', task_history_retention_days: '30' })
    const scrape = readFields(SCRAPE_FIELDS, { scrape_write_nfo: '0' })
    expect(scrape.scrape_write_nfo).toBe(false)
    expect(scrape.scrape_write_poster).toBe(true)
    expect(Object.keys(writeFields(PROXY_FIELDS, {}))).toEqual(['proxy_url', 'proxy_domains'])
  })

  it('分块与标签名解析，旧 ?tab= 兼容', () => {
    expect(resolveSettingsSection('proxy')).toBe('proxy')
    expect(resolveSettingsSection('basic')).toBe('general')
    expect(resolveSettingsSection('tmdb')).toBe('recognition')
    expect(resolveSettingsSection(undefined)).toBe('general')
    expect(resolveRecognitionTab('naming')).toBe('naming')
    expect(resolveRecognitionTab('x')).toBe('rules')
  })
})

describe('未保存提示守卫', () => {
  it('没有修改直接放行；有修改时按确认结果放行或拦截', async () => {
    let dirty = false
    const ask = vi.fn(async () => false)
    const guard = createUnsavedGuard({ isDirty: () => dirty, confirm: ask })
    expect(await guard.allowLeave()).toBe(true)
    expect(ask).not.toHaveBeenCalled()
    dirty = true
    expect(await guard.allowLeave()).toBe(false)
    ask.mockResolvedValueOnce(true)
    expect(await guard.allowLeave()).toBe(true)
  })

  it('beforeunload 仅在有修改时阻止', () => {
    let dirty = false
    const guard = createUnsavedGuard({ isDirty: () => dirty, confirm: async () => true })
    const event = { preventDefault: vi.fn(), returnValue: undefined }
    guard.beforeUnload(event)
    expect(event.preventDefault).not.toHaveBeenCalled()
    dirty = true
    guard.beforeUnload(event)
    expect(event.preventDefault).toHaveBeenCalled()
    expect(event.returnValue).toBe('')
  })
})

describe('系统设置页', () => {
  const mountSettings = async () => {
    const { default: Settings } = await import('../../src/views/Settings.vue')
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/dashboard/settings', component: Settings }, { path: '/dashboard/home', component: { render: () => null } }] })
    await router.push('/dashboard/settings')
    await router.isReady()
    const Host = defineComponent({ render: () => h(NDialogProvider, null, { default: () => h(NMessageProvider, null, { default: () => h(RouterView) }) }) })
    const wrapper = mount(Host, { global: { plugins: [router] }, attachTo: document.body })
    await flushPromises()
    return { wrapper, router }
  }

  it('左侧导航切换分块；有未保存修改时确认，取消则留在原分块，保存只提交本块字段', { timeout: 30000 }, async () => {
    const { wrapper, router } = await mountSettings()
    expect(wrapper.find('[aria-label="日志与任务历史"]').exists()).toBe(true)

    // 未修改：直接切换，不询问
    confirm.calls = 0
    await wrapper.find('[data-testid="settings-nav-proxy"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.section).toBe('proxy')
    expect(confirm.calls).toBe(0)

    // 修改代理地址 → 出现“未保存”，切换时询问；取消留在原分块
    const input = wrapper.find('[aria-label="网络代理"] input')
    await input.setValue('http://changed:2')
    await nextTick()
    expect(wrapper.find('[data-testid="settings-dirty"]').exists()).toBe(true)
    confirm.answer = false
    await wrapper.find('[data-testid="settings-nav-general"]').trigger('click')
    await flushPromises()
    expect(confirm.calls).toBe(1)
    expect(router.currentRoute.value.query.section).toBe('proxy')

    // 保存：只提交 proxy 两个键，保存后不再脏
    await wrapper.find('[data-testid="settings-save"]').trigger('click')
    await flushPromises()
    expect(api.updateSettings).toHaveBeenCalledTimes(1)
    expect(api.updateSettings.mock.calls[0][0]).toEqual({ proxy_url: 'http://changed:2', proxy_domains: '' })
    expect(wrapper.find('[data-testid="settings-dirty"]').exists()).toBe(false)

    // 再修改后确认放弃 → 切换成功
    await wrapper.find('[aria-label="网络代理"] input').setValue('http://again:3')
    await nextTick()
    confirm.answer = true
    await wrapper.find('[data-testid="settings-nav-general"]').trigger('click')
    await flushPromises()
    expect(confirm.calls).toBe(2)
    expect(router.currentRoute.value.query.section).toBe('general')

    // 离开页面时同样检查
    const general = wrapper.find('[aria-label="日志与任务历史"] input')
    await general.setValue('9')
    await nextTick()
    confirm.answer = false
    await router.push('/dashboard/home')
    await flushPromises()
    expect(confirm.calls).toBe(3)
    expect(router.currentRoute.value.path).toBe('/dashboard/settings')
    wrapper.unmount()
  })
})
