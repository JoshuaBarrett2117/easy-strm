<template>
  <div class="space-y-4">
    <section class="overflow-hidden rounded-2xl border border-indigo-100 bg-gradient-to-r from-indigo-50 via-white to-cyan-50 p-4 dark:border-indigo-500/15 dark:from-indigo-500/10 dark:via-white/[0.025] dark:to-cyan-500/10">
      <div class="flex flex-col justify-between gap-3 sm:flex-row sm:items-center">
        <div>
          <div class="flex items-center gap-2">
            <n-icon size="22" color="var(--brand)" :component="SwapHorizontalOutline" />
            <h2 class="text-base font-extrabold text-slate-800 dark:text-white">双栏文件管理器</h2>
          </div>
          <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">左右两栏可独立选择本地媒体源或任意 115 账号。复制或剪切后，在另一栏进入目标目录并粘贴；目录位于某个媒体源下时，勾选后可直接识别或整理。</p>
        </div>
        <div v-if="clipboard" class="flex items-center gap-2 rounded-xl border border-indigo-200/70 bg-white/80 px-3 py-2 text-xs dark:border-indigo-400/20 dark:bg-black/15">
          <n-tag :type="clipboard.operation === 'move' ? 'warning' : 'info'" size="small">{{ clipboard.operation === 'move' ? '剪切' : '复制' }}</n-tag>
          <span class="font-semibold text-slate-600 dark:text-slate-300">{{ clipboard.items.length }} 项来自 {{ clipboard.source.name }}</span>
          <n-button text type="error" size="tiny" @click="clipboard = null">清空</n-button>
        </div>
      </div>
    </section>

    <n-alert v-if="loadingLocations" type="info" :show-icon="false">正在加载本地媒体源与115账号…</n-alert>
    <n-alert v-else-if="!locations.length" type="warning">暂无可用位置，请先添加本地媒体源或115账号。</n-alert>

    <div v-else class="flex flex-col gap-4 xl:flex-row">
      <FileManagerPane ref="leftPane" title="左侧位置" :locations="locations" :preferred-index="0" :clipboard-count="clipboard?.items?.length || 0" :pasting="transferPending" @copy="setClipboard('copy', $event)" @cut="setClipboard('move', $event)" @paste="pasteTo($event)" @delete="deleteEntries($event, 'left')" :media-sources="mediaSources" @identify="identifyEntries($event, 'left')" @organize="organizeEntries($event, 'left')" />
      <FileManagerPane ref="rightPane" title="右侧位置" :locations="locations" :preferred-index="1" :clipboard-count="clipboard?.items?.length || 0" :pasting="transferPending" @copy="setClipboard('copy', $event)" @cut="setClipboard('move', $event)" @paste="pasteTo($event)" @delete="deleteEntries($event, 'right')" :media-sources="mediaSources" @identify="identifyEntries($event, 'right')" @organize="organizeEntries($event, 'right')" />
    </div>

    <!-- 识别 / 整理：当前栏目录位于某个媒体源下时按该媒体源执行（规则见 utils/dualPaneMedia.js） -->
    <OrganizeFlow
      ref="organizeFlowRef"
      :current-source="organizeContext?.source || null"
      :current-path="organizeContext?.sourcePath || '/'"
      :current-display-path="organizeContext?.displayPath || '/'"
      @organized="refreshPane(organizePane)"
    />
  </div>
</template>

<script setup>
import { visibleDelay } from '../../composables/usePolling'
import { notifyTaskSubmitted } from '../../utils/ui/taskToast'
import { nextTick, onMounted, ref } from 'vue'
import { NAlert, NButton, NIcon, NTag } from 'naive-ui'
import { SwapHorizontalOutline } from '@vicons/ionicons5'
import FileManagerPane from '../../components/file-manager/FileManagerPane.vue'
import OrganizeFlow from '../../components/media/OrganizeFlow.vue'
import { batchIdentifyDirectoryFiles, batchIdentifyFiles, getMediaSources } from '../../utils/api/media'
import { createFileManagerTransfer, deleteFileManagerEntries, getFileManagerLocations } from '../../utils/api/fileManager'
import { getTaskDetail } from '../../utils/api/task'
import { message } from '../../utils/ui/feedback'
import { showConfirmDialog } from '../../utils/ui/messageBox'

const locations = ref([])
const loadingLocations = ref(false)
const clipboard = ref(null)
const transferPending = ref(false)
const leftPane = ref(null)
const rightPane = ref(null)
const mediaSources = ref([])
const organizeFlowRef = ref(null)
const organizeContext = ref(null)
const organizePane = ref('left')

// 媒体源只用于判断“识别 / 整理”是否可用；读取失败时两栏照常复制移动，识别 / 整理显示不可用。
const loadMediaSources = async () => {
  try {
    const response = await getMediaSources()
    const apiData = response.data?.data
    mediaSources.value = Array.isArray(apiData) ? apiData : (apiData?.data || [])
  } catch {
    mediaSources.value = []
  }
}

