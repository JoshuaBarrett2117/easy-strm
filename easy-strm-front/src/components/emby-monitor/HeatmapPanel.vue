<template>
  <div class="space-y-4">
    <div class="flex flex-wrap gap-2">
      <div class="w-36"><n-select v-model:value="range" :options="rangeOptions" /></div>
      <div class="w-48"><n-select v-model:value="userId" :options="userOptions" /></div>
    </div>
    <n-spin :show="busy">
      <div v-if="users.length" class="grid gap-3 xl:grid-cols-2">
        <div v-for="user in users" :key="user.user_id" class="rounded-2xl border border-slate-200 p-3 dark:border-white/10">
          <div class="flex justify-between font-bold">
            <span>{{ user.user_name }}</span>
            <span>{{ formatDuration(user.total_seconds) }}</span>
          </div>
          <v-chart :style="{ height: '260px', width: '100%' }" :option="optionFor(user)" autoresize />
        </div>
      </div>
      <n-empty v-else description="当前范围没有热力数据" />
    </n-spin>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NEmpty, NSelect, NSpin } from 'naive-ui'
import { VChart } from './chart'
import { getEmbyMonitorHeatmap } from '../../utils/api/emby'
import { EMBY_MONITOR_REFRESH_EVENT, formatDuration, payload } from '../../utils/embyMonitorFormat'

const props = defineProps({ serverId: Number, active: Boolean })
const emit = defineEmits(['meta'])

const rangeOptions = [{ label: '今日', value: 'today' }, { label: '昨日', value: 'yesterday' }, { label: '近 7 天', value: '7d' }]
const range = ref('7d')
const userId = ref('')
const users = ref([])
const busy = ref(false)
const userOptions = computed(() => [{ label: '全部用户', value: '' }, ...users.value.map(u => ({ label: u.user_name, value: u.user_id }))])

const load = async () => {
  if (!props.active || !props.serverId) return
  busy.value = true
  try {
    const result = payload(await getEmbyMonitorHeatmap(props.serverId, { range: range.value, user_id: userId.value || undefined }))
    users.value = result.users || []
    emit('meta', result.meta)
  } finally {
    busy.value = false
  }
}

const optionFor = user => {
  const cells = user.cells || []
  const dates = [...new Set(cells.map(c => c.date))].sort()
  return {
    tooltip: { position: 'top', formatter: p => `${dates[p.value[1]]} ${p.value[0]}:00<br/>${formatDuration(p.value[2])}` },
    grid: { left: 56, right: 20, top: 18, bottom: 42, containLabel: true },
    xAxis: { type: 'category', data: Array.from({ length: 24 }, (_, i) => i), splitArea: { show: true }, axisLabel: { interval: 0 } },
    yAxis: { type: 'category', data: dates, splitArea: { show: true } },
    visualMap: { type: 'continuous', min: 0, max: Math.max(60, ...cells.map(c => c.seconds)), show: false, inRange: { color: ['#eef2f7', '#5eead4', '#0891b2'] } },
    series: [{ type: 'heatmap', data: cells.map(c => [c.hour, dates.indexOf(c.date), c.seconds]), itemStyle: { borderColor: '#fff', borderWidth: 1 } }]
  }
}

watch(() => [props.serverId, props.active, range.value, userId.value], load, { immediate: true })
onMounted(() => window.addEventListener(EMBY_MONITOR_REFRESH_EVENT, load))
onBeforeUnmount(() => window.removeEventListener(EMBY_MONITOR_REFRESH_EVENT, load))
</script>
