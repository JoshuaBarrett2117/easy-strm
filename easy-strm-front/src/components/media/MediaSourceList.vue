<!--
  MediaSourceList - 媒体源管理卡片
  包含媒体源列表表格和新增/编辑媒体源对话框
  支持本地存储和 115 云盘两种类型
-->
<template>
  <PageCard title="媒体源管理" subtitle="本地目录和 115 云盘媒体源统一在这里管理">
    <template #action>
      <n-button type="primary" @click="handleAdd">
        <template #icon>
          <n-icon :component="AddOutline" />
        </template>
        新增媒体源
      </n-button>
    </template>

    <section class="mb-4 grid gap-4 lg:grid-cols-[minmax(260px,1fr)_minmax(0,2fr)]">
      <div class="rounded-2xl border border-cyan-500/10 bg-gradient-to-br from-cyan-500/10 to-amber-400/10 p-4 lg:p-5">
        <h2 class="text-lg font-bold text-slate-800 dark:text-white">媒体源编排区</h2>
        <p class="mt-2 text-sm leading-relaxed text-slate-500 dark:text-slate-400">
          本地目录和 115 云盘媒体源统一在这里管理。新增、编辑、浏览和自动整理配置仍然沿用现有后端接口。
        </p>
      </div>
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4">
        <StatCard
          v-for="card in sourceOverviewCards"
          :key="card.label"
          :label="card.label"
          :value="card.value"
          :hint="card.hint"
        />
      </div>
    </section>

    <section v-if="mediaSources.length" class="mb-4">
      <div>
        <h3 class="text-base font-bold text-slate-800 dark:text-white">最近媒体源</h3>
        <span class="mt-1 block text-xs text-slate-500 dark:text-slate-400">优先从这里进入浏览和整理</span>
      </div>
      <div class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <button
          v-for="source in highlightedSources"
          :key="source.id"
          type="button"
          class="rounded-2xl border border-slate-200 bg-white p-4 text-left shadow-sm transition-all hover:-translate-y-0.5 hover:shadow-md dark:border-white/5 dark:bg-ink-800"
          @click="emit('browse', source)"
        >
          <div class="flex items-start justify-between gap-3">
            <strong class="text-sm font-bold text-slate-800 dark:text-white">{{ source.name }}</strong>
            <n-tag :type="source.source_type === 'local' ? 'success' : 'primary'" size="small" round>
              {{ source.source_type === 'local' ? '本地存储' : '115 云盘' }}
            </n-tag>
          </div>
          <div class="mt-3 break-all font-mono text-xs text-slate-500 dark:text-slate-400">{{ source.path || '/' }}</div>
          <div class="mt-3 flex flex-wrap justify-between gap-2 text-xs text-slate-500 dark:text-slate-400">
            <span>{{ getOrganizeDefaultsSummary(source) }}</span>
            <span>{{ getWatchStatusLabel(source) }}</span>
          </div>
        </button>
      </div>
    </section>

    <n-alert v-if="strmCounts[0]" type="warning" class="mb-3" data-testid="strm-unattached-alert">
      有 {{ strmCounts[0] }} 个 STRM 输出尚未关联媒体源（照常生成），可在
      <n-button text type="primary" @click="emit('strm', null)">STRM 输出</n-button>
      中关联到对应的 115 媒体源。
    </n-alert>

    <div class="overflow-x-auto">
      <ResponsiveTable
        :columns="columns"
        :data="mediaSources"
        :striped="true"
        :row-key="(row) => row.id"
        :scroll-x="1760"
      />
    </div>

    <MediaSourceFormDialog v-if="formDialogMounted" ref="formDialog" :cloud115-list="cloud115List" :emby-libraries="embyLibraries" @saved="handleSaved" />
  </PageCard>
</template>

<script setup>
import { computed, h, onMounted, onUnmounted, ref } from 'vue'
import { NButton, NDropdown, NIcon, NTag, NAlert, useMessage } from 'naive-ui'
import {
  AddOutline,
  FolderOpenOutline,
  CreateOutline,
  TrashOutline,
  ChevronDownOutline,
  DocumentTextOutline
} from '@vicons/ionicons5'
import PageCard from '../common/PageCard.vue'
import ResponsiveTable from '../common/ResponsiveTable.vue'
import StatCard from '../common/StatCard.vue'
import { lazyDialog, waitForRef } from '../../utils/ui/lazyComponent'
import { showConfirmDialog } from '../../utils/ui/messageBox'
import { getMediaSources, deleteMediaSource } from '../../utils/api/media'
import { getCloud115List } from '../../utils/api/cloud115'
import { getEmbyLibraries } from '../../utils/api/emby'
import { getStrmOutputs } from '../../utils/api/strm'
import { countOutputsBySource } from '../../utils/strmOutputs'
import { useIsMobile } from '../../composables/useIsMobile'
import {
  getOrganizeDefaultsSummary,
  getWatchStatusDescription,
  getWatchStatusLabel,
  getWatchStatusType
} from '../../utils/mediaSourceFormat'

const emit = defineEmits(['browse', 'strm'])

