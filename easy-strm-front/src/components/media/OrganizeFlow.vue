<!--
  OrganizeFlow - 整理流程：整理预览/执行对话框 + 预览行手动识别修正（含数据源搜索）+ 同步执行结果与失败重试。
  单栏文件浏览与双栏文件管理器共用；父组件调用 open(fileIds)，整理完成后发出 organized 以刷新文件列表。
-->
<template>
  <OrganizeDialog
    ref="organizeDialogRef"
    v-model:visible="organizeDialogVisible"
    :current-source="currentSource"
    :current-path="currentPath || '/'"
    :is-cloud115="isCloud115"
    :current-display-path="currentDisplayPath || '/'"
    @execute-success="handleOrganizeSuccess"
    @preview-identify="handlePreviewIdentify"
  />

  <ManualIdentifyDialog
    v-model:visible="identifyDialogVisible"
    v-model:form="identifyForm"
    @apply="handleApplyOverride"
    @clear="handleClearOverride"
    @search-tmdb="handleSearchTmdb"
  />

  <TmdbIdentifyDialog
    ref="tmdbDialogRef"
    v-model:visible="tmdbDialogVisible"
    select-mode="organize"
    :current-file="tmdbCurrentFile"
    :metadata-source="currentSource?.metadata_source || 'auto'"
    @select="handleTmdbSelect"
  />

  <OrganizeResultDialog
    v-model:visible="resultDialogVisible"
    :summary="executeSummary"
    :result-list="resultList"
    :current-source="currentSource"
    :executing="false"
    @retry-failed="handleRetryFailedItems"
  />
</template>

<script setup>
import { computed, ref } from 'vue'
import OrganizeDialog from './OrganizeDialog.vue'
import ManualIdentifyDialog from './ManualIdentifyDialog.vue'
import TmdbIdentifyDialog from './TmdbIdentifyDialog.vue'
import OrganizeResultDialog from './OrganizeResultDialog.vue'

const props = defineProps({
  currentSource: { type: Object, default: null },
  /** 整理的源目录：本地为相对媒体源根的路径，115 为媒体源路径或目录 CID */
  currentPath: { type: String, default: '/' },
  /** 115 当前目录的文本路径（用于展示） */
  currentDisplayPath: { type: String, default: '/' }
})
const emit = defineEmits(['organized'])

const isCloud115 = computed(() => props.currentSource?.source_type === 'cloud115')

const organizeDialogRef = ref(null)
const tmdbDialogRef = ref(null)
const organizeDialogVisible = ref(false)
const identifyDialogVisible = ref(false)
const tmdbDialogVisible = ref(false)
const resultDialogVisible = ref(false)
const tmdbCurrentFile = ref(null)
const resultList = ref([])
const executeSummary = ref(null)

const emptyIdentifyForm = () => ({
  file_id: '',
  cloud_id: '',
  file_name: '',
  media_type: 'movie',
  tmdb_id: 0,
  title: '',
  original_title: '',
  year: 0,
  season: 0,
  episode: 0,
  metadata_source: '',
  metadata_id: '',
  metadata_provider: '',
  override_key: ''
})
const identifyForm = ref(emptyIdentifyForm())

const open = (fileIds) => organizeDialogRef.value?.open(fileIds, props.currentSource)
/** 识别结果在别处变更后（如单栏行内识别），若整理对话框开着则重新预览。 */
const refreshPreviewIfOpen = () => {
  if (organizeDialogVisible.value) organizeDialogRef.value?.handlePreview()
}
defineExpose({ open, refreshPreviewIfOpen })

const handleOrganizeSuccess = ({ async: asyncTask, summary, resultList: list }) => {
  // 异步整理只提交任务，结果统一在任务中心追踪，避免打开空的同步结果弹窗。
  if (!asyncTask) {
    resultList.value = list
    executeSummary.value = summary
    resultDialogVisible.value = true
  }
  emit('organized')
}

const handlePreviewIdentify = (row) => {
  const key = organizeDialogRef.value?.getOverrideKey(row) || ''
  const existing = key ? organizeDialogRef.value?.manualOverrides[key] : null
  identifyForm.value = {
    file_id: row.file_id || row.id || '',
    cloud_id: row.cloud_id || '',
    file_name: row.file_name || row.name || '',
    media_type: existing?.media_type || row.media_type || 'movie',
    tmdb_id: existing?.tmdb_id || row.tmdb_id || 0,
    title: existing?.title || row.title || '',
    original_title: existing?.original_title || row.original_title || '',
    year: existing?.year || row.year || 0,
    season: existing?.season || row.season || 0,
    episode: existing?.episode || row.episode || 0,
    metadata_source: existing?.metadata_source || row.metadata_source || '',
    metadata_id: existing?.metadata_id || row.metadata_id || '',
    metadata_provider: existing?.metadata_provider || row.metadata_provider || '',
    override_key: key
  }
  identifyDialogVisible.value = true
}

const handleApplyOverride = async (form) => {
  await organizeDialogRef.value?.applyManualOverride(form)
  identifyDialogVisible.value = false
}

const handleClearOverride = async (key) => {
  await organizeDialogRef.value?.clearManualOverride(key)
  identifyDialogVisible.value = false
}

const handleSearchTmdb = (form) => {
  tmdbCurrentFile.value = { file_id: form.file_id, cloud_id: form.cloud_id, file_name: form.file_name }
  tmdbDialogVisible.value = true
  const keyword = form.title || form.file_name.replace(/\.[^/.]+$/, '')
  tmdbDialogRef.value?.setKeyword(keyword, form.media_type || 'movie')
}

const handleTmdbSelect = ({ item, searchType, metadataSource }) => {
  identifyForm.value = {
    ...identifyForm.value,
    source_candidate_selected: true,
    media_type: searchType,
    tmdb_id: item.tmdb_id || item.id || 0,
    title: item.title || item.name || '',
    original_title: item.original_title || '',
    year: item.year || 0,
    metadata_source: metadataSource || item.metadata_source || '',
    metadata_id: item.metadata_id || '',
    metadata_provider: item.metadata_provider || ''
  }
  tmdbDialogVisible.value = false
  identifyDialogVisible.value = true
}

const handleRetryFailedItems = async (failedItems) => {
  const result = await organizeDialogRef.value?.retryFailedItems(failedItems)
  if (!result) return
  const retryFileIds = new Set(result.resultList.map(r => r.file_id || r.cloud_id))
  const merged = resultList.value.filter(item => item.success || item.skipped || !retryFileIds.has(item.file_id || item.cloud_id))
  merged.push(...result.resultList)
  resultList.value = merged
  executeSummary.value = {
    total: merged.length,
    success: merged.filter(r => r.success).length,
    skipped: merged.filter(r => r.skipped).length,
    failed: merged.filter(r => !r.success && !r.skipped).length
  }
  emit('organized')
}
</script>
