<!--
  分享目录树：按目录懒加载已同步的分享文件（GET /media/share-records/:id/tree），
  可按 revealFileId / revealPath 自动展开到目标目录、加载到目标文件并滚动高亮（GET .../tree/reveal）。
-->
<template>
  <div ref="rootRef" class="share-tree-browser" data-testid="share-tree-browser">
    <div class="share-tree-toolbar">
      <span class="share-tree-location" :title="locationText">{{ locationText }}</span>
      <n-button size="tiny" quaternary :loading="rootLoading" @click="reload">刷新</n-button>
    </div>
    <n-alert v-if="error" type="error" class="share-tree-alert" :show-icon="false">
      {{ error }} <n-button text type="primary" @click="reload">重试</n-button>
    </n-alert>
    <n-alert v-if="revealWarning" type="warning" class="share-tree-alert" :show-icon="false">{{ revealWarning }}</n-alert>
    <n-spin :show="rootLoading || revealing">
      <n-tree
        v-if="treeData.length"
        ref="treeRef"
        block-line
        :virtual-scroll="virtual"
        class="share-tree"
        :style="{ height }"
        :data="treeData"
        :expanded-keys="expandedKeys"
        :selected-keys="selectedKeys"
        :on-load="onLoad"
        :render-prefix="renderPrefix"
        :render-label="renderLabel"
        :render-suffix="renderSuffix"
        :node-props="nodeProps"
        @update:expanded-keys="expandedKeys = $event"
        @update:selected-keys="onSelect"
      />
      <n-empty v-else-if="!rootLoading && !error" class="share-tree-empty" description="该分享还没有同步的文件" />
    </n-spin>
  </div>
</template>

