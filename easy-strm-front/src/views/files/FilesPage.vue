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
          {{ layout === 'dual' ? '左右两栏各选一个本地媒体源或 115 账号，复制或剪切后在另一栏粘贴；位于媒体源目录下时也可直接识别、整理。' : '选择媒体源浏览文件，勾选后即可识别、整理、重命名或刮削。' }}
        </p>
      </div>
      <n-radio-group :value="layout" size="small" data-testid="files-layout" @update:value="setLayout">
        <n-radio-button value="single">单栏 · 识别整理</n-radio-button>
        <n-radio-button value="dual">双栏 · 复制移动</n-radio-button>
      </n-radio-group>
    </section>

    <MediaWorkbench v-if="layout === 'single'" @strm="openStrm" />
    <DualPaneManager v-else />

    <!-- 第 5 阶段：STRM 输出挂在媒体源下（?panel=strm[&media_source_id=]，旧 /dashboard/strm-config 重定向到这里） -->
    <StrmOutputDrawer :show="strmPanel.open" :media-source-id="strmPanel.mediaSourceId" @close="closeStrm" />
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NRadioButton, NRadioGroup } from 'naive-ui'
import MediaWorkbench from './MediaWorkbench.vue'
import { lazyComponent } from '../../utils/ui/lazyComponent'
import StrmOutputDrawer from '../../components/media/StrmOutputDrawer.vue'
import { strmPanelFromQuery, strmPanelQuery } from '../../utils/filesLayout'
import { normalizeFilesLayout, rememberFilesLayout, resolveFilesLayout } from '../../utils/filesLayout'

// 双栏为非默认布局，切换后才加载其代码
const DualPaneManager = lazyComponent(() => import('./DualPaneManager.vue'))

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

const strmPanel = computed(() => strmPanelFromQuery(route.query))
const openStrm = (source) => router.replace({ path: route.path, query: strmPanelQuery(route.query, source?.id ?? null, true) })
const closeStrm = () => router.replace({ path: route.path, query: strmPanelQuery(route.query, null, false) })

watch(() => route.query.layout, (value) => {
  const next = normalizeFilesLayout(value)
  if (next && next !== layout.value) layout.value = next
})
</script>
