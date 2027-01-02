<!--
  文件浏览视图（文件页 ?source=<id>&path= 时显示）
  负责协调文件浏览、TMDB 识别、重命名预览、批量整理、手动识别修正与整理结果展示等子对话框。
  当前媒体源和目录写在 URL 里：可刷新、后退、收藏。
-->
<template>
  <div class="space-y-3">
    <div class="flex flex-wrap items-center gap-2">
      <n-button size="small" data-testid="file-browser-back" @click="emit('back')">
        <template #icon><n-icon :component="ArrowBackOutline" /></template>
        媒体源列表
      </n-button>
      <span v-if="currentSource" class="text-sm font-semibold text-slate-700 dark:text-slate-200">{{ currentSource.name }}</span>
      <span v-else-if="sourceError" class="text-sm text-rose-500">{{ sourceError }}</span>
      <span v-else class="text-sm text-[var(--text-subtle)]">加载媒体源…</span>
    </div>

    <FileBrowser
      v-if="currentSource"
      ref="fileBrowserRef"
      :current-source="currentSource"
      @navigate="handleNavigate"
      @selection-change="handleSelectionChange"
      @identify="handleIdentify"
      @rename="handleRename"
      @single-organize="handleSingleOrganize"
      @scrape="handleScrapeFile"
      @delete-file="handleDeleteFile"
      @batch-identify="handleBatchIdentify"
      @batch-directory-identify="handleBatchDirectoryIdentify"
      @batch-rename="handleBatchRename"
      @batch-scrape="handleBatchScrape"
      @batch-directory-scrape="handleBatchDirectoryScrape"
      @open-organize="handleOpenOrganize"
    />

    <TmdbCandidatesDialog
      v-model:visible="candidatesDialogVisible"
      v-model:loading="candidatesLoading"
      :candidates-list="candidatesList"
      :media-type="candidatesMediaType"
      @select="handleSelectCandidate"
      @manual-search="handleManualSearchFromCandidates"
    />

    <TmdbIdentifyDialog
      ref="tmdbDialogRef"
      v-model:visible="tmdbDialogVisible"
      :current-file="currentIdentifyFile"
      :metadata-source="currentSource?.metadata_source || 'auto'"
      @select="handleTmdbSelect"
    />

    <RenamePreviewDialog
      v-model:visible="renameDialogVisible"
      v-model:loading="renameLoading"
      :preview-list="renamePreviewList"
      :source-id="currentSource?.id"
      @execute-success="handleRenameSuccess"
    />

    <!-- 单文件重命名 -->
    <n-modal
      v-model:show="singleRenameDialogVisible"
      preset="card"
      title="重命名单个文件"
      class="w-[92vw] max-w-lg"
    >
      <n-form :model="singleRenameForm" label-placement="top">
        <n-form-item label="原文件名">
          <n-input v-model:value="singleRenameForm.original_name" disabled />
        </n-form-item>
        <n-form-item label="新文件名">
          <n-input v-model:value="singleRenameForm.new_name" placeholder="请输入新文件名" />
        </n-form-item>
      </n-form>
      <template #action>
        <div class="flex justify-end gap-2">
          <n-button @click="singleRenameDialogVisible = false">取消</n-button>
          <n-button type="primary" :loading="singleRenameLoading" @click="handleExecuteSingleRename">确定</n-button>
        </div>
      </template>
    </n-modal>

    <OrganizeFlow
      ref="organizeFlowRef"
      :current-source="currentSource"
      :current-path="fileBrowserRef?.currentPath || '/'"
      :current-display-path="fileBrowserRef?.currentCloud115DisplayPath || '/'"
      @organized="fileBrowserRef?.fetchFileList()"
    />
  </div>
</template>

<script setup>
import { nextTick, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NIcon, NModal, NForm, NFormItem, NInput, useMessage } from 'naive-ui'
import { ArrowBackOutline } from '@vicons/ionicons5'
import { browseLocationFromQuery, browseQuery } from '../../utils/filesLayout'
import FileBrowser from '../../components/media/FileBrowser.vue'
import TmdbCandidatesDialog from '../../components/media/TmdbCandidatesDialog.vue'
import TmdbIdentifyDialog from '../../components/media/TmdbIdentifyDialog.vue'
import RenamePreviewDialog from '../../components/media/RenamePreviewDialog.vue'
import OrganizeFlow from '../../components/media/OrganizeFlow.vue'
import { getFileType } from '../../components/media/fileBrowserColumns'
import { showConfirmDialog } from '../../utils/ui/messageBox'

