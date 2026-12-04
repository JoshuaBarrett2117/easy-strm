<template>
  <div class="space-y-5 lg:space-y-6">
    <!-- Hero -->
    <section class="surface-card relative overflow-hidden rounded-[1.5rem] p-5 sm:p-6 lg:p-8">
      <div class="pointer-events-none absolute -right-16 -top-24 h-64 w-64 rounded-full bg-indigo-500/15 blur-3xl"></div>
      <div class="pointer-events-none absolute -bottom-28 left-1/4 h-56 w-56 rounded-full bg-cyan-500/10 blur-3xl"></div>
      <div class="relative grid gap-8 xl:grid-cols-[1.25fr_0.75fr] xl:items-center">
        <div class="max-w-3xl">
          <div class="inline-flex items-center gap-2 rounded-full border border-indigo-400/20 bg-indigo-500/10 px-3 py-1.5 text-[11px] font-bold uppercase tracking-[0.14em] text-indigo-600 dark:text-indigo-300">
            <span class="relative flex h-1.5 w-1.5"><span class="absolute inline-flex h-full w-full animate-ping rounded-full bg-cyan-400 opacity-60"></span><span class="relative h-1.5 w-1.5 rounded-full bg-cyan-400"></span></span>
            Resource operations hub
          </div>
          <h2 class="mt-5 max-w-3xl text-3xl font-black leading-[1.18] tracking-[-0.035em] text-slate-900 dark:text-white lg:text-[2.65rem]">
            从媒体源到 STRM，
            <span class="text-gradient">让整理流程简单清晰。</span>
          </h2>
          <p class="mt-4 max-w-2xl text-sm leading-7 text-slate-500 dark:text-slate-400">
            统一完成文件浏览、TMDB 识别、重命名整理与 STRM 生成，保留真正高频的媒体处理能力。
          </p>
          <div class="mt-6 flex flex-wrap items-center gap-2 text-xs text-slate-500 dark:text-slate-400 [&>span]:rounded-full [&>span]:border [&>span]:border-[var(--line)] [&>span]:bg-[var(--surface-solid)]/60 [&>span]:px-3 [&>span]:py-1.5 [&>span]:font-medium">
            <span class="flex items-center gap-2"><i class="h-2 w-2 rounded-full bg-emerald-400"></i>{{ stats.media_sources.enabled || 0 }} 个媒体源启用</span>
            <span class="flex items-center gap-2"><i class="h-2 w-2 rounded-full bg-indigo-400"></i>{{ stats.tasks.running || 0 }} 个任务运行中</span>
            <span class="flex items-center gap-2"><i class="h-2 w-2 rounded-full bg-cyan-400"></i>{{ stats.strm_files.total || 0 }} 条 STRM 资产</span>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-3">
          <router-link
            v-for="action in quickActions"
            :key="action.to"
            :to="action.to"
            class="group relative flex min-h-28 flex-col justify-between overflow-hidden rounded-2xl border border-[var(--line)] bg-white/70 p-4 transition-all duration-300 ease-[cubic-bezier(0.22,1,0.36,1)] hover:-translate-y-1 hover:border-indigo-300/60 hover:shadow-[var(--shadow-card-hover)] active:scale-[0.98] dark:bg-white/[0.035] dark:hover:border-indigo-400/25 dark:hover:bg-white/[0.06]"
          >
            <span class="flex h-10 w-10 items-center justify-center rounded-xl bg-gradient-to-br from-indigo-500/15 to-cyan-500/10 text-indigo-600 ring-1 ring-inset ring-indigo-400/10 transition-all duration-300 group-hover:scale-110 group-hover:from-indigo-500 group-hover:to-cyan-500 group-hover:text-white dark:text-indigo-300 dark:group-hover:text-white">
              <n-icon size="19" :component="action.icon" />
            </span>
            <span class="flex items-end justify-between gap-2">
              <span>
                <strong class="block text-sm text-slate-800 dark:text-slate-100">{{ action.title }}</strong>
                <small class="mt-0.5 block text-[11px] text-slate-400 dark:text-slate-500">{{ action.description }}</small>
              </span>
              <span class="text-lg text-slate-300 transition-all duration-300 group-hover:translate-x-1 group-hover:text-indigo-500 dark:text-slate-600 dark:group-hover:text-indigo-300">→</span>
            </span>
          </router-link>
        </div>
      </div>
    </section>

    <!-- 待处理 -->
    <PendingPanel />

    <!-- 工作流 -->
    <section class="workflow relative grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4 lg:gap-4">
      <article
        v-for="step in workflowSteps"
        :key="step.title"
        class="surface-card group relative rounded-[var(--radius-card)] p-4 transition-[transform,box-shadow,border-color] duration-300 hover:-translate-y-0.5 hover:border-[var(--line-strong)] hover:shadow-[var(--shadow-card-hover)] lg:p-5"
      >
        <div class="flex items-center justify-between">
          <span class="font-mono text-[11px] font-semibold tracking-[0.12em] text-slate-400 dark:text-slate-500"><span class="text-gradient font-bold">{{ step.index }}</span> / STEP</span>
          <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-indigo-500/10 text-indigo-500 transition-transform duration-300 group-hover:-rotate-6 group-hover:scale-110 dark:text-indigo-300">
            <n-icon size="17" :component="step.icon" />
          </span>
        </div>
        <div class="mt-4 text-[15px] font-bold text-slate-900 dark:text-white">{{ step.title }}</div>
        <div class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">{{ step.desc }}</div>
      </article>
    </section>

    <!-- 统计卡 -->
    <section class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4">
      <StatCard
        v-for="card in metricCards"
        :key="card.label"
        :label="card.label"
        :value="card.value"
        :hint="card.foot"
        :icon="card.icon"
        :tone="card.tone"
      />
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
              <div class="mt-1 text-xs text-slate-400 dark:text-slate-500">当前仍在执行的任务</div>
            </div>
            <div class="rounded-xl border border-emerald-500/15 bg-gradient-to-br from-emerald-500/10 to-transparent p-4">
              <div class="text-xs text-slate-500 dark:text-slate-400">今日完成</div>
              <div class="mt-2 text-2xl font-extrabold tabular-nums text-slate-800 dark:text-white">{{ stats.tasks.completed_today || 0 }}</div>
              <div class="mt-1 text-xs text-slate-400 dark:text-slate-500">当天成功落地的任务</div>
            </div>
            <div class="rounded-xl border border-red-500/15 bg-gradient-to-br from-red-500/10 to-transparent p-4">
              <div class="text-xs text-slate-500 dark:text-slate-400">今日失败</div>
              <div class="mt-2 text-2xl font-extrabold tabular-nums text-slate-800 dark:text-white">{{ stats.tasks.failed_today || 0 }}</div>
              <div class="mt-1 text-xs text-slate-400 dark:text-slate-500">需要进入任务中心排查</div>
            </div>
          </div>

          <div class="flex flex-col gap-2">
            <p v-if="recentTasks.length === 0" class="text-sm text-slate-400 dark:text-slate-500">暂无任务记录</p>
            <button
              v-for="task in recentTasks"
              :key="task.task_id"
              type="button"
              class="group flex items-center justify-between gap-3 rounded-xl border border-transparent bg-[var(--surface-sunken)] px-4 py-3 text-left transition-all duration-200 hover:border-[var(--line)] hover:bg-[var(--surface-solid)] hover:shadow-[var(--shadow-xs)] active:scale-[0.995]"
              @click="router.push('/dashboard/tasks')"
            >
              <span class="truncate text-sm font-semibold text-slate-700 dark:text-slate-200">
                {{ task.task_name || task.task_type || '任务' }}
              </span>
              <span
                class="shrink-0 rounded-full px-2.5 py-1 text-xs font-bold"
                :class="taskStatusPillClass(task.status)"
              >
                {{ formatTaskStatus(task.status) }}
              </span>
            </button>
          </div>
        </PageCard>

        <!-- 近 7 天整理趋势 -->
        <PageCard title="近 7 天整理趋势" subtitle="Trend">
          <template #action>
            <div class="flex items-center gap-4 text-xs text-slate-400 dark:text-slate-500">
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
                <div class="text-xs text-slate-400 dark:text-slate-500">{{ point.label }}</div>
              </div>
            </div>
          </div>
          <p v-else class="py-16 text-center text-sm text-slate-400 dark:text-slate-500">暂无近 7 天整理趋势数据</p>
        </PageCard>

        <!-- 最近处理 -->
        <PageCard title="最近处理" subtitle="Recent Activity">
          <template #action>
            <router-link to="/dashboard/tasks" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              查看任务
            </router-link>
          </template>

          <p v-if="recentActivity.length === 0" class="text-sm text-slate-400 dark:text-slate-500">暂无最近处理记录</p>
          <div v-else class="flex flex-col gap-2.5">
            <div
              v-for="item in recentActivity"
              :key="item.task_id"
              class="flex items-center justify-between gap-3 rounded-xl bg-[var(--surface-sunken)] px-4 py-3 transition-colors hover:bg-[var(--brand-soft)]"
            >
              <div class="min-w-0">
                <div class="truncate text-sm font-bold text-slate-700 dark:text-slate-200">{{ item.task_name || '任务' }}</div>
                <div class="mt-0.5 truncate text-xs text-slate-400 dark:text-slate-500">{{ item.source_name || item.task_type || '系统任务' }}</div>
              </div>
              <div class="flex shrink-0 flex-col items-end gap-0.5 text-right">
                <span class="text-xs text-slate-600 dark:text-slate-300">{{ item.result_brief }}</span>
                <small class="text-xs text-slate-400 dark:text-slate-500">{{ item.update_time || '-' }}</small>
              </div>
            </div>
          </div>
        </PageCard>
      </div>

      <!-- 侧栏 -->
      <div class="flex flex-col gap-4">
        <!-- 媒体源入口 -->
        <PageCard title="媒体源" subtitle="Source">
          <template #action>
            <router-link to="/dashboard/files" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              打开工作台
            </router-link>
          </template>

          <div class="flex flex-col gap-3">
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">总媒体源</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ stats.media_sources.total || 0 }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">本地</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ stats.media_sources.local || 0 }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">115</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ stats.media_sources.cloud115 || 0 }}</strong>
            </div>
            <div class="flex items-center justify-between">
              <span class="text-sm text-slate-400 dark:text-slate-500">启用中</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ stats.media_sources.enabled || 0 }}</strong>
            </div>
          </div>
        </PageCard>

        <!-- 账号配额 -->
        <PageCard title="账号配额" subtitle="Quota">
          <template #action>
            <router-link to="/dashboard/cloud115" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              查看账号
            </router-link>
          </template>

          <p v-if="storageAccounts.length === 0" class="text-sm text-slate-400 dark:text-slate-500">暂无账号配额数据</p>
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
            <span class="text-xs text-slate-400 dark:text-slate-500">{{ formatDateTime(monitor.sampled_at) }}</span>
          </template>

          <div class="flex flex-col gap-3">
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">运行内存</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ formatBytes(monitor.memory_bytes) }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">堆分配</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ formatBytes(monitor.heap_alloc_bytes) }}</strong>
            </div>
            <div class="flex items-center justify-between border-b border-[var(--line)] pb-2.5">
              <span class="text-sm text-slate-400 dark:text-slate-500">Goroutines</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ monitor.goroutines || 0 }}</strong>
            </div>
            <div class="flex items-center justify-between">
              <span class="text-sm text-slate-400 dark:text-slate-500">CPU 核心</span>
              <strong class="text-base font-bold tabular-nums text-slate-900 dark:text-white">{{ monitor.cpu_cores || 0 }}</strong>
            </div>
          </div>
        </PageCard>

        <!-- 网络探针 -->
        <PageCard title="网络探针" subtitle="Probe">
          <template #action>
            <router-link to="/dashboard/network" class="rounded-lg px-2 py-1 text-xs font-semibold text-indigo-600 transition-colors hover:bg-[var(--brand-soft)] dark:text-indigo-300">
              详细探测
            </router-link>
          </template>

          <p v-if="probeLoading" class="text-sm text-slate-400 dark:text-slate-500">探针检测中...</p>
          <div v-else class="flex flex-col gap-2.5">
            <div
              v-for="probe in probes"
              :key="probe.url"
              class="flex items-center justify-between gap-3 rounded-xl bg-[var(--surface-sunken)] px-4 py-3 transition-colors hover:bg-[var(--brand-soft)]"
            >
              <div class="min-w-0">
                <div class="truncate text-sm font-bold text-slate-700 dark:text-slate-200">{{ probe.name }}</div>
                <div class="mt-0.5 truncate text-xs text-slate-400 dark:text-slate-500">{{ probe.url }}</div>
              </div>
              <span
                class="shrink-0 rounded-full px-2.5 py-1 text-xs font-bold"
                :class="probeStatusPillClass(probe.ok)"
              >
                {{ probe.ok === true ? '正常' : probe.ok === false ? '失败' : '待测' }}
              </span>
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
  ServerOutline,
  FolderOpenOutline,
  SearchOutline,
  CreateOutline,
  ListOutline
} from '@vicons/ionicons5'
import { NIcon } from 'naive-ui'
import PageCard from '../../components/common/PageCard.vue'
import StatCard from '../../components/common/StatCard.vue'
import PendingPanel from '../../components/dashboard/PendingPanel.vue'
import { getDashboardOverview, getDashboardResourceMonitor, getDashboardTrend } from '../../utils/api/dashboard'
import { getNetworkProbeSites, testNetworkConnectivity } from '../../utils/api/setting'

