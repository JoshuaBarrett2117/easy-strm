<template>
  <div class="space-y-5 lg:space-y-6">
    <!-- 待处理（置顶） -->
    <PendingPanel />

    <!-- 快速开始：配置清单，全部完成后收起 -->
    <PageCard v-if="showChecklist" title="快速开始" :subtitle="checklistBusy ? '检查配置中…' : `已完成 ${checklist.doneCount} / ${checklist.total}`" data-testid="setup-checklist">
      <template #action>
        <n-button v-if="checklist.complete" size="tiny" quaternary @click="checklistDismissed = true">收起</n-button>
      </template>
      <div v-if="checklistBusy" class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <n-skeleton v-for="n in 6" :key="n" height="64px" :sharp="false" />
      </div>
      <ol v-else class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <li
          v-for="(step, index) in checklist.steps"
          :key="step.key"
          :data-testid="`setup-step-${step.key}`"
          class="flex items-center gap-3 rounded-xl border px-4 py-3"
          :class="step.key === checklist.nextKey ? 'border-indigo-300 bg-indigo-500/5 dark:border-indigo-400/30' : 'border-[var(--line)] bg-[var(--surface-sunken)]'"
        >
          <span
            class="flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-xs font-bold"
            :class="step.done === true ? 'bg-emerald-500 text-white' : step.done === null ? 'bg-slate-200 text-slate-600 dark:bg-white/10 dark:text-slate-300' : 'bg-indigo-500/10 text-indigo-600 dark:text-indigo-300'"
          >{{ step.done === true ? '✓' : index + 1 }}</span>
          <span class="min-w-0 flex-1">
            <strong class="block text-sm text-slate-800 dark:text-slate-100">{{ step.title }}</strong>
            <small class="mt-0.5 block text-xs text-slate-500 dark:text-slate-400">{{ step.done === null ? '状态读取失败，可进入页面查看' : step.desc }}</small>
          </span>
          <router-link v-if="step.done !== true" :to="step.to" class="shrink-0 rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 hover:bg-[var(--brand-soft)] dark:text-indigo-300">{{ step.action }}</router-link>
        </li>
      </ol>
    </PageCard>

    <!-- 统计卡 -->
    <section class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4">
      <template v-if="overviewLoading">
        <n-skeleton v-for="n in 4" :key="n" height="104px" :sharp="false" />
      </template>
      <template v-else>
        <StatCard
          v-for="card in metricCards"
          :key="card.label"
          :label="card.label"
          :value="card.value"
          :hint="card.foot"
          :icon="card.icon"
          :tone="card.tone"
        />
      </template>
    </section>

    <!-- 主区域：主列（2/3）+ 侧栏（1/3），避免混合 col-span 在右列产生空白格 -->
    <section class="grid grid-cols-1 gap-4 lg:grid-cols-3">
      <!-- 主列 -->
      <div class="flex flex-col gap-4 lg:col-span-2">
        <!-- 资源整理任务 -->
        <PageCard title="资源整理任务" subtitle="Task Flow">
          <template #action>
            <router-link to="/dashboard/tasks" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              查看全部
            </router-link>
          </template>

          <div class="mb-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div class="rounded-xl border border-cyan-500/15 bg-gradient-to-br from-cyan-500/10 to-transparent p-4">
              <div class="text-xs text-slate-500 dark:text-slate-400">运行中</div>
              <div class="mt-2 text-2xl font-extrabold tabular-nums text-slate-800 dark:text-white">{{ stats.tasks.running || 0 }}</div>
              <div class="mt-1 text-xs text-slate-500 dark:text-slate-400">当前仍在执行的任务</div>
            </div>
            <div class="rounded-xl border border-emerald-500/15 bg-gradient-to-br from-emerald-500/10 to-transparent p-4">
              <div class="text-xs text-slate-500 dark:text-slate-400">今日完成</div>
              <div class="mt-2 text-2xl font-extrabold tabular-nums text-slate-800 dark:text-white">{{ stats.tasks.completed_today || 0 }}</div>
              <div class="mt-1 text-xs text-slate-500 dark:text-slate-400">当天成功落地的任务</div>
            </div>
            <div class="rounded-xl border border-red-500/15 bg-gradient-to-br from-red-500/10 to-transparent p-4">
              <div class="text-xs text-slate-500 dark:text-slate-400">今日失败</div>
              <div class="mt-2 text-2xl font-extrabold tabular-nums text-slate-800 dark:text-white">{{ stats.tasks.failed_today || 0 }}</div>
              <div class="mt-1 text-xs text-slate-500 dark:text-slate-400">需要进入任务中心排查</div>
            </div>
          </div>

          <div class="flex flex-col gap-2">
            <p v-if="recentTasks.length === 0" class="text-sm text-slate-500 dark:text-slate-400">暂无任务记录</p>
            <button
              v-for="task in recentTasks"
              :key="task.task_id"
              type="button"
              class="group flex items-center justify-between gap-3 rounded-xl border border-transparent bg-[var(--surface-sunken)] px-4 py-3 text-left transition-all duration-200 hover:border-[var(--line)] hover:bg-[var(--surface-solid)] hover:shadow-[var(--shadow-xs)] active:scale-[0.995]"
              @click="router.push(taskCenterRoute(task.task_id))"
            >
              <span class="truncate text-sm font-semibold text-slate-700 dark:text-slate-200">
                {{ task.task_name || taskTypeLabel(task.task_type) }}
              </span>
              <span
                class="shrink-0 rounded-full px-2.5 py-1 text-xs font-bold"
                :class="taskStatusPillClass(effectiveTaskStatus(task))"
              >
                {{ taskStatusLabel(effectiveTaskStatus(task)) }}
              </span>
            </button>
          </div>
        </PageCard>

        <!-- 近 7 天整理趋势 -->
        <PageCard title="近 7 天整理趋势" subtitle="Trend">
          <template #action>
            <div class="flex items-center gap-4 text-xs text-slate-500 dark:text-slate-400">
              <span class="flex items-center gap-1.5">
                <i class="inline-block h-2 w-2 rounded-full bg-cyan-500"></i>STRM
              </span>
              <span class="flex items-center gap-1.5">
                <i class="inline-block h-2 w-2 rounded-full bg-amber-400"></i>整理/刮削
              </span>
            </div>
          </template>

          <div v-if="trendPoints.length" class="relative h-64 pt-3">
            <div class="absolute inset-x-0 top-0 bottom-7 grid grid-rows-4">
              <div v-for="row in 4" :key="row" class="border-t border-dashed border-slate-200 dark:border-white/10"></div>
            </div>
            <div class="relative z-10 grid h-full grid-cols-7 items-end gap-2 sm:gap-3">
              <div v-for="point in trendPoints" :key="point.date" class="group/bar flex h-full flex-col items-center gap-2 rounded-lg transition-colors hover:bg-[var(--brand-soft)]">
                <div class="flex w-full flex-1 items-end justify-center gap-1.5 sm:gap-2">
                  <span
                    class="trend-bar w-3 rounded-t-md bg-gradient-to-b from-cyan-400 to-cyan-600 shadow-[0_0_12px_-2px_rgba(34,211,238,0.5)] sm:w-4"
                    :style="{ height: `${point.strmHeight}%` }"
                  ></span>
                  <span
                    class="trend-bar w-3 rounded-t-md bg-gradient-to-b from-amber-300 to-amber-500 shadow-[0_0_12px_-2px_rgba(251,191,36,0.45)] sm:w-4"
                    :style="{ height: `${point.organizeHeight}%`, animationDelay: '60ms' }"
                  ></span>
                </div>
                <div class="text-xs text-slate-500 dark:text-slate-400">{{ point.label }}</div>
              </div>
            </div>
          </div>
          <p v-else class="py-16 text-center text-sm text-slate-500 dark:text-slate-400">暂无近 7 天整理趋势数据</p>
        </PageCard>

        <!-- 最近处理 -->
        <PageCard title="最近处理" subtitle="Recent Activity">
          <template #action>
            <router-link to="/dashboard/tasks" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              查看任务
            </router-link>
          </template>

          <p v-if="recentActivity.length === 0" class="text-sm text-slate-500 dark:text-slate-400">暂无最近处理记录</p>
          <div v-else class="flex flex-col gap-2.5">
            <button
              v-for="item in recentActivity"
              :key="item.task_id"
              type="button"
              class="flex items-center justify-between gap-3 rounded-xl bg-[var(--surface-sunken)] px-4 py-3 text-left transition-colors hover:bg-[var(--brand-soft)]"
              @click="router.push(taskCenterRoute(item.task_id))"
            >
              <div class="min-w-0">
                <div class="truncate text-sm font-bold text-slate-700 dark:text-slate-200">{{ item.task_name || '任务' }}</div>
                <div class="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400">{{ item.source_name || item.task_type || '系统任务' }}</div>
              </div>
              <div class="flex shrink-0 flex-col items-end gap-0.5 text-right">
                <span class="text-xs text-slate-600 dark:text-slate-300">{{ item.result_brief }}</span>
                <small class="text-xs text-slate-500 dark:text-slate-400">{{ item.update_time || '-' }}</small>
              </div>
            </button>
          </div>
        </PageCard>
      </div>

      <!-- 侧栏 -->
      <div class="flex flex-col gap-4">

        <!-- 账号配额 -->
        <PageCard title="账号配额" subtitle="Quota">
          <template #action>
            <router-link to="/dashboard/cloud115" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              查看账号
            </router-link>
          </template>

          <p v-if="storageAccounts.length === 0" class="text-sm text-slate-500 dark:text-slate-400">暂无账号配额数据</p>
          <div v-else class="flex flex-col gap-4">
            <div v-for="account in storageAccounts" :key="account.name">
              <div class="mb-2 flex items-center justify-between gap-3">
                <span class="truncate text-sm text-slate-500 dark:text-slate-400">{{ account.name }}</span>
                <strong v-if="account.available" class="shrink-0 text-sm tabular-nums text-slate-800 dark:text-white">
                  {{ formatBytes(account.used) }} / {{ formatBytes(account.total) }}
                </strong>
                <strong v-else class="shrink-0 text-xs text-amber-500 dark:text-amber-400">容量获取失败</strong>
              </div>
              <div class="h-2 overflow-hidden rounded-full bg-slate-100 dark:bg-white/[0.06]">
                <span
                  class="block h-full rounded-full bg-gradient-to-r transition-[width] duration-700 ease-[cubic-bezier(0.22,1,0.36,1)]"
                  :class="account.percentage >= 90 ? 'from-red-500 to-orange-400' : account.percentage >= 75 ? 'from-amber-500 to-yellow-300' : 'from-indigo-500 to-cyan-400'"
                  :style="{ width: `${account.available ? account.percentage : 0}%` }"
                ></span>
              </div>
            </div>
          </div>
        </PageCard>

        <!-- 资源监控 -->
        <PageCard title="资源监控" subtitle="Runtime">
          <template #action>
            <span class="text-xs text-slate-500 dark:text-slate-400">{{ formatDateTime(monitor.sampled_at) }}</span>
          </template>

          <div class="flex flex-col gap-3">
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-500 dark:text-slate-400">运行内存</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ formatBytes(monitor.memory_bytes) }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-500 dark:text-slate-400">堆分配</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ formatBytes(monitor.heap_alloc_bytes) }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-500 dark:text-slate-400">Goroutines</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ monitor.goroutines || 0 }}</strong>
            </div>
            <div class="flex items-center justify-between">
              <span class="text-sm text-slate-500 dark:text-slate-400">CPU 核心</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ monitor.cpu_cores || 0 }}</strong>
            </div>
          </div>
        </PageCard>

      </div>
    </section>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  DocumentTextOutline,
  CloudOutline,
  PlayCircleOutline,
  ServerOutline
} from '@vicons/ionicons5'
import { NButton, NSkeleton } from 'naive-ui'
import PageCard from '../../components/common/PageCard.vue'
import StatCard from '../../components/common/StatCard.vue'
import PendingPanel from '../../components/dashboard/PendingPanel.vue'
import { getDashboardOverview, getDashboardResourceMonitor, getDashboardTrend } from '../../utils/api/dashboard'
import { getTmdbConfig } from '../../utils/api/media'
import { getStrmOutputs } from '../../utils/api/strm'
import { getCronTasks } from '../../utils/api/cron'
import { getEmbyServers } from '../../utils/api/emby'
import { buildSetupChecklist } from '../../utils/setupChecklist'
import { effectiveTaskStatus, taskCenterRoute, taskStatusLabel, taskTypeLabel, TASK_STATUS_GROUPS } from '../../utils/tasks'
import { formatBytes } from '../../utils/format'

