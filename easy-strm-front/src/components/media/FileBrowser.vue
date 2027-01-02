<!--
  FileBrowserDialog - 文件浏览对话框
  支持面包屑导航、搜索过滤、文件选择，以及识别、重命名、整理、刮削、删除等操作
  兼容本地存储和 115 云盘两种媒体源类型
-->
<!--
  FileBrowser - 文件浏览（文件页 ?source= 视图中的页面内组件，不再是弹窗）
  支持面包屑导航、搜索过滤、文件选择，以及识别、重命名、整理、刮削、删除等操作
  兼容本地存储和 115 云盘两种媒体源类型；目录切换通过 navigate 事件交给父组件写入 URL。
-->
<template>
  <section class="surface-card min-w-0 rounded-2xl p-3 lg:p-4" data-testid="file-browser">
    <div class="space-y-3">
      <!-- 面包屑 + 当前目录计数 -->
      <div class="flex flex-col gap-2 rounded-xl bg-[var(--surface-sunken)] px-3 py-2 md:flex-row md:items-center md:justify-between">
        <div class="min-w-0">
          <n-breadcrumb separator="/">
            <n-breadcrumb-item>
              <button type="button" class="inline-flex items-center gap-1 transition-colors hover:text-cyan-500" @click="navigateToRoot">
                <n-icon :component="HomeOutline" />
                {{ currentSource?.name || '根目录' }}
              </button>
            </n-breadcrumb-item>
            <n-breadcrumb-item
              v-for="(item, index) in breadcrumbItems"
              :key="index"
            >
              <button type="button" class="inline-flex items-center gap-1 transition-colors hover:text-cyan-500" @click="navigateToPath(item.path)">
                <n-icon :component="FolderOutline" />
                {{ item.name }}
              </button>
            </n-breadcrumb-item>
          </n-breadcrumb>
          <p class="mt-1 text-xs text-[var(--text-subtle)]" data-testid="file-browser-summary">
            {{ isCloud115 ? '115 云盘' : '本地' }} · {{ currentDisplayPath }} · 共 {{ total || filteredFileList.length }} 项（{{ directoryCount }} 个目录、{{ videoCount }} 个视频，已识别 {{ identifiedCount }}）
          </p>
        </div>
        <div v-if="canGoBack" class="flex shrink-0 flex-wrap gap-2">
          <n-button size="small" @click="navigateToParent">
            <template #icon><n-icon :component="ArrowBackOutline" /></template>
            上一级
          </n-button>
        </div>
      </div>

      <!-- 搜索与筛选 -->
      <div class="flex flex-wrap items-center gap-3">
        <!-- Naive UI 输入框自带 width:100%，宽度放在外层容器上 -->
        <div class="w-full md:w-[300px]">
          <n-input
            v-model:value="searchKeyword"
            placeholder="搜索文件名"
            clearable
            @keyup.enter="handleSearch"
          >
            <template #prefix>
              <n-icon :component="SearchOutline" />
            </template>
          </n-input>
        </div>
        <div class="w-full md:w-[150px]">
          <n-select
            v-model:value="filterType"
            :options="filterTypeOptions"
            placeholder="文件类型"
            clearable
          />
        </div>
        <n-button type="primary" @click="handleSearch">
          <template #icon><n-icon :component="SearchOutline" /></template>
          搜索
        </n-button>
        <n-button @click="handleRefresh">
          <template #icon><n-icon :component="RefreshOutline" /></template>
          刷新
        </n-button>
      </div>

      <!-- 选中文件后的操作：识别 / 整理 / 重命名 / 刮削 -->
      <div v-if="selectedFiles.length" class="selection-actions flex flex-wrap items-center gap-2 rounded-2xl border border-cyan-500/20 bg-cyan-500/5 px-3 py-2" data-testid="file-selection-actions">
        <!-- 桌面端按钮组 -->
        <div class="hidden flex-wrap items-center gap-2 md:flex">
          <span class="mr-1 text-sm font-bold text-slate-700 dark:text-slate-200">已选 {{ selectedFiles.length }} 项</span>
          <n-button type="success" :disabled="selectedFiles.length === 0" @click="emit('batch-identify')">
            <template #icon><n-icon :component="SparklesOutline" /></template>
            批量识别
          </n-button>
          <n-button type="success" ghost :disabled="selectedFiles.length === 0" @click="emit('batch-directory-identify')">
            <template #icon><n-icon :component="FolderOpenOutline" /></template>
            整目录识别
          </n-button>
          <n-tooltip :disabled="!isCloud115" placement="top">
            <template #trigger>
              <n-button type="warning" :disabled="selectedFiles.length === 0 || isCloud115" @click="emit('batch-rename')">
                <template #icon><n-icon :component="CreateOutline" /></template>
                批量重命名
              </n-button>
            </template>
            115 云盘暂不支持单独批量重命名，请使用整理功能
          </n-tooltip>
          <n-button v-if="!isCloud115" type="info" :disabled="selectedFiles.length === 0" @click="emit('batch-scrape')">
            <template #icon><n-icon :component="DocumentTextOutline" /></template>
            批量刮削
          </n-button>
          <n-button type="info" ghost :disabled="selectedFiles.length === 0 || isCloud115" @click="emit('batch-directory-scrape')">
            <template #icon><n-icon :component="FolderOpenOutline" /></template>
            整目录刮削
          </n-button>
          <n-button type="success" class="min-w-[132px] font-bold" :disabled="selectedFiles.length === 0" @click="emit('open-organize')">
            <template #icon><n-icon :component="FileTrayFullOutline" /></template>
            批量整理{{ selectedFiles.length ? ` (${selectedFiles.length})` : '' }}
          </n-button>
        </div>

        <!-- 移动端下拉菜单 -->
        <div class="md:hidden">
          <n-dropdown trigger="click" :options="batchActionOptions" @select="handleBatchAction">
            <n-button type="primary" size="small" icon-placement="right">
              <template #icon><n-icon :component="ChevronDownOutline" /></template>
              已选 {{ selectedFiles.length }} 项 · 操作
            </n-button>
          </n-dropdown>
        </div>
        <n-button size="small" quaternary @click="handleCheckedRowKeys([])">清除选择</n-button>
      </div>
      <p v-else class="text-xs text-slate-500 dark:text-slate-400" data-testid="file-selection-hint">勾选文件或目录后，可执行识别、整理、重命名、刮削等操作。</p>

      <!-- 文件列表 -->
      <div class="overflow-x-auto">
        <n-data-table
          :columns="columns"
          :data="filteredFileList"
          :loading="loading"
          :max-height="tableMaxHeight"
          :striped="true"
          :row-key="rowKey"
          :row-props="rowProps"
          :checked-row-keys="checkedRowKeys"
          :scroll-x="1180"
          @update:checked-row-keys="handleCheckedRowKeys"
        />
      </div>

      <!-- 分页 -->
      <div class="flex flex-wrap justify-center md:justify-end">
        <n-pagination
          :page="currentPage"
          :page-size="pageSize"
          :item-count="total"
          :page-sizes="[20, 50, 100, 200]"
          show-size-picker
          show-quick-jumper
          :prefix="paginationPrefix"
          @update:page="handleCurrentChange"
          @update:page-size="handleSizeChange"
        />
      </div>
    </div>
  </section>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import {
  NBreadcrumb,
  NBreadcrumbItem,
  NButton,
  NIcon,
  NInput,
  NSelect,
  NTooltip,
  NDropdown,
  NDataTable,
  NPagination,
  useMessage
} from 'naive-ui'
import {
  HomeOutline,
  FolderOutline,
  FolderOpenOutline,
  ArrowBackOutline,
  SearchOutline,
  RefreshOutline,
  SparklesOutline,
  CreateOutline,
  DocumentTextOutline,
  FileTrayFullOutline,
  ChevronDownOutline
} from '@vicons/ionicons5'
import { getMediaFiles } from '../../utils/api/media'
import { useIsMobile } from '../../composables/useIsMobile'
import { createFileBrowserColumns, getFileType, renderIcon } from './fileBrowserColumns'

