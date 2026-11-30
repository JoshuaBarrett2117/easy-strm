<template>
  <SettingsBlock title="分享任务" description="分享同步/识别的并发与转存默认目录，对新发起的任务生效。" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <n-form-item label="同步 worker 数"><n-input-number v-model:value="model.share_sync_workers" :min="1" :max="16" :step="1" /></n-form-item>
        <n-form-item label="识别 worker 数"><n-input-number v-model:value="model.share_identify_workers" :min="1" :max="16" :step="1" /></n-form-item>
      </div>
      <n-form-item label="分享转存默认目录">
        <div class="w-full">
          <n-input v-model:value="model.share_transfer_dir" placeholder="/EmbyCache" />
          <p class="mt-2 text-sm text-gray-500">未指定转存目录时使用此目录；已配置的 STRM 转存目录或账号目录优先。留空恢复 /EmbyCache，请填写以 / 开头且不含 .. 的路径。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted } from 'vue'
import { NForm, NFormItem, NInput, NInputNumber, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSystemConfigSection } from '../../../composables/useSettingsSection'
import { SHARE_TASK_FIELDS } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const { model, dirty, saving, loading, load, save, reset } = useSystemConfigSection(SHARE_TASK_FIELDS, { emit, message: useMessage() })
onMounted(load)
defineExpose({ reset })
</script>
