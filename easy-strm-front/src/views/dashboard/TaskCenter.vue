<template>
  <div class="space-y-4">
    <!-- 页头 -->
    <PageCard title="统一任务队列" subtitle="Task Center">
      <template #action>
        <n-button :loading="taskLoading" @click="loadTasks()">
          <template #icon>
            <n-icon :component="RefreshOutline" />
          </template>
          刷新
        </n-button>
        <div class="flex items-center gap-2">
          <n-switch v-model:value="autoRefresh" />
          <span class="text-xs text-slate-500 dark:text-slate-400">自动刷新</span>
        </div>
      </template>
      <p class="text-sm text-slate-400 dark:text-slate-500">
        {{ autoRefreshHint }}
      </p>
    </PageCard>

    <!-- 统计卡：随筛选变化，点击按状态分组筛选 -->
    <section class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4">
      <StatCard
        v-for="card in statCards"
        :key="card.key"
        :data-testid="`stat-${card.key}`"
        :label="card.label"
        :value="card.value"
        :icon="card.icon"
        :tone="card.tone"
        :hint="card.hint"
        clickable
        :active="activeStatCard === card.key"
        @click="selectStatCard(card.key)"
      />
    </section>

    <PageCard title="任务筛选" subtitle="筛选条件会写入地址栏，可直接收藏或分享；统计卡随筛选变化">
      <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-6">
        <n-input
          v-model:value="keywordInput"
          clearable
          placeholder="搜索任务名 / 任务 ID / 失败文件名"
          data-testid="task-keyword"
          class="xl:col-span-2"
          @keyup.enter="applyKeyword"
          @clear="applyKeyword"
          @blur="applyKeyword"
        >
          <template #prefix><n-icon :component="SearchOutline" /></template>
        </n-input>
        <n-select v-model:value="filters.taskType" :options="taskTypeOptions" clearable filterable placeholder="任务类型" data-testid="task-type-filter" />
        <n-select v-model:value="filters.status" :options="statusOptions" clearable placeholder="执行状态" data-testid="task-status-filter" @update:value="onStatusSelect" />
        <n-select v-model:value="filters.serverId" :options="embyServerOptions" clearable placeholder="Emby 实例" />
        <n-select v-model:value="filters.origin" :options="originOptions" clearable placeholder="发起方式" />
        <n-date-picker v-model:value="filters.timeRange" type="datetimerange" clearable class="md:col-span-2 xl:col-span-2" />
      </div>
    </PageCard>

    <!-- 任务列表：紧凑行式，执行中置顶 -->
    <PageCard>
      <div class="mb-3 flex flex-wrap items-center gap-2" data-testid="task-toolbar">
        <n-checkbox
          :checked="allPageSelected"
          :indeterminate="somePageSelected"
          :disabled="taskList.length === 0"
          data-testid="task-select-page"
          @update:checked="togglePageSelection"
        >
          本页全选
        </n-checkbox>
        <span v-if="selectedIds.length" class="text-xs text-slate-500">已选 {{ selectedIds.length }} 项</span>
        <n-button size="small" secondary type="error" :disabled="!selectedActive.length" data-testid="batch-cancel" @click="batchCancel">
          取消所选{{ selectedActive.length ? `（${selectedActive.length}）` : '' }}
        </n-button>
        <n-button size="small" secondary type="warning" :disabled="!selectedRetryable.length" data-testid="batch-retry" @click="batchRetry">
          重试所选{{ selectedRetryable.length ? `（${selectedRetryable.length}）` : '' }}
        </n-button>
        <n-button size="small" secondary :disabled="!selectedFinished.length" data-testid="batch-delete" @click="cleanupSelected">
          删除所选记录{{ selectedFinished.length ? `（${selectedFinished.length}）` : '' }}
        </n-button>
        <n-dropdown trigger="click" :options="cleanupOptions" @select="cleanupByOption">
          <n-button size="small" secondary data-testid="cleanup-menu">
            <template #icon><n-icon :component="TrashOutline" /></template>
            清理已结束
          </n-button>
        </n-dropdown>
        <span class="ml-auto text-xs text-slate-400">共 {{ total }} 条</span>
      </div>

      <!-- 宽屏紧凑行；窄屏（<768px）每个任务一张卡片 -->
      <div
        v-if="taskList.length > 0"
        :data-layout="isMobile ? 'cards' : 'rows'"
        data-testid="task-list"
        :class="isMobile ? 'space-y-3' : 'divide-y divide-slate-100 overflow-hidden rounded-xl border border-slate-100 dark:divide-white/5 dark:border-white/5'"
      >
        <div
          v-for="task in taskList"
          :key="task.task_id"
          data-testid="task-row"
          class="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm md:flex-nowrap"
          :class="[
            isMobile ? 'rounded-2xl border border-slate-200 bg-white p-3 shadow-sm dark:border-white/10 dark:bg-ink-900' : 'px-3 py-2.5 hover:bg-slate-50 dark:hover:bg-white/5',
            isTaskActive(task) ? (isMobile ? 'border-amber-300 bg-amber-50/60 dark:border-amber-500/40 dark:bg-amber-500/5' : 'bg-amber-50/40 dark:bg-amber-500/5') : ''
          ]"
        >
          <n-checkbox :checked="selectedSet.has(task.task_id)" @update:checked="checked => toggleSelection(task.task_id, checked)" />
          <n-tag size="small" :type="taskStatusTagType(effectiveTaskStatus(task))" class="shrink-0" data-testid="task-row-status">
            {{ taskStatusLabel(effectiveTaskStatus(task)) }}
          </n-tag>
          <div class="min-w-0 flex-1 basis-48">
            <div class="flex min-w-0 items-center gap-2">
              <button type="button" class="truncate text-left font-medium text-slate-800 hover:text-indigo-500 dark:text-slate-100" data-testid="task-row-name" @click="handleTaskDetail(task.task_id)">
                {{ task.task_name || task.task_id }}
              </button>
              <n-tag v-if="task.priority && task.priority < 5" type="error" size="tiny" round>P{{ task.priority }}</n-tag>
            </div>
            <div class="truncate text-xs text-slate-400">
              {{ taskTypeLabel(task.task_type) }} · {{ task.task_id }}
              <span v-if="task.error_message && !isTaskActive(task)" class="text-red-400"> · {{ task.error_message }}</span>
            </div>
          </div>
          <div class="w-full shrink-0 md:w-44">
            <n-progress
              v-if="isTaskActive(task)"
              type="line"
              :percentage="rowProgress(task)"
              :height="6"
              :show-indicator="false"
              processing
            />
            <div class="text-xs text-slate-500">
              <template v-if="Number(task.total_files) > 0">
                {{ task.processed_files || 0 }}/{{ task.total_files }} · 成功 {{ task.success_files || 0 }}
                <span v-if="Number(task.failed_files) > 0" class="text-red-500"> · 失败 {{ task.failed_files }}</span>
              </template>
              <template v-else-if="isTaskActive(task)">{{ rowProgress(task) }}%</template>
              <span v-if="Number(task.failed_item_count) > 0 && !(Number(task.failed_files) > 0)" class="text-red-500">失败项 {{ task.failed_item_count }}</span>
            </div>
          </div>
          <div class="shrink-0 text-xs text-slate-400" :class="isMobile ? 'flex flex-1 gap-3' : 'w-36'">
            <div>{{ task.create_time || '-' }}</div>
            <div data-testid="task-row-duration">{{ ['pending', 'queued'].includes(task.status) ? '等待中' : `耗时 ${taskDuration(task, now)}` }}</div>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <n-button size="tiny" secondary @click="handleTaskDetail(task.task_id)">详情</n-button>
            <n-button v-if="isTaskActive(task)" size="tiny" secondary type="error" @click="handleCancelTask(task.task_id)">取消</n-button>
            <n-button v-else-if="task.retryable" size="tiny" secondary type="warning" data-testid="task-row-retry" @click="handleResumeTask(task.task_id)">重试</n-button>
          </div>
        </div>
      </div>
      <EmptyState v-else :title="hasFilters ? '没有符合筛选条件的任务' : '暂无任务记录'" />

      <div v-if="total > pageSize" class="mt-3 flex justify-end">
        <n-pagination
          v-model:page="page"
          v-model:page-size="pageSize"
          :item-count="total"
          :page-sizes="[20, 50, 100]"
          show-size-picker
          data-testid="task-pagination"
        />
      </div>
    </PageCard>

    <!-- 任务详情抽屉 -->
    <n-drawer v-model:show="taskDetailVisible" :width="drawerWidth" placement="right">
      <n-drawer-content title="任务详情" closable body-content-class="!p-4">
        <template #header>
          <div class="flex items-center gap-3">
            <span>任务详情</span>
            <n-button
              v-if="activeTaskId"
              size="tiny"
              secondary
              data-testid="task-view-logs"
              @click="openTaskLogs(activeTaskId)"
            >
              <template #icon><n-icon :component="ReaderOutline" /></template>
              查看日志
            </n-button>
          </div>
        </template>
        <n-spin :show="taskDetailLoading">
          <div class="min-h-40 space-y-4">
            <n-alert
              v-if="taskDetailError"
              type="error"
              :title="taskDetailError"
              :closable="false"
            />

            <template v-if="taskDetailData">
              <n-descriptions :column="1" bordered label-placement="left" size="small">
                <n-descriptions-item label="任务ID">{{ taskDetailData.task_id || '-' }}</n-descriptions-item>
                <n-descriptions-item label="任务名称">{{ taskDetailData.task_name || '-' }}</n-descriptions-item>
                <n-descriptions-item label="任务类型">{{ taskDetailTypeText }}</n-descriptions-item>
                <n-descriptions-item label="状态">
                  <n-tag size="small" :type="taskStatusTagType(taskDetailStatus)" data-testid="task-detail-status">{{ taskStatusLabel(taskDetailStatus) }}</n-tag>
                </n-descriptions-item>
                <n-descriptions-item label="创建时间">{{ taskDetailData.create_time || '-' }}</n-descriptions-item>
                <n-descriptions-item label="开始时间">{{ taskDetailData.start_time || '-' }}</n-descriptions-item>
                <n-descriptions-item label="结束时间">{{ taskDetailData.end_time || '-' }}</n-descriptions-item>
                <n-descriptions-item label="耗时"><span data-testid="task-detail-duration">{{ taskDetailDuration }}</span></n-descriptions-item>
                <n-descriptions-item label="进度">
                  <n-progress type="line" :percentage="taskDetailProgress" :status="['partial_success', 'unknown'].includes(taskDetailStatus) ? 'warning' : taskDetailStatus === 'failed' ? 'error' : ['completed', 'success'].includes(taskDetailStatus) ? 'success' : taskDetailStatus === 'cancelled' ? 'warning' : 'default'">{{ taskDetailProgress }}%</n-progress>
                  <span>已处理 {{ taskDetailData.processed_files || 0 }} / {{ taskDetailData.total_files || 0 }}</span>
                </n-descriptions-item>
                <n-descriptions-item label="文件统计">
                  成功 {{ taskDetailData.success_files || 0 }} / 总数 {{ taskDetailData.total_files || 0 }} / 失败 {{ taskDetailData.failed_files || 0 }}
                </n-descriptions-item>
                <n-descriptions-item label="错误信息">{{ taskDetailData.error_message || '-' }}</n-descriptions-item>
              </n-descriptions>

              <div v-if="taskDetailData.retryable" class="flex justify-end">
                <n-button size="small" type="warning" secondary @click="handleResumeTask(taskDetailData.task_id)">重试此任务</n-button>
              </div>

              <div v-if="taskDetailSteps.length > 0">
                <div class="mb-3 text-sm font-bold text-slate-800 dark:text-white">执行步骤</div>
                <div class="space-y-2">
                  <div v-for="(step, index) in taskDetailSteps" :key="`${index}-${step.name}`" class="flex gap-3 rounded-xl border border-slate-100 px-3 py-2.5 dark:border-white/5">
                    <n-tag size="small" :type="stepStatusType(step.status)">{{ stepStatusText(step.status) }}</n-tag>
                    <div><div class="text-sm font-medium text-slate-700 dark:text-slate-200">{{ step.name }}</div><div v-if="step.message" class="mt-0.5 text-xs text-slate-500">{{ step.message }}</div></div>
                  </div>
                </div>
              </div>

              <!-- 任务元数据 -->
              <div>
                <div class="mb-3 text-sm font-bold text-slate-800 dark:text-white">任务元数据</div>
                <div v-if="taskDetailMetadataRows.length > 0" class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <div
                    v-for="item in taskDetailMetadataRows"
                    :key="item.key"
                    class="rounded-xl border border-slate-100 bg-slate-50 px-3 py-2.5 dark:border-white/5 dark:bg-white/5"
                  >
                    <div class="mb-1 text-xs text-slate-400 dark:text-slate-500">{{ item.label }}</div>
                    <div class="whitespace-pre-line break-words text-sm leading-relaxed text-slate-700 dark:text-slate-200">{{ item.value }}</div>
                  </div>
                </div>
                <EmptyState v-else title="暂无任务元数据" />
              </div>

              <!-- 失败文件：按分组 → 原因折叠，可复制 / 导出 -->
              <div v-if="taskDetailFailedItems.length > 0" data-testid="task-failures">
                <div class="mb-3 flex flex-wrap items-center gap-2">
                  <span class="text-sm font-bold text-slate-800 dark:text-white">失败文件（{{ taskDetailFailedItems.length }}）</span>
                  <n-button size="tiny" secondary class="ml-auto" data-testid="failures-copy" @click="copyFailures(taskDetailFailedItems)">
                    <template #icon><n-icon :component="CopyOutline" /></template>
                    复制全部
                  </n-button>
                  <n-button size="tiny" secondary data-testid="failures-export" @click="exportFailures">
                    <template #icon><n-icon :component="DownloadOutline" /></template>
                    导出 CSV
                  </n-button>
                </div>
                <n-collapse :default-expanded-names="taskDetailFailureGroups.length === 1 ? [taskDetailFailureGroups[0].key] : []">
                  <n-collapse-item
                    v-for="group in taskDetailFailureGroups"
                    :key="group.key"
                    :name="group.key"
                    data-testid="failure-group"
                  >
                    <template #header>
                      <div class="flex items-center gap-2">
                        <n-tag :type="group.tagType" size="small">{{ group.label }}</n-tag>
                        <span class="text-xs text-slate-500">{{ group.count }} 个文件 · {{ group.reasons.length }} 种原因</span>
                      </div>
                    </template>
                    <template #header-extra>
                      <n-button size="tiny" text @click.stop="copyFailures(group.reasons.flatMap(reason => reason.items))">复制</n-button>
                    </template>
                    <div class="space-y-3">
                      <div v-for="reason in group.reasons" :key="reason.reason" class="rounded-xl border border-slate-100 px-3 py-2 dark:border-white/5">
                        <div class="mb-1.5 flex items-start gap-2">
                          <span class="break-words text-xs leading-relaxed text-red-500 dark:text-red-400">{{ reason.reason }}</span>
                          <n-tag size="tiny" class="ml-auto shrink-0">{{ reason.items.length }}</n-tag>
                        </div>
                        <ul class="space-y-1">
                          <li v-for="item in reason.items.slice(0, FAILURE_DISPLAY_LIMIT)" :key="`${item.file_id}-${item.file_name}`" class="flex flex-wrap items-center gap-2 text-xs">
                            <span class="break-all font-medium text-slate-700 dark:text-slate-200">{{ item.file_name }}</span>
                            <span v-if="item.file_id" class="break-all text-slate-400">{{ item.file_id }}</span>
                            <n-tag v-if="item.ai_used" type="info" size="tiny">AI辅助 · {{ item.ai_scene || '未知场景' }}</n-tag>
                            <n-tag v-if="item.metadata_source" size="tiny">{{ item.metadata_source }}</n-tag>
                          </li>
                        </ul>
                        <div v-if="reason.items.length > FAILURE_DISPLAY_LIMIT" class="mt-1 text-xs text-slate-400">
                          另有 {{ reason.items.length - FAILURE_DISPLAY_LIMIT }} 个文件未显示，可复制或导出查看全部
                        </div>
                      </div>
                    </div>
                  </n-collapse-item>
                </n-collapse>
              </div>
            </template>
          </div>
        </n-spin>
      </n-drawer-content>
    </n-drawer>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NAlert,
  NButton,
  NCheckbox,
  NCollapse,
  NCollapseItem,
  NDescriptions,
  NDescriptionsItem,
  NDrawer,
  NDrawerContent,
  NDatePicker,
  NDropdown,
  NIcon,
  NInput,
  NPagination,
  NProgress,
  NSpin,
  NSelect,
  NSwitch,
  NTag,
  useMessage
} from 'naive-ui'
import {
  RefreshOutline,
  ListOutline,
  PlayCircleOutline,
  CloseCircleOutline,
  CheckmarkCircleOutline,
  ReaderOutline,
  SearchOutline,
  TrashOutline,
  CopyOutline,
  DownloadOutline
} from '@vicons/ionicons5'
import PageCard from '../../components/common/PageCard.vue'
import StatCard from '../../components/common/StatCard.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import {
  batchCancelTasks,
  batchRetryTasks,
  cancelTask,
  cleanupTasks,
  getTaskDetail,
  getUnifiedTaskList,
  resumeTask
} from '../../utils/api/task'
import { getEmbyServers } from '../../utils/api/emby'
import { usePolling } from '../../composables/usePolling'
import {
  TASK_STATUS_GROUPS,
  effectiveTaskStatus,
  isTaskActive,
  loadTaskTypes,
  summarizeStatusCounts,
  taskDuration,
  taskLogsRoute,
  taskStatusLabel,
  taskStatusTagType,
  taskTypeLabel,
  taskTypeSelectOptions
} from '../../utils/tasks'
import { downloadTextFile, failedItemsToCSV, failedItemsToText, groupFailedItems, normalizeFailedItems } from '../../utils/taskFailures'
import { taskMetadataRows } from '../../utils/taskMetadata'
import { showConfirmDialog } from '../../utils/ui/messageBox'

