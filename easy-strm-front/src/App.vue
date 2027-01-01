<template>
  <n-config-provider
    :theme="isDark ? darkTheme : null"
    :theme-overrides="isDark ? themeOverridesDark : themeOverridesLight"
    :locale="zhCN"
    :date-locale="dateZhCN"
    class="h-full"
  >
    <n-dialog-provider>
      <router-view />
    </n-dialog-provider>
  </n-config-provider>
</template>

<script setup>
import { provide } from 'vue'
import { NConfigProvider, NDialogProvider, zhCN, dateZhCN } from 'naive-ui'
import { messageApiInjectionKey } from 'naive-ui/es/message/src/context.mjs'
import { message } from './utils/ui/feedback'
import { darkTheme } from './themeDark'
import { useTheme } from './composables/useTheme'
import { themeOverridesDark, themeOverridesLight } from './theme'

const { isDark } = useTheme()
// 组件里的 useMessage() 与拦截器共用同一个离散消息容器：提示堆叠在一处，重复错误统一去重。
provide(messageApiInjectionKey, message)
</script>
