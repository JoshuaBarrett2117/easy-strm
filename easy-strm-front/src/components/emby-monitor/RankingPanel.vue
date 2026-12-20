<template>
  <div class="space-y-4">
    <div class="flex flex-wrap gap-2">
      <div class="w-36"><n-select v-model:value="period" :options="periodOptions" /></div>
      <div v-if="dimension === 'media'" class="w-32"><n-select v-model:value="mediaType" :options="mediaTypeOptions" /></div>
    </div>
    <n-spin :show="busy">
      <div v-if="data.length" class="space-y-2">
        <div v-for="item in data" :key="item.id || item.rank" class="rounded-2xl border border-slate-200 p-4 dark:border-white/10">
          <div class="flex items-start justify-between gap-3">
            <div class="flex min-w-0 items-center gap-3">
              <n-avatar :round="dimension !== 'media'" :size="48" :src="urls[item.id]">{{ (item.name || '?').slice(0, 1) }}</n-avatar>
              <div>
                <div class="font-bold">{{ item.rank }}. {{ item.name || '未知' }}</div>
                <div class="text-xs text-slate-500 dark:text-slate-400">{{ item.subtitle || (dimension === 'clients' ? '客户端' : '用户') }} · 播放 {{ item.play_count }} 次</div>
              </div>
            </div>
            <strong>{{ formatDuration(item.watched_seconds) }}</strong>
          </div>
          <n-progress class="mt-2" :percentage="Math.round(item.percentage || 0)" :show-indicator="false" color="var(--chart-bar)" />
        </div>
      </div>
      <n-empty v-else description="当前范围没有播放记录" />
    </n-spin>
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NAvatar, NEmpty, NProgress, NSelect, NSpin } from 'naive-ui'
import { getEmbyMonitorItemImage, getEmbyMonitorRankings, getEmbyUserAvatar } from '../../utils/api/emby'
import { EMBY_MONITOR_REFRESH_EVENT, formatDuration, payload, revokeObjectURLs } from '../../utils/embyMonitorFormat'

const props = defineProps({ dimension: String, serverId: Number, active: Boolean })
const emit = defineEmits(['meta'])

const periodOptions = [{ label: '日榜', value: 'day' }, { label: '昨日榜', value: 'yesterday' }, { label: '周榜', value: 'week' }, { label: '月榜', value: 'month' }, { label: '总榜', value: 'total' }]
const mediaTypeOptions = [{ label: '电影', value: 'movie' }, { label: '剧集', value: 'series' }]
const period = ref('day')
const mediaType = ref('movie')
const data = ref([])
const busy = ref(false)
const urls = ref({})

const revoke = () => { revokeObjectURLs(urls.value); urls.value = {} }
const loadImage = async item => {
  if (!item.id) return
  try {
    const response = props.dimension === 'users' ? await getEmbyUserAvatar(props.serverId, item.id) : await getEmbyMonitorItemImage(props.serverId, item.id)
    urls.value = { ...urls.value, [item.id]: URL.createObjectURL(response.data) }
  } catch {
    // 头像/海报缺失时显示首字
  }
}
const load = async () => {
  if (!props.active || !props.serverId) return
  busy.value = true
  revoke()
  try {
    const result = payload(await getEmbyMonitorRankings(props.serverId, props.dimension, { period: period.value, media_type: mediaType.value }))
    data.value = result.data || []
    emit('meta', result.meta)
    if (props.dimension !== 'clients') data.value.forEach(loadImage)
  } finally {
    busy.value = false
  }
}

watch(() => [props.serverId, props.active, period.value, mediaType.value], load, { immediate: true })
onMounted(() => window.addEventListener(EMBY_MONITOR_REFRESH_EVENT, load))
onBeforeUnmount(() => { revoke(); window.removeEventListener(EMBY_MONITOR_REFRESH_EVENT, load) })
</script>
