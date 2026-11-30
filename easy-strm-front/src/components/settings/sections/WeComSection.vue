<template>
  <SettingsBlock title="企业微信应用" description="使用企业微信自建应用发送 Markdown 通知，请在应用可见范围内配置接收成员、部门或标签。" always-savable save-text="保存并应用" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top" class="max-w-2xl">
      <n-form-item label="启用企业微信应用通知">
        <n-switch v-model:value="model.enabled">
          <template #checked>启用</template>
          <template #unchecked>关闭</template>
        </n-switch>
      </n-form-item>

      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <n-form-item label="企业 ID（Corp ID）">
          <n-input v-model:value="model.corp_id" placeholder="例如：wwxxxxxxxxxxxxxxxx" clearable />
        </n-form-item>
        <n-form-item label="应用 Agent ID">
          <n-input v-model:value="model.agent_id" placeholder="例如：1000002" clearable />
        </n-form-item>
      </div>

      <n-form-item label="应用 Secret">
        <div class="w-full">
          <SecretConfigInput
            v-model:value="model.secret"
            clearable
            :placeholder="model.has_secret ? '已配置，留空则保持不变' : '请输入企业微信应用 Secret'"
          secret-key="wecom_secret" :has-saved="model.has_secret" :reset-key="saved" />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            Secret 不会通过配置读取接口返回；保存时留空会保留原值。
          </p>
        </div>
      </n-form-item>

      <n-form-item label="企业微信消息转发代理地址">
        <div class="w-full">
          <n-input
            v-model:value="model.api_base_url"
            placeholder="例如：http://192.168.1.10:8080"
            clearable
          />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            用于 ddsderek/wxchat 等企业微信 API 转发服务；留空则直连 https://qyapi.weixin.qq.com。
          </p>
        </div>
      </n-form-item>

      <n-form-item label="通知详情跳转地址">
        <div class="w-full">
          <n-input
            v-model:value="model.detail_url"
            placeholder="例如：https://example.com/dashboard/tasks"
            clearable
          />
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            配置后使用微信兼容的文本卡片并显示“查看详情”；留空时发送纯文本。
          </p>
        </div>
      </n-form-item>

      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <n-form-item label="接收成员">
          <n-input v-model:value="model.to_user" placeholder="成员账号用 | 分隔，全部成员填 @all" clearable />
        </n-form-item>
        <n-form-item label="接收部门">
          <n-input v-model:value="model.to_party" placeholder="部门 ID 用 | 分隔" clearable />
        </n-form-item>
        <n-form-item label="接收标签">
          <n-input v-model:value="model.to_tag" placeholder="标签 ID 用 | 分隔" clearable />
        </n-form-item>
      </div>
      <p class="-mt-3 mb-5 text-xs text-slate-400 dark:text-slate-500">
        接收成员、部门、标签至少填写一项。
      </p>

      <n-divider class="my-6" />
      <h3 class="mb-3 text-sm font-bold text-slate-800 dark:text-white">API 接收消息</h3>
      <n-form-item label="启用 API 接收消息">
        <n-switch v-model:value="model.receive_enabled">
          <template #checked>启用</template>
          <template #unchecked>关闭</template>
        </n-switch>
      </n-form-item>
      <n-alert type="info" :show-icon="true" :closable="false" class="mb-5">
        企业微信必须能通过公网 HTTPS 访问下方 URL。回调接口不使用系统登录 Token，而是校验企业微信消息签名并解密消息。
      </n-alert>
      <n-form-item label="回调 URL">
        <n-input-group>
          <n-input :value="callbackURL" readonly />
          <n-button @click="copyCallbackURL">复制</n-button>
        </n-input-group>
      </n-form-item>
      <n-form-item label="回调 Token">
        <div class="w-full">
          <n-input-group>
            <SecretConfigInput
              v-model:value="model.callback_token"
              clearable
              :placeholder="model.has_callback_token ? '已配置，留空则保持不变' : '填写企业微信 API 接收消息页面中的 Token'"
            secret-key="wecom_callback_token" :has-saved="model.has_callback_token" :reset-key="saved" />
            <n-button @click="generateCallbackToken">随机生成</n-button>
          </n-input-group>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            保存后将同一个 Token 填入企业微信后台；读取接口不会返回明文。
          </p>
        </div>
      </n-form-item>
      <n-form-item label="EncodingAESKey">
        <div class="w-full">
          <n-input-group>
            <SecretConfigInput
              v-model:value="model.encoding_aes_key"
              clearable
              :placeholder="model.has_encoding_aes_key ? '已配置，留空则保持不变' : '请输入 43 位 EncodingAESKey'"
            secret-key="wecom_encoding_aes_key" :has-saved="model.has_encoding_aes_key" :reset-key="saved" />
            <n-button @click="generateEncodingAESKey">随机生成</n-button>
          </n-input-group>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">
            必须为 43 位，并与企业微信后台保持完全一致；读取接口不会返回明文。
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
        发送测试通知
      </n-button>
    </template>
  </SettingsBlock>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { NAlert, NButton, NDivider, NForm, NFormItem, NIcon, NInput, NInputGroup, NSwitch, useMessage } from 'naive-ui'
