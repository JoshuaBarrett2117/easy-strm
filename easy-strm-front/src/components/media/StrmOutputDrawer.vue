<!--
  STRM 输出（第 5 阶段）：媒体源 = 来源，下挂“整理目标”和“STRM 输出”。
  mediaSourceId 有值时只显示该媒体源的输出；为 null 时按媒体源分组显示全部，含“未关联媒体源”。
  定时只在「定时任务管理」中配置，这里展示关联任务并提供启停、立即执行与跳转。
-->
<template>
  <n-drawer :show="show" :width="drawerWidth" placement="right" @update:show="value => !value && emit('close')">
    <n-drawer-content :title="title" closable :native-scrollbar="false">
      <div class="space-y-4" data-testid="strm-output-drawer">
        <div v-if="source" class="rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs text-slate-600 dark:border-white/10 dark:bg-white/[0.03] dark:text-slate-300">
          <div class="grid gap-1 sm:grid-cols-2">
            <div><span class="text-slate-400">来源目录：</span><span class="font-mono">{{ source.path || '/' }}</span></div>
            <div><span class="text-slate-400">整理目标：</span><span class="font-mono">{{ source.organize_target_path || '未配置' }}</span></div>
          </div>
        </div>
        <n-alert v-if="source && !isStrmCapableSource(source)" type="info" :show-icon="false">
          本地媒体源没有 STRM 输出；STRM 只能从 115 云盘媒体源生成。
        </n-alert>

        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="text-xs text-slate-500 dark:text-slate-400">定时生成在「定时任务管理」中配置，每个输出可关联全量生成或目录树增量同步任务。</p>
          <n-button v-if="!source || isStrmCapableSource(source)" type="primary" size="small" data-testid="strm-output-add" @click="openCreate">新增 STRM 输出</n-button>
        </div>

        <n-spin :show="loading">
          <n-alert v-if="loadError" type="error" class="mb-3">{{ loadError }}</n-alert>
          <n-empty v-if="!loading && !groups.length" :description="source ? '该媒体源还没有 STRM 输出' : '还没有 STRM 输出'" class="py-8" />
          <section v-for="group in groups" :key="group.source ? group.source.id : 'unattached'" class="mb-5">
            <h4 v-if="!source" class="mb-2 flex items-center gap-2 text-sm font-bold text-slate-700 dark:text-slate-200">
              <span>{{ group.source ? group.source.name : '未关联媒体源' }}</span>
              <n-tag v-if="!group.source" size="small" type="warning" round>{{ group.outputs.length }}</n-tag>
            </h4>
            <p v-if="!group.source && !source" class="mb-2 text-xs text-amber-600 dark:text-amber-400">
              迁移时未能按网盘目录匹配到媒体源的输出，照常生成；可在下拉中关联到同账号的 115 媒体源。
            </p>
            <div class="space-y-3">
              <article
                v-for="output in group.outputs"
                :key="output.id"
                class="rounded-xl border border-slate-200 p-3 dark:border-white/10"
                :data-testid="`strm-output-${output.id}`"
              >
                <div class="flex flex-wrap items-start justify-between gap-2">
                  <div class="min-w-0 space-y-1 text-xs">
                    <div class="font-bold text-slate-800 dark:text-white">#{{ output.id }} · {{ accountName(output.cloud115_id) }}</div>
                    <div class="break-all"><span class="text-slate-400">网盘目录：</span><span class="font-mono">{{ output.net_disk_path }}</span></div>
                    <div class="break-all"><span class="text-slate-400">本地输出：</span><span class="font-mono">{{ output.local_path }}</span></div>
                    <div class="text-slate-400">已登记 {{ output.file_count || 0 }} 个文件 · 115 事件增量 {{ output.behavior_sync_enabled ? `开（${output.behavior_sync_interval}s）` : '关' }} · 同步字幕 {{ output.subtitle_sync_enabled === false ? '关' : '开' }}</div>
                  </div>
                  <div class="flex flex-wrap gap-1">
                    <n-button size="tiny" @click="openEdit(output)">编辑</n-button>
                    <n-button size="tiny" type="warning" @click="confirmGenerate(output)">全量生成</n-button>
                    <n-button size="tiny" type="error" quaternary @click="confirmDelete(output)">删除</n-button>
                  </div>
                </div>
                <div class="mt-2 flex flex-wrap items-center gap-2">
                  <template v-if="output.schedules?.length">
                    <span v-for="schedule in output.schedules" :key="schedule.id" class="inline-flex items-center gap-1">
                      <n-tag size="small" :type="schedule.status === 'enabled' ? 'success' : 'default'">{{ scheduleSummary(schedule) }}</n-tag>
                      <n-button text size="tiny" type="primary" :disabled="busy.has(schedule.id)" @click="toggleSchedule(schedule)">{{ schedule.status === 'enabled' ? '停用' : '启用' }}</n-button>
                      <n-button text size="tiny" type="primary" :disabled="busy.has(schedule.id)" @click="runSchedule(schedule)">立即执行</n-button>
                      <n-button text size="tiny" @click="goSchedule(output, schedule)">定时任务 →</n-button>
                    </span>
                  </template>
                  <template v-else>
                    <span class="text-xs text-slate-400">未配置定时</span>
                    <n-button text size="tiny" type="primary" @click="goSchedule(output)">去定时任务中添加 →</n-button>
                  </template>
                  <!-- 宽度放在外层：Naive UI 的 .n-select { width: 100% } 会覆盖直接写在组件上的 w-48 -->
                  <div v-if="!source" class="ml-auto w-full sm:w-48" data-testid="strm-output-attach">
                    <n-select
                      size="tiny"
                      :value="output.media_source_id ?? null"
                      :options="attachOptions(output)"
                      placeholder="关联媒体源"
                      @update:value="value => attach(output, value)"
                    />
                  </div>
                </div>
              </article>
            </div>
          </section>
        </n-spin>
      </div>
    </n-drawer-content>
  </n-drawer>

  <n-modal v-model:show="formVisible" preset="card" :title="form.id ? `编辑 STRM 输出 #${form.id}` : '新增 STRM 输出'" class="w-[92vw] max-w-2xl" :mask-closable="!saving">
    <n-form label-placement="left" label-width="110">
      <n-form-item label="所属媒体源">
        <n-select v-model:value="form.media_source_id" :options="sourceOptions" clearable placeholder="不关联（独立 STRM 输出）" @update:value="onSourceChange" />
      </n-form-item>
      <n-form-item label="115 账号">
        <n-select v-model:value="form.cloud115_id" :options="accountOptions" :disabled="!!selectedFormSource" placeholder="请选择 115 账号" @update:value="form.net_disk_path = ''" />
      </n-form-item>
      <n-form-item label="网盘目录">
        <TargetFolderPicker
          :key="`${form.cloud115_id}-${form.id}-${form.media_source_id}`"
          :cloud-115-id="Number(form.cloud115_id) || 0"
          :default-path="form.net_disk_path"
          placeholder="请选择网盘目录（默认整理目标目录）"
          @update:path="form.net_disk_path = $event"
        />
      </n-form-item>
      <n-form-item label="本地输出目录">
        <n-input v-model:value="form.local_path" placeholder="例如 /media/strm/电影" />
      </n-form-item>
      <n-form-item label="视频后缀">
        <n-input v-model:value="form.extension" placeholder=".mp4,.mkv,.avi" />
      </n-form-item>
      <n-form-item label="115 事件增量">
        <div class="flex w-full items-center gap-3">
          <n-switch v-model:value="form.behavior_sync_enabled" />
          <n-input-number v-model:value="form.behavior_sync_interval" :min="1" :disabled="!form.behavior_sync_enabled" class="w-40" />
          <span class="text-xs text-slate-400">秒</span>
        </div>
      </n-form-item>
      <n-form-item label="同步字幕">
        <div class="flex w-full items-center gap-3">
          <n-switch v-model:value="form.subtitle_sync_enabled" data-testid="strm-output-subtitle-sync" />
          <span class="text-xs text-slate-400">新生成 STRM 时，把网盘同目录的字幕（srt/ass/ssa/vtt/sub/idx/sup）下载到 STRM 旁；只处理新文件</span>
        </div>
      </n-form-item>
      <n-alert type="info" :show-icon="false">定时生成不在这里设置：保存后可在「定时任务管理」为该输出添加全量生成或增量同步任务。</n-alert>
      <n-alert v-if="formError" type="error" class="mt-3">{{ formError }}</n-alert>
    </n-form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button :disabled="saving" @click="formVisible = false">取消</n-button>
        <n-button type="primary" :loading="saving" data-testid="strm-output-save" @click="save">保存</n-button>
      </div>
    </template>
  </n-modal>