const router = useRouter()
const quiet = { skipGlobalErrorMessage: true }

const overview = ref({
  stats: {
    accounts: {},
    media_sources: {},
    strm_files: {},
    tasks: {},
    storage: { accounts: [] }
  },
  strm_task: {},
  archive_task: {},
  recent_tasks: [],
  recent_activity: []
})
const overviewLoaded = ref(false)
const overviewLoading = ref(true)
const monitorState = ref({})
const strmTrend = ref({ points: [] })
const archiveTrend = ref({ points: [] })
const setupSettled = ref({})
const checklistLoading = ref(true)
const checklistDismissed = ref(false)

const checklist = computed(() => buildSetupChecklist(overviewLoaded.value ? overview.value : null, setupSettled.value))
// 全部完成后默认不显示，避免老用户首页被占位；未完成时一直显示
const showChecklist = computed(() => checklistBusy.value || (!checklist.value.complete && !checklistDismissed.value))
const checklistBusy = computed(() => checklistLoading.value || overviewLoading.value)

const stats = computed(() => ({
  accounts: {
    total: 0,
    active: 0,
    cooling: 0,
    disabled: 0,
    ...(overview.value?.stats?.accounts || {})
  },
  media_sources: {
    total: 0,
    local: 0,
    cloud115: 0,
    enabled: 0,
    ...(overview.value?.stats?.media_sources || {})
  },
  strm_files: {
    total: 0,
    last_generation_time: null,
    ...(overview.value?.stats?.strm_files || {})
  },
  tasks: {
    running: 0,
    completed_today: 0,
    failed_today: 0,
    ...(overview.value?.stats?.tasks || {})
  },
  storage: {
    accounts: [],
    ...(overview.value?.stats?.storage || {})
  }
}))