const router = useRouter()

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
const monitorState = ref({})
const probes = ref([])
const probeLoading = ref(false)
const strmTrend = ref({ points: [] })
const archiveTrend = ref({ points: [] })

const workflowSteps = [
  { index: '01', title: '媒体源', desc: '本地与 115 统一接入', icon: FolderOpenOutline },
  { index: '02', title: '识别', desc: '通过 TMDB 匹配媒体信息', icon: SearchOutline },
  { index: '03', title: '整理', desc: '预览并执行命名与归档', icon: CreateOutline },
  { index: '04', title: '任务追踪', desc: '查看进度、结果与失败原因', icon: ListOutline }
]

const quickActions = [
  { to: '/dashboard/files', title: '文件', description: '浏览、识别与整理媒体', icon: FolderOpenOutline },
  { to: '/dashboard/files?panel=strm', title: 'STRM 输出', description: '在媒体源下管理 STRM 输出', icon: DocumentTextOutline },
  { to: '/dashboard/cloud115', title: '115 云管理', description: '维护云盘账号', icon: CloudOutline },
  { to: '/dashboard/tasks', title: '任务中心', description: '追踪执行状态', icon: ListOutline }
]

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
  const response = await getDashboardOverview()
  overview.value = response.data.data || response.data || overview.value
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

