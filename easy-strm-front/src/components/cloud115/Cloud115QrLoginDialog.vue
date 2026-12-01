<template>
  <n-modal
    v-model:show="qrcodeDialogVisible"
    preset="card"
    :title="qrcodeDialogTitle"
    class="w-[92vw] max-w-md"
    :mask-closable="false"
  >
    <div class="flex flex-col items-center">
      <!-- 登录方式选择 -->
      <n-tabs :value="loginMode" type="segment" size="small" class="mb-4" @update:value="selectLoginMode">
        <n-tab name="cookie" tab="Cookie 登录" />
        <n-tab name="open" tab="开放平台登录" />
      </n-tabs>

      <!-- 渠道选择（仅 Cookie 登录） -->
      <div v-if="loginMode === 'cookie'" class="mb-4 w-full">
        <p class="mb-2 text-center text-xs font-medium text-slate-400 dark:text-slate-500">扫码渠道</p>
        <div class="flex flex-wrap justify-center gap-2">
          <button
            v-for="channel in loginChannels"
            :key="channel.value"
            type="button"
            class="rounded-lg border px-3 py-1.5 text-xs transition-colors"
            :class="selectedChannel === channel.value
              ? 'border-cyan-500 bg-cyan-500/10 font-semibold text-cyan-600 dark:text-cyan-400'
              : 'border-slate-200 text-slate-500 hover:border-cyan-400 hover:text-cyan-600 dark:border-white/10 dark:text-slate-400 dark:hover:text-cyan-400'"
            @click="selectChannel(channel.value)"
          >
            {{ channel.label }}
          </button>
        </div>
      </div>

      <!-- 加载中 -->
      <div v-if="qrcodeLoading" class="flex flex-col items-center gap-3 py-10 text-cyan-600 dark:text-cyan-400">
        <n-spin size="large" />
        <span class="text-sm">正在获取二维码...</span>
      </div>

      <!-- 错误 -->
      <div v-else-if="qrcodeError" class="flex flex-col items-center gap-4 py-8">
        <n-icon size="40" class="text-red-500" :component="WarningOutline" />
        <span class="text-sm text-red-500">{{ qrcodeError }}</span>
        <n-button type="primary" @click="refreshQRCode">重新获取</n-button>
      </div>

      <!-- 二维码 -->
      <div v-else class="flex flex-col items-center gap-4">
        <div class="rounded-2xl border border-slate-200 bg-white p-4 shadow-sm dark:border-white/10">
          <img :src="qrcodeDataUrl" alt="115登录二维码" class="h-[200px] w-[200px]" />
        </div>
        <n-tag :type="loginStatusType" size="large" round>{{ loginStatusText }}</n-tag>
        <div class="text-center text-sm text-slate-400 dark:text-slate-500">
          <p>{{ channelTip }}</p>
          <p v-if="qrcodeExpireTime > 0" class="mt-1 font-bold text-amber-500">
            二维码有效期：{{ formatExpireTime(qrcodeExpireTime) }}
          </p>
        </div>
      </div>
    </div>
    <div class="mt-6 flex justify-end gap-2">
      <n-button @click="qrcodeDialogVisible = false">关闭</n-button>
      <n-button type="primary" :disabled="qrcodeLoading" @click="refreshQRCode">刷新二维码</n-button>
    </div>
  </n-modal>
</template>

<script setup>
// 115 扫码登录 / 扫码更新对话框：Cookie 登录（多渠道）与开放平台登录两种方式，
// 轮询登录状态、二维码倒计时，成功后保存凭据并触发 success（父页面刷新账号列表）。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NButton, NIcon, NModal, NSpin, NTab, NTabs, NTag, useMessage } from 'naive-ui'
import { WarningOutline } from '@vicons/ionicons5'
import { createPoller } from '../../composables/usePolling'
import { channelTips, formatExpireTime, loginStatusMap, sortChannelsWithWechatFirst } from '../../utils/cloud115Display'
import { check115LoginStatus, check115OpenLoginStatus, confirm115Login, confirm115OpenLogin, get115LoginChannels, get115OpenQRCode, get115QRCode } from '../../utils/api/cloud115'

