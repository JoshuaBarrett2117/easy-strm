<!--
  手动核对中心：处理自动识别失败和待识别的分享媒体。
  提效：打开即搜索、「保存并下一个」、键盘快捷键、按作品分组、批量核对、筛选写入 URL（?status=&share_id=&q=&page=&view=）。
-->
<template>
  <div class="space-y-4">
    <section class="surface-card space-y-3 rounded-2xl p-3 lg:p-4">
      <p class="text-xs text-slate-500 dark:text-slate-400">集中处理自动识别失败和待识别的分享媒体。选择 TMDB 候选并保存后，媒体会从核对队列移除。</p>
      <div class="flex flex-wrap items-center gap-2" data-testid="review-toolbar">
        <n-select v-model:value="status" class="w-full sm:w-[150px]" :options="statusOptions" @update:value="reload" />
        <n-select v-model:value="shareID" class="w-full sm:w-[220px]" filterable remote clearable :options="shareOptions" placeholder="筛选分享来源" @search="loadShares" @update:value="reload" />
        <n-input v-model:value="keyword" class="w-full sm:w-[300px]" clearable placeholder="搜索分享名称、文件路径或错误信息" @keyup.enter="reload" @clear="reload" />
        <n-button type="primary" :loading="loading" @click="reload">搜索</n-button>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-radio-group :value="view" size="small" data-testid="review-view" @update:value="setView">
          <n-radio-button value="file">按文件</n-radio-button>
          <n-radio-button value="group">按作品</n-radio-button>
        </n-radio-group>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <n-button v-if="checkedKeys.length" type="primary" secondary data-testid="review-batch" @click="openBatchReview">批量核对（已选 {{ checkedKeys.length }}）</n-button>
        <n-tooltip :disabled="aiReady">
          <template #trigger>
            <span><n-button type="info" secondary :disabled="!aiReady || aiStarting || !aiScopeCount" :loading="aiStarting" @click="openAIConfirm">AI 核对{{ checkedKeys.length ? `（已选 ${checkedKeys.length}）` : '' }}</n-button></span>
          </template>
          {{ aiReason }}
        </n-tooltip>
        <n-button v-if="!aiReady && aiConfigLoaded" text type="primary" size="small" data-testid="review-ai-config" @click="router.push({ path: '/dashboard/recognition', query: { tab: 'ai' } })">去「识别与命名 → AI 辅助识别」配置</n-button>
        <span class="text-xs text-slate-500 dark:text-slate-400">共 {{ total }} 条待核对媒体<template v-if="view === 'group'">，本页 {{ groups.length }} 部作品</template></span>
      </div>
      <n-alert v-if="aiTask" type="success" closable @close="aiTask=null">
        AI 核对任务已创建（{{ aiTask.total }} 项{{ aiTask.truncated ? '，超出部分请任务完成后再次发起' : '' }}），可在任务中心查看进度、取消或导出失败项。
        <n-button text type="primary" @click="router.push({ path: '/dashboard/tasks', query: { task_id: aiTask.task_id } })">任务中心</n-button>
      </n-alert>
    </section>

    <n-modal v-model:show="aiConfirmShow" preset="card" title="AI 核对" style="width: min(560px, 96vw)" :mask-closable="!aiStarting" :closable="!aiStarting">
      <n-space vertical>
        <div>将对<strong>{{ checkedKeys.length ? '选中的' : '当前筛选的全部' }} {{ aiScopeCount }} 条</strong>待核对媒体启动 AI 核对<span v-if="!checkedKeys.length && total > aiMaxItems">（共 {{ total }} 条，本次只处理前 {{ aiMaxItems }} 条）</span>。</div>
        <n-alert type="info">规则识别失败时会调用一次 AI 获取片名/年份建议，建议仍需通过 TMDB 标题、年份、类型与季集核验才会保存；有歧义或核验不通过的保持待核对，并在识别说明中记录 AI 建议与原因。</n-alert>
        <n-space justify="end">
          <n-button :disabled="aiStarting" @click="aiConfirmShow=false">取消</n-button>
          <n-button type="primary" :loading="aiStarting" @click="startAI">开始 AI 核对</n-button>
        </n-space>
      </n-space>
    </n-modal>

    <section class="surface-card rounded-2xl p-3 lg:p-4">
      <ResponsiveTable
        v-if="view === 'file'"
        :columns="columns"
        :data="items"
        :loading="loading"
        :pagination="pagination"
        remote
        :row-key="row => row.id"
        :checked-row-keys="checkedKeys"
        :scroll-x="900"
        @update:checked-row-keys="checkedKeys = $event"
        @update:page="changePage"
        @update:page-size="changePageSize"
      />
      <ResponsiveTable
        v-else
        :columns="groupColumns"
        :data="groups"
        :loading="loading"
        :pagination="pagination"
        remote
        :row-key="row => row.key"
        :scroll-x="900"
        data-testid="review-group-table"
        @update:page="changePage"
        @update:page-size="changePageSize"
      />
    </section>

    <n-modal :content-style="{maxHeight:'78vh',overflowY:'auto'}" v-model:show="reviewShow" preset="card" :title="reviewTitle" style="width: min(900px, 96vw)" :mask-closable="!saving" :closable="!saving">
      <n-space v-if="target" vertical>
        <n-alert v-if="batchRows.length > 1" type="info" data-testid="review-batch-note">
          批量核对 {{ batchRows.length }} 条：选中的候选会应用到全部 {{ batchRows.length }} 条。电视剧使用每个文件已解析的季集（当前文件用下方填写的），没有季集的文件会跳过。
        </n-alert>
        <n-descriptions bordered :column="1" size="small">
          <n-descriptions-item label="分享">{{ target.share_name }}</n-descriptions-item>
          <n-descriptions-item label="文件路径"><span class="break-all">{{ target.file_name }}</span></n-descriptions-item>
          <n-descriptions-item label="当前状态">{{ statusText(target.status) }}</n-descriptions-item>
          <n-descriptions-item label="识别说明">{{ target.error || target.result?.message || '暂无' }}</n-descriptions-item>
          <n-descriptions-item label="规则解析">{{ target.parsed_title || '标题未知' }} · {{ target.parsed_year || '年份未知' }} · {{ target.media_type || '类型未知' }}</n-descriptions-item>
        </n-descriptions>
        <n-form label-placement="top" :disabled="saving">
          <n-form-item label="片名"><n-input ref="keywordInput" v-model:value="form.keyword" placeholder="输入电影或剧集名称，回车搜索" @keyup.enter="search" /></n-form-item>
          <div class="flex flex-wrap gap-x-4">
            <n-form-item label="媒体类型"><n-select v-model:value="form.type" :options="typeOptions" class="w-[130px]" /></n-form-item>
            <n-form-item label="年份"><n-input-number v-model:value="form.year" :min="1800" :max="2200" placeholder="可选" /></n-form-item>
            <n-form-item label="数据源"><n-select v-model:value="form.source" :disabled="form.type === 'tv'" :options="sourceOptions" class="w-[130px]" /></n-form-item>
          </div>
          <div v-if="form.type === 'tv'" class="flex flex-wrap gap-x-4">
            <n-form-item label="季号"><n-input-number v-model:value="form.season" :min="0" :precision="0" /></n-form-item>
            <n-form-item label="集号"><n-input v-model:value="form.episodes" placeholder="例如 1,2；第 0 集填 0" class="w-[220px]" /></n-form-item>
          </div>
        </n-form>
        <n-space><n-button type="primary" :loading="searching" :disabled="saving" @click="search">搜索 TMDB</n-button><n-button :disabled="saving" @click="skip">跳过</n-button><n-button :disabled="saving" @click="reviewShow=false">取消</n-button></n-space>
        <n-empty v-if="searched && !searching && !candidates.length" description="没有匹配候选，请调整片名、年份或类型" />
        <n-list v-if="candidates.length" bordered data-testid="review-candidates">
          <n-list-item
            v-for="(candidate, index) in candidates"
            :key="`${candidate.media_type}-${candidate.tmdb_id}-${candidate.metadata_id}`"
            :class="index === activeIndex ? 'review-candidate-active' : ''"
            @mouseenter="activeIndex = index"
          >
            <n-thing :title="`${index < 9 ? index + 1 + '. ' : ''}${candidate.title}`" :description="`${candidate.original_title || '无原名'} · ${candidate.year || '年份未知'} · ${candidate.media_type === 'tv' ? '电视剧' : '电影'}`">
              <template #avatar><n-image v-if="candidate.poster_path" :src="candidate.poster_path" width="48" height="72" object-fit="cover" /></template>
              <template #action>
                <n-space size="small">
                  <n-button size="small" :disabled="saving" @click="selected=candidate">选择候选</n-button>
                  <n-button size="small" type="primary" :loading="saving && selected === candidate" :disabled="saving" @click="pickAndSave(candidate)">选用并保存下一个</n-button>
                </n-space>
              </template>
            </n-thing>
          </n-list-item>
        </n-list>
        <n-alert v-if="selected" type="info">确认将当前文件关联到 {{ selected.title }} · {{ selected.year }} · {{ selected.media_type }} · ID {{ selected.tmdb_id || selected.metadata_id }}<span v-if="form.type==='tv'"> · 第 {{ form.season }} 季 · 集号 {{ form.episodes }}</span></n-alert>
        <n-checkbox v-if="selected && form.type==='tv'" v-model:checked="applyToSeries" :disabled="saving">同步核对同一分享链接下同剧的其他季、集（只处理该剧目录及其同名合集目录内、与本文件或作品同名且季集可解析的待核对文件，不覆盖已识别或已手动核对的结果）<template v-if="batchRows.length > 1">；勾选时只提交当前文件、其余由同剧同步处理，取消勾选则逐条提交已选 {{ batchRows.length }} 条</template></n-checkbox>
        <n-space v-if="selected">
          <n-button type="primary" :loading="saving" data-testid="review-save-next" @click="save(selected, { next: true })">保存并下一个</n-button>
          <n-button :loading="saving" @click="save(selected)">保存核对结果</n-button>
        </n-space>
        <p class="text-xs text-[var(--text-subtle)]" data-testid="review-shortcuts">快捷键：↑/↓ 或数字键选择候选 · Enter 选用并保存下一个 · S 跳过 · / 编辑片名 · Esc 关闭</p>
      </n-space>
    </n-modal>
  </div>
