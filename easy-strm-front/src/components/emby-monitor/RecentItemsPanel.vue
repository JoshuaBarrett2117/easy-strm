<template>
  <div class="space-y-4">
    <div class="flex flex-wrap gap-2">
      <div class="w-40"><n-select v-model:value="basis" :options="basisOptions" /></div>
      <div class="w-32"><n-select v-model:value="range" :options="rangeOptions" /></div>
      <div class="w-28"><n-select v-model:value="mediaType" :options="mediaTypeOptions" /></div>
    </div>
    <n-spin :show="busy">
      <div v-if="data.length" class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5 2xl:grid-cols-7">
        <div v-for="item in data" :key="item.item_id" class="overflow-hidden rounded-2xl border border-slate-200 bg-slate-50 dark:border-white/10 dark:bg-white/[.03]">
          <img v-if="urls[item.item_id]" :src="urls[item.item_id]" class="aspect-[2/3] w-full object-cover" :alt="item.name">
          <div v-else class="flex aspect-[2/3] items-center justify-center text-slate-400">暂无海报</div>
          <div class="p-3">
            <div class="line-clamp-2 font-bold">{{ item.name }}</div>
            <div class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ item.year || '年份未知' }}</div>
            <div class="mt-1 text-[11px] text-slate-400">{{ formatDateTime(basis === 'emby' ? item.date_created : item.first_seen_at) }}</div>
          </div>
        </div>
      </div>
      <n-empty v-else description="当前范围没有入库媒体" />
    </n-spin>
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NEmpty, NSelect, NSpin } from 'naive-ui'
import { getEmbyMonitorItemImage, getEmbyMonitorRecentItems } from '../../utils/api/emby'
import { EMBY_MONITOR_REFRESH_EVENT, formatDateTime, payload, revokeObjectURLs } from '../../utils/embyMonitorFormat'

const props = defineProps({ serverId: Number, active: Boolean })
const emit = defineEmits(['meta'])

const basisOptions = [{ label: '按 Emby 时间', value: 'emby' }, { label: '按首次发现', value: 'first_seen' }]
const rangeOptions = [{ label: '今天', value: 'today' }, { label: '昨天', value: 'yesterday' }, { label: '近 7 天', value: '7d' }]
const mediaTypeOptions = [{ label: '电影', value: 'movie' }, { label: '剧集', value: 'series' }]
const basis = ref('emby')
const range = ref('today')
const mediaType = ref('movie')
const data = ref([])
const busy = ref(false)
const urls = ref({})

const revoke = () => { revokeObjectURLs(urls.value); urls.value = {} }
const loadPoster = async item => {
  try {
    const response = await getEmbyMonitorItemImage(props.serverId, item.item_id)
    urls.value = { ...urls.value, [item.item_id]: URL.createObjectURL(response.data) }
  } catch {
    // 无海报时显示占位
  }
}
const load = async () => {
  if (!props.active || !props.serverId) return
  busy.value = true
  revoke()
  try {
    const result = payload(await getEmbyMonitorRecentItems(props.serverId, { time_basis: basis.value, range: range.value, media_type: mediaType.value }))
    data.value = result.data || []
    emit('meta', result.meta)
    data.value.forEach(loadPoster)
  } finally {
    busy.value = false
  }
}

watch(() => [props.serverId, props.active, basis.value, range.value, mediaType.value], load, { immediate: true })
onMounted(() => window.addEventListener(EMBY_MONITOR_REFRESH_EVENT, load))
onBeforeUnmount(() => { revoke(); window.removeEventListener(EMBY_MONITOR_REFRESH_EVENT, load) })
</script>