const emit = defineEmits(['success'])
const message = useMessage()

// 旧工具函数返回 Element Plus 的 tag 类型，danger 需映射为 Naive 的 error
const NAIVE_TAG_TYPE = { primary: 'primary', success: 'success', warning: 'warning', danger: 'error', info: 'info' }
const toTagType = (tag) => NAIVE_TAG_TYPE[tag] || 'default'

const qrcodeDialogVisible = ref(false)
const qrcodeDialogTitle = ref('扫码登录115账号')
const qrcodeLoading = ref(false)
const qrcodeError = ref('')
const qrcodeDataUrl = ref('')
const qrcodeSession = ref({
  uid: '',
  time: 0,
  sign: ''
})
const loginStatus = ref(0)
const qrcodeExpireTime = ref(0)
const pollTimer = ref(null)
const expireTimer = ref(null)
const updateCloudId = ref(null)

// 登录方式：cookie（扫码取 Cookie）/ open（115 开放平台，取 access_token）
const loginMode = ref('cookie')
// 开放平台登录会话标识
const openLoginState = ref('')

// 渠道选择相关
const loginChannels = ref([])
const selectedChannel = ref('wechatmini')

// 计算属性
const loginStatusText = computed(() => loginStatusMap[loginStatus.value]?.text || '未知状态')
const loginStatusType = computed(() => toTagType(loginStatusMap[loginStatus.value]?.type || 'info'))
const channelTip = computed(() => {
  if (loginMode.value === 'open') return '请使用 115 APP 扫描二维码授权开放平台登录'
  return channelTips[selectedChannel.value] || '请扫描二维码登录'
})

/**
 * 获取支持的登录渠道列表
 */
const fetchLoginChannels = async () => {
  try {
    const response = await get115LoginChannels()
    const channels = response.data.data || []
    // 将微信渠道放在第一位
    loginChannels.value = sortChannelsWithWechatFirst(channels)
  } catch (error) {
    console.error('获取登录渠道列表失败:', error)
    // 使用默认渠道列表，微信放在第一位
    loginChannels.value = [
      { value: 'wechatmini', label: '微信小程序', description: '使用微信小程序扫码登录' },
      { value: 'web', label: '网页版', description: '使用115网页版扫码登录' },
      { value: 'android', label: '安卓APP', description: '使用115安卓APP扫码登录' },
      { value: 'ios', label: 'iOS APP', description: '使用115 iOS APP扫码登录' },
      { value: 'tv', label: '电视版', description: '使用115电视版扫码登录' },
      { value: 'alipaymini', label: '支付宝小程序', description: '使用支付宝小程序扫码登录' },
      { value: 'qandroid', label: '安卓Q版', description: '使用115安卓Q版扫码登录' }
    ]
  }
}

/**
 * 打开对话框：不传 cloudId 为扫码新增账号，传 cloudId 为扫码更新该账号凭据
 */
const open = ({ cloudId = null, title = '扫码登录115账号' } = {}) => {
  updateCloudId.value = cloudId
  qrcodeDialogTitle.value = title
  qrcodeDialogVisible.value = true
  fetchCurrentQRCode()
}

/**
 * 渠道选择处理
 * @param {string} channel - 选中的渠道值
 */
const selectChannel = (channel) => {
  if (selectedChannel.value !== channel) {
    selectedChannel.value = channel
    refreshQRCode()
  }
}

/**
 * 登录方式切换处理
 * @param {string} mode - cookie | open
 */
const selectLoginMode = (mode) => {
  if (loginMode.value !== mode) {
    loginMode.value = mode
    refreshQRCode()
  }
}

/**
 * 按当前登录方式获取二维码
 */