const route = useRoute()
const router = useRouter()
const message = useMessage()

const LIST_REFRESH_MS = 3000
const DETAIL_REFRESH_MS = 2000
const FAILURE_DISPLAY_LIMIT = 100

const taskLoading = ref(false)
const taskList = ref([])
const total = ref(0)
const activeCount = ref(0)
const statusCounts = ref({})
const page = ref(1)
const pageSize = ref(20)
const autoRefresh = ref(true)
const taskDetailVisible = ref(false)
const taskDetailLoading = ref(false)
const taskDetailData = ref(null)
const taskDetailStatus = computed(() => effectiveTaskStatus(taskDetailData.value))
const taskDetailProgress = computed(() => ['completed', 'success'].includes(taskDetailData.value?.status) ? 100 : Math.min(100, Math.max(0, Number(taskDetailData.value?.progress) || 0)))
const taskDetailError = ref('')
const activeTaskId = ref('')
const filters = ref({ serverId: null, taskType: null, status: null, statusGroup: null, origin: null, timeRange: null, keyword: '' })
const keywordInput = ref('')
const now = ref(Date.now())
const embyServers = ref([])
const selectedIds = ref([])

// 抽屉宽度：桌面 42%，移动端占满；随窗口尺寸变化
const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1280)
const onResize = () => { viewportWidth.value = window.innerWidth }
const isMobile = computed(() => viewportWidth.value < 768)
const drawerWidth = computed(() => (isMobile.value ? '100%' : '42%'))

