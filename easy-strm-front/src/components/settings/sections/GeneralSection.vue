<template>
  <SettingsBlock title="日志与任务历史" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="日志保留天数">
        <div class="w-full">
          <n-input-number v-model:value="model.log_save_day_limit" :min="1" :max="365" :step="1" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">日志文件保留天数，范围 1-365 天。</p>
        </div>
      </n-form-item>
      <n-form-item label="任务历史保留天数">
        <div class="w-full">
          <n-input-number v-model:value="model.task_history_retention_days" :min="1" :max="3650" :step="1" data-testid="task-history-retention" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">已结束任务在任务中心保留的天数（默认 30 天），每天自动清理一次。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted } from 'vue'
import { NForm, NFormItem, NInputNumber, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSystemConfigSection } from '../../../composables/useSettingsSection'
import { GENERAL_FIELDS } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const { model, dirty, saving, loading, load, save, reset } = useSystemConfigSection(GENERAL_FIELDS, { emit, message: useMessage() })
onMounted(load)
defineExpose({ reset })
</script>
