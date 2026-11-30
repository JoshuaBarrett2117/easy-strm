<template>
  <SettingsBlock title="API 配置" description="第三方通过 X-API-Key 请求头访问现有 API。" always-savable :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="启用全局 API Key">
        <n-switch v-model:value="model.enabled"><template #checked>启用</template><template #unchecked>关闭</template></n-switch>
      </n-form-item>
      <n-form-item label="外部 API 地址">
        <div class="w-full">
          <n-input v-model:value="model.base_url" placeholder="例如 https://example.com/api" clearable />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">用于生成外部访问地址，留空时使用当前服务地址。</p>
        </div>
      </n-form-item>
      <n-form-item label="API Key">
        <div class="w-full">
          <SecretConfigInput v-model:value="model.api_key" :placeholder="model.has_api_key ? '已配置，留空保持不变' : '保存时自动生成'" clearable secret-key="global_api_key" :has-saved="model.has_api_key" :reset-key="saved" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">第三方请求请使用 X-API-Key 请求头访问现有 API。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { NForm, NFormItem, NInput, NSwitch, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import SecretConfigInput from '../../common/SecretConfigInput.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getGlobalApiConfig, updateGlobalApiConfig } from '../../../utils/api/systemApi'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const { model, saved, dirty, commit, reset } = useSettingsSection({ enabled: false, base_url: '', api_key: '', has_api_key: false }, { emit })
const loading = ref(false), saving = ref(false)

const load = async () => {
  loading.value = true
  try {
    const response = await getGlobalApiConfig({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    commit({ enabled: !!data.enabled, base_url: data.base_url || '', api_key: '', has_api_key: !!data.has_api_key })
  } catch (error) {
    console.error('获取全局 API 配置失败:', error)
  } finally {
    loading.value = false
  }
}
const save = async () => {
  saving.value = true
  try {
    const response = await updateGlobalApiConfig(model.value, { skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    commit({ ...model.value, has_api_key: !!data.has_api_key, api_key: '' })
    message.success('全局 API 配置已保存')
  } catch (error) {
    message.error(error?.response?.data?.error || '保存失败')
  } finally {
    saving.value = false
  }
}
onMounted(load)
defineExpose({ reset })
</script>