const taskDetailTypeText = computed(() => {
  const type = taskDetailData.value?.task_type
  if (!type) return '-'
  const label = taskTypeLabel(type)
  return label === type ? type : `${label}（${type}）`
})
const taskDetailDuration = computed(() => taskDuration(taskDetailData.value, now.value))
const rowProgress = (task) => ['completed', 'success'].includes(task?.status) ? 100 : Math.min(100, Math.max(0, Number(task?.progress) || 0))

// ---------- 筛选 ⇄ URL query ----------
const hasFilters = computed(() => {
  const f = filters.value
  return Boolean(f.serverId || f.taskType || f.status || f.statusGroup || f.origin || f.keyword || (Array.isArray(f.timeRange) && f.timeRange.length === 2))
})

const filtersFromQuery = (query) => {
  const range = query.from && query.to ? [Number(query.from), Number(query.to)] : null
  return {
    serverId: query.emby_server_id ? Number(query.emby_server_id) : null,
    taskType: query.task_type ? String(query.task_type) : null,
    status: query.status ? String(query.status) : null,
    statusGroup: query.group && TASK_STATUS_GROUPS[query.group] ? String(query.group) : null,
    origin: query.origin ? String(query.origin) : null,
    timeRange: range && range.every(Number.isFinite) ? range : null,
    keyword: query.q ? String(query.q) : ''
  }
}

