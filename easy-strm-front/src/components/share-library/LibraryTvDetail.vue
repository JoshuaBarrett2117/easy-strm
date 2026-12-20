<template>
  <div class="tv-detail-shell">
    <header
      class="tv-hero"
      :style="item && poster(item) ? { '--tv-backdrop': `url(${poster(item)})` } : undefined"
    >
      <button class="tv-close" type="button" aria-label="关闭" @click="emit('close')">×</button>
      <div class="tv-hero-content">
        <div class="tv-kicker">
          电视剧<span v-if="item?.tmdb_id"> · TMDB {{ item.tmdb_id }}</span>
        </div>
        <h2>{{ tvDetail?.title || item?.title || '未知剧集' }}</h2>
        <p class="tv-meta">
          {{ item?.year || '年份未知' }} · {{ tvDetail?.seasons?.length || 0 }} 季 · {{ tvEpisodeTotal }} 集 ·
          {{ item?.rating == null ? '暂无评分' : Number(item.rating).toFixed(1) + ' 分' }}
        </p>
        <p v-if="tvDetail?.overview" class="tv-description">{{ tvDetail.overview }}</p>
      </div>
      <div class="tv-stat-list">
        <span
          ><b>{{ tvDetail?.seasons?.length || 0 }}</b
          >季</span
        ><span
          ><b>{{ tvEpisodeTotal }}</b
          >集</span
        ><span
          ><b>{{ tvMatchedEpisodeTotal }}</b
          >已关联</span
        ><span
          ><b>{{ tvCoverage }}%</b>覆盖率</span
        >
      </div>
    </header>
    <n-spin :show="tvLoading">
      <n-alert v-if="tvError" type="error"
        >{{ tvError }} <n-button text @click="loadTVDetail">重试</n-button></n-alert
      >
      <template v-if="tvDetail">
        <n-alert v-if="tvDetail.warning" type="warning" class="tv-warning">{{ tvDetail.warning }}</n-alert>
        <div class="tv-detail-body">
          <aside class="season-sidebar">
            <div class="season-sidebar-title">季列表</div>
            <button
              v-for="season in tvDetail.seasons"
              :key="season.season_number"
              type="button"
              class="season-nav-item"
              :class="{ active: activeSeason === season.season_number }"
              @click="selectSeason(season.season_number)"
            >
              <strong>{{ season.name || seasonLabel(season.season_number) }}</strong>
              <small
                >{{ season.matched_episode_count }} / {{ season.episode_count }} 集 ·
                {{ season.file_count }} 文件</small
              >
              <i
                ><em
                  :style="{
                    width: `${season.episode_count ? Math.min(100, (season.matched_episode_count / season.episode_count) * 100) : 0}%`,
                  }"
              /></i>
            </button>
          </aside>
          <section class="season-content">
            <n-alert v-if="activeSeason != null && tvSeasonErrors[activeSeason]" type="error"
              >{{ tvSeasonErrors[activeSeason] }}
              <n-button text @click="loadTVSeason(activeSeason, true)">重试</n-button></n-alert
            >
            <n-spin :show="activeSeason != null && Boolean(tvSeasonLoading[activeSeason])">
              <template v-if="activeSeason != null && tvSeasons[activeSeason]">
                <div class="season-content-header">
                  <div>
                    <h3>{{ tvSeasons[activeSeason].name || seasonLabel(activeSeason) }}</h3>
                    <p>
                      {{ tvSeasons[activeSeason].air_date || '播出日期未知' }} · 已关联
                      {{ seasonStat(activeSeason).matched_episode_count }} 集 /
                      {{ seasonStat(activeSeason).file_count }} 个文件
                    </p>
                  </div>
                  <div class="season-filters">
                    <span class="selected">全部 {{ tvSeasons[activeSeason].episodes.length }}</span
                    ><span>有资源 {{ seasonMatched(activeSeason) }}</span
                    ><span
                      >缺集
                      {{
                        Math.max(0, tvSeasons[activeSeason].episodes.length - seasonMatched(activeSeason))
                      }}</span
                    >
                  </div>
                </div>
                <n-alert v-if="tvSeasons[activeSeason].warning" type="warning" class="tv-warning">{{
                  tvSeasons[activeSeason].warning
                }}</n-alert>
                <article
                  v-for="episode in tvSeasons[activeSeason].episodes"
                  :key="episode.episode_number"
                  class="episode-row"
                >
                  <header class="episode-heading">
                    <div class="episode-visual">
                      <img
                        v-if="episodeImage(episode) && !failed[episodeImage(episode)]"
                        :src="imageRetry.src(episodeImage(episode))"
                        :alt="episode.name || `第 ${episode.episode_number} 集`"
                        loading="lazy"
                        @error="imageRetry.bump(episodeImage(episode))"
                      />
                      <span v-else>暂无剧照</span>
                      <b>E{{ padEpisode(episode.episode_number) }}</b>
                    </div>
                    <div class="episode-main">
                      <strong>{{ episode.name || '未命名' }}</strong>
                      <p v-if="episode.overview" class="episode-overview">{{ episode.overview }}</p>
                    </div>
                    <small
                      >{{ episode.air_date || '播出日期未知'
                      }}<template v-if="episode.runtime"> · {{ episode.runtime }} 分钟</template
                      ><n-tag :type="episode.files.length ? 'success' : 'default'">{{
                        episode.files.length ? `${episode.files.length} 个关联文件` : '暂无关联文件'
                      }}</n-tag></small
                    >
                  </header>
                  <n-empty v-if="!episode.files.length" size="small" description="暂无关联分享文件" />
                  <div v-else class="episode-file-grid">
                    <div v-for="file in episode.files" :key="file.id" class="episode-file">
                      <div>
                        <strong>🔗 {{ file.name || '未命名分享' }}</strong
                        ><n-tag :type="fileStatus(file).type">{{ fileStatus(file).label }}</n-tag>
                      </div>
                      <p>
                        {{ file.file_name }}<span v-if="file.file_size"> · {{ formatSize(file.file_size) }}</span>
                      </p>
                      <div class="episode-file-actions">
                        <span>{{ file.password ? `提取码 ${file.password}` : '无提取码' }}</span
                        ><n-button
                          text
                          size="small"
                          @click="emit('open-share', file.share_id, file.id)"
                          >查看该分享 →</n-button
                        >
                      </div>
                      <n-button size="small" type="primary" secondary :loading="Boolean(embyLoading[episode.episode_number])" @click="openEmby(episode)">打开 Emby 播放</n-button>
                    </div>
                  </div>
                </article>
                <n-empty v-if="!tvSeasons[activeSeason].episodes.length" description="该季暂无分集信息" />
              </template>
            </n-spin>
          </section>
        </div>
      </template>
    </n-spin>
  </div>