import {
  getMediaSourceById,
  autoIdentifyFile,
  identifyFile,
  batchPreviewRename,
  batchIdentifyFiles,
  batchIdentifyDirectoryFiles,
  renameFile,
  deleteFile,
  scrapeFile,
  scrapeFiles,
  scrapeDirectoryFiles
} from '../../utils/api/media'

const message = useMessage()

const fileBrowserRef = ref(null)
const tmdbDialogRef = ref(null)
const organizeFlowRef = ref(null)

const currentSource = ref(null)

const selectedFiles = ref([])

const tmdbDialogVisible = ref(false)
const currentIdentifyFile = ref(null)

const candidatesDialogVisible = ref(false)
const candidatesLoading = ref(false)
const candidatesList = ref([])
const candidatesMediaType = ref('movie')

const renameDialogVisible = ref(false)
const renamePreviewList = ref([])
const renameLoading = ref(false)

const singleRenameDialogVisible = ref(false)
const singleRenameForm = ref({
  source_id: null,
  file_id: null,
  original_name: '',
  new_name: ''
})
const singleRenameLoading = ref(false)

const props = defineProps({
  sourceId: { type: Number, required: true }
})
const emit = defineEmits(['back'])
const route = useRoute()
const router = useRouter()
const sourceError = ref('')

const locationFromRoute = () => browseLocationFromQuery(route.query) || { sourceId: props.sourceId, path: '', stack: [] }

const loadSource = async () => {
  sourceError.value = ''
  currentSource.value = null
  try {
    const response = await getMediaSourceById(props.sourceId)
    const source = response.data?.data || null
    if (!source) throw new Error('媒体源不存在')
    currentSource.value = source
    await nextTick()
    const location = locationFromRoute()
    fileBrowserRef.value?.open(source, location)
  } catch (error) {
    sourceError.value = error.response?.data?.error || error.message || '媒体源加载失败'
  }
}

// 进入子目录用 push（浏览器后退回到上一级目录），URL 变化（后退/前进/粘贴链接）时同步到浏览器组件
const handleNavigate = ({ path, stack }) => {
  router.push({ path: route.path, query: browseQuery(route.query, { sourceId: props.sourceId, path, stack }) })
}

watch(() => [route.query.path, route.query.trail], () => {
  if (!currentSource.value) return
  const location = locationFromRoute()
  fileBrowserRef.value?.navigateTo(location.path, location.stack)
})
watch(() => props.sourceId, loadSource)
onMounted(loadSource)

const handleSelectionChange = (selection) => {
  selectedFiles.value = selection
}

const handleIdentify = async (row) => {
  currentIdentifyFile.value = row
  const filename = row.name || row.file_name || ''
  if (!filename) {
    message.warning('文件名为空，无法识别')
    return
  }

  candidatesLoading.value = true
  candidatesDialogVisible.value = true
  candidatesList.value = []

  try {
    const response = await autoIdentifyFile({ filename, metadata_source: currentSource.value?.metadata_source || 'auto' })
    const result = response.data.data || response.data

    if (!result.success) {
      candidatesDialogVisible.value = false
      message.warning(result.message || '自动识别未找到结果，请尝试手动搜索')
      openTmdbIdentifyDialog(row)
      return
    }

    candidatesMediaType.value = result.media_type || 'movie'
    candidatesList.value = result.candidates || []

    if (candidatesList.value.length === 0) {
      candidatesDialogVisible.value = false
      message.warning('未找到匹配的候选结果，请尝试手动搜索')
      openTmdbIdentifyDialog(row)
    }
  } catch (error) {
    console.error('[MediaManager] 自动识别失败:', error)
    candidatesDialogVisible.value = false
    const errorMsg = error.response?.data?.error || error.message || '自动识别失败'
    message.error(errorMsg)
    openTmdbIdentifyDialog(row)
  } finally {
    candidatesLoading.value = false
  }
}

const openTmdbIdentifyDialog = (row) => {
  currentIdentifyFile.value = row
  tmdbDialogVisible.value = true
  const filename = (row.name || row.file_name || '').replace(/\.[^/.]+$/, '')
  tmdbDialogRef.value?.setKeyword(filename, 'movie')
}