</template>

<script setup>
import { computed, h, nextTick, onMounted, onBeforeUnmount, watch, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NCheckbox, NDescriptions, NDescriptionsItem, NEmpty, NForm, NFormItem, NImage, NInput, NInputNumber, NList, NListItem, NModal, NRadioButton, NRadioGroup, NSpace, NSelect, NThing, NTooltip, useMessage } from 'naive-ui'
import ResponsiveTable from '../../components/common/ResponsiveTable.vue'
import { aiIdentifyShareReview, getShareRecords, getShareReviewItems, manualIdentifyShareMedia, searchTmdb } from '../../utils/api/media'
import { getAIConfig } from '../../utils/api/ai'
import { episodeTextFor, parseEpisodeNumbers } from '../../utils/shareHub'
import { batchReviewPlan, episodeLabel, groupReviewItems, reviewFiltersFromQuery, reviewFiltersQuery } from '../../utils/shareReview'

const emit = defineEmits(['changed'])
const route = useRoute(), router = useRouter(), message = useMessage()
const initial = reviewFiltersFromQuery(route.query)
const shareID=ref(initial.shareID), shareOptions=ref([]), selected=ref(null)
let disposed=false
let loadVersion=0, searchVersion=0, shareVersion=0
const loadShares=async (keyword='')=>{ const version=++shareVersion; try { const r=await getShareRecords({keyword,page:1,page_size:100}); if(version===shareVersion) shareOptions.value=(r.data?.data?.data||[]).map(s=>({label:s.name,value:s.id})) } catch { message.error('分享来源加载失败') } }
const items = ref([]), total = ref(0), loading = ref(false), page = ref(initial.page), status = ref(initial.status), keyword = ref(initial.keyword), view = ref(initial.view)
const pagination = reactive({ page: initial.page, pageSize: initial.view === 'group' ? 100 : 20, pageSizes: [10, 20, 50, 100], showSizePicker: true, itemCount: 0 })
const reviewShow = ref(false), target = ref(null), searching = ref(false), saving = ref(false), searched = ref(false), candidates = ref([]), activeIndex = ref(0)
const batchRows = ref([])
const keywordInput = ref(null)
const applyToSeries = ref(true)
const form = reactive({ keyword: '', type: 'tv', source: 'tmdb', year: null, season: 1, episodes: '' })
const statusOptions = [{ label: '全部待核对', value: 'failed,pending' }, { label: '识别失败', value: 'failed' }, { label: '待识别', value: 'pending' }]
const typeOptions = [{ label: '电视剧', value: 'tv' }, { label: '电影', value: 'movie' }]
const sourceOptions = [{ label: 'TMDB', value: 'tmdb' }, { label: 'MetaTube', value: 'metatube' }]
const statusText = value => value === 'failed' ? '识别失败' : value === 'pending' ? '待识别' : value
const groups = computed(() => groupReviewItems(items.value))
const currentIndex = computed(() => items.value.findIndex(item => item.id === target.value?.id))
const reviewTitle = computed(() => {
  if (batchRows.value.length > 1) return `批量核对 · ${batchRows.value.length} 条`
  return currentIndex.value >= 0 ? `手动核对媒体 · 本页第 ${currentIndex.value + 1} / ${items.value.length} 条` : '手动核对媒体'
})