const queryFromState = () => {
  const f = filters.value
  const query = {}
  if (f.taskType) query.task_type = f.taskType
  if (f.status) query.status = f.status
  if (f.statusGroup) query.group = f.statusGroup
  if (f.serverId) query.emby_server_id = String(f.serverId)
  if (f.origin) query.origin = f.origin
  if (f.keyword) query.q = f.keyword
  if (Array.isArray(f.timeRange) && f.timeRange.length === 2) {
    query.from = String(f.timeRange[0])
    query.to = String(f.timeRange[1])
  }
  if (page.value > 1) query.page = String(page.value)
  if (pageSize.value !== 20) query.size = String(pageSize.value)
  if (route.query.task_id) query.task_id = String(route.query.task_id)
  return query
}

const syncUrl = () => {
  const next = queryFromState()
  const current = route.query || {}
  const same = Object.keys(next).length === Object.keys(current).length && Object.entries(next).every(([key, value]) => String(current[key]) === value)
  if (!same) router.replace({ path: route.path || '/dashboard/tasks', query: next })
}

const requestParams = () => {
  const f = filters.value
  const params = { page: page.value, page_size: pageSize.value }
  if (f.taskType) params.type = f.taskType
  if (f.status) params.status = f.status
  else if (f.statusGroup) params.status = TASK_STATUS_GROUPS[f.statusGroup].join(',')
  if (f.serverId) params.server_id = f.serverId
  if (f.origin) params.origin = f.origin
  if (f.keyword) params.keyword = f.keyword
  if (Array.isArray(f.timeRange) && f.timeRange.length === 2) {
    params.from = f.timeRange[0]
    params.to = f.timeRange[1]
  }
  return params
}