// 每个媒体源下的 STRM 输出数量（key 0 = 未关联媒体源）；抽屉里增删改后通过 strm-outputs-changed 事件刷新。
const strmCounts = ref({})
const fetchStrmCounts = async () => {
  try {
    const response = await getStrmOutputs()
    const data = response?.data?.data
    strmCounts.value = countOutputsBySource(Array.isArray(data) ? data : [])
  } catch {
    strmCounts.value = {}
  }
}

const message = useMessage()
const isMobile = useIsMobile()

// --- 列表状态 ---
const mediaSources = ref([])
const cloud115List = ref([])
const embyLibraries = ref([])
const formDialog = ref(null)
// 新增/编辑弹窗点了才加载（约 26KB）
const MediaSourceFormDialog = lazyDialog(() => import('./MediaSourceFormDialog.vue'))
const formDialogMounted = ref(false)
const withFormDialog = async () => {
  formDialogMounted.value = true
  return waitForRef(formDialog)
}

const getCloud115Name = (source) => {
  if (!source?.cloud115_id) return '-'
  return cloud115List.value.find(account => account.id === source.cloud115_id)?.name || '-'
}

const localSourceCount = computed(() => mediaSources.value.filter(item => item.source_type === 'local').length)
const cloudSourceCount = computed(() => mediaSources.value.filter(item => item.source_type === 'cloud115').length)
const watchEnabledCount = computed(() => mediaSources.value.filter(item => item.watch_running).length)
const autoOrganizeCount = computed(() => mediaSources.value.filter(item => item.watch_running && item.auto_organize).length)
const sourceOverviewCards = computed(() => [
  {
    label: '媒体源总数',
    value: mediaSources.value.length,
    hint: `${localSourceCount.value} 个本地源，${cloudSourceCount.value} 个云源`
  },
  {
    label: '已开启监控',
    value: watchEnabledCount.value,
    hint: autoOrganizeCount.value ? `${autoOrganizeCount.value} 个会继续自动整理` : '当前没有自动整理中的媒体源'
  },
  {
    label: '115 关联账号',
    value: cloud115List.value.length,
    hint: cloud115List.value.length ? '可用于创建 115 云盘媒体源' : '当前没有可选的 115 账号'
  },
  {
    label: 'Emby 媒体库',
    value: embyLibraries.value.length || '-',
    hint: embyLibraries.value.length ? '可选绑定到整理后的刷新动作' : '打开编辑弹窗时会静默加载'
  }
])
const highlightedSources = computed(() => mediaSources.value.slice(0, 3))

// --- 表格列定义(render 中读取的 ref 会被表格渲染副作用跟踪，自动响应更新) ---
const mutedText = 'text-[13px] text-slate-500 dark:text-slate-400'

const rowActionOptions = [
  {
    label: '浏览',
    key: 'browse',
    icon: () => h(NIcon, { component: FolderOpenOutline })
  },
  {
    label: 'STRM 输出',
    key: 'strm',
    icon: () => h(NIcon, { component: DocumentTextOutline })
  },
  {
    label: '编辑',
    key: 'edit',
    icon: () => h(NIcon, { component: CreateOutline })
  },
  {
    label: '删除',
    key: 'delete',
    icon: () => h(NIcon, { component: TrashOutline })
  }
]

const handleRowAction = (key, row) => {
  if (key === 'browse') {
    emit('browse', row)
  } else if (key === 'strm') {
    emit('strm', row)
  } else if (key === 'edit') {
    handleEdit(row)
  } else if (key === 'delete') {
    handleDelete(row)
  }
}