// 筛选、页码、视图写入 URL：刷新或分享链接后回到同一位置
const syncQuery = () => {
  const query = reviewFiltersQuery(route.query, { status: status.value, shareID: shareID.value, keyword: keyword.value.trim(), page: page.value, view: view.value })
  router.replace?.({ path: route.path, query })?.catch?.(() => {})
}

const load = async () => {
  const version=++loadVersion
  loading.value = true
  pagination.page=page.value
  try {
    const response = await getShareReviewItems({ page: page.value, page_size: pagination.pageSize, status: status.value, keyword: keyword.value, share_id: shareID.value || undefined })
    if(version!==loadVersion)return
    const payload = response.data?.data || {}
    items.value = payload.data || []; total.value = payload.total || 0; pagination.itemCount = total.value
    if(page.value>1 && !items.value.length && total.value){ page.value=Math.max(1,Math.ceil(total.value/pagination.pageSize)); return load() }
    syncQuery()
  } catch { message.error('加载核对队列失败') } finally { if(version===loadVersion) loading.value = false }
}
const reload = () => { page.value = 1; checkedKeys.value = []; load() }
const changePage = value => { page.value = value; load() }
const changePageSize = size => { pagination.pageSize = size; page.value = 1; load() }
// 按作品分组时每页取 100 条，让同一部剧的文件尽量落在同一页
const setView = value => {
  view.value = value
  checkedKeys.value = []
  pagination.pageSize = value === 'group' ? 100 : 20
  page.value = 1
  load()
}