const monitor = computed(() => ({
  memory_bytes: 0,
  heap_alloc_bytes: 0,
  system_bytes: 0,
  goroutines: 0,
  cpu_cores: 0,
  running_tasks: 0,
  active_accounts: 0,
  enabled_sources: 0,
  sampled_at: '',
  ...(monitorState.value || {})
}))

const metricCards = computed(() => {
  return [
    {
      label: 'STRM 资产',
      value: stats.value.strm_files.total || 0,
      foot: stats.value.strm_files.last_generation_time ? `最近生成 ${formatDateTime(stats.value.strm_files.last_generation_time)}` : '暂无最近生成记录',
      icon: DocumentTextOutline,
      tone: 'cyan'
    },
    {
      label: '云盘账号',
      value: stats.value.accounts.total || 0,
      foot: `可用 ${stats.value.accounts.active || 0} / 冷却 ${stats.value.accounts.cooling || 0}`,
      icon: CloudOutline,
      tone: 'violet'
    },
    {
      label: '运行中任务',
      value: stats.value.tasks.running || 0,
      foot: `今日完成 ${stats.value.tasks.completed_today || 0} 项`,
      icon: PlayCircleOutline,
      tone: 'amber'
    },
    {
      label: '启用媒体源',
      value: stats.value.media_sources.enabled || 0,
      foot: `总数 ${stats.value.media_sources.total || 0}`,
      icon: ServerOutline,
      tone: 'green'
    }
  ]
})