const fetchCurrentQRCode = () => {
  if (loginMode.value === 'open') {
    fetchOpenQRCode()
  } else {
    fetchQRCode()
  }
}

/**
 * 获取登录二维码（Cookie 登录）
 */
const fetchQRCode = async () => {
  qrcodeLoading.value = true
  qrcodeError.value = ''
  qrcodeDataUrl.value = ''
  loginStatus.value = 0

  try {
    const response = await get115QRCode()
    const data = response.data.data

    qrcodeSession.value = {
      uid: data.uid,
      time: data.time,
      sign: data.sign
    }

    // 生成二维码图片 URL
    qrcodeDataUrl.value = generateQRCodeDataUrl(data.qrcode)

    // 设置二维码过期时间，默认 120 秒
    qrcodeExpireTime.value = 120
    startExpireTimer()
    startPolling()
  } catch (error) {
    console.error('获取二维码失败:', error)
    qrcodeError.value = '获取二维码失败，请重试'
  } finally {
    qrcodeLoading.value = false
  }
}

/**
 * 获取开放平台登录二维码
 */
const fetchOpenQRCode = async () => {
  qrcodeLoading.value = true
  qrcodeError.value = ''
  qrcodeDataUrl.value = ''
  loginStatus.value = 0

  try {
    const response = await get115OpenQRCode()
    const data = response.data.data

    openLoginState.value = data.state
    qrcodeDataUrl.value = generateQRCodeDataUrl(data.qrcode_url)

    // 设置二维码过期时间，默认 120 秒
    qrcodeExpireTime.value = 120
    startExpireTimer()
    startOpenPolling()
  } catch (error) {
    console.error('获取开放平台二维码失败:', error)
    const errorMsg = error.response?.data?.error || error.response?.data?.message || ''
    qrcodeError.value = errorMsg || '获取开放平台二维码失败，请重试'
  } finally {
    qrcodeLoading.value = false
  }
}

/**
 * 生成二维码 Data URL
 * @param {string} content - 二维码内容
 * @returns {string} 二维码图片的 Data URL
 */
const generateQRCodeDataUrl = (content) => {
  // 使用第三方 API 生成二维码图片
  return `https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent(content)}`
}

/**
 * 刷新二维码
 */
const refreshQRCode = () => {
  stopPolling()
  stopExpireTimer()
  fetchCurrentQRCode()
}

/**
 * 开始轮询检查登录状态（Cookie 登录）
 */
const startPolling = () => {
  stopPolling()

  pollTimer.value = createPoller(async () => {
    if (loginStatus.value === 2 || loginStatus.value === 3 || loginStatus.value === 4) {
      stopPolling()
      return
    }

    try {
      const response = await check115LoginStatus({
        uid: qrcodeSession.value.uid,
        time: qrcodeSession.value.time,
        sign: qrcodeSession.value.sign
      })

      const status = response.data.data.status
      loginStatus.value = status

      // 状态 2 表示登录成功
      if (status === 2) {
        stopPolling()
        stopExpireTimer()
        await handleLoginConfirm()
      }
      // 状态 3 表示二维码过期
      else if (status === 3) {
        stopPolling()
        stopExpireTimer()
        qrcodeError.value = '二维码已过期，请刷新'
      }
      // 状态 4 表示登录失败
      else if (status === 4) {
        stopPolling()
        stopExpireTimer()
        qrcodeError.value = '登录失败，请重试'
      }
    } catch (error) {
      console.error('检查登录状态失败:', error)
    }
  }, 2000)
  pollTimer.value.start()
}

/**
 * 开始轮询检查登录状态（开放平台登录）
 */
