<template>
  <section class="schedule-page">
    <n-space justify="space-between"
      ><div>
        <h2>定时任务管理</h2>
        <p>统一管理业务与系统维护任务；分享库增量与全量对账使用两个独立调度。</p>
      </div>
      <n-button type="primary" @click="edit()">新建任务</n-button></n-space
    >
    <n-space style="margin-bottom: 20px"
      ><n-input v-model:value="keyword" placeholder="任务名称" clearable @keyup.enter="search" /><n-select
        v-model:value="handler"
        :options="handlerOptions"
        placeholder="处理器"
        clearable
        style="width: 180px"
      /><n-select
        v-model:value="status"
        :options="statusOptions"
        placeholder="状态"
        clearable
        style="width: 130px"
      /><n-select
        v-model:value="lastRunStatus"
        :options="lastRunStatusOptions"
        placeholder="最近结果"
        clearable
        style="width: 150px"
        data-testid="cron-last-run-filter"
      /><n-button @click="search">查询</n-button><n-button @click="load">刷新</n-button></n-space
    >
    <n-alert v-if="error" type="error">{{ error }}</n-alert>
    <ResponsiveTable :columns="columns" :data="rows" :loading="loading" :scroll-x="1300" :row-key="(row) => row.id" />
    <n-pagination v-model:page="page" :page-size="20" :item-count="total" style="margin-top: 20px" />
    <n-modal
      v-model:show="showEdit"
      preset="card"
      :title="form.id ? '编辑任务' : '新建任务'"
      style="width: min(600px, 94vw)"
      :mask-closable="!saving"
      :closable="!saving"
    >
      <n-form label-placement="top"
        ><n-form-item label="任务名称"><n-input v-model:value="form.task_name" /></n-form-item>
        <n-form-item label="处理器"
          ><n-select
            v-model:value="form.handler"
            :options="handlerOptions"
            :disabled="form.builtin || (form.id && form.handler === 'cleanup_directories')"
            @update:value="resetParams"
        /></n-form-item>
        <n-form-item v-for="parameter in currentHandler?.parameters || []" :key="parameter.key" :label="parameter.label"
          ><n-checkbox v-if="parameter.type === 'boolean'" v-model:checked="form.params[parameter.key]">清空目标目录全部内容</n-checkbox><n-select
            v-else-if="paramOptions[parameter.key]"
            v-model:value="form.params[parameter.key]"
            :options="paramOptions[parameter.key]"
            filterable
            :placeholder="`选择${parameter.label.replace(/ID$/, '')}`"
            :data-testid="`cron-param-${parameter.key}`"
            @update:value="value => onParamSelected(parameter.key, value)"
          /><n-input-number v-else v-model:value="form.params[parameter.key]" :min="1" :precision="0"
        /></n-form-item>
        <CronCleanupTargets v-if="form.handler === 'cleanup_directories'" v-model="form.cleanup_targets" />
        <n-form-item label="Cron表达式（五段或六段）" :validation-status="cronPreviewState.ok ? undefined : 'error'" :feedback="cronPreviewState.ok ? undefined : cronPreviewState.error"
          ><div class="cron-expr-field"><n-select
            :value="cronPresetValue"
            :options="cronPresetOptions"
            placeholder="常用周期"
            class="cron-preset"
            data-testid="cron-preset"
            @update:value="value => (form.cron_expr = value)"
          /><n-input v-model:value="form.cron_expr" placeholder="0 0 3 * * *" data-testid="cron-expr"
        /></div></n-form-item>
        <div v-if="cronPreviewState.ok && cronPreviewState.runs.length" class="cron-next-runs" data-testid="cron-next-runs">
          <span>接下来运行（{{ cronPreviewState.zoneHint }}）：</span>
          <ol><li v-for="item in cronPreviewState.runs" :key="item">{{ item }}</li></ol>
        </div>
        <n-form-item label="时区"
          ><n-input v-model:value="form.timezone" placeholder="Local 或 Asia/Shanghai"
        /></n-form-item>
        <n-alert v-if="currentHandler?.default_cron && form.handler !== 'cleanup_directories'" type="info" style="margin-bottom: 16px">
          分享库增量建议每日每 6 小时运行，全量对账建议每周日 03:00 运行。两类任务互斥，冲突会跳过并记录占用任务。
          检查点不可信时增量会升级为全量对账；中断后等待下次调度续跑，不自动补跑。仅标记失效，不删除文件。
        </n-alert>
        <p>Local 使用服务所在时区。停用仅停止后续调度，当前执行可在任务中心取消。</p>
        <n-form-item label="状态"
          ><n-select v-model:value="form.status" :options="statusOptions"
        /></n-form-item> </n-form
      ><n-button type="primary" :loading="saving" @click="save">保存</n-button>
    </n-modal>
    <n-modal
      v-model:show="showRuns"
      preset="card"
      :title="'执行记录 · ' + (selected?.task_name || '')"
      style="width: min(1000px, 94vw)"
    >
      <n-space style="margin-bottom: 12px"
        ><n-button @click="loadRuns">刷新记录</n-button><span>运行任务的进度与取消请进入任务中心。</span></n-space
      >
      <n-alert v-if="runsError" type="error">{{ runsError }}</n-alert>
      <ResponsiveTable :columns="runColumns" :data="runs" :loading="runsLoading" :scroll-x="850" :row-key="(row) => row.task_id || row.id" />
      <n-pagination v-model:page="runPage" :page-size="20" :item-count="runTotal" style="margin-top: 16px" />
    </n-modal>
  </section>