// AI 核对：选中项优先，否则按当前筛选取全部（后端单次最多 aiMaxItems 条）；AI 未启用或配置不完整时禁用。
const aiMaxItems = 1000
const checkedKeys = ref([]), aiReady = ref(false), aiConfigLoaded = ref(false), aiReason = ref('正在读取 AI 配置…'), aiConfirmShow = ref(false), aiStarting = ref(false), aiTask = ref(null)
const aiScopeCount = computed(() => checkedKeys.value.length || Math.min(total.value, aiMaxItems))
const loadAIConfig = async () => {
  try {
    const cfg = (await getAIConfig()).data?.data || {}
    aiReady.value = !!(cfg.enabled && cfg.model && cfg.base_url)
    aiReason.value = aiReady.value ? '' : (cfg.enabled ? 'AI 辅助识别配置不完整（缺少接口地址或模型），请先在「识别与命名 → AI 辅助识别」中完善' : 'AI 辅助识别未启用，请先在「识别与命名 → AI 辅助识别」中开启')
  } catch { aiReady.value = false; aiReason.value = '无法读取 AI 配置' } finally { aiConfigLoaded.value = true }
}
const openAIConfirm = () => { if (aiReady.value && aiScopeCount.value) aiConfirmShow.value = true }
const startAI = async () => {
  if (aiStarting.value) return
  aiStarting.value = true
  const payload = checkedKeys.value.length ? { ids: [...checkedKeys.value] } : { status: status.value, keyword: keyword.value, share_id: shareID.value || 0 }
  try {
    const data = (await aiIdentifyShareReview(payload)).data?.data || {}
    aiTask.value = { task_id: data.task_id, total: data.total || 0, truncated: !!data.truncated }
    aiConfirmShow.value = false; checkedKeys.value = []
    message.success(`AI 核对任务已创建，共 ${data.total || 0} 项`)
  } catch (error) { message.error(error.response?.data?.error || error.response?.data?.message || 'AI 核对任务创建失败') } finally { aiStarting.value = false }
}

