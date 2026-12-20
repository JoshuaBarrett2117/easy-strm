<template>
  <div class="movie-detail-shell">
    <header
      class="tv-hero movie-hero"
      :style="item && poster(item) ? { '--tv-backdrop': `url(${poster(item)})` } : undefined"
    >
      <button class="tv-close" type="button" aria-label="关闭" @click="emit('close')">×</button>
      <div class="tv-hero-content">
        <div class="tv-kicker">
          电影<span v-if="item?.tmdb_id"> · TMDB {{ item.tmdb_id }}</span>
        </div>
        <h2>{{ item?.title || '未知电影' }}</h2>
        <p class="tv-meta">
          {{ item?.year || '年份未知' }} ·
          {{ item?.rating == null ? '暂无评分' : Number(item.rating).toFixed(1) + ' 分' }}
        </p>
      </div>
      <div class="tv-stat-list">
        <span
          ><b>{{ item?.source_count || 0 }}</b
          >分享来源</span
        >
        <span
          ><b>{{ item?.file_count || sourceTotal || 0 }}</b
          >文件</span
        >
        <span
          ><b>{{ item?.available ? '可用' : '失效' }}</b
          >资源状态</span
        >
      </div>
    </header>
    <section class="movie-source-content">
      <div class="movie-source-header">
        <div>
          <h3>分享文件</h3>
          <p>共 {{ sourceTotal }} 个可以关联的分享文件</p>
        </div>
        <n-tag :type="item?.available ? 'success' : 'error'">{{
          item?.available ? '存在有效分享' : '全部分享已失效'
        }}</n-tag>
      </div>
      <n-spin :show="sourceLoading">
        <n-alert v-if="sourceError" type="error"
          >{{ sourceError }} <n-button text @click="loadSources">重试</n-button></n-alert
        >
        <div class="movie-source-grid">
          <article v-for="row in sources" :key="row.id" class="movie-source-card">
            <div class="episode-file-top">
              <strong>🔗 {{ row.name || '未命名分享' }}</strong
              ><n-tag :type="fileStatus(row).type">{{ fileStatus(row).label }}</n-tag>
            </div>
            <p class="movie-file-name">
              {{ row.file_name }}<span v-if="row.file_size"> · {{ formatSize(row.file_size) }}</span>
            </p>
            <a :href="safeURL(row.url)" target="_blank" rel="noreferrer">{{ row.url }}</a>
            <div class="episode-file-actions">
              <span>{{ row.password ? `提取码 ${row.password}` : '无提取码' }}</span
              ><n-button
                text
                size="small"
                @click="emit('open-share', row.share_id, row.id)"
                >查看该分享 →</n-button
              >
            </div>
            <n-button size="small" type="primary" secondary :loading="movieEmbyLoading" @click="openMovieEmby">打开 Emby 播放</n-button>
          </article>
        </div>
        <n-empty v-if="!sourceLoading && !sources.length && !sourceError" description="暂无来源" />
      </n-spin>
      <n-pagination
        v-model:page="sourcePage"
        :page-size="20"
        :item-count="sourceTotal"
        :disabled="sourceLoading"
      />
    </section>
  </div>
</template>
<script setup>
// 分享资源库 · 电影详情：分页列出可关联的分享文件，可打开 Emby 播放。
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NAlert, NButton, NEmpty, NPagination, NSpin, NTag, useMessage } from 'naive-ui'
import { getEmbyPlaybackLinks, getLibrarySources } from '../../utils/api/share-library'
import { fileStatus, formatSize, poster, safeURL } from '../../utils/shareLibraryFormat'
import './share-library-detail.css'

const props = defineProps({ item: { type: Object, required: true } })
const emit = defineEmits(['close', 'open-share'])
const message = useMessage()
const sources = ref([]),
  sourcePage = ref(1),
  sourceTotal = ref(0),
  sourceLoading = ref(false),
  sourceError = ref(''),
  movieEmbyLoading = ref(false)
let revision = 0, disposed = false

const loadSources = async () => {
  const v = ++revision
  sourceLoading.value = true
  sourceError.value = ''
  try {
    const r = await getLibrarySources({ work_key: props.item.work_key, page: sourcePage.value, page_size: 20 })
    if (disposed || v !== revision) return
    sources.value = r.data.data.data
    sourceTotal.value = r.data.data.total
  } catch (e) {
    if (v === revision) sourceError.value = e.message
  } finally {
    if (v === revision) sourceLoading.value = false
  }
}
const openMovieEmby = async () => {
  if (movieEmbyLoading.value) return
  movieEmbyLoading.value = true
  const playbackWindow = window.open('about:blank', '_blank')
  if (!playbackWindow) { movieEmbyLoading.value = false; message.warning('浏览器拦截了播放窗口，请允许本站弹出窗口后重试'); return }
  playbackWindow.opener = null
  try {
    const response = await getEmbyPlaybackLinks({ media_type: 'movie', title: props.item.title, tmdb_id: props.item.tmdb_id })
    const links = response.data?.data?.data || response.data?.data || []
    if (!links.length) { playbackWindow.close(); message.warning('Emby 中未找到对应电影，请确认电影已入库并正确识别'); return }
    playbackWindow.location.replace(new URL(links[0].url).href)
  } catch (error) { playbackWindow.close(); message.error(error.response?.data?.message || error.response?.data?.error || '查询 Emby 播放地址失败') }
  finally { movieEmbyLoading.value = false }
}
watch(sourcePage, loadSources)
onMounted(loadSources)
onBeforeUnmount(() => { disposed = true; revision++ })
</script>
