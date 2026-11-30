<template>
  <SettingsBlock title="TMDB" description="影视元数据主数据源：API Key 与检索语言。" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="TMDB API Key">
        <div class="w-full">
          <SecretConfigInput
            v-model:value="model.api_key"
            :placeholder="maskedKey ? `当前已配置:${maskedKey},留空则保持不变` : '请输入 TMDB API Key'"
            clearable
            secret-key="tmdb_api_key"
            :has-saved="hasKey"
            :reset-key="saved"
          />
          <p class="mt-1 flex flex-wrap items-center gap-1 text-xs text-slate-400 dark:text-slate-500">
            <template v-if="hasKey">
              <n-tag type="success" size="small">已配置</n-tag>
              输入新的 API Key 将覆盖已有值。
            </template>
            <template v-else>
              可前往
              <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener noreferrer" class="text-cyan-600 hover:underline dark:text-cyan-400">TMDB API 设置页</a>
              创建并获取 API Key。
            </template>
          </p>
        </div>
      </n-form-item>
      <n-form-item label="语言">
        <div class="w-full">
          <n-select v-model:value="model.language" :options="languageOptions" placeholder="请选择语言" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">用于 TMDB 检索结果的默认语言。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { NForm, NFormItem, NSelect, NTag, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import SecretConfigInput from '../../common/SecretConfigInput.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getTmdbConfig, updateTmdbApiKey } from '../../../utils/api/media'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const languageOptions = [
  { label: '简体中文', value: 'zh-CN' },
  { label: '繁体中文', value: 'zh-TW' },
  { label: '英语', value: 'en' },
  { label: '日语', value: 'ja' },
  { label: '韩语', value: 'ko' }
]
const { model, saved, dirty, commit, reset } = useSettingsSection({ api_key: '', language: 'zh-CN' }, { emit })
const hasKey = ref(false), maskedKey = ref(''), loading = ref(false), saving = ref(false)

const load = async () => {
  loading.value = true
  try {
    const response = await getTmdbConfig({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    hasKey.value = data.has_key || false
    maskedKey.value = data.api_key || ''
    commit({ api_key: '', language: data.language || 'zh-CN' })
  } catch (error) {
    console.error('获取 TMDB 配置失败:', error)
  } finally {
    loading.value = false
  }
}
const save = async () => {
  const apiKey = (model.value.api_key || '').trim()
  if (!apiKey && !hasKey.value) { message.warning('请输入 TMDB API Key'); return }
  saving.value = true
  try {
    await updateTmdbApiKey({ api_key: apiKey, language: model.value.language }, { skipGlobalErrorMessage: true })
    message.success('TMDB 配置保存成功')
    await load()
  } catch (error) {
    console.error('保存 TMDB 配置失败:', error)
    message.error('保存 TMDB 配置失败')
  } finally {
    saving.value = false
  }
}
onMounted(load)
defineExpose({ reset })
</script>
