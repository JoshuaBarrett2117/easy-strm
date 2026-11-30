// 设置分块状态：model 为编辑中的值，saved 为最近一次加载/保存的快照，dirty 表示有未保存修改。
// 组件通过 emit('dirty-change', dirty) 告诉所在页面，用于切换分块/离开页面前提示。
import { computed, ref, watch } from 'vue'
import { cloneForm, isFormDirty, readFields, writeFields } from '../utils/settingsForm'
import { getSettings, updateSettings } from '../utils/api/setting'

export function useSettingsSection(initial, { emit } = {}) {
  const model = ref(cloneForm(initial))
  const saved = ref(cloneForm(initial))
  const dirty = computed(() => isFormDirty(model.value, saved.value))
  const commit = (value = model.value) => {
    model.value = cloneForm(value)
    saved.value = cloneForm(value)
  }
  const reset = () => { model.value = cloneForm(saved.value) }
  if (emit) watch(dirty, value => emit('dirty-change', value), { immediate: true })
  return { model, saved, dirty, commit, reset }
}

/**
 * 系统配置（PUT /settings）里的一个分块：只读取、只提交 fields 列出的键。
 * 返回 load/save 以及 useSettingsSection 的状态。
 */
export function useSystemConfigSection(fields, { emit, message, successText = '配置保存成功', validate } = {}) {
  const defaults = Object.fromEntries(fields.map(field => [field.key, field.default]))
  const section = useSettingsSection(defaults, { emit })
  const loading = ref(false)
  const saving = ref(false)
  const load = async () => {
    loading.value = true
    try {
      const response = await getSettings({ skipGlobalErrorMessage: true })
      section.commit(readFields(fields, response.data?.data || {}))
    } catch (error) {
      if (error?.response?.status !== 404) message?.error?.('读取配置失败')
    } finally {
      loading.value = false
    }
  }
  const save = async () => {
    const problem = validate?.(section.model.value)
    if (problem) { message?.warning?.(problem); return false }
    saving.value = true
    try {
      await updateSettings(writeFields(fields, section.model.value), { skipGlobalErrorMessage: true })
      section.commit()
      message?.success?.(successText)
      return true
    } catch (error) {
      message?.error?.(error?.response?.data?.error || '保存配置失败')
      return false
    } finally {
      saving.value = false
    }
  }
  return { ...section, loading, saving, load, save }
}
