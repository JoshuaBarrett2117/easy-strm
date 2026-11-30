<!--
  文件：合并原“文件工作台”（媒体源浏览、识别、整理、刮削）与“文件管理”（双栏复制/剪切/粘贴/删除）。
  默认单栏；切到双栏后在两个位置之间传输文件。布局写入 URL ?layout= 并在本地记住。
-->
<template>
  <div class="space-y-4">
    <section class="surface-card flex flex-wrap items-center justify-between gap-3 rounded-2xl px-4 py-3 lg:px-5">
      <div>
        <h2 class="text-lg font-extrabold text-slate-800 dark:text-white">文件</h2>
        <p class="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
          {{ layout === 'dual' ? '左右两栏各选一个本地媒体源或 115 账号，复制或剪切后在另一栏粘贴。' : '选择媒体源浏览文件，勾选后即可识别、整理、重命名或刮削。' }}
        </p>
      </div>
      <n-radio-group :value="layout" size="small" data-testid="files-layout" @update:value="setLayout">
        <n-radio-button value="single">单栏 · 识别整理</n-radio-button>
        <n-radio-button value="dual">双栏 · 复制移动</n-radio-button>
      </n-radio-group>
    </section>

    <MediaWorkbench v-if="layout === 'single'" />
    <DualPaneManager v-else />
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NRadioButton, NRadioGroup } from 'naive-ui'
import MediaWorkbench from './MediaWorkbench.vue'
import DualPaneManager from './DualPaneManager.vue'
import { normalizeFilesLayout, rememberFilesLayout, resolveFilesLayout } from '../../utils/filesLayout'

const route = useRoute()
const router = useRouter()
const layout = ref(resolveFilesLayout(route.query.layout))

const setLayout = (value) => {
  const next = normalizeFilesLayout(value) || 'single'
  layout.value = next
  rememberFilesLayout(next)
  const query = { ...route.query }
  if (next === 'dual') query.layout = 'dual'
  else delete query.layout
  router.replace({ path: route.path, query })
}

watch(() => route.query.layout, (value) => {
  const next = normalizeFilesLayout(value)
  if (next && next !== layout.value) layout.value = next
})
</script>