const recentTasks = computed(() => (overview.value.recent_tasks || []).slice(0, 5))
const recentActivity = computed(() => (overview.value.recent_activity || []).slice(0, 5))
const storageAccounts = computed(() => stats.value.storage.accounts.slice(0, 4))

const trendPoints = computed(() => {
  const strmPoints = strmTrend.value.points || []
  const archivePoints = archiveTrend.value.points || []
  const peak = Math.max(
    1,
    ...strmPoints.map(item => item.value || 0),
    ...archivePoints.map(item => item.value || 0)
  )

  return strmPoints.map((item, index) => {
    const archivePoint = archivePoints[index] || { value: 0 }
    return {
      date: item.date,
      label: String(item.date || '').slice(5),
      strmHeight: Math.max(8, Math.round(((item.value || 0) / peak) * 100)),
      organizeHeight: Math.max(8, Math.round(((archivePoint.value || 0) / peak) * 100))
    }
  })
})

const loadOverview = async () => {
  try {
    const response = await getDashboardOverview()
    overview.value = response.data.data || response.data || overview.value
    overviewLoaded.value = true
  } finally {
    overviewLoading.value = false
  }
}

const loadMonitor = async () => {
  const response = await getDashboardResourceMonitor()
  monitorState.value = response.data.data || response.data || {}
}

