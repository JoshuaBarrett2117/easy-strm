<template>
  <div class="space-y-5">
    <PageCard>
      <template #action>
        <template v-if="servers.length">
          <div class="w-56 max-w-full"><n-select v-model:value="serverId" :options="serverOptions" placeholder="选择 Emby 实例" /></div>
          <n-button :loading="loading" @click="reloadActive">刷新</n-button>
        </template>
      </template>

      <EmptyState
        v-if="serversLoaded && !servers.length"
        title="还没有连接 Emby 服务器"
        description="观影监控读取 Emby 的实时会话和播放记录。先在 Emby 管理里添加一个服务器，回到这里即可查看。"
        data-testid="emby-monitor-empty"
      >
        <router-link to="/dashboard/emby-management"><n-button type="primary">去添加 Emby 服务器</n-button></router-link>
      </EmptyState>
      <template v-else>
      <n-alert v-if="meta.degraded_reason" type="warning" :closable="false" class="mb-4">
        Playback Reporting 暂不可用，已使用 easy-strm 自采历史。{{ meta.degraded_reason }}
      </n-alert>
      <div class="mb-4 flex flex-wrap items-center gap-2 text-xs text-slate-500">
        <n-tag size="small" :type="meta.source === 'playback_reporting' ? 'success' : 'info'">{{ sourceText }}</n-tag>
        <span>生成时间 {{ formatDateTime(meta.generated_at) }}</span>
        <span v-if="meta.history_start_at">· 统计始于 {{ formatDateTime(meta.history_start_at) }}</span>
      </div>

      <n-tabs v-model:value="activeTab" :type="isMobile ? 'line' : 'segment'" animated @update:value="loadActive">
        <n-tab-pane name="overview" tab="概览"><OverviewPanel :data="overview" :loading="loading" :image-urls="imageURLs" /></n-tab-pane>
        <n-tab-pane name="users" tab="用户排行"><RankingPanel dimension="users" :server-id="serverId" :active="activeTab === 'users'" @meta="setMeta" /></n-tab-pane>
        <n-tab-pane name="media" tab="媒体排行"><RankingPanel dimension="media" :server-id="serverId" :active="activeTab === 'media'" @meta="setMeta" /></n-tab-pane>
        <n-tab-pane name="clients" tab="客户端排行"><RankingPanel dimension="clients" :server-id="serverId" :active="activeTab === 'clients'" @meta="setMeta" /></n-tab-pane>
        <n-tab-pane name="heatmap" tab="活跃热力图"><HeatmapPanel :server-id="serverId" :active="activeTab === 'heatmap'" @meta="setMeta" /></n-tab-pane>
        <n-tab-pane name="recent" tab="最近入库"><RecentItemsPanel :server-id="serverId" :active="activeTab === 'recent'" @meta="setMeta" /></n-tab-pane>
      </n-tabs>
      </template>
    </PageCard>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NAlert, NButton, NSelect, NTabPane, NTabs, NTag } from 'naive-ui'
import PageCard from '../components/common/PageCard.vue'
import EmptyState from '../components/common/EmptyState.vue'
import OverviewPanel from '../components/emby-monitor/OverviewPanel.vue'
import RankingPanel from '../components/emby-monitor/RankingPanel.vue'
import HeatmapPanel from '../components/emby-monitor/HeatmapPanel.vue'
import RecentItemsPanel from '../components/emby-monitor/RecentItemsPanel.vue'
import { createPoller } from '../composables/usePolling'
import { useIsMobile } from '../composables/useIsMobile'
import { getEmbyServers, getEmbyMonitorOverview, getEmbyMonitorItemImage, getEmbyUserAvatar } from '../utils/api/emby'
import { EMBY_MONITOR_REFRESH_EVENT, formatDateTime, payload, revokeObjectURLs } from '../utils/embyMonitorFormat'

// 窄屏六个分段标签挤不下，改用可横向滚动的线条标签
const isMobile = useIsMobile()
const servers = ref([])
const serversLoaded = ref(false)
const serverId = ref(null)
const activeTab = ref('overview')
const loading = ref(false)
const overview = ref({ summary: {}, trend: [], sessions: [] })
const meta = ref({})
const imageURLs = ref({})
// 概览每 15 秒刷新一次；页面不可见时暂停
let overviewPoller = null

const serverOptions = computed(() => servers.value.map(item => ({ label: item.name, value: item.id })))
const sourceText = computed(() => (meta.value.source === 'playback_reporting' ? 'Playback Reporting 历史' : 'easy-strm 自采历史'))
const setMeta = value => { meta.value = value || {} }

const revokeImages = () => { revokeObjectURLs(imageURLs.value); imageURLs.value = {} }
const loadImage = async (key, request) => {
  try {
    const response = await request()
    imageURLs.value = { ...imageURLs.value, [key]: URL.createObjectURL(response.data) }
  } catch {
    // 头像/海报缺失时显示占位
  }
}
const loadOverviewImages = data => {
  revokeImages()
  data.sessions?.forEach(item => {
    if (item.item_id) loadImage(`item:${item.item_id}`, () => getEmbyMonitorItemImage(serverId.value, item.item_id))
    if (item.user_id) loadImage(`user:${item.user_id}`, () => getEmbyUserAvatar(serverId.value, item.user_id))
  })
}
const loadOverview = async () => {
  if (!serverId.value) return
  loading.value = true
  try {
    const data = payload(await getEmbyMonitorOverview(serverId.value))
    overview.value = data
    setMeta(data.meta)
    loadOverviewImages(data)
  } finally {
    loading.value = false
  }
}
const clearOverviewTimer = () => { overviewPoller?.stop() }
const startOverviewTimer = () => {
  clearOverviewTimer()
  if (activeTab.value === 'overview' && serverId.value) {
    overviewPoller = overviewPoller || createPoller(loadOverview, 15000)
    overviewPoller.start()
  }
}
const loadActive = () => {
  if (activeTab.value === 'overview') loadOverview()
  startOverviewTimer()
}
const reloadActive = () => {
  if (activeTab.value === 'overview') loadOverview()
  else window.dispatchEvent(new CustomEvent(EMBY_MONITOR_REFRESH_EVENT, { detail: activeTab.value }))
}

onMounted(async () => {
  try {
    const data = payload(await getEmbyServers())
    servers.value = data.data || []
  } finally {
    serversLoaded.value = true
  }
  serverId.value = servers.value.find(item => item.is_default)?.id || servers.value[0]?.id || null
  if (serverId.value) await loadOverview()
  startOverviewTimer()
})
watch(serverId, () => { revokeImages(); loadActive() })
onBeforeUnmount(() => { clearOverviewTimer(); revokeImages() })
</script>