const openReview = (item, rows = [item]) => {
  applyToSeries.value = true
  batchRows.value = rows
  searchVersion++; searching.value=false; selected.value=null; target.value = item; candidates.value = []; searched.value = false; activeIndex.value = 0; reviewShow.value = true
  form.keyword = item.result?.title || item.result?.original_title || item.parsed_title || item.file_name.split(/[\\/]/).pop().replace(/\.[^.]+$/, '')
  form.type = ['movie','tv'].includes(item.result?.media_type) ? item.result.media_type : (item.media_type==='tv'?'tv':'movie'); form.source = item.metadata_source === 'metatube' ? 'metatube' : 'tmdb'; form.year = item.result?.year || item.parsed_year || null
  form.season = item.episodes?.[0]?.season_number ?? item.result?.season_number ?? 1; form.episodes = episodeTextFor(item)
  // 打开即搜索：表单已按解析结果预填
  nextTick(() => { if (reviewShow.value && target.value === item) search() })
}
const openBatchReview = () => {
  const rows = items.value.filter(item => checkedKeys.value.includes(item.id))
  if (!rows.length) return
  openReview(rows[0], rows)
}
const search = async () => {
  if (!form.keyword.trim() || searching.value) return
  const version=++searchVersion
  searching.value = true; candidates.value = []; selected.value=null; activeIndex.value = 0
  try { const response = await searchTmdb({ keyword: form.keyword.trim(), year: form.year || undefined, type: form.type, metadata_source: form.type === 'tv' ? 'tmdb' : form.source }); if(version!==searchVersion)return; candidates.value = response.data?.data?.data || []; searched.value = true }
  catch { message.error('TMDB 搜索失败') } finally { if(version===searchVersion) searching.value = false }
}

// 保存后自动打开本页下一条（已保存的条目会从队列移除，原位置即是下一条）
const openNextAfter = (index, savedIDs) => {
  const rest = items.value.filter(item => !savedIDs.has(item.id))
  if (!rest.length) { reviewShow.value = false; message.info(total.value ? '本页已核对完，继续下一页' : '核对队列已清空'); return }
  openReview(rest[Math.min(Math.max(index, 0), rest.length - 1)])
}

