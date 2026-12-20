<template>
  <n-spin :show="loading">
    <div class="space-y-5">
      <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <div v-for="[key, label] in statLabels" :key="key" class="rounded-2xl border border-slate-200 p-4 dark:border-white/10">
          <div class="text-xs text-slate-500 dark:text-slate-400">{{ label }}</div>
          <div class="mt-2 text-xl font-extrabold">{{ statValue(key) }}</div>
        </div>
      </div>

      <div class="rounded-2xl border border-slate-200 p-3 dark:border-white/10">
        <div class="mb-2 flex justify-between text-sm font-bold">
          <span>近 7 天每小时活跃用户</span>
          <span>峰值 {{ data?.summary?.peak_users || 0 }} 人</span>
        </div>
        <!-- 高度写成内联样式：vue-echarts 自带的非分层样式 height:100% 会压过 Tailwind v4 分层里的 h-72 -->
        <v-chart :style="{ height: '18rem', width: '100%' }" :option="trendOption" autoresize />
      </div>

      <div>
        <h3 class="mb-3 font-extrabold">正在观看</h3>
        <div v-if="data?.sessions?.length" class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          <div v-for="(item, index) in data.sessions" :key="item.session_id || index" class="rounded-2xl border border-slate-200 p-4 dark:border-white/10">
            <div class="flex gap-3">
              <n-avatar round :size="48" :src="imageUrls?.[`user:${item.user_id}`]">{{ (item.user_name || '?').slice(0, 1) }}</n-avatar>
              <div class="min-w-0 flex-1">
                <div class="font-bold">{{ item.user_name || '未知用户' }}</div>
                <div class="truncate text-sm text-slate-600 dark:text-slate-300">{{ item.series_name ? `${item.series_name} · ${item.item_name}` : item.item_name }}</div>
                <div class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ item.client_name || '未知客户端' }} · {{ item.device_name || '未知设备' }} · {{ item.playback_method || '未知方式' }}</div>
              </div>
            </div>
            <n-progress class="mt-3" :percentage="Math.min(100, Math.round(item.progress || 0))" :status="item.paused ? 'warning' : 'success'" show-indicator />
          </div>
        </div>
        <n-empty v-else description="当前没有播放中的会话" />
      </div>
    </div>
  </n-spin>
</template>

<script setup>
import { computed } from 'vue'
import { NAvatar, NEmpty, NProgress, NSpin } from 'naive-ui'
import { VChart } from './chart'
import { axisStyle, tooltipStyle, useChartTheme } from '../../composables/useChartTheme'
import { formatDuration } from '../../utils/embyMonitorFormat'

const props = defineProps({ data: Object, loading: Boolean, imageUrls: Object })

const statLabels = [['today_seconds', '今日观影'], ['week_seconds', '本周观影'], ['month_seconds', '本月观影'], ['total_seconds', '历史总时长'], ['today_active_users', '今日活跃'], ['week_active_users', '本周活跃'], ['month_active_users', '本月活跃']]
const statValue = key => (key.includes('seconds') ? formatDuration(props.data?.summary?.[key]) : String(props.data?.summary?.[key] || 0))

const { palette } = useChartTheme()

// 依赖 palette：主题切换后重新生成 option，折线与坐标轴颜色同步更新
const trendOption = computed(() => {
  const trend = props.data?.trend || []
  const colors = palette.value
  const axis = axisStyle(colors)
  return {
    tooltip: { trigger: 'axis', ...tooltipStyle(colors) },
    grid: { left: 42, right: 18, top: 28, bottom: 42 },
    xAxis: { type: 'category', data: trend.map(p => new Date(p.time).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit' })), ...axis },
    yAxis: { type: 'value', minInterval: 1, ...axis },
    series: [{ type: 'line', smooth: true, showSymbol: false, itemStyle: { color: colors.lineColor }, areaStyle: { opacity: 0.12, color: colors.lineColor }, lineStyle: { width: 2, color: colors.lineColor }, data: trend.map(p => p.active_users) }]
  }
})
</script>