const applyKeyword = () => {
  const value = String(keywordInput.value || '').trim()
  if (value !== filters.value.keyword) filters.value.keyword = value
}

// ---------- 统计卡 ----------
const groupCounts = computed(() => summarizeStatusCounts(statusCounts.value))
const statCards = computed(() => [
  { key: 'all', label: '总任务', value: groupCounts.value.all, icon: ListOutline, tone: 'cyan', hint: '显示全部状态' },
  { key: 'active', label: '排队 / 执行中', value: groupCounts.value.active, icon: PlayCircleOutline, tone: 'amber', hint: '等待执行与执行中' },
  { key: 'failed', label: '失败', value: groupCounts.value.failed, icon: CloseCircleOutline, tone: 'red', hint: '失败与结果未知' },
  { key: 'done', label: '已完成', value: groupCounts.value.done, icon: CheckmarkCircleOutline, tone: 'green', hint: '成功、部分成功与跳过' }
])
const activeStatCard = computed(() => {
  if (filters.value.statusGroup) return filters.value.statusGroup
  return filters.value.status ? '' : 'all'
})
const selectStatCard = (key) => {
  filters.value.status = null
  filters.value.statusGroup = key === 'all' || filters.value.statusGroup === key ? null : key
}
const onStatusSelect = () => { filters.value.statusGroup = null }