<script setup>
import { computed, h, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { NAlert, NButton, NEmpty, NIcon, NSpin, NTag, NTree } from 'naive-ui'
import { DocumentOutline, EllipsisHorizontal, FolderOutline } from '@vicons/ionicons5'
import { getShareTree, revealShareTree } from '../../utils/api/media'
import { errorText, formatSize } from '../../utils/shareLibraryFormat'
import { SHARE_TREE_PAGE_SIZE, buildShareTreeNodes, dirKey, fileKey, revealPageSize, shareTreeMediaText, shareTreeStatus } from '../../utils/shareTree'

const props = defineProps({
  shareId: { type: Number, required: true },
  revealFileId: { type: Number, default: 0 },
  revealPath: { type: String, default: '' },
  height: { type: String, default: '60vh' },
  // 虚拟滚动：大目录（上千文件）只渲染可见行；测试环境（无布局）可关闭
  virtual: { type: Boolean, default: true }
})
const emit = defineEmits(['revealed'])

// 状态
const rootRef = ref(null)
const treeRef = ref(null)
const treeData = ref([])
const expandedKeys = ref([])
const selectedKeys = ref([])
const targetKey = ref('')
const rootLoading = ref(false)
const revealing = ref(false)
const error = ref('')
const revealWarning = ref('')
let controller = new AbortController()
let generation = 0

// 派生状态
const locationText = computed(() => {
  const key = selectedKeys.value[0] || ''
  const node = key ? findNodeByKey(key) : null
  if (node?.kind === 'file') return `/${node.file.path}`
  if (node?.kind === 'dir') return `/${node.dir.path}/`
  return '/（分享根目录）'
})

// 节点查找：按路径逐级在已加载的 children 中查找（返回响应式节点，修改 children 会驱动树更新）
const findDirNode = (path) => {
  if (!path) return null
  let list = treeData.value
  let node = null
  const parts = path.split('/')
  for (let i = 0; i < parts.length; i++) {
    node = (list || []).find(item => item.key === dirKey(parts.slice(0, i + 1).join('/')))
    if (!node) return undefined
    list = node.children
  }
  return node
}
const childrenOf = (path) => (path ? findDirNode(path)?.children : treeData.value)
const setChildren = (path, nodes) => {
  if (!path) treeData.value = nodes
  else {
    const node = findDirNode(path)
    if (node) node.children = nodes
  }
}
function findNodeByKey (key, list = treeData.value) {
  for (const node of list || []) {
    if (node.key === key) return node
    const found = node.children ? findNodeByKey(key, node.children) : null
    if (found) return found
  }
  return null
}

// 行为
const fetchPage = async (path, offset, limit) => {
  const response = await getShareTree(props.shareId, { path, offset, limit }, controller.signal)
  return response.data?.data || response.data || {}
}

const loadDir = async (path, limit = SHARE_TREE_PAGE_SIZE) => {
  const page = await fetchPage(path, 0, limit)
  setChildren(path, buildShareTreeNodes(page))
}

const loadMore = async (node) => {
  if (node.loading) return
  node.loading = true
  try {
    const page = await fetchPage(node.dirPath, node.offset, SHARE_TREE_PAGE_SIZE)
    const current = (childrenOf(node.dirPath) || []).filter(item => item.kind !== 'more' && item.kind !== 'note')
    const loaded = node.offset + (page.files || []).length
    const appended = buildShareTreeNodes({ ...page, dirs: [], dir_total: 0 }, loaded)
    const note = (childrenOf(node.dirPath) || []).filter(item => item.kind === 'note')
    setChildren(node.dirPath, [...current, ...appended, ...note])
  } catch (e) {
    error.value = `加载更多失败：${errorText(e)}`
  } finally {
    node.loading = false
  }
}

const onLoad = async (node) => {
  if (node.kind !== 'dir') return
  try {
    await loadDir(node.dir.path)
  } catch (e) {
    error.value = `目录加载失败：${errorText(e)}`
    throw e
  }
}

const nextFrame = () => new Promise(resolve => (typeof requestAnimationFrame === 'function' ? requestAnimationFrame(() => resolve()) : setTimeout(resolve, 0)))
// 先让虚拟列表把目标行渲染出来，再把它移到可视区中部，避免停在边缘
const scrollToKey = async (key) => {
  await nextTick()
  try {
    if (props.virtual) {
      treeRef.value?.scrollTo?.({ key })
      await nextFrame()
    }
    const el = rootRef.value?.querySelector(`[data-tree-key="${CSS.escape(key)}"]`)
    const container = el?.closest('.v-vl')
    if (el && container) {
      const offset = el.getBoundingClientRect().top - container.getBoundingClientRect().top
      container.scrollTop += offset - container.clientHeight / 2 + el.offsetHeight / 2
    } else el?.scrollIntoView?.({ block: 'center' })
  } catch {
    /* 滚动失败不影响定位结果，节点仍会高亮 */
  }
}

/** 展开到目标目录并（定位文件时）一直加载到文件出现，再高亮滚动。 */
const reveal = async (current) => {
  if (!props.revealFileId && !props.revealPath) return
  revealing.value = true
  revealWarning.value = ''
  try {
    const params = props.revealFileId ? { file_id: props.revealFileId } : { path: props.revealPath }
    const response = await revealShareTree(props.shareId, params, controller.signal)
    if (current !== generation) return
    const target = response.data?.data || response.data || {}
    const ancestors = target.ancestors || []
    const fileLimit = target.file_id ? revealPageSize(target.file_index) : SHARE_TREE_PAGE_SIZE
    if (!ancestors.length && target.file_id && (target.file_index || 0) >= SHARE_TREE_PAGE_SIZE) await loadDir('', fileLimit)
    const expanded = new Set(expandedKeys.value)
    for (let i = 0; i < ancestors.length; i++) {
      const node = findDirNode(ancestors[i])
      if (!node) {
        revealWarning.value = `目录 /${ancestors[i]} 已不在该分享中，可能已重新同步`
        return
      }
      if (!node.children) await loadDir(ancestors[i], i === ancestors.length - 1 ? fileLimit : SHARE_TREE_PAGE_SIZE)
      if (current !== generation) return
      expanded.add(node.key)
    }
    expandedKeys.value = [...expanded]
    let key = target.file_id ? fileKey(target.file_id) : (ancestors.length ? dirKey(ancestors[ancestors.length - 1]) : '')
    if (target.file_id) {
      for (let guard = 0; guard < 50 && !findNodeByKey(key); guard++) {
        const more = (childrenOf(target.dir) || []).find(item => item.kind === 'more')
        if (!more) break
        await loadMore(more)
        if (current !== generation) return
      }
      if (!findNodeByKey(key)) {
        revealWarning.value = '目标文件已不在该分享中，可能已重新同步'
        key = ancestors.length ? dirKey(ancestors[ancestors.length - 1]) : ''
      }
    }
    if (key) {
      targetKey.value = key
      selectedKeys.value = [key]
      await scrollToKey(key)
      emit('revealed', target)
    }
  } catch (e) {
    if (current === generation && e?.name !== 'CanceledError') revealWarning.value = `定位失败：${errorText(e)}`
  } finally {
    if (current === generation) revealing.value = false
  }
}

const reload = async () => {
  controller.abort()
  controller = new AbortController()
  const current = ++generation
  error.value = ''
  revealWarning.value = ''
  treeData.value = []
  expandedKeys.value = []
  selectedKeys.value = []
  targetKey.value = ''
  rootLoading.value = true
  try {
    const page = await fetchPage('', 0, SHARE_TREE_PAGE_SIZE)
    if (current !== generation) return
    treeData.value = buildShareTreeNodes(page)
  } catch (e) {
    if (current === generation && e?.name !== 'CanceledError') error.value = `目录加载失败：${errorText(e)}`
    return
  } finally {
    if (current === generation) rootLoading.value = false
  }
  await reveal(current)
}

// 渲染
const iconFor = (kind) => (kind === 'dir' ? FolderOutline : kind === 'file' ? DocumentOutline : EllipsisHorizontal)
const renderPrefix = ({ option }) => h(NIcon, { class: `share-tree-icon share-tree-icon--${option.kind}`, size: 16 }, { default: () => h(iconFor(option.kind)) })
const renderLabel = ({ option }) => h('span', { class: ['share-tree-label', `share-tree-label--${option.kind}`], title: option.kind === 'file' ? option.file.path : option.label }, option.label)
const renderSuffix = ({ option }) => {
  if (option.kind === 'dir') {
    return h('span', { class: 'share-tree-meta' }, `${option.dir.file_count} 个文件 · ${formatSize(option.dir.total_size) || '0 B'}`)
  }
  if (option.kind !== 'file') return null
  const status = shareTreeStatus(option.file)
  const media = shareTreeMediaText(option.file)
  return h('span', { class: 'share-tree-meta' }, [
    media ? h('span', { class: 'share-tree-media', title: media }, media) : null,
    h('span', { class: 'share-tree-size' }, formatSize(option.file.file_size)),
    h(NTag, { size: 'small', type: status.type, bordered: false }, { default: () => status.label })
  ])
}
// n-tree 自己占用节点上的 data-key 与 onClick，这里用 data-tree-key 标记节点供定位滚动与测试使用
const nodeProps = ({ option }) => ({
  class: option.key === targetKey.value ? 'share-tree-node--target' : undefined,
  'data-tree-key': option.key
})
// 点击“加载更多”节点时加载下一页，不改变当前选中项
const onSelect = (keys, _options, meta) => {
  const node = meta?.node
  if (node?.kind === 'more') {
    void loadMore(node)
    return
  }
  if (node?.kind === 'note') return
  selectedKeys.value = keys
}

// 生命周期
watch(() => [props.shareId, props.revealFileId, props.revealPath], ([shareId], previous) => {
  if (previous && previous[0] === shareId && treeData.value.length) {
    const current = generation
    void reveal(current)
    return
  }
  void reload()
}, { immediate: true })
onBeforeUnmount(() => {
  generation++
  controller.abort()
})
defineExpose({ reload })
</script>

<style scoped>
.share-tree-browser { display: flex; flex-direction: column; gap: 8px; min-height: 0; }
.share-tree-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 10px; border: 1px solid var(--line); border-radius: 10px; background: var(--surface-muted); }
.share-tree-location { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--font-mono); font-size: 12px; color: var(--text-muted); }
.share-tree-alert { font-size: 12px; }
.share-tree { border: 1px solid var(--line); border-radius: 10px; padding: 4px 0; background: var(--surface-solid); }
.share-tree-empty { padding: 32px 0; }
.share-tree :deep(.n-tree-node-content) { min-width: 0; }
.share-tree :deep(.n-tree-node-content__text) { min-width: 0; overflow: hidden; }
.share-tree :deep(.n-tree-node-content__suffix) { flex-shrink: 0; max-width: 55%; overflow: hidden; }
.share-tree :deep(.share-tree-node--target) { background: var(--brand-soft); box-shadow: inset 3px 0 0 var(--brand); }
.share-tree :deep(.share-tree-node--target .share-tree-label) { color: var(--brand); font-weight: 600; }
:deep(.share-tree-icon--dir) { color: var(--folder); }
:deep(.share-tree-icon--file) { color: var(--kind-video); }
:deep(.share-tree-icon--more) { color: var(--text-subtle); }
:deep(.share-tree-label) { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text); }
:deep(.share-tree-label--more) { color: var(--brand); cursor: pointer; }
:deep(.share-tree-label--note) { color: var(--text-subtle); }
:deep(.share-tree-meta) { display: inline-flex; align-items: center; gap: 8px; font-size: 12px; color: var(--text-muted); white-space: nowrap; overflow: hidden; }
:deep(.share-tree-media) { overflow: hidden; text-overflow: ellipsis; max-width: 260px; color: var(--text-muted); }
:deep(.share-tree-size) { color: var(--text-subtle); font-variant-numeric: tabular-nums; }
</style>