</template>
<script setup>
// 分享资源库 · 电视剧详情：季列表 + 分集与关联分享文件，可打开 Emby 播放。
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { NAlert, NButton, NEmpty, NSpin, NTag, useMessage } from 'naive-ui'
import { getEmbyPlaybackLinks, getLibraryTVDetail, getLibraryTVSeason } from '../../utils/api/share-library'
import { createImageRetry } from '../../utils/image-retry'
import { episodeImage, errorText, fileStatus, formatSize, padEpisode, poster, seasonLabel } from '../../utils/shareLibraryFormat'
import './share-library-detail.css'

const props = defineProps({ item: { type: Object, required: true } })
const emit = defineEmits(['close', 'open-share'])
const message = useMessage()
const imageRetry = createImageRetry()
const failed = imageRetry.failed

const tvDetail = ref(null),
  tvLoading = ref(false),
  tvError = ref(''),
  activeSeason = ref(null),
  tvSeasons = reactive({}),
  tvSeasonLoading = reactive({}),
  tvSeasonErrors = reactive({}),
  embyLoading = reactive({})
let revision = 0, disposed = false

const tvEpisodeTotal = computed(() => (tvDetail.value?.seasons || []).reduce((sum, season) => sum + Number(season.episode_count || 0), 0))
const tvMatchedEpisodeTotal = computed(() => (tvDetail.value?.seasons || []).reduce((sum, season) => sum + Number(season.matched_episode_count || 0), 0))
const tvCoverage = computed(() => (tvEpisodeTotal.value ? Math.round((tvMatchedEpisodeTotal.value / tvEpisodeTotal.value) * 100) : 0))
const seasonStat = (season) => tvDetail.value?.seasons?.find((item) => item.season_number === season) || {}
const seasonMatched = (season) => (tvSeasons[season]?.episodes || []).filter((episode) => episode.files.length).length

const loadTVDetail = async () => {
  const v = ++revision
  tvLoading.value = true
  tvError.value = ''
  try {
    const r = await getLibraryTVDetail({ work_key: props.item.work_key })
    if (disposed || v !== revision) return
    tvDetail.value = r.data.data
    const seasons = tvDetail.value?.seasons || []
    if (seasons.length) {
      const preferred = [...seasons].reverse().find((season) => season.matched_episode_count > 0) || seasons[0]
      selectSeason(preferred.season_number)
    }
  } catch (e) {
    if (v === revision) tvError.value = errorText(e)
  } finally {
    if (v === revision) tvLoading.value = false
  }
}
const loadTVSeason = async (season, force = false) => {
  if ((tvSeasonLoading[season] || tvSeasons[season]) && !force) return
  const v = revision
  tvSeasonLoading[season] = true
  tvSeasonErrors[season] = ''
  try {
    const r = await getLibraryTVSeason({ work_key: props.item.work_key, season_number: season })
    if (disposed || v !== revision) return
    tvSeasons[season] = r.data.data
  } catch (e) {
    if (v === revision) tvSeasonErrors[season] = errorText(e)
  } finally {
    if (v === revision) tvSeasonLoading[season] = false
  }
}
const selectSeason = (season) => {
  activeSeason.value = Number(season)
  loadTVSeason(activeSeason.value)
}
const openEmby = async (episode) => {
  const number = Number(episode?.episode_number)
  if (!Number.isInteger(number) || activeSeason.value == null || embyLoading[number]) return
  // 在点击事件内打开窗口，避免异步查询完成后被浏览器拦截。
  const playbackWindow = window.open('about:blank', '_blank')
  if (!playbackWindow) { message.warning('浏览器拦截了播放窗口，请允许本站弹出窗口后重试'); return }
  playbackWindow.opener = null
  embyLoading[number] = true
  try {
    const response = await getEmbyPlaybackLinks({ title: props.item.title, tmdb_id: props.item.tmdb_id, season_number: activeSeason.value, episode_number: number })
    const links = response.data?.data?.data || response.data?.data || []
    if (!links.length) { playbackWindow.close(); message.warning('Emby 中未找到对应分集，请确认该剧集和分集已入库并正确识别'); return }
    const target = new URL(links[0].url)
    if (!['http:', 'https:'].includes(target.protocol)) throw new Error('无效的 Emby 地址')
    playbackWindow.location.replace(target.href)
    if (links[0].fallback === 'true' || links[0].fallback === true) message.info('Emby 中未找到精确分集，已打开剧集搜索结果')
  } catch (error) { playbackWindow.close(); message.error(error.response?.data?.message || error.response?.data?.error || '查询 Emby 播放地址失败') }
  finally { embyLoading[number] = false }
}
onMounted(loadTVDetail)
onBeforeUnmount(() => { disposed = true; revision++ })
</script>