import { PaperPlaneOutline } from '@vicons/ionicons5'
import SettingsBlock from './SettingsBlock.vue'
import SecretConfigInput from '../../common/SecretConfigInput.vue'
import { useSettingsSection } from '../../../composables/useSettingsSection'
import { getWeComConfig, testWeCom, updateWeComConfig } from '../../../utils/api/notification'
import { getGlobalApiConfig } from '../../../utils/api/systemApi'

const emit = defineEmits(['dirty-change'])
const message = useMessage()
const EVENTS = ['notify_task_started', 'notify_task_completed', 'notify_task_failed', 'notify_task_cancelled', 'notify_account_status']
const TEXT_KEYS = ['corp_id', 'agent_id', 'api_base_url', 'detail_url', 'to_user', 'to_party', 'to_tag']
const empty = () => ({
  enabled: false, receive_enabled: false, secret: '', has_secret: false, callback_token: '', has_callback_token: false, encoding_aes_key: '', has_encoding_aes_key: false,
  ...Object.fromEntries(TEXT_KEYS.map(key => [key, ''])),
  ...Object.fromEntries(EVENTS.map(key => [key, true]))
})
const { model, saved, dirty, commit, reset } = useSettingsSection(empty(), { emit })
const loading = ref(false), saving = ref(false), testing = ref(false), apiBaseURL = ref('')
const callbackURL = computed(() => {
  const base = (apiBaseURL.value || window.location.origin).replace(/\/$/, '')
  return `${base}${base.endsWith('/api') ? '' : '/api'}/notify/wecom/callback`
})

const load = async () => {
  loading.value = true
  try {
    const response = await getWeComConfig({ skipGlobalErrorMessage: true })
    const data = response.data.data || {}
    commit({
      ...empty(),
      enabled: data.enabled || false,
      receive_enabled: data.receive_enabled || false,
      has_secret: data.has_secret || false,
      has_callback_token: data.has_callback_token || false,
      has_encoding_aes_key: data.has_encoding_aes_key || false,
      ...Object.fromEntries(TEXT_KEYS.map(key => [key, data[key] || ''])),
      ...Object.fromEntries(EVENTS.map(key => [key, data[key] !== false]))
    })
  } catch (error) {
    console.error('获取企业微信配置失败:', error)
  } finally {
    loading.value = false
  }
}
const loadApiBase = async () => {
  try {
    const response = await getGlobalApiConfig({ skipGlobalErrorMessage: true })
    apiBaseURL.value = response.data.data?.base_url || ''
  } catch { /* 回调地址退回当前站点 */ }
}
const validate = (form) => {
  if (form.enabled || form.receive_enabled) {
    if (!form.corp_id.trim()) return '请输入企业 ID'
    if (!/^[1-9]\d*$/.test(form.agent_id.trim())) return '应用 Agent ID 必须是正整数'
    if (!form.secret.trim() && !form.has_secret) return '请输入应用 Secret'
  }
  if (form.enabled && !form.to_user.trim() && !form.to_party.trim() && !form.to_tag.trim()) return '接收成员、部门或标签至少填写一项'
  if (form.receive_enabled) {
    if (!form.callback_token.trim() && !form.has_callback_token) return '请输入企业微信回调 Token'
    if (form.encoding_aes_key.trim()) {
      if (form.encoding_aes_key.trim().length !== 43) return 'EncodingAESKey 必须是 43 位'
    } else if (!form.has_encoding_aes_key) return '请输入企业微信 EncodingAESKey'
  }
  return ''
}
const save = async () => {
  const form = model.value
  const problem = validate(form)
  if (problem) { message.warning(problem); return }
  saving.value = true
  try {
    await updateWeComConfig({
      enabled: form.enabled,
      receive_enabled: form.receive_enabled,
      secret: form.secret.trim(),
      callback_token: form.callback_token.trim(),
      encoding_aes_key: form.encoding_aes_key.trim(),
      ...Object.fromEntries(TEXT_KEYS.map(key => [key, form[key].trim()])),
      ...Object.fromEntries(EVENTS.map(key => [key, form[key]]))
    }, { skipGlobalErrorMessage: true })
    message.success('企业微信配置已保存并应用')
    await load()
  } catch (error) {
    message.error(error.response?.data?.error || '保存企业微信配置失败')
  } finally {
    saving.value = false
  }
}
const randomAlphaNumeric = length => {
  const alphabet = '0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ'
  const values = new Uint8Array(length)
  window.crypto.getRandomValues(values)
  return Array.from(values, value => alphabet[value % alphabet.length]).join('')
}
const generateCallbackToken = () => { model.value.callback_token = randomAlphaNumeric(32) }
const generateEncodingAESKey = () => {
  const values = new Uint8Array(32)
  window.crypto.getRandomValues(values)
  const binary = Array.from(values, value => String.fromCharCode(value)).join('')
  model.value.encoding_aes_key = window.btoa(binary).replace(/=/g, '')
}
const copyCallbackURL = async () => {
  try {
    await navigator.clipboard.writeText(callbackURL.value)
    message.success('企业微信回调 URL 已复制')
  } catch {
    message.error('复制失败，请手动选择 URL')
  }
}
const test = async () => {
  testing.value = true
  try {
    await testWeCom({ skipGlobalErrorMessage: true })
    message.success('企业微信测试通知发送成功')
  } catch (error) {
    message.error(error.response?.data?.error || '企业微信测试失败')
  } finally {
    testing.value = false
  }
}
onMounted(() => { load(); loadApiBase() })
defineExpose({ reset })
</script>