const submitOne = (row, candidate, episodes, series) => manualIdentifyShareMedia(row.id, { ...row, result: candidate, apply_to_series: series, episodes })

const save = async (candidate, { next = false } = {}) => {
  if(saving.value)return
  const parsedEpisodes = parseEpisodeNumbers(form.episodes)
  if(form.type==='tv' && !parsedEpisodes.valid){ message.error('集号必须为非负整数（第 0 集填 0），多个用逗号分隔'); return }
  const episodes = form.type === 'tv' ? parsedEpisodes.episodes : []
  if (form.type === 'tv' && (!Number.isInteger(form.season) || form.season < 0 || !episodes.length)) { message.error('电视剧必须填写有效的季号和集号'); return }
  const index = currentIndex.value
  const series = form.type === 'tv' && applyToSeries.value
  const batch = batchRows.value.length > 1 && !series
  saving.value = true
  const savedIDs = new Set()
  try {
    if (batch) {
      const { plan, skipped } = batchReviewPlan(batchRows.value, { type: form.type, season: form.season, episodes })
      let ok = 0, failed = 0
      for (const entry of plan) {
        try { await submitOne(entry.row, candidate, entry.episodes, false); ok += 1; savedIDs.add(entry.row.id) } catch { failed += 1 }
      }
      const parts = [`已核对 ${ok} 个文件`]
      if (skipped.length) parts.push(`${skipped.length} 个没有季集已跳过`)
      if (failed) parts.push(`${failed} 个失败`)
      if (failed || skipped.length) message.warning(parts.join('，')); else message.success(parts[0])
      checkedKeys.value = checkedKeys.value.filter(id => !savedIDs.has(id))
    } else {
      const response = await submitOne(target.value, candidate, episodes.map(v => ({ season_number: form.season, episode_number: v })), series)
      savedIDs.add(target.value.id)
      const count = response.data?.data?.identified_count || 1
      message.success(count > 1 ? `已核对 ${count} 个文件（含同剧其他季集 ${count - 1} 个）` : (series ? '已核对 1 个文件，未找到可同步的同剧其他季集' : '已核对 1 个文件'))
    }
    emit('changed')
    const wasBatch = batchRows.value.length > 1
    await load()
    if (next && !wasBatch) openNextAfter(index, savedIDs)
    else reviewShow.value = false
  }
  catch (error) { message.error(error.response?.data?.error || error.response?.data?.message || '保存核对结果失败') } finally { saving.value = false }
}
const pickAndSave = candidate => { selected.value = candidate; return save(candidate, { next: true }) }

// 跳过：本页下一条；本页最后一条时翻到下一页第一条
const skip = async () => {
  if (saving.value || batchRows.value.length > 1) { reviewShow.value = false; return }
  const index = currentIndex.value
  if (index >= 0 && index + 1 < items.value.length) { openReview(items.value[index + 1]); return }
  if (page.value * pagination.pageSize < total.value) {
    page.value += 1
    await load()
    if (items.value.length) { openReview(items.value[0]); return }
  }
  reviewShow.value = false
  message.info('已经是最后一条')
}