const embyServerOptions = computed(() => embyServers.value.map(server => ({ value: Number(server.id), label: server.name || `实例 ${server.id}` })))
const taskTypeOptions = computed(() => taskTypeSelectOptions(taskList.value.map(task => task.task_type)))
const statusOptions = ['pending', 'running', 'transferring', 'success', 'completed', 'partial_success', 'failed', 'cancelled', 'skipped', 'unknown']
  .map(value => ({ label: taskStatusLabel(value), value }))
const originOptions = [{ label: '页面手动', value: 'manual' }, { label: '整理联动', value: 'organize_linkage' }, { label: '系统自动', value: 'automatic' }]

const hasActiveTasks = computed(() => activeCount.value > 0 || taskList.value.some(isTaskActive))
const autoRefreshHint = computed(() => {
  if (!autoRefresh.value) return '自动刷新已关闭，可手动刷新。'
  return hasActiveTasks.value
    ? `有排队或执行中的任务，每 ${LIST_REFRESH_MS / 1000} 秒自动刷新（页面不可见时暂停）。`
    : '当前没有排队或执行中的任务，自动刷新已暂停；新提交的任务请点击刷新。'
})

// ---------- 勾选与批量 ----------
const selectedSet = computed(() => new Set(selectedIds.value))
const selectedTasks = computed(() => taskList.value.filter(task => selectedSet.value.has(task.task_id)))
const selectedActive = computed(() => selectedTasks.value.filter(isTaskActive))
const selectedRetryable = computed(() => selectedTasks.value.filter(task => !isTaskActive(task) && task.retryable))
const selectedFinished = computed(() => selectedTasks.value.filter(task => !isTaskActive(task)))
const allPageSelected = computed(() => taskList.value.length > 0 && taskList.value.every(task => selectedSet.value.has(task.task_id)))
const somePageSelected = computed(() => !allPageSelected.value && taskList.value.some(task => selectedSet.value.has(task.task_id)))
const toggleSelection = (id, checked) => {
  const set = new Set(selectedIds.value)
  if (checked) set.add(id)
  else set.delete(id)
  selectedIds.value = [...set]
}
const togglePageSelection = (checked) => {
  selectedIds.value = checked ? taskList.value.map(task => task.task_id) : []
}

const batchResultMessage = (action, payload) => {
  const data = payload?.data?.data || payload?.data || {}
  const failedItems = (data.items || []).filter(item => !item.success)
  if (!failedItems.length) {
    message.success(`${action} ${data.succeeded || 0} 个任务`)
  } else {
    message.warning(`${action} ${data.succeeded || 0} 个，${failedItems.length} 个未处理：${failedItems[0].message || ''}`)
  }
}