const startOpenPolling = () => {
  stopPolling()

  pollTimer.value = createPoller(async () => {
    if (loginStatus.value === 2 || loginStatus.value === 3 || loginStatus.value === 4) {
      stopPolling()
      return
    }

    try {
      const response = await check115OpenLoginStatus({ state: openLoginState.value })

      const status = response.data.data.status
      loginStatus.value = status

      // 状态 2 表示登录成功
      if (status === 2) {
        stopPolling()
        stopExpireTimer()
        await handleOpenLoginConfirm()
      }
      // 状态 3 表示二维码过期
      else if (status === 3) {
        stopPolling()
        stopExpireTimer()
        qrcodeError.value = '二维码已过期，请刷新'
      }
      // 状态 4 表示登录失败
      else if (status === 4) {
        stopPolling()
        stopExpireTimer()
        qrcodeError.value = '登录失败，请重试'
      }
    } catch (error) {
      console.error('检查开放平台登录状态失败:', error)
    }
  }, 2000)
  pollTimer.value.start()
}

/**
 * 停止轮询
 */
const stopPolling = () => {
  if (pollTimer.value) {
    pollTimer.value.stop()
    pollTimer.value = null
  }
}

/**
 * 开始过期倒计时
 */
const startExpireTimer = () => {
  stopExpireTimer()

  expireTimer.value = setInterval(() => {
    if (qrcodeExpireTime.value > 0) {
      qrcodeExpireTime.value--
      if (qrcodeExpireTime.value <= 0) {
        stopExpireTimer()
        loginStatus.value = 3
        qrcodeError.value = '二维码已过期，请刷新'
      }
    }
  }, 1000)
}

/**
 * 停止过期倒计时
 */
const stopExpireTimer = () => {
  if (expireTimer.value) {
    clearInterval(expireTimer.value)
    expireTimer.value = null
  }
}

/**
 * 确认登录并保存凭据（Cookie 登录）
 */
const handleLoginConfirm = async () => {
  try {
    const confirmData = {
      uid: qrcodeSession.value.uid,
      time: qrcodeSession.value.time,
      sign: qrcodeSession.value.sign,
      app: selectedChannel.value,
      name: updateCloudId.value ? undefined : `115账号_${Date.now()}`,
      cloud_id: updateCloudId.value
    }

    await confirm115Login(confirmData)

    message.success(updateCloudId.value ? '账号 Cookie 更新成功' : '扫码登录成功，账号已创建')
    qrcodeDialogVisible.value = false
    emit('success')
  } catch (error) {
    console.error('确认登录失败:', error)
    message.error('保存登录凭据失败')
    loginStatus.value = 4
    qrcodeError.value = '保存登录凭据失败，请重试'
  }
}

/**
 * 确认登录并保存 Token（开放平台登录）
 */
const handleOpenLoginConfirm = async () => {
  try {
    const confirmData = {
      state: openLoginState.value,
      name: updateCloudId.value ? undefined : `115账号_${Date.now()}`,
      cloud_id: updateCloudId.value
    }

    await confirm115OpenLogin(confirmData)

    message.success(updateCloudId.value ? '账号 Token 更新成功' : '开放平台登录成功，账号已创建')
    qrcodeDialogVisible.value = false
    emit('success')
  } catch (error) {
    console.error('确认开放平台登录失败:', error)
    message.error('保存登录凭据失败')
    loginStatus.value = 4
    qrcodeError.value = '保存登录凭据失败，请重试'
  }
}

/**
 * 扫码对话框关闭处理
 */
const handleQRCodeDialogClose = () => {
  stopPolling()
  stopExpireTimer()
  qrcodeLoading.value = false
  qrcodeError.value = ''
  qrcodeDataUrl.value = ''
  loginStatus.value = 0
  qrcodeExpireTime.value = 0
  updateCloudId.value = null
  openLoginState.value = ''
}

// 对话框关闭时清理轮询与倒计时
watch(qrcodeDialogVisible, (visible) => {
  if (!visible) {
    handleQRCodeDialogClose()
  }
})

onMounted(fetchLoginChannels)

// 组件卸载时清理定时器
onBeforeUnmount(() => {
  stopPolling()
  stopExpireTimer()
})

defineExpose({ open })
</script>
