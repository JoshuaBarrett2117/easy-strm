<template>
  <SettingsBlock title="Telegram 机器人" always-savable save-text="保存并应用" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top" class="max-w-2xl">
      <div class="mb-5 rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-white/5 dark:bg-white/5">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-sm font-bold text-slate-700 dark:text-slate-200">机器人状态</span>
          <n-tag :type="telegramStatus.running ? 'success' : 'default'" size="small" round>
            {{ telegramStatus.running ? '运行中' : '未运行' }}
          </n-tag>
          <span v-if="telegramStatus.bot_username" class="text-sm text-slate-500 dark:text-slate-400">
            @{{ telegramStatus.bot_username }}
          </span>
        </div>
        <n-alert
          v-if="telegramStatus.last_error"
          type="error"
          :show-icon="true"
          :closable="false"
          class="mt-3"
        >
          {{ telegramStatus.last_error }}
        </n-alert>
      </div>

      <n-form-item label="启用 Telegram 机器人">
        <n-switch v-model:value="model.enabled">
          <template #checked>启用</template>
          <template #unchecked>关闭</template>
        </n-switch>
      </n-form-item>

      <n-form-item label="Bot Token">
        <div class="w-full">
          <SecretConfigInput
            v-model:value="model.bot_token"
            clearable
            :placeholder="model.has_bot_token ? '已配置，留空则保持不变' : '请输入 BotFather 提供的 Bot Token'"
          secret-key="telegram_bot_token" :has-saved="model.has_bot_token" :reset-key="saved" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            Token 不会通过配置读取接口返回；保存时留空会保留原值。
          </p>
        </div>
      </n-form-item>

      <n-form-item label="管理员私聊 Chat ID">
        <div class="w-full">
          <n-input
            v-model:value="model.chat_id"
            placeholder="例如：123456789"
            clearable
          />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            仅该私聊可以接收通知和执行机器人操作，不支持群组或多用户。
          </p>
        </div>
      </n-form-item>

      <h3 class="mb-3 mt-6 text-sm font-bold text-slate-800 dark:text-white">通知事件</h3>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div class="rounded-xl bg-slate-50 px-4 py-3 dark:bg-white/5">
          <span class="text-sm text-slate-700 dark:text-slate-200">任务触发</span>
          <n-switch v-model:value="model.notify_task_started" class="float-right" />
        </div>
        <div class="rounded-xl bg-slate-50 px-4 py-3 dark:bg-white/5">
          <span class="text-sm text-slate-700 dark:text-slate-200">任务成功</span>
          <n-switch v-model:value="model.notify_task_completed" class="float-right" />
        </div>
        <div class="rounded-xl bg-slate-50 px-4 py-3 dark:bg-white/5">
          <span class="text-sm text-slate-700 dark:text-slate-200">任务失败</span>
          <n-switch v-model:value="model.notify_task_failed" class="float-right" />
        </div>
        <div class="rounded-xl bg-slate-50 px-4 py-3 dark:bg-white/5">
          <span class="text-sm text-slate-700 dark:text-slate-200">任务取消</span>
          <n-switch v-model:value="model.notify_task_cancelled" class="float-right" />
        </div>
        <div class="rounded-xl bg-slate-50 px-4 py-3 dark:bg-white/5">
          <span class="text-sm text-slate-700 dark:text-slate-200">115 账号状态</span>
          <n-switch v-model:value="model.notify_account_status" class="float-right" />
        </div>
      </div>

    </n-form>

    <template #actions>
      <n-button type="success" :loading="testing" @click="test">
        <template #icon><n-icon :component="PaperPlaneOutline" /></template>
        发送测试卡片
      </n-button>
      <n-button :loading="statusLoading" @click="fetchStatus">
        <template #icon><n-icon :component="RefreshOutline" /></template>
        刷新状态
      </n-button>
    </template>
  </SettingsBlock>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { NAlert, NButton, NForm, NFormItem, NIcon, NInput, NSwitch, NTag, useMessage } from 'naive-ui'
import { PaperPlaneOutline, RefreshOutline } from '@vicons/ionicons5'
import SettingsBlock from './SettingsBlock.vue'
import SecretConfigInput from '../../common/SecretConfigInput.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getTelegramConfig, getTelegramStatus, testTelegram, updateTelegramConfig } from '../../../utils/api/notification'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const EVENTS = ['notify_task_started', 'notify_task_completed', 'notify_task_failed', 'notify_task_cancelled', 'notify_account_status']
const empty = () => ({ enabled: false, bot_token: '', chat_id: '', has_bot_token: false, ...Object.fromEntries(EVENTS.map(key => [key, true])) })
const { model, saved, dirty, commit, reset } = useSettingsSection(empty(), { emit })
const telegramStatus = ref({ enabled: false, running: false, bot_username: '', chat_id: '', last_update_time: '', last_error: '' })
const loading = ref(false), saving = ref(false), testing = ref(false), statusLoading = ref(false)

const load = async () => {
  loading.value = true
  try {
    const response = await getTelegramConfig({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    commit({ enabled: data.enabled || false, bot_token: '', chat_id: data.chat_id || '', has_bot_token: data.has_bot_token || false, ...Object.fromEntries(EVENTS.map(key => [key, data[key] !== false])) })
  } catch (error) {
    console.error('获取 Telegram 配置失败:', error)
  } finally {
    loading.value = false
  }
}
const fetchStatus = async () => {
  statusLoading.value = true
  try {
    const response = await getTelegramStatus({ skipGlobalErrorMessage: true })
    telegramStatus.value = response.data.data || telegramStatus.value
  } catch (error) {
    console.error('获取 Telegram 状态失败:', error)
  } finally {
    statusLoading.value = false
  }
}
const save = async () => {
  const form = model.value
  if (form.enabled) {
    if (!form.bot_token.trim() && !form.has_bot_token) { message.warning('请输入 Bot Token'); return }
    if (!form.chat_id.trim()) { message.warning('请输入管理员私聊 Chat ID'); return }
  }
  saving.value = true
  try {
    await updateTelegramConfig({ enabled: form.enabled, bot_token: form.bot_token.trim(), chat_id: form.chat_id.trim(), ...Object.fromEntries(EVENTS.map(key => [key, form[key]])) }, { skipGlobalErrorMessage: true })
    message.success('Telegram 配置已保存并应用')
    await Promise.all([load(), fetchStatus()])
  } catch (error) {
    message.error(error.response?.data?.error || '保存 Telegram 配置失败')
  } finally {
    saving.value = false
  }
}
const test = async () => {
  testing.value = true
  try {
    await testTelegram({ skipGlobalErrorMessage: true })
    message.success('Telegram 测试卡片发送成功')
    await fetchStatus()
  } catch (error) {
    message.error(error.response?.data?.error || 'Telegram 测试失败')
  } finally {
    testing.value = false
  }
}
onMounted(() => { load(); fetchStatus() })
defineExpose({ reset })
</script>