</template>

<script setup>
import { computed, h, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NCheckbox, NDrawer, NDrawerContent, NEmpty, NForm, NFormItem, NInput, NInputNumber, NModal, NSelect, NSpin, NSwitch, NTag, useDialog, useMessage } from 'naive-ui'
import TargetFolderPicker from '../resource/TargetFolderPicker.vue'
import { getMediaSources } from '../../utils/api/media'
import { getCloud115List } from '../../utils/api/cloud115'
import { runCronTask, updateCronTask } from '../../utils/api/cron'
import { createStrmOutput, deleteStrmOutput, generateFullStrmOutput, getStrmOutputs, setStrmOutputMediaSource, updateStrmOutput } from '../../utils/api/strm'
import { notifyTaskSubmitted } from '../../utils/ui/taskToast'
import {
  buildOutputPayload, defaultOutputForm, formFromOutput, groupOutputsBySource, isStrmCapableSource,
  scheduleLink, scheduleSummary, validateOutputForm
} from '../../utils/strmOutputs'

const props = defineProps({
  show: { type: Boolean, default: false },
  mediaSourceId: { type: Number, default: null }
})
const emit = defineEmits(['close', 'changed'])

const message = useMessage()
const dialog = useDialog()
const router = useRouter()

const outputs = ref([])
const sources = ref([])
const accounts = ref([])
const loading = ref(false)
const loadError = ref('')
const busy = ref(new Set())
const formVisible = ref(false)
const saving = ref(false)
const formError = ref('')
const form = ref(defaultOutputForm())