const loadTrends = async () => {
  const [strmResponse, archiveResponse] = await Promise.all([
    getDashboardTrend('strm', 7),
    getDashboardTrend('archive', 7)
  ])
  strmTrend.value = strmResponse.data.data || strmResponse.data || { points: [] }
  archiveTrend.value = archiveResponse.data.data || archiveResponse.data || { points: [] }
}


const loadSetupState = async () => {
  checklistLoading.value = true
  const [tmdb, strm, cron, emby] = await Promise.allSettled([
    getTmdbConfig(quiet),
    getStrmOutputs(),
    getCronTasks({ status: 'enabled', page: 1, page_size: 1 }),
    getEmbyServers()
  ])
  setupSettled.value = { tmdb, strm, cron, emby }
  checklistLoading.value = false
}

const formatDateTime = (value) => {
  if (!value) return '-'
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
}

// 状态文案统一走 utils/tasks.js；这里只按状态分组上色
const taskStatusPillClass = (status) => {
  if (TASK_STATUS_GROUPS.done.includes(status)) return status === 'partial_success' ? 'bg-amber-500/10 text-amber-700 dark:text-amber-400' : 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
  if (TASK_STATUS_GROUPS.failed.includes(status)) return 'bg-red-500/10 text-red-700 dark:text-red-400'
  if (TASK_STATUS_GROUPS.active.includes(status)) return 'bg-cyan-500/10 text-cyan-700 dark:text-cyan-400'
  return 'bg-slate-500/10 text-slate-600 dark:text-slate-400'
}

onMounted(() => {
  // 各区块独立加载：任一接口失败不影响其他区块（不再每次进入首页做外网探测）
  Promise.allSettled([loadOverview(), loadMonitor(), loadTrends(), loadSetupState()])
})
</script>

<style scoped>
.trend-bar {
  transform-origin: bottom;
  animation: grow 700ms cubic-bezier(0.22, 1, 0.36, 1) both;
}

@keyframes grow {
  from { transform: scaleY(0); }
  to { transform: scaleY(1); }
}

</style>
