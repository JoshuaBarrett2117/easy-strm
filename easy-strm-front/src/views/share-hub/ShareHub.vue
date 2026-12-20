<!--
  分享库：合并 分享管理 / 手动核对 / 分享资源库 / STRM 来源选择。
  标签按流程排列 导入 → 识别 → 核对 → 资源库 → STRM，标签上显示待处理数（GET /media/share-summary）。
  当前标签写在 URL ?tab=，旧路由重定向到对应标签（见 router/legacy.js）。
-->
<template>
  <div class="share-hub space-y-4">
    <section class="surface-card rounded-2xl p-4 lg:p-5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 class="text-lg font-extrabold text-slate-800 dark:text-white">分享库</h2>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">导入 115 分享 → 识别媒体 → 核对失败项 → 浏览资源库 → 管理 STRM 播放来源。</p>
        </div>
        <n-button size="small" quaternary :loading="summaryLoading" @click="loadSummary">刷新待处理数</n-button>
      </div>
      <n-tabs class="mt-3" type="line" :value="activeTab" data-testid="share-hub-tabs" @update:value="switchTab">
        <n-tab v-for="(tab, index) in tabs" :key="tab.name" :name="tab.name">
          <span class="inline-flex items-center gap-1.5" :data-testid="`share-hub-tab-${tab.name}`">
            <span class="text-[11px] text-slate-400">{{ index + 1 }}</span>
            {{ tab.label }}
            <n-badge v-if="badges[tab.name]" :value="badges[tab.name]" :max="9999" :type="tab.name === 'review' ? 'error' : 'info'" :title="tab.badgeTitle" />
          </span>
        </n-tab>
      </n-tabs>
    </section>

    <component
      :is="currentComponent.component"
      :key="activeTab"
      v-bind="currentComponent.props"
      @changed="loadSummary"
      @switch-tab="switchTab"
    />
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NBadge, NButton, NTab, NTabs } from 'naive-ui'
import { lazyComponent } from '../../utils/ui/lazyComponent'
import { getShareHubSummary } from '../../utils/api/media'
import { SHARE_HUB_TABS, resolveShareHubTab, shareHubBadges, shareHubLocation } from '../../utils/shareHub'

const route = useRoute()
const router = useRouter()
const tabs = SHARE_HUB_TABS
const activeTab = ref(resolveShareHubTab(route.query.tab))
const badges = ref({})
const summaryLoading = ref(false)

// 各标签按需加载：只下载当前标签的代码；import() 由模块系统缓存，切回已加载过的标签不会重复下载。
// 导入/识别两个标签共用同一个 ShareRecordsTab，切换时仍按 :key 重建实例，行为与静态引入一致。
const ShareRecordsTab = lazyComponent(() => import('./ShareRecordsTab.vue'))
const ShareReviewTab = lazyComponent(() => import('./ShareReviewTab.vue'))
const ShareLibraryTab = lazyComponent(() => import('./ShareLibraryTab.vue'))
const ShareSelectionTab = lazyComponent(() => import('./ShareSelectionTab.vue'))

const components = {
  import: { component: ShareRecordsTab, props: { mode: 'import' } },
  identify: { component: ShareRecordsTab, props: { mode: 'identify' } },
  review: { component: ShareReviewTab, props: {} },
  library: { component: ShareLibraryTab, props: {} },
  strm: { component: ShareSelectionTab, props: {} }
}
const currentComponent = computed(() => components[activeTab.value])

let summaryRevision = 0
const loadSummary = async () => {
  const revision = ++summaryRevision
  summaryLoading.value = true
  try {
    const response = await getShareHubSummary()
    if (revision === summaryRevision) badges.value = shareHubBadges(response.data?.data || {})
  } catch {
    /* 待处理数读取失败不影响标签内容 */
  } finally {
    if (revision === summaryRevision) summaryLoading.value = false
  }
}

/** 切换标签；extraQuery 用于带筛选跳转（如核对某个分享的失败项）。 */
const switchTab = (name, extraQuery = {}) => {
  const target = shareHubLocation(name, extraQuery)
  if (target.query.tab === activeTab.value && !Object.keys(extraQuery).length) return
  router.push(target)
}

watch(() => route.query.tab, (value) => {
  const next = resolveShareHubTab(value)
  if (next !== activeTab.value) {
    activeTab.value = next
    loadSummary()
  }
})

onMounted(() => {
  if (route.query.tab !== activeTab.value) router.replace({ path: route.path, query: { ...route.query, tab: activeTab.value } })
  loadSummary()
})
</script>