const loadProbes = async () => {
  probeLoading.value = true
  try {
    const siteResponse = await getNetworkProbeSites({ skipGlobalErrorMessage: true })
    const rawSiteList = siteResponse.data.data?.data || siteResponse.data.data || siteResponse.data || []
    const siteList = Array.isArray(rawSiteList) ? rawSiteList : []
    probes.value = siteList.map(site => ({ ...site, ok: null }))

    for (const site of siteList.slice(0, 3)) {
      try {
        const response = await testNetworkConnectivity({
          name: site.name,
          url: site.url,
          skipGlobalErrorMessage: true
        })
        const result = Array.isArray(response.data.data)
          ? response.data.data[0]
          : response.data.data?.data?.[0] || response.data.data || null
        const target = probes.value.find(item => item.url === site.url)
        if (target && result) {
          Object.assign(target, result)
        }
      } catch (error) {
        const target = probes.value.find(item => item.url === site.url)
        if (target) {
          target.ok = false
        }
      }
    }
  } finally {
    probeLoading.value = false
  }
}

const formatBytes = (value) => {
  const size = Number(value || 0)
  if (!size) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const level = Math.min(Math.floor(Math.log(size) / Math.log(1024)), units.length - 1)
  return `${(size / (1024 ** level)).toFixed(level === 0 ? 0 : 1)} ${units[level]}`
}

