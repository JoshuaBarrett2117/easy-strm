<template>
  <SettingsBlock title="网络代理" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="代理服务器地址">
        <div class="w-full">
          <n-input v-model:value="model.proxy_url" placeholder="例如:http://127.0.0.1:7890" clearable />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">支持 `http://host:port` 或 `socks5://host:port`，留空表示不启用代理。</p>
        </div>
      </n-form-item>
      <n-form-item label="自定义代理站点（可选）">
        <div class="w-full">
          <n-input v-model:value="model.proxy_domains" type="textarea" :rows="3" placeholder="填写需要额外走代理的域名" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">Telegram、GitHub、TMDB 已默认走代理；此处仅需填写额外站点，支持别名或完整域名。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted } from 'vue'
import { NForm, NFormItem, NInput, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSystemConfigSection } from '../../../composables/useSettingsSection'
import { PROXY_FIELDS } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const { model, dirty, saving, loading, load, save, reset } = useSystemConfigSection(PROXY_FIELDS, { emit, message: useMessage() })
onMounted(load)
defineExpose({ reset })
</script>