const props = defineProps({
  /** 当前媒体源 */
  currentSource: {
    type: Object,
    default: null
  }
})

const emit = defineEmits([
  'selection-change',
  'identify',
  'rename',
  'single-organize',
  'scrape',
  'delete-file',
  'batch-identify',
  'batch-rename',
  'batch-scrape',
  'batch-directory-identify',
  'batch-directory-scrape',
  'open-organize',
  'navigate'
])
const message = useMessage()
const activeSource = ref(null)

// --- 响应式布局状态 ---
const isMobile = useIsMobile()
// 表格占满视口剩余高度（页面模式），窄屏保留更多行
const tableMaxHeight = computed(() => (isMobile.value ? 'calc(100vh - 320px)' : 'calc(100vh - 400px)'))

// --- 导航状态 ---
const currentPath = ref('/')
const directoryStack = ref([])

// --- 文件列表状态 ---
const fileList = ref([])
const selectedFiles = ref([])
const checkedRowKeys = ref([])
const loading = ref(false)
const searchKeyword = ref('')
const filterType = ref('')
const currentPage = ref(1)
const pageSize = ref(50)
const total = ref(0)

const filterTypeOptions = [
  { label: '全部', value: '' },
  { label: '视频', value: 'video' },
  { label: '文件夹', value: 'folder' },
  { label: '已识别', value: 'identified' },
  { label: '未识别', value: 'unidentified' }
]