const formatDateTime = (value) => {
  if (!value) return '-'
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
}

const formatTaskStatus = (status) => {
  const map = {
    pending: '待执行',
    running: '执行中',
    completed: '已完成',
    failed: '失败',
    cancelled: '已取消',
    scheduled: '已调度'
  }
  return map[status] || '未知'
}

const taskStatusPillClass = (status) => {
  const map = {
    completed: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
    running: 'bg-cyan-500/10 text-cyan-600 dark:text-cyan-400',
    failed: 'bg-red-500/10 text-red-600 dark:text-red-400',
    pending: 'bg-amber-500/10 text-amber-600 dark:text-amber-400',
    cancelled: 'bg-slate-500/10 text-slate-500 dark:text-slate-400',
    scheduled: 'bg-violet-500/10 text-violet-600 dark:text-violet-400'
  }
  return map[status] || 'bg-slate-500/10 text-slate-500 dark:text-slate-400'
}

const probeStatusPillClass = (ok) => {
  if (ok === true) return 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
  if (ok === false) return 'bg-red-500/10 text-red-600 dark:text-red-400'
  return 'bg-slate-500/10 text-slate-500 dark:text-slate-400'
}

onMounted(async () => {
  await Promise.all([loadOverview(), loadMonitor(), loadTrends(), loadProbes()])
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