const drawerWidth = computed(() => (typeof window !== 'undefined' && window.innerWidth < 768 ? '100%' : 720))
const source = computed(() => (props.mediaSourceId ? sources.value.find(item => item.id === props.mediaSourceId) || null : null))
const title = computed(() => (props.mediaSourceId ? `STRM 输出 · ${source.value?.name || `媒体源 #${props.mediaSourceId}`}` : 'STRM 输出 · 全部媒体源'))
const groups = computed(() => {
  if (props.mediaSourceId) return outputs.value.length ? [{ source: source.value, outputs: outputs.value }] : []
  return groupOutputsBySource(outputs.value, sources.value)
})
const capableSources = computed(() => sources.value.filter(isStrmCapableSource))
const sourceOptions = computed(() => capableSources.value.map(item => ({ label: `${item.name}（${accountName(item.cloud115_id)}）`, value: item.id })))
const accountOptions = computed(() => accounts.value.map(item => ({ label: item.name, value: item.id })))
const selectedFormSource = computed(() => capableSources.value.find(item => item.id === form.value.media_source_id) || null)

const accountName = id => accounts.value.find(item => item.id === id)?.name || (id ? `账号 #${id}` : '未选择账号')
const attachOptions = output => [
  { label: '不关联', value: null },
  ...capableSources.value.filter(item => item.cloud115_id === output.cloud115_id).map(item => ({ label: item.name, value: item.id }))
]
const errorText = error => error?.response?.data?.error || error?.message || '请求失败'
const list = response => {
  const data = response?.data?.data
  return Array.isArray(data) ? data : (data?.data || [])
}

const load = async () => {
  loading.value = true
  loadError.value = ''
  try {
    const [outputResponse, sourceResponse, accountResponse] = await Promise.all([
      getStrmOutputs(props.mediaSourceId ? { media_source_id: props.mediaSourceId } : {}),
      getMediaSources(),
      getCloud115List()
    ])
    outputs.value = list(outputResponse)
    sources.value = list(sourceResponse)
    accounts.value = list(accountResponse)
  } catch (error) {
    loadError.value = `读取 STRM 输出失败：${errorText(error)}`
  } finally {
    loading.value = false
  }
}

const changed = async () => {
  await load()
  emit('changed')
  if (typeof window !== 'undefined') window.dispatchEvent(new Event('strm-outputs-changed'))
}

watch(() => [props.show, props.mediaSourceId], ([visible]) => { if (visible) void load() }, { immediate: true })

const openCreate = () => {
  form.value = defaultOutputForm(source.value)
  formError.value = ''
  formVisible.value = true
}
const openEdit = output => {
  form.value = formFromOutput(output)
  formError.value = ''
  formVisible.value = true
}
const onSourceChange = id => {
  const next = capableSources.value.find(item => item.id === id)
  if (!next) return
  form.value.cloud115_id = next.cloud115_id
  if (!form.value.id || !form.value.net_disk_path) form.value.net_disk_path = next.organize_target_path || next.path || ''
}

const save = async () => {
  formError.value = validateOutputForm(form.value, selectedFormSource.value)
  if (formError.value) return
  saving.value = true
  try {
    const payload = buildOutputPayload(form.value)
    if (form.value.id) await updateStrmOutput(form.value.id, payload)
    else await createStrmOutput(payload)
    message.success(form.value.id ? 'STRM 输出已更新' : 'STRM 输出已创建')
    formVisible.value = false
    await changed()
  } catch (error) {
    formError.value = errorText(error)
  } finally {
    saving.value = false
  }
}

const attach = async (output, mediaSourceId) => {
  try {
    await setStrmOutputMediaSource(output.id, mediaSourceId)
    message.success(mediaSourceId ? '已关联到媒体源' : '已解除关联')
    await changed()
  } catch (error) {
    message.error(errorText(error))
  }
}

const confirmGenerate = output => {
  const clear = ref(false)
  dialog.warning({
    title: '全量生成 STRM',
    content: () => h('div', { class: 'space-y-2' }, [
      h('p', {}, `输出 #${output.id}：${output.local_path}`),
      h(NCheckbox, { checked: clear.value, 'onUpdate:checked': value => { clear.value = value } }, () => '生成前清空目标目录'),
      h('p', { class: 'text-xs text-slate-500' }, clear.value ? '将删除目录内全部内容，包括分享 STRM、字幕、图片和其他配置文件。' : '保留现有文件；其他来源占用的路径将报告冲突。')
    ]),
    positiveText: '生成',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        const response = await generateFullStrmOutput(output.id, clear.value)
        notifyTaskSubmitted('全量生成任务已提交', response?.data?.task_id)
      } catch (error) {
        message.error(`全量生成失败：${errorText(error)}`)
      }
    }
  })
}