// --- 计算属性 ---
/** 是否为 115 云盘媒体源 */
const isCloud115 = computed(() => {
  return (activeSource.value || props.currentSource)?.source_type === 'cloud115'
})

/** 媒体源根路径 */
const sourceRootPath = computed(() => {
  const source = activeSource.value || props.currentSource
  if (!source) return '/'
  return source.path || '/'
})

/** 115 云盘当前显示路径 */
const currentCloud115DisplayPath = computed(() => {
  if (!isCloud115.value) return currentPath.value
  const root = sourceRootPath.value === '/' ? '' : sourceRootPath.value.replace(/\/+$/g, '')
  const suffix = directoryStack.value.map(item => item.name).join('/')
  return `${root}/${suffix}`.replace(/\/{2,}/g, '/').replace(/\/$/, '') || '/'
})

/** 面包屑导航项 */
const breadcrumbItems = computed(() => {
  const source = activeSource.value || props.currentSource
  if (source?.source_type === 'cloud115') {
    return directoryStack.value.map(item => ({
      name: item.name,
      path: item.cid
    }))
  }
  if (currentPath.value === '/') return []
  const parts = currentPath.value.split('/').filter(p => p)
  return parts.map((part, index) => ({
    name: part,
    path: '/' + parts.slice(0, index + 1).join('/')
  }))
})

const currentDisplayPath = computed(() => {
  return isCloud115.value ? currentCloud115DisplayPath.value : currentPath.value
})

/** 是否可以返回上一级 */
const canGoBack = computed(() => {
  const source = activeSource.value || props.currentSource
  if (!source) return false
  if (source.source_type === 'cloud115') {
    return directoryStack.value.length > 0
  }
  return currentPath.value !== '/'
})

/** 本地过滤文件列表 */
const filteredFileList = computed(() => {
  if (filterType.value === 'identified') {
    return fileList.value.filter(f => f.tmdb_title)
  }
  if (filterType.value === 'unidentified') {
    return fileList.value.filter(f => !f.tmdb_title && !f.is_dir)
  }
  return fileList.value
})