const columns = [
  { title: 'ID', key: 'id', width: 60, align: 'center', mobileHidden: true },
  { title: '名称', key: 'name', minWidth: 120 },
  {
    title: '类型',
    key: 'source_type',
    width: 110,
    align: 'center',
    render: (row) => h(
      NTag,
      { type: row.source_type === 'local' ? 'success' : 'primary', size: 'small' },
      { default: () => (row.source_type === 'local' ? '本地存储' : '115云盘') }
    )
  },
  { title: '路径', key: 'path', minWidth: 200, ellipsis: { tooltip: true } },
  {
    title: '监控目录',
    key: 'watch_path',
    minWidth: 200,
    ellipsis: { tooltip: true },
    render: (row) => (
      row.source_type === 'cloud115'
        ? h('span', row.watch_path || row.path || '未配置')
        : h('span', { class: mutedText }, '-')
    )
  },
  {
    title: '整理目标目录',
    key: 'organize_target_path',
    minWidth: 150,
    ellipsis: { tooltip: true },
    render: (row) => (
      row.organize_target_path
        ? h('span', row.organize_target_path)
        : h('span', { class: mutedText }, '未配置')
    )
  },
  {
    title: '整理默认',
    key: 'organize_defaults',
    minWidth: 180,
    ellipsis: { tooltip: true },
    render: (row) => getOrganizeDefaultsSummary(row)
  },
  {
    title: '监控状态',
    key: 'watch_status',
    minWidth: 220,
    align: 'center',
    render: (row) => h('div', { class: 'flex flex-col items-center gap-1' }, [
      h(
        NTag,
        { type: getWatchStatusType(row), size: 'small' },
        { default: () => getWatchStatusLabel(row) }
      ),
      h('span', { class: 'text-xs leading-snug text-slate-500 dark:text-slate-400' }, getWatchStatusDescription(row))
    ])
  },
  {
    title: '关联账号',
    key: 'cloud115_name',
    width: 120,
    align: 'center',
    render: (row) => (
      row.cloud115_id
        ? h('span', getCloud115Name(row))
        : h('span', { class: mutedText }, '-')
    )
  },
  {
    title: 'STRM 输出',
    key: 'strm_outputs',
    width: 120,
    align: 'center',
    render: (row) => (
      row.source_type === 'cloud115'
        ? h(NButton, { size: 'small', secondary: true, type: strmCounts.value[row.id] ? 'info' : 'default', onClick: () => emit('strm', row) }, { default: () => `${strmCounts.value[row.id] || 0} 个输出` })
        : h('span', { class: mutedText }, '-')
    )
  },
  { title: '创建时间', key: 'create_time', width: 160, align: 'center' },
  {
    title: '操作',
    key: 'actions',
    width: 240,
    align: 'center',
    fixed: 'right',
    render: (row) => {
      // 移动端：下拉菜单;桌面端：平铺按钮
      if (isMobile.value) {
        return h(
          NDropdown,
          {
            trigger: 'click',
            options: rowActionOptions,
            onSelect: (key) => handleRowAction(key, row)
          },
          {
            default: () => h(
              NButton,
              { type: 'primary', size: 'small' },
              {
                default: () => '操作',
                icon: () => h(NIcon, { component: ChevronDownOutline })
              }
            )
          }
        )
      }
      return h('div', { class: 'flex flex-nowrap justify-center gap-1' }, [
        h(
          NButton,
          { type: 'primary', size: 'small', onClick: () => emit('browse', row) },
          {
            default: () => '浏览',
            icon: () => h(NIcon, { component: FolderOpenOutline })
          }
        ),
        h(
          NButton,
          { type: 'warning', size: 'small', onClick: () => handleEdit(row) },
          {
            default: () => '编辑',
            icon: () => h(NIcon, { component: CreateOutline })
          }
        ),
        h(
          NButton,
          { type: 'error', size: 'small', onClick: () => handleDelete(row) },
          {
            default: () => '删除',
            icon: () => h(NIcon, { component: TrashOutline })
          }
        )
      ])
    }
  }
]

// --- 方法 ---

const fetchMediaSources = async () => {
  try {
    const response = await getMediaSources()
    const apiData = response.data.data
    const sources = Array.isArray(apiData) ? apiData : (apiData?.data || [])
    mediaSources.value = [...sources].sort((a, b) => (b.id || 0) - (a.id || 0))
  } catch (error) {
    console.error('[MediaSourceList] 获取媒体源列表失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '获取媒体源列表失败'
    message.error(errorMsg)
  }
}

const fetchCloud115List = async () => {
  try {
    const response = await getCloud115List()
    const apiData = response.data.data
    cloud115List.value = Array.isArray(apiData) ? apiData : (apiData?.data || [])
  } catch (error) {
    console.error('[MediaSourceList] 获取115账号列表失败:', error)
    const errorMsg = error.response?.data?.error || error.message || '获取115账号列表失败'
    message.error(errorMsg)
  }
}

/**
 * 加载 Emby 媒体库列表
 * 静默加载，失败时不阻塞媒体源编辑
 */
const loadEmbyLibraries = async () => {
  try {
    const response = await getEmbyLibraries()
    const apiData = response.data.data
    embyLibraries.value = apiData?.data || []
  } catch (_error) {
    embyLibraries.value = []
  }
}

const handleAdd = async () => {
  ;(await withFormDialog())?.openCreate()
  loadEmbyLibraries()
}

const handleEdit = async (row) => {
  ;(await withFormDialog())?.openEdit(row)
  loadEmbyLibraries()
}

const handleSaved = () => {
  fetchMediaSources()
}

const handleDelete = (row) => {
  const outputCount = strmCounts.value[row.id] || 0
  showConfirmDialog(
    outputCount ? `确定要删除这个媒体源吗？它下面的 ${outputCount} 个 STRM 输出会保留为“未关联媒体源”，照常生成。` : '确定要删除这个媒体源吗？',
    '删除确认',
    {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning'
    }
  ).then(async () => {
    try {
      await deleteMediaSource(row.id)
      message.success('删除成功')
      fetchMediaSources()
      fetchStrmCounts()
    } catch (error) {
      console.error('[MediaSourceList] 删除媒体源失败:', error)
      const errorMsg = error.response?.data?.error || error.message || '删除失败'
      message.error(errorMsg)
    }
  }).catch(() => {})
}

onMounted(() => {
  window.addEventListener('strm-outputs-changed', fetchStrmCounts)
  fetchMediaSources()
  fetchCloud115List()
  fetchStrmCounts()
})

onUnmounted(() => {
  window.removeEventListener('strm-outputs-changed', fetchStrmCounts)
})

</script>
