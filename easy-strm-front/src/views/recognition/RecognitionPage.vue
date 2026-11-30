<!--
  识别与命名：合并 整理规则、识别测试、AI 辅助识别，以及原系统设置中的 TMDB / MetaTube / 命名模板。
  当前标签写在 URL ?tab=；TMDB / MetaTube / 命名模板为独立保存的分块，有未保存修改时切换或离开会先确认。
-->
<template>
  <div class="space-y-4">
    <section class="surface-card rounded-2xl px-4 pt-4 lg:px-5">
      <h2 class="text-lg font-extrabold text-slate-800 dark:text-white">识别与命名</h2>
      <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">整理链路如何识别媒体（规则、数据源、AI 辅助）以及识别后如何命名与归类。</p>
      <n-tabs class="mt-2" type="line" :value="current" data-testid="recognition-tabs" @update:value="select">
        <n-tab v-for="tab in tabs" :key="tab.name" :name="tab.name">
          <span :data-testid="`recognition-tab-${tab.name}`">{{ tab.label }}<span v-if="tab.name === current && dirty" class="ml-1 text-amber-500" title="有未保存的修改">●</span></span>
        </n-tab>
      </n-tabs>
    </section>

    <PageCard v-if="framed" class="min-w-0">
      <component :is="tabComponent" :key="current" @dirty-change="setDirty" />
    </PageCard>
    <component :is="tabComponent" v-else :key="current" @dirty-change="setDirty" />
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { NTab, NTabs } from 'naive-ui'
import PageCard from '../../components/common/PageCard.vue'
import CategoryStrategy from './CategoryStrategy.vue'
import FilenameRecognition from './FilenameRecognition.vue'
import AIRecognition from './AIRecognition.vue'
import TmdbSection from '../../components/settings/sections/TmdbSection.vue'
import MetaTubeSection from '../../components/settings/sections/MetaTubeSection.vue'
import NamingSection from '../../components/settings/sections/NamingSection.vue'
import { useQuerySection } from '../../composables/useQuerySection'
import { RECOGNITION_TABS, resolveRecognitionTab } from '../../utils/settingsNav'

const tabs = RECOGNITION_TABS
const components = {
  rules: CategoryStrategy,
  test: FilenameRecognition,
  ai: AIRecognition,
  tmdb: TmdbSection,
  metatube: MetaTubeSection,
  naming: NamingSection
}
const { current, dirty, select, setDirty } = useQuerySection('tab', resolveRecognitionTab)
const tabComponent = computed(() => components[current.value])
// 配置分块放在卡片里；原有页面组件自带外框
const framed = computed(() => ['tmdb', 'metatube', 'naming'].includes(current.value))
</script>