const directoryCount = computed(() => filteredFileList.value.filter(item => item.is_dir).length)
const videoCount = computed(() => filteredFileList.value.filter(item => !item.is_dir && getFileType(item.name) === 'video').length)
const identifiedCount = computed(() => filteredFileList.value.filter(item => item.tmdb_title).length)
/** 移动端批量操作下拉菜单 */
const batchActionOptions = computed(() => {
  const noneSelected = selectedFiles.value.length === 0
  const options = [
    { label: '批量识别', key: 'batch-identify', disabled: noneSelected, icon: renderIcon(SparklesOutline) },
    { label: '整目录识别', key: 'batch-directory-identify', disabled: noneSelected, icon: renderIcon(FolderOpenOutline) },
    { label: '批量重命名', key: 'batch-rename', disabled: noneSelected || isCloud115.value, icon: renderIcon(CreateOutline) }
  ]
  if (!isCloud115.value) {
    options.push({ label: '批量刮削', key: 'batch-scrape', disabled: noneSelected, icon: renderIcon(DocumentTextOutline) })
  }
  options.push({ label: '整目录刮削', key: 'batch-directory-scrape', disabled: noneSelected || isCloud115.value, icon: renderIcon(FolderOpenOutline) })
  options.push({
    label: `批量整理${selectedFiles.value.length ? ` (${selectedFiles.value.length})` : ''}`,
    key: 'open-organize',
    disabled: noneSelected,
    icon: renderIcon(FileTrayFullOutline)
  })
  return options
})

const handleBatchAction = (key) => {
  emit(key)
}

// --- 方法 ---
/**
 * 归一化文件项字段
 * 后端 115 与本地存储返回的字段名存在差异，这里统一处理
 */
const normalizeFileItem = (file) => ({
  ...file,
  is_dir: Boolean(file.is_dir || file.is_directory),
  id: file.id || file.cid || ''
})

/**
 * 获取文件列表
 */