</template>
<script setup>
import { notifyTaskSubmitted } from '../utils/ui/taskToast'
import { computed, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import CronCleanupTargets from '../components/CronCleanupTargets.vue'
import ResponsiveTable from '../components/common/ResponsiveTable.vue'
import { parseSchedulePrefill } from '../utils/strmOutputs'
import { CRON_PRESETS, cronPreview } from '../utils/cronPreview'
import { getCloud115List } from '../utils/api/cloud115'
import { getStrmOutputs } from '../utils/api/strm'
import {
  NAlert,
  NButton,
  NCheckbox,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NModal,
  NPagination,
  NSelect,
  NSpace,
  NTag,
  useDialog,
  useMessage
} from 'naive-ui'
import {
  getCronTasks,
  getCronHandlers,
  createCronTask,
  updateCronTask,
  deleteCronTask,
  runCronTask,
  getCronRuns
} from '../utils/api/cron'
const message = useMessage(),
  dialog = useDialog(),
  rows = ref([]),
  handlers = ref([]),
  page = ref(1),
  total = ref(0),
  loading = ref(false),
  error = ref(''),
  keyword = ref(''),
  handler = ref(null),
  status = ref(null)
const statusOptions = [
  { label: '启用', value: 'enabled' },
  { label: '停用', value: 'disabled' }
]
// 最近结果筛选：与 URL ?last_run_status= 同步（首页“失败的定时任务”跳转使用 failed,interrupted）
const route = useRoute(), router = useRouter()
if (typeof route?.query?.keyword === 'string') keyword.value = route.query.keyword
const lastRunStatusOptions = [
  { label: '失败或中断', value: 'failed,interrupted' },
  { label: '失败', value: 'failed' },
  { label: '已中断', value: 'interrupted' },
  { label: '成功', value: 'success' }
]
const initialLastRun = route?.query?.last_run_status
const lastRunStatus = ref(typeof initialLastRun === 'string' && initialLastRun ? initialLastRun : null)
const handlerOptions = computed(() => handlers.value.map((h) => ({ label: h.name, value: h.key })))
let revision = 0,
  runRevision = 0,
  disposed = false,
  query = { ...(lastRunStatus.value ? { last_run_status: lastRunStatus.value } : {}), ...(keyword.value ? { keyword: keyword.value } : {}) }
const errorText = (e) => e.response?.data?.error || e.response?.data?.message || e.message
const load = async () => {
  const v = ++revision
  loading.value = true
  error.value = ''
  try {
    const r = await getCronTasks({ ...query, page: page.value, page_size: 20 })
    if (disposed || v !== revision) return
    rows.value = r.data.data.data
    total.value = r.data.data.total
    if (page.value > Math.max(1, Math.ceil(total.value / 20))) page.value = 1
  } catch (e) {
    if (v === revision) error.value = errorText(e)
  } finally {
    if (v === revision) loading.value = false
  }
}
const search = () => {
  query = { keyword: keyword.value, handler: handler.value, status: status.value, last_run_status: lastRunStatus.value || undefined }
  if (route && router) {
    const urlQuery = { ...route.query }
    if (lastRunStatus.value) urlQuery.last_run_status = lastRunStatus.value
    else delete urlQuery.last_run_status
    router.replace({ path: route.path, query: urlQuery })
  }
  if (page.value !== 1) page.value = 1
  else load()
}
watch(page, load)
const showEdit = ref(false),
  saving = ref(false),
  form = ref({ params: {} })
const currentHandler = computed(() => handlers.value.find((h) => h.key === form.value.handler))
const resetParams = () => {
  form.value.cleanup_targets = []
  form.value.params = Object.fromEntries(
    (currentHandler.value?.parameters || []).map((p) => [p.key, p.type==='boolean' ? false : p.default || null])
  )
  if (currentHandler.value?.default_cron) {
    form.value.cron_expr = currentHandler.value.default_cron
    if (!form.value.task_name || handlers.value.some(handler => handler.name === form.value.task_name)) form.value.task_name = currentHandler.value.name
  }
}
// 参数下拉：115 账号与 STRM 输出按名称选择，不再手填 ID
const paramSources = ref({ cloud115_id: null, strm_config_id: null })
const loadParamSources = async () => {
  const [accounts, outputs] = await Promise.allSettled([getCloud115List(), getStrmOutputs()])
  const listOf = r => { const d = r?.data?.data; return Array.isArray(d) ? d : (d?.data || []) }
  paramSources.value = {
    cloud115_id: accounts.status === 'fulfilled' ? listOf(accounts.value).map(a => ({ label: `${a.name || '115 账号'}（ID ${a.id}）`, value: a.id })) : null,
    strm_config_id: outputs.status === 'fulfilled' ? listOf(outputs.value).map(o => ({ label: `#${o.id} ${o.local_path || o.net_disk_path || ''}`.trim(), value: o.id, cloud115_id: o.cloud115_id })) : null
  }
}
const paramOptions = computed(() => Object.fromEntries(Object.entries(paramSources.value).filter(([, list]) => Array.isArray(list) && list.length)))
const onParamSelected = (key, value) => {
  if (key !== 'strm_config_id') return
  const output = paramSources.value.strm_config_id?.find(item => item.value === value)
  const needsAccount = (currentHandler.value?.parameters || []).some(p => p.key === 'cloud115_id')
  if (output?.cloud115_id && needsAccount) form.value.params.cloud115_id = output.cloud115_id
}
const cronPresetOptions = CRON_PRESETS.map(preset => ({ label: `${preset.label}（${preset.value}）`, value: preset.value }))
const cronPresetValue = computed(() => CRON_PRESETS.find(preset => preset.value === String(form.value.cron_expr || '').trim())?.value || null)
const cronPreviewState = computed(() => (showEdit.value ? cronPreview(form.value.cron_expr, form.value.timezone, 3) : { ok: true, runs: [] }))
const edit = (row) => {
  loadParamSources()
  form.value = row
    ? JSON.parse(JSON.stringify(row))
    : {
        task_name: '',
        handler: handlers.value[0]?.key,
        params: {},
        cron_expr: '0 0 3 * * *',
        timezone: 'Local',
        status: 'enabled'
      }
  if (!row) resetParams()
  showEdit.value = true
}
const save = async () => {
  saving.value = true
  try {
    if (form.value.id) await updateCronTask(form.value.id, form.value)
    else await createCronTask(form.value)
    showEdit.value = false
    message.success('任务已保存，后续调度已更新')
    await load()
  } catch (e) {
    message.error(errorText(e))
  } finally {
    saving.value = false
  }
}
const busy = ref(new Set())
const action = async (row, fn) => {
  busy.value = new Set(busy.value).add(row.id)
  try {
    await fn()
    await load()
  } catch (e) {
    message.error(errorText(e))
  } finally {
    const n = new Set(busy.value)
    n.delete(row.id)
    busy.value = n
  }
}
const executeRun = (row) =>
  action(row, async () => {
    const r = await runCronTask(row.id)
    notifyTaskSubmitted('定时任务已触发', r.data.data.task_id)
  })
const run = row => {
  if (row.handler !== 'cleanup_directories') return executeRun(row)
  const targets = (row.cleanup_targets || []).filter(target => target.enabled)
  dialog.warning({
    title: '立即清空目录内容',
    content: `将清空 ${targets.length} 个目标：${targets.map(target => `账号 ${target.cloud115_id} · ${target.dir_path}`).join('；')}。保留目标目录，删除其全部内容。`,
    positiveText: '确认清空', negativeText: '取消', onPositiveClick: () => executeRun(row)
  })
}
const toggle = (row) =>
  action(row, () => updateCronTask(row.id, { status: row.status === 'enabled' ? 'disabled' : 'enabled' }))
const remove = (row) =>
  dialog.warning({
    title: '删除定时任务',
    content: '确定删除“' + row.task_name + '”？当前正在运行的任务不会因此停止。',
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: () => action(row, () => deleteCronTask(row.id))
  })
const time = (value) => (value ? new Date(value).toLocaleString() : '—')
const stateNames = {
  enabled: '启用',
  disabled: '停用',
  pending: '待执行',
  running: '运行中',
  success: '成功',
  failed: '失败',
  cancelled: '已取消',
  skipped: '已跳过',
  interrupted: '已中断'
}
const button = (text, fn, row, disabled = false) =>
  h(NButton, { size: 'small', disabled: disabled || busy.value.has(row.id), onClick: fn }, () => text)
const columns = [
  { title: '名称', key: 'task_name', width: 190 },
  {
    title: '处理器',
    key: 'handler',
    width: 170,
    render: (r) => handlers.value.find((h) => h.key === r.handler)?.name || r.handler
  },
  { title: '周期 / 时区', key: 'cron_expr', width: 200, render: (r) => (r.manual_only ? '—' : `${r.cron_expr} / ${r.timezone}`) },
  {
    title: '状态',
    key: 'status',
    width: 80,
    // 仅手动任务不进调度器：显示“仅手动”，不显示启用/停用与下次执行
    render: (r) => (r.manual_only
      ? h(NTag, { type: 'info' }, () => '仅手动')
      : h(NTag, { type: r.status === 'enabled' ? 'success' : 'default' }, () => stateNames[r.status]))
  },
  { title: '最近结果', key: 'last_run_status', width: 110, render: (r) => stateNames[r.last_run_status] || '未执行' },
  { title: '下次执行', key: 'next_run_time', width: 185, render: (r) => (r.manual_only ? '—' : time(r.next_run_time)) },
  {
    title: '操作',
    key: 'actions',
    width: 380,
    render: (r) =>
      h(NSpace, {}, () => [
        button('编辑', () => edit(r), r),
        ...(r.manual_only ? [] : [button(r.status === 'enabled' ? '停用' : '启用', () => toggle(r), r)]),
        button('立即执行', () => run(r), r),
        button('记录', () => openRuns(r), r),
        button('删除', () => remove(r), r, r.builtin)
      ])
  }
]
const showRuns = ref(false),
  selected = ref(null),
  runs = ref([]),
  runPage = ref(1),
  runTotal = ref(0),
  runsLoading = ref(false),
  runsError = ref('')
const loadRuns = async () => {
  if (!showRuns.value || !selected.value) return
  const v = ++runRevision
  runsLoading.value = true
  runsError.value = ''
  try {
    const r = await getCronRuns(selected.value.id, { page: runPage.value, page_size: 20 })
    if (disposed || v !== runRevision) return
    runs.value = r.data.data.data
    runTotal.value = r.data.data.total
  } catch (e) {
    if (v === runRevision) runsError.value = errorText(e)
  } finally {
    if (v === runRevision) runsLoading.value = false
  }
}
const openRuns = (row) => {
  selected.value = row
  runs.value = []
  runTotal.value = 0
  showRuns.value = true
  if (runPage.value !== 1) runPage.value = 1
  else loadRuns()
}
watch(runPage, loadRuns)
watch(showRuns, (v) => {
  if (!v) runRevision++
})
const runColumns = [
  { title: '执行ID', key: 'task_id', width: 260 },
  { title: '触发', key: 'trigger_type', width: 80, render: (r) => (r.trigger_type === 'scheduled' ? '定时' : '手动') },
  { title: '开始时间', key: 'started_at', width: 175, render: (r) => time(r.started_at) },
  { title: '结束时间', key: 'ended_at', width: 175, render: (r) => time(r.ended_at) },
  { title: '状态', key: 'status', width: 85, render: (r) => stateNames[r.status] || r.status },
  { title: '结果', key: 'message', width: 250 }
]
// STRM 输出抽屉跳转：?keyword= 预填搜索；?create=full_generate&strm_config_id=&cloud115_id= 打开预填好的新建表单。
const applyRoutePrefill = () => {
  const prefill = parseSchedulePrefill(route?.query)
  if (!prefill || !handlers.value.some((item) => item.key === prefill.handler)) return
  edit()
  form.value.handler = prefill.handler
  resetParams()
  form.value.task_name = prefill.task_name
  form.value.params = { ...form.value.params, ...prefill.params }
  if (router && route) {
    const query = { ...route.query }
    delete query.create
    delete query.strm_config_id
    delete query.cloud115_id
    router.replace({ path: route.path, query })
  }
}
onMounted(async () => {
  load()
  try {
    const r = await getCronHandlers()
    if (!disposed) {
      handlers.value = r.data.data
      applyRoutePrefill()
    }
  } catch (e) {
    message.error(errorText(e))
  }
})
onBeforeUnmount(() => {
  disposed = true
  revision++
  runRevision++
})
</script>
<style scoped>
.schedule-page {
  padding: 24px;
}
.cron-expr-field {
  display: flex;
  gap: 8px;
  width: 100%;
  flex-wrap: wrap;
}
.cron-preset {
  flex: 0 0 220px;
  max-width: 100%;
}
.cron-expr-field :deep(.n-input) {
  flex: 1 1 180px;
}
.cron-next-runs {
  margin: -8px 0 16px;
  font-size: 12px;
  color: var(--text-muted);
}
.cron-next-runs ol {
  margin: 4px 0 0;
  padding-left: 18px;
  font-variant-numeric: tabular-nums;
}
.schedule-page p {
  color: var(--text-color-3);
}
@media (max-width: 600px) {
  .schedule-page {
    padding: 12px;
  }
}
</style>
