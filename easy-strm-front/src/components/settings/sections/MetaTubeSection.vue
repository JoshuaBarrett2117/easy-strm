<template>
  <SettingsBlock title="MetaTube" description="本地成人内容数据源；需先开启成人内容识别（同时影响系统设置里的 MDC-NG）。" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="启用成人内容识别">
        <div class="w-full">
          <n-switch :value="model.adult_content_enabled" @update:value="toggleAdult">
            <template #checked>已启用</template>
            <template #unchecked>默认关闭</template>
          </n-switch>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">开启后才允许配置 MetaTube 和识别成人内容，首次开启必须二次确认。</p>
        </div>
      </n-form-item>
      <n-form-item label="自动策略默认使用 MetaTube">
        <n-switch v-model:value="model.enabled" :disabled="!model.adult_content_enabled"><template #checked>MetaTube</template><template #unchecked>TMDB</template></n-switch>
      </n-form-item>
      <n-form-item label="MetaTube 服务地址">
        <div class="w-full">
          <n-input v-model:value="model.url" :disabled="!model.adult_content_enabled" placeholder="例如 http://127.0.0.1:8080" clearable />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">填写 easy-strm 可访问的本地 MetaTube 地址，后端将调用官方 /v1/movies 接口。</p>
        </div>
      </n-form-item>
      <n-form-item label="访问令牌（可选）">
        <n-input v-model:value="model.token" :disabled="!model.adult_content_enabled" type="password" show-password-on="click" placeholder="无鉴权可留空" clearable />
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { NForm, NFormItem, NInput, NSwitch, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getSettings, updateSettings } from '../../../utils/api/setting'
import { parseStrictBool } from '../../../utils/settingsForm'
import { showConfirmDialog } from '../../../utils/ui/messageBox'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const { model, dirty, commit, reset } = useSettingsSection({ adult_content_enabled: false, enabled: false, url: '', token: '' }, { emit })
const loading = ref(false), saving = ref(false)

const load = async () => {
  loading.value = true
  try {
    const response = await getSettings({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    const adult = parseStrictBool(data.adult_content_enabled)
    commit({ adult_content_enabled: adult, enabled: adult && parseStrictBool(data.metatube_enabled), url: adult ? (data.metatube_url || '') : '', token: '' })
  } catch (error) {
    console.error('获取 MetaTube 配置失败:', error)
  } finally {
    loading.value = false
  }
}
const toggleAdult = async (enabled) => {
  if (!enabled) {
    model.value = { ...model.value, adult_content_enabled: false, enabled: false, url: '', token: '' }
    return
  }
  try {
    await showConfirmDialog('成人内容识别可能返回露骨内容，并将允许配置 MetaTube 数据源。确定要开启吗？', '确认开启成人内容识别', { type: 'warning', confirmButtonText: '确认开启', cancelButtonText: '取消' })
    model.value = { ...model.value, adult_content_enabled: true }
  } catch {
    model.value = { ...model.value, adult_content_enabled: false }
  }
}
const save = async () => {
  if (model.value.enabled && !model.value.url.trim()) { message.warning('启用 MetaTube 时请输入服务地址'); return }
  saving.value = true
  try {
    const settings = { adult_content_enabled: model.value.adult_content_enabled ? 'true' : 'false', metatube_enabled: model.value.enabled ? 'true' : 'false', metatube_url: model.value.url.trim() }
    if (model.value.token.trim()) settings.metatube_token = model.value.token.trim()
    await updateSettings(settings, { skipGlobalErrorMessage: true })
    message.success('MetaTube 配置保存成功')
    commit({ ...model.value, token: '' })
  } catch (error) {
    message.error(error?.response?.data?.error || 'MetaTube 配置保存失败')
  } finally {
    saving.value = false
  }
}
onMounted(load)
defineExpose({ reset })
</script>