const batchCancel = async () => {
  const ids = selectedActive.value.map(task => task.task_id)
  try {
    await showConfirmDialog(`取消 ${ids.length} 个排队/执行中的任务？`, '批量取消')
  } catch { return }
  try {
    batchResultMessage('已取消', await batchCancelTasks(ids))
  } catch {
    message.error('批量取消失败')
  }
  selectedIds.value = []
  await loadTasks()
}

const batchRetry = async () => {
  const ids = selectedRetryable.value.map(task => task.task_id)
  try {
    batchResultMessage('已重新提交', await batchRetryTasks(ids))
  } catch {
    message.error('批量重试失败')
  }
  selectedIds.value = []
  await loadTasks()
}

const runCleanup = async (payload, text) => {
  try {
    await showConfirmDialog(`${text}。执行中与等待中的任务不受影响，删除后不可恢复。`, '清理任务记录')
  } catch { return }
  try {
    const response = await cleanupTasks(payload)
    const deleted = response?.data?.data?.deleted ?? response?.data?.deleted ?? 0
    message.success(`已清理 ${deleted} 条任务记录`)
  } catch {
    message.error('清理任务失败')
  }
  selectedIds.value = []
  await loadTasks()
}

const cleanupSelected = () => {
  const ids = selectedFinished.value.map(task => task.task_id)
  return runCleanup({ task_ids: ids }, `删除所选 ${ids.length} 条已结束任务记录`)
}

const DAY_MS = 24 * 60 * 60 * 1000
const cleanupOptions = [
  { label: '清理全部已结束任务', key: 'all' },
  { label: '清理已成功的任务', key: 'done' },
  { label: '清理 1 天前结束的任务', key: 'before-1' },
  { label: '清理 7 天前结束的任务', key: 'before-7' }
]
const cleanupByOption = (key) => {
  if (key === 'all') return runCleanup({ all: true }, '删除全部已结束任务记录')
  if (key === 'done') return runCleanup({ statuses: TASK_STATUS_GROUPS.done }, '删除全部成功 / 部分成功 / 跳过的任务记录')
  const days = Number(String(key).split('-')[1]) || 1
  return runCleanup({ finished_before: String(Date.now() - days * DAY_MS) }, `删除 ${days} 天前结束的任务记录`)
}

// ---------- 详情 ----------
const taskDetailMetadataRows = computed(() => taskMetadataRows(taskDetailData.value?.metadata))
const taskDetailSteps = computed(() => Array.isArray(taskDetailData.value?.metadata?.steps) ? taskDetailData.value.metadata.steps : [])
const stepStatusText = status => ({ pending: '待执行', running: '执行中', success: '成功', skipped: '已跳过', failed: '失败', unknown: '未知', cancelled: '已取消' })[status] || status
const stepStatusType = status => ({ running: 'info', success: 'success', failed: 'error', unknown: 'warning', cancelled: 'default' })[status] || 'default'
const taskDetailFailedItems = computed(() => normalizeFailedItems(taskDetailData.value?.metadata?.failed_items))
const taskDetailFailureGroups = computed(() => groupFailedItems(taskDetailData.value?.metadata?.failed_items))

const writeClipboard = async (text) => {
  if (navigator?.clipboard?.writeText) {
    await navigator.clipboard.writeText(text)
    return
  }
  const area = document.createElement('textarea')
  area.value = text
  document.body.appendChild(area)
  area.select()
  document.execCommand('copy')
  area.remove()
}
const copyFailures = async (items) => {
  try {
    await writeClipboard(failedItemsToText(items))
    message.success(`已复制 ${items.length} 个失败文件`)
  } catch {
    message.error('复制失败，请改用导出 CSV')
  }
}
const exportFailures = () => {
  const id = taskDetailData.value?.task_id || 'task'
  downloadTextFile(`失败文件-${id}.csv`, failedItemsToCSV(taskDetailData.value?.metadata?.failed_items))
}

// ---------- 数据加载 ----------
// 列表只在存在排队/执行中任务时自动刷新；详情仅在任务未结束时刷新。页面不可见时均暂停。
usePolling(() => loadTasks({ silent: true }), LIST_REFRESH_MS, { enabled: () => autoRefresh.value && hasActiveTasks.value })
const detailActive = computed(() => taskDetailVisible.value && !!activeTaskId.value && isTaskActive(taskDetailData.value))
usePolling(() => loadTaskDetail(activeTaskId.value, false), DETAIL_REFRESH_MS, { enabled: detailActive })