const confirmDelete = output => {
  dialog.warning({
    title: '删除 STRM 输出',
    content: `删除输出 #${output.id}（${output.local_path}）及其定时任务和文件记录？已生成的 STRM 文件保留在磁盘上。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await deleteStrmOutput(output.id)
        message.success('STRM 输出已删除')
        await changed()
      } catch (error) {
        message.error(errorText(error))
      }
    }
  })
}

const withBusy = async (id, fn) => {
  busy.value = new Set(busy.value).add(id)
  try {
    await fn()
  } catch (error) {
    message.error(errorText(error))
  } finally {
    const next = new Set(busy.value)
    next.delete(id)
    busy.value = next
  }
}
const toggleSchedule = schedule => withBusy(schedule.id, async () => {
  await updateCronTask(schedule.id, { status: schedule.status === 'enabled' ? 'disabled' : 'enabled' })
  message.success(schedule.status === 'enabled' ? '定时任务已停用' : '定时任务已启用')
  await load()
})
const runSchedule = schedule => withBusy(schedule.id, async () => {
  const response = await runCronTask(schedule.id)
  notifyTaskSubmitted('定时任务已触发', response?.data?.data?.task_id)
  await load()
})
const goSchedule = (output, schedule = null) => {
  emit('close')
  router.push(scheduleLink(output, schedule))
}

defineExpose({ load })
</script>