// 键盘快捷键：只在核对弹窗打开、焦点不在输入框/按钮上时生效
const isTypingTarget = el => !!el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))
const onKeydown = event => {
  if (!reviewShow.value || saving.value || event.ctrlKey || event.metaKey || event.altKey) return
  const el = event.target
  if (isTypingTarget(el)) return
  const list = candidates.value
  if (event.key === 'ArrowDown' && list.length) { event.preventDefault(); activeIndex.value = (activeIndex.value + 1) % list.length }
  else if (event.key === 'ArrowUp' && list.length) { event.preventDefault(); activeIndex.value = (activeIndex.value - 1 + list.length) % list.length }
  else if (/^[1-9]$/.test(event.key) && Number(event.key) <= list.length) { event.preventDefault(); activeIndex.value = Number(event.key) - 1; selected.value = list[activeIndex.value] }
  else if (event.key === 'Enter' && el?.tagName !== 'BUTTON') {
    const candidate = selected.value || list[activeIndex.value]
    if (candidate) { event.preventDefault(); pickAndSave(candidate) }
  }
  else if (event.key === 's' || event.key === 'S') { event.preventDefault(); skip() }
  else if (event.key === '/') { event.preventDefault(); keywordInput.value?.focus?.() }
}

const columns = [
  { type: 'selection' },
  { title: '文件路径', key: 'file_name', mobileTitle: true, ellipsis: { tooltip: true } },
  { title: '分享', key: 'share_name', width: 160, ellipsis: { tooltip: true } },
  { title: '状态', key: 'status', width: 96, render: row => h('span', { class: row.status === 'failed' ? 'text-red-600 dark:text-red-400' : 'text-amber-600 dark:text-amber-400' }, `${row.status === 'failed' ? '✕ ' : '… '}${statusText(row.status)}`) },
  { title: '识别说明', render: row => row.error || row.result?.message || '待识别', ellipsis: { tooltip: true } },
  { title: '季集', width: 120, render: row => episodeLabel(row) || '—' },
  { title: '操作', key: 'actions', width: 80, render: row => h(NButton, { type: 'primary', size: 'small', onClick: () => openReview(row) }, { default: () => '核对' }) }
]
const groupColumns = [
  { title: '作品', key: 'title', mobileTitle: true, render: row => h('div', { class: 'min-w-0' }, [h('div', { class: 'font-semibold' }, row.title), h('div', { class: 'break-all text-xs text-[var(--text-subtle)]' }, row.directory || '—')]) },
  { title: '分享', key: 'share_name', width: 160, ellipsis: { tooltip: true } },
  { title: '文件数', key: 'count', width: 90, render: row => `${row.count}${row.failed ? `（失败 ${row.failed}）` : ''}` },
  { title: '季集', key: 'episodeRange', width: 180, render: row => row.episodeRange || '—' },
  { title: '操作', key: 'actions', width: 200, render: row => h('div', { class: 'flex flex-wrap gap-2' }, [
    h(NButton, { type: 'primary', size: 'small', onClick: () => openReview(row.items[0], row.items) }, { default: () => `核对整组（${row.count}）` }),
    h(NButton, { size: 'small', onClick: () => { view.value = 'file'; checkedKeys.value = row.items.map(item => item.id); pagination.pageSize = 100; syncQuery() } }, { default: () => '查看文件' })
  ]) }
]
watch(()=>[form.keyword,form.type,form.source,form.year],()=>{searchVersion++; searching.value=false; candidates.value=[]; selected.value=null; searched.value=false})
watch(reviewShow,(open)=>{searchVersion++; searching.value=false; if (!open) batchRows.value = []})
onBeforeUnmount(()=>{disposed=true;loadVersion++;searchVersion++;shareVersion++;window.removeEventListener('keydown', onKeydown)})
onMounted(async()=>{
  window.addEventListener('keydown', onKeydown)
  await Promise.all([load(),loadShares(),loadAIConfig()])
  if(!disposed && route.query.media_id){ try {const r=await getShareReviewItems({media_id:route.query.media_id,page:1,page_size:1});const item=r.data?.data?.data?.[0];if(disposed)return;if(item)openReview(item);else message.info('该媒体已处理或不在待核对队列中')}catch{message.error('目标媒体加载失败')} }
})
</script>

<style scoped>
:deep(.review-candidate-active) {
  background: rgba(99, 102, 241, 0.08);
  box-shadow: inset 3px 0 0 rgb(99, 102, 241);
}
</style>