const loadLocations = async () => {
  loadingLocations.value = true
  try {
    const response = await getFileManagerLocations()
    locations.value = response.data?.data?.data || []
  } catch (error) {
    message.error(error?.response?.data?.error || '加载文件位置失败')
  } finally { loadingLocations.value = false }
}

const setClipboard = (operation, payload) => {
  clipboard.value = { operation, source: payload.location, items: payload.items }
  message.success(`已${operation === 'move' ? '剪切' : '复制'} ${payload.items.length} 项，请选择目标目录后粘贴`)
}

const waitForTransferTask = async taskId => {
  for (let attempt = 0; attempt < 300; attempt += 1) {
    const response = await getTaskDetail(taskId)
    const task = response.data?.data || {}
    if (task.status === 'completed') return task
    if (task.status === 'failed') throw new Error(task.error_message || '文件传输任务执行失败')
    if (task.status === 'cancelled') throw new Error('文件传输任务已取消')
    await visibleDelay(1000)
  }
  throw new Error('文件传输任务等待超时，请前往任务中心查看')
}

const refreshBothPanes = () => {
  leftPane.value?.refresh?.()
  rightPane.value?.refresh?.()
}

const pasteTo = async target => {
  if (!clipboard.value || transferPending.value) return
  transferPending.value = true
  try {
    const response = await createFileManagerTransfer({
      operation: clipboard.value.operation,
      source: { type: clipboard.value.source.type, id: clipboard.value.source.id },
      target: { type: target.location.type, id: target.location.id },
      target_path: target.path,
      items: clipboard.value.items.map(item => ({ id: item.id, name: item.name, path: item.path, is_directory: item.is_directory, pick_code: item.pick_code || '', sha1: item.sha1 || '', size: item.size || 0 }))
    })
    const task = response.data?.data || {}
    if (!task.task_id) throw new Error('文件传输任务未返回任务ID')
    notifyTaskSubmitted('文件传输任务已创建，完成后自动刷新', task.task_id, { type: 'info' })
    await waitForTransferTask(task.task_id)
    if (clipboard.value.operation === 'move') clipboard.value = null
    refreshBothPanes()
    message.success('文件传输完成')
  } catch (error) {
    message.error(error?.response?.data?.error || error?.message || '文件传输任务失败')
  } finally {
    transferPending.value = false
  }
}

const deleteEntries = async (payload, pane) => {
  try {
    await showConfirmDialog(`确定永久删除选中的 ${payload.items.length} 项吗？目录会连同其内容一起删除。`, '删除文件', { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' })
    await deleteFileManagerEntries({
      location: { type: payload.location.type, id: payload.location.id },
      items: payload.items.map(item => ({ id: item.id, name: item.name, path: item.path, is_directory: item.is_directory, pick_code: item.pick_code || '' }))
    })
    message.success(`已删除 ${payload.items.length} 项`)
    refreshPane(pane)
  } catch (error) {
    if (error === 'cancel' || error === 'close') return
    message.error(error?.response?.data?.error || '删除失败')
  }
}

const refreshPane = pane => (pane === 'left' ? leftPane.value : rightPane.value)?.refresh?.()

const identifyEntries = async (payload, pane) => {
  const { context, items, fileIds } = payload
  const dirs = items.filter(item => item.is_directory)
  if (dirs.length && dirs.length !== items.length) {
    message.warning('请只勾选文件，或只勾选目录（目录会递归识别）')
    return
  }
  const label = dirs.length ? '整目录识别' : '识别'
  try {
    await showConfirmDialog(
      `按媒体源「${context.source.name}」${dirs.length ? `递归识别选中的 ${dirs.length} 个目录` : `识别选中的 ${fileIds.length} 个文件`}？`,
      `${label}确认`,
      { confirmButtonText: '确定', cancelButtonText: '取消', type: 'info' }
    )
  } catch {
    return
  }
  try {
    const response = dirs.length
      ? await batchIdentifyDirectoryFiles({ source_id: context.source.id, source_path: context.sourcePath, file_ids: fileIds })
      : await batchIdentifyFiles({ source_id: context.source.id, file_ids: fileIds })
    const data = response.data?.data || {}
    const results = Array.isArray(data) ? data : (data.data || [])
    const success = typeof data.success === 'number' ? data.success : results.filter(r => r.success).length
    const failed = typeof data.failed === 'number' ? data.failed : results.filter(r => !r.success).length
    const text = `${label}完成：成功 ${success} 项，失败 ${failed} 项`
    if (failed > 0 && success === 0) message.error(text)
    else if (failed > 0) message.warning(text)
    else message.success(text)
    refreshPane(pane)
  } catch (error) {
    message.error(error?.response?.data?.error || error?.message || `${label}失败`)
  }
}

const organizeEntries = async (payload, pane) => {
  organizeContext.value = payload.context
  organizePane.value = pane
  await nextTick()
  organizeFlowRef.value?.open(payload.fileIds)
}

onMounted(() => {
  loadLocations()
  loadMediaSources()
})
</script>