const fetchFileList = async () => {
  const source = activeSource.value || props.currentSource
  if (!source) return

  loading.value = true
  try {
    const serverFilterType = ['video', 'folder'].includes(filterType.value) ? filterType.value : ''
    const params = {
      source_id: source.id,
      path: currentPath.value,
      page: currentPage.value,
      page_size: pageSize.value,
      keyword: searchKeyword.value,
      type: serverFilterType
    }

    const response = await getMediaFiles(params)
    const apiData = response.data.data
    fileList.value = (apiData?.files || []).map(normalizeFileItem)
    total.value = apiData?.total || 0
  } catch (error) {
    console.error('[FileBrowser] 获取文件列表失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '获取文件列表失败'
    message.error(errorMsg)
  } finally {
    loading.value = false
  }
}

/** 目录变化后：回到第一页、通知父组件写入 URL（可刷新、后退、收藏）、重新加载 */
const afterNavigate = () => {
  currentPage.value = 1
  emit('navigate', { path: currentPath.value, stack: directoryStack.value.map(item => ({ ...item })) })
  fetchFileList()
}

/**
 * 按外部给定的位置（URL 恢复、浏览器后退）切换目录，不再回写 URL。
 * stack 只对 115 有意义：[{ name, cid }]，用于面包屑与显示路径。
 */
const navigateTo = (path, stack = []) => {
  const source = activeSource.value || props.currentSource
  if (!source) return
  const isCloud = source.source_type === 'cloud115'
  const nextPath = path || '/'  // 与 open() 一致：URL 没带 path 时从 / 开始
  const nextStack = isCloud && Array.isArray(stack) ? stack.filter(item => item && item.cid) : []
  if (nextPath === currentPath.value && JSON.stringify(nextStack) === JSON.stringify(directoryStack.value)) return
  currentPath.value = nextPath
  directoryStack.value = nextStack
  currentPage.value = 1
  fetchFileList()
}

/**
 * 导航到根目录
 */
const navigateToRoot = () => {
  const source = activeSource.value || props.currentSource
  if (source?.source_type === 'cloud115') {
    currentPath.value = sourceRootPath.value || '/'
    directoryStack.value = []
  } else {
    currentPath.value = '/'
  }
  afterNavigate()
}

/**
 * 导航到上一级目录
 */
const navigateToParent = () => {
  const source = activeSource.value || props.currentSource
  if (!source) return

  if (source.source_type === 'cloud115') {
    if (directoryStack.value.length > 0) {
      directoryStack.value.pop()
      const parent = directoryStack.value.length > 0
        ? directoryStack.value[directoryStack.value.length - 1].cid
        : (sourceRootPath.value || '/')
      currentPath.value = parent
    } else {
      currentPath.value = sourceRootPath.value || '/'
    }
  } else {
    if (currentPath.value === '/') return
    const parts = currentPath.value.split('/').filter(p => p)
    parts.pop()
    currentPath.value = parts.length > 0 ? '/' + parts.join('/') : '/'
  }
  afterNavigate()
}

/**
 * 导航到指定路径
 */
const navigateToPath = (path) => {
  const source = activeSource.value || props.currentSource
  if (source?.source_type === 'cloud115') {
    const idx = directoryStack.value.findIndex(item => item.cid === path)
    if (idx >= 0) {
      directoryStack.value = directoryStack.value.slice(0, idx + 1)
    }
  }
  currentPath.value = path
  afterNavigate()
}

/**
 * 双击进入文件夹
 */
const handleRowDblClick = (row) => {
  if (!row.is_dir) return

  const source = activeSource.value || props.currentSource
  if (source?.source_type === 'cloud115') {
    directoryStack.value.push({ name: row.name, cid: row.cid || row.id })
    currentPath.value = row.cid || row.id
  } else {
    currentPath.value = currentPath.value === '/'
      ? `/${row.name}`
      : `${currentPath.value}/${row.name}`
  }
  afterNavigate()
}

const handleSearch = () => {
  currentPage.value = 1
  fetchFileList()
}

const handleRefresh = () => {
  fetchFileList()
}

/** 多选行 key（本地文件可能没有 id，回退到 path/name） */
const rowKey = (row) => row.id || row.path || row.name

const handleCheckedRowKeys = (keys) => {
  checkedRowKeys.value = keys
  selectedFiles.value = fileList.value.filter(file => keys.includes(rowKey(file)))
  emit('selection-change', selectedFiles.value)
}

// 数据变化（重新加载 / 客户端筛选切换）时清空选择，与原 el-table 行为一致
watch(filteredFileList, () => {
  if (checkedRowKeys.value.length > 0) {
    checkedRowKeys.value = []
    selectedFiles.value = []
    emit('selection-change', [])
  }
})

const handleSizeChange = (size) => {
  pageSize.value = size
  fetchFileList()
}

const handleCurrentChange = (page) => {
  currentPage.value = page
  fetchFileList()
}

const paginationPrefix = ({ itemCount }) => `共 ${itemCount} 项`

const columns = computed(() => createFileBrowserColumns({ isCloud115, isMobile, emit, openDirectory: handleRowDblClick }))

/** 行属性：目录行手型光标 + 双击进入 */
const rowProps = (row) => ({
  style: row.is_dir ? 'cursor: pointer;' : '',
  onDblclick: () => handleRowDblClick(row)
})

// --- 暴露方法供父组件调用 ---
/**
 * 打开某个媒体源（可带初始位置）并加载
 */
const open = (source, location = {}) => {
  activeSource.value = source || props.currentSource || null
  const isCloud = activeSource.value?.source_type === 'cloud115'
  currentPath.value = location.path || '/'
  currentPage.value = 1
  searchKeyword.value = ''
  filterType.value = ''
  directoryStack.value = isCloud && Array.isArray(location.stack) ? location.stack.filter(item => item && item.cid) : []
  fetchFileList()
}

/**
 * 刷新当前文件列表
 */
const refresh = () => {
  fetchFileList()
}

/**
 * 获取当前路径，供父组件使用
 */
const getCurrentPath = () => currentPath.value

/**
 * 获取当前显示路径，供父组件使用
 */
const getCurrentDisplayPath = () => currentCloud115DisplayPath.value

/**
 * 获取选中的文件列表
 */
const getSelectedFiles = () => selectedFiles.value

defineExpose({
  open,
  navigateTo,
  refresh,
  fetchFileList,
  getCurrentPath,
  getCurrentDisplayPath,
  getSelectedFiles,
  currentPath,
  directoryStack,
  selectedFiles,
  isCloud115,
  currentCloud115DisplayPath
})
</script>