const handleSelectCandidate = async (candidate) => {
  if (!currentIdentifyFile.value) return

  try {
    await identifyFile({
      file_id: currentIdentifyFile.value.identify_cache_key || currentIdentifyFile.value.id,
      tmdb_id: candidate.tmdb_id,
      tmdb_type: candidate.media_type || candidatesMediaType.value,
      title: candidate.title,
      year: candidate.year,
      poster_url: candidate.poster_path,
      metadata_source: candidate.metadata_source || currentSource.value?.metadata_source || 'auto',
      metadata_id: candidate.metadata_id || '',
      metadata_provider: candidate.metadata_provider || ''
    })
    message.success('识别成功')
    candidatesDialogVisible.value = false
    fileBrowserRef.value?.fetchFileList()
    organizeFlowRef.value?.refreshPreviewIfOpen()
  } catch (error) {
    console.error('[MediaManager] 绑定识别结果失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '识别失败'
    message.error(errorMsg)
  }
}

const handleManualSearchFromCandidates = () => {
  candidatesDialogVisible.value = false
  openTmdbIdentifyDialog(currentIdentifyFile.value)
}

const handleTmdbSelect = async ({ item, searchType, metadataSource }) => {
  if (!currentIdentifyFile.value) return

  try {
    await identifyFile({
      file_id: currentIdentifyFile.value.identify_cache_key || currentIdentifyFile.value.id,
      tmdb_id: item.tmdb_id || item.id,
      tmdb_type: searchType,
      title: item.title || item.name,
      year: item.year,
      poster_url: item.poster_path,
      metadata_source: item.metadata_source || metadataSource || currentSource.value?.metadata_source || 'auto',
      metadata_id: item.metadata_id || '',
      metadata_provider: item.metadata_provider || ''
    })
    message.success('识别成功')
    tmdbDialogVisible.value = false
    fileBrowserRef.value?.fetchFileList()
    organizeFlowRef.value?.refreshPreviewIfOpen()
  } catch (error) {
    console.error('[MediaManager] 识别失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '识别失败'
    message.error(errorMsg)
  }
}

const getBatchActionCounts = (payload, results) => {
  const safeResults = Array.isArray(results) ? results : []
  const successCount = typeof payload?.success === 'number' ? payload.success : safeResults.filter(r => r.success).length
  const failedCount = typeof payload?.failed === 'number' ? payload.failed : safeResults.filter(r => !r.success).length
  return { successCount, failedCount }
}

const notifyBatchActionResult = (label, successCount, failedCount) => {
  const text = `${label}完成：成功 ${successCount} 项，失败 ${failedCount} 项`
  if (failedCount > 0 && successCount === 0) {
    message.error(text)
  } else if (failedCount > 0) {
    message.warning(text)
  } else {
    message.success(text)
  }
}

function handleBatchIdentify() {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要识别的文件')
    return
  }

  showConfirmDialog(
    `确定要批量识别选中的 ${selectedFiles.value.length} 个文件吗？`,
    '批量识别确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'info'
    }
  ).then(async () => {
    try {
      const fileIds = selectedFiles.value.map(f => f.id)
      const response = await batchIdentifyFiles({
        source_id: currentSource.value.id,
        file_ids: fileIds
      })
      const results = response.data.data?.data || response.data.data || []
      const successCount = Array.isArray(results) ? results.filter(r => r.success).length : 0
      const failedCount = Array.isArray(results) ? results.filter(r => !r.success).length : 0
      message.success(`批量识别完成：成功 ${successCount} 项，失败 ${failedCount} 项`)
      fileBrowserRef.value?.fetchFileList()
    } catch (error) {
      console.error('[MediaManager] 批量识别失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '批量识别失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}

const handleBatchDirectoryIdentify = () => {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要识别的目录')
    return
  }

  showConfirmDialog(
    `确定要递归识别选中的 ${selectedFiles.value.length} 个目录文件吗？`,
    '整目录识别确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'info'
    }
  ).then(async () => {
    try {
      const fileIds = selectedFiles.value.map(f => f.id).filter(Boolean)
      const response = await batchIdentifyDirectoryFiles({
        source_id: currentSource.value.id,
        source_path: fileBrowserRef.value?.getCurrentPath() || '/',
        file_ids: fileIds
      })
      const payload = response.data.data || {}
      const results = payload.data || []
      const { successCount, failedCount } = getBatchActionCounts(payload, results)
      notifyBatchActionResult('整目录识别', successCount, failedCount)
      fileBrowserRef.value?.fetchFileList()
    } catch (error) {
      console.error('[MediaManager] 整目录识别失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '整目录识别失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}

const handleRename = (row) => {
  singleRenameForm.value = {
    source_id: currentSource.value.id,
    file_id: row.id,
    original_name: row.name,
    new_name: row.name
  }
  singleRenameDialogVisible.value = true
}

const handleExecuteSingleRename = async () => {
  if (!singleRenameForm.value.new_name.trim()) {
    message.warning('请输入新文件名')
    return
  }

  singleRenameLoading.value = true
  try {
    await renameFile({
      source_id: singleRenameForm.value.source_id,
      file_id: singleRenameForm.value.file_id,
      new_name: singleRenameForm.value.new_name
    })
    message.success('重命名成功')
    singleRenameDialogVisible.value = false
    fileBrowserRef.value?.fetchFileList()
  } catch (error) {
    console.error('[MediaManager] 重命名失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '重命名失败'
    message.error(errorMsg)
  } finally {
    singleRenameLoading.value = false
  }
}

async function handleBatchRename() {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要重命名的文件')
    return
  }

  renameLoading.value = true
  try {
    const items = selectedFiles.value.map(f => ({
      source_id: currentSource.value.id,
      file_id: f.id
    }))

    const response = await batchPreviewRename({ items })
    renamePreviewList.value = response.data.data?.data || response.data.data || []
    renameDialogVisible.value = true
  } catch (error) {
    console.error('[MediaManager] 预览重命名失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '预览重命名失败'
    message.error(errorMsg)
  } finally {
    renameLoading.value = false
  }
}

const handleRenameSuccess = () => {
  fileBrowserRef.value?.fetchFileList()
}

function handleOpenOrganize() {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要整理的文件')
    return
  }

  const fileIds = selectedFiles.value.map(f => f.id)
  organizeFlowRef.value?.open(fileIds)
}

const handleSingleOrganize = (row) => {
  selectedFiles.value = [row]
  handleOpenOrganize()
}

const handleScrapeFile = async (row) => {
  try {
    const response = await scrapeFile({
      source_id: currentSource.value.id,
      file_path: row.path || row.name
    })
    const data = response.data.data
    if (data?.success) {
      message.success(`刮削成功：${data.nfo_path || row.name}`)
    } else {
      message.warning('刮削未生成 NFO 文件')
    }
  } catch (error) {
    console.error('[MediaManager] 刮削失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '刮削失败'
    message.error(errorMsg)
  }
}

function handleBatchScrape() {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要刮削的文件')
    return
  }

  const videoFiles = selectedFiles.value.filter(
    f => !f.is_dir && getFileType(f.name) === 'video'
  )
  if (videoFiles.length === 0) {
    message.warning('选中的文件中没有可刮削的视频文件')
    return
  }

  showConfirmDialog(
    `确定要批量刮削选中的 ${videoFiles.length} 个视频文件的 NFO 吗？`,
    '批量刮削确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'info'
    }
  ).then(async () => {
    try {
      const filePaths = videoFiles.map(f => f.path || f.name)
      const response = await scrapeFiles({
        source_id: currentSource.value.id,
        file_paths: filePaths
      })
      const data = response.data.data
      const successCount = data?.success || 0
      const failedCount = data?.failed || 0
      message.success(`批量刮削完成：成功 ${successCount} 项，失败 ${failedCount} 项`)
      fileBrowserRef.value?.fetchFileList()
    } catch (error) {
      console.error('[MediaManager] 批量刮削失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '批量刮削失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}

const handleBatchDirectoryScrape = () => {
  if (selectedFiles.value.length === 0) {
    message.warning('请先选择要刮削的目录')
    return
  }

  showConfirmDialog(
    `确定要递归刮削选中的 ${selectedFiles.value.length} 个目录文件吗？`,
    '整目录刮削确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'info'
    }
  ).then(async () => {
    try {
      const fileIds = selectedFiles.value.map(f => f.id).filter(Boolean)
      const response = await scrapeDirectoryFiles({
        source_id: currentSource.value.id,
        source_path: fileBrowserRef.value?.getCurrentPath() || '/',
        file_ids: fileIds
      })
      const payload = response.data.data || {}
      const results = payload.results || []
      const { successCount, failedCount } = getBatchActionCounts(payload, results)
      notifyBatchActionResult('整目录刮削', successCount, failedCount)
      fileBrowserRef.value?.fetchFileList()
    } catch (error) {
      console.error('[MediaManager] 整目录刮削失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '整目录刮削失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}

const handleDeleteFile = (row) => {
  showConfirmDialog(
    `确定要删除“${row.name}”吗？`,
    '删除确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning'
    }
  ).then(async () => {
    try {
      await deleteFile({
        source_id: currentSource.value.id,
        file_ids: [row.id || row.path].filter(Boolean)
      })
      message.success('删除成功')
      fileBrowserRef.value?.fetchFileList()
    } catch (error) {
      console.error('[MediaManager] 删除文件失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '删除失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}
</script>