let loadSeq = 0
const loadTasks = async ({ silent = false } = {}) => {
  const seq = ++loadSeq
  taskLoading.value = true
  try {
    const response = await getUnifiedTaskList(requestParams())
    if (seq !== loadSeq) return
    const payload = response?.data?.data ?? response?.data ?? {}
    const list = Array.isArray(payload) ? payload : (payload.data || [])
    taskList.value = Array.isArray(list) ? list : []
    total.value = Number(payload.total ?? taskList.value.length) || 0
    activeCount.value = Number(payload.active_count ?? taskList.value.filter(isTaskActive).length) || 0
    statusCounts.value = payload.status_counts || {}
    const visible = new Set(taskList.value.map(task => task.task_id))
    selectedIds.value = selectedIds.value.filter(id => visible.has(id))
    now.value = Date.now()
  } catch (error) {
    if (!silent && seq === loadSeq) message.error('加载任务列表失败')
  } finally {
    if (seq === loadSeq) taskLoading.value = false
  }
}

const loadTaskDetail = async (taskId, showLoading = true) => {
  activeTaskId.value = taskId
  if (showLoading) {
    taskDetailLoading.value = true
  }
  try {
    const response = await getTaskDetail(taskId)
    const payload = response.data.data || response.data || null
    if (taskId !== activeTaskId.value) return
    taskDetailData.value = payload
    now.value = Date.now()
  } catch (error) {
    if (taskId !== activeTaskId.value) return
    taskDetailError.value = error.response?.data?.error || error.message || '加载任务详情失败'
  } finally {
    if (showLoading) {
      taskDetailLoading.value = false
    }
  }
}

const openTaskLogs = (taskId) => {
  taskDetailVisible.value = false
  router.push(taskLogsRoute(taskId))
}

const handleTaskDetail = async (taskId) => {
  taskDetailVisible.value = true
  taskDetailError.value = ''
  taskDetailData.value = null
  await loadTaskDetail(taskId, true)
}

const handleCancelTask = async (taskId) => {
  try {
    await cancelTask(taskId)
    message.success('任务已取消')
    await loadTasks()
  } catch (error) {
    message.error('取消任务失败')
  }
}

const handleResumeTask = async (taskId) => {
  try {
    await resumeTask(taskId)
    message.success('任务已重新执行')
    await loadTasks()
    if (taskDetailVisible.value && activeTaskId.value === taskId) await loadTaskDetail(taskId, false)
  } catch (error) {
    message.error(error?.response?.data?.error || '重试任务失败')
  }
}

const loadEmbyServers = async () => {
  try {
    const response = await getEmbyServers()
    const payload = response?.data?.data ?? response?.data ?? []
    embyServers.value = Array.isArray(payload) ? payload : (payload.data || [])
  } catch {
    embyServers.value = []
  }
}

// 筛选变化：回到第一页；页码/每页变化：只重新加载。两者都写回地址栏。
let restoring = false
watch(filters, () => {
  if (restoring) return
  page.value = 1
  syncUrl()
  void loadTasks()
}, { deep: true })
watch([page, pageSize], () => {
  if (restoring) return
  syncUrl()
  void loadTasks()
})

const restoreFromQuery = (query) => {
  restoring = true
  filters.value = { ...filters.value, ...filtersFromQuery(query || {}) }
  keywordInput.value = filters.value.keyword
  page.value = Number(query?.page) > 0 ? Number(query.page) : 1
  pageSize.value = [20, 50, 100].includes(Number(query?.size)) ? Number(query.size) : 20
  // watch 回调在本轮 flush 中执行（被 restoring 跳过），flush 之后再恢复监听
  nextTick(() => { restoring = false })
}

watch(taskDetailVisible, (value) => {
  if (!value) {
    activeTaskId.value = ''
    taskDetailError.value = ''
    taskDetailData.value = null
  }
})

watch(() => route.query.task_id, async (taskId) => {
  if (taskId) {
    await handleTaskDetail(String(taskId))
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
})

onMounted(async () => {
  window.addEventListener('resize', onResize)
  void loadTaskTypes()
  void loadEmbyServers()
  restoreFromQuery(route.query)
  await loadTasks()
  if (route.query.task_id) await handleTaskDetail(String(route.query.task_id))
})
</script>
