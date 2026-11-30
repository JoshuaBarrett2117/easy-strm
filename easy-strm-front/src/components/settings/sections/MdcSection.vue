<template>
  <SettingsBlock title="MDC-NG 成人刮削" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-alert v-if="!loading && !adultEnabled" type="info" class="mb-4" :show-icon="false">
      需先在 <router-link class="text-cyan-600 hover:underline dark:text-cyan-400" :to="{ path: '/dashboard/recognition', query: { tab: 'metatube' } }">识别与命名 → MetaTube</router-link> 开启成人内容识别。
    </n-alert>
    <n-form :model="model" label-placement="top">
      <n-form-item label="启用 MDC-NG 成人刮削">
        <n-switch v-model:value="model.enabled" :disabled="!adultEnabled"><template #checked>已启用</template><template #unchecked>默认关闭</template></n-switch>
      </n-form-item>
      <n-form-item label="MDC-NG 服务地址">
        <div class="w-full">
          <n-input v-model:value="model.url" :disabled="!adultEnabled" placeholder="例如 http://192.168.31.12:9208" clearable />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">easy-strm 将通过该地址连接 MDC-NG；任务仍由 MDC-NG 负责执行。</p>
        </div>
      </n-form-item>
    </n-form>
    <template #actions>
      <n-button :loading="testing" :disabled="!model.url" @click="test">测试连接</n-button>
    </template>
  </SettingsBlock>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { NAlert, NButton, NForm, NFormItem, NInput, NSwitch, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getSettings, testMdcConnection, updateSettings } from '../../../utils/api/setting'
import { parseStrictBool } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const { model, dirty, commit, reset } = useSettingsSection({ enabled: false, url: '' }, { emit })
const adultEnabled = ref(false), loading = ref(false), saving = ref(false), testing = ref(false)

const load = async () => {
  loading.value = true
  try {
    const response = await getSettings({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    adultEnabled.value = parseStrictBool(data.adult_content_enabled)
    commit({ enabled: adultEnabled.value && parseStrictBool(data.mdc_enabled), url: adultEnabled.value ? (data.mdc_url || '') : '' })
  } catch (error) {
    console.error('获取 MDC-NG 配置失败:', error)
  } finally {
    loading.value = false
  }
}
// 只提交本块字段；成人内容开关以服务端已保存的值为准
const save = async () => {
  if (model.value.enabled && !model.value.url.trim()) { message.warning('启用 MDC-NG 时请输入服务地址'); return }
  saving.value = true
  try {
    await updateSettings({ mdc_enabled: model.value.enabled ? 'true' : 'false', mdc_url: model.value.url.trim() }, { skipGlobalErrorMessage: true })
    message.success('MDC-NG 配置保存成功')
    commit()
  } catch (error) {
    message.error(error?.response?.data?.error || 'MDC-NG 配置保存失败')
  } finally {
    saving.value = false
  }
}
const test = async () => {
  testing.value = true
  try {
    const response = await testMdcConnection(model.value.url.trim(), { skipGlobalErrorMessage: true })
    const result = response?.data?.data || response?.data || {}
    message.success(result.authenticated ? 'MDC-NG 连接成功且已认证' : 'MDC-NG 可访问，但尚未认证')
  } catch (error) {
    message.error(error?.response?.data?.error || 'MDC-NG 连接失败')
  } finally {
    testing.value = false
  }
}
onMounted(load)
defineExpose({ reset })
</script>
