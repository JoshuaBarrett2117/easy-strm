<!--
  识别与命名：合并 整理规则、识别测试、AI 辅助识别，以及原系统设置中的 TMDB / MetaTube / 命名模板。
  当前标签写在 URL ?tab=；TMDB / MetaTube / 命名模板为独立保存的分块，有未保存修改时切换或离开会先确认。
-->
<template>
  <div class="space-y-4">
    <!-- 页面标题与说明由顶栏显示，这里只保留标签栏 -->
    <section class="surface-card rounded-2xl px-4 pt-2 lg:px-5">
      <n-tabs type="line" :value="current" data-testid="recognition-tabs" @update:value="select">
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
import { lazyComponent } from '../../utils/ui/lazyComponent'
import { useQuerySection } from '../../composables/useQuerySection'
import { RECOGNITION_TABS, resolveRecognitionTab } from '../../utils/settingsNav'

const tabs = RECOGNITION_TABS
// 各标签切到时才加载
const CategoryStrategy = lazyComponent(() => import('./CategoryStrategy.vue'))
const FilenameRecognition = lazyComponent(() => import('./FilenameRecognition.vue'))
const AIRecognition = lazyComponent(() => import('./AIRecognition.vue'))
const TmdbSection = lazyComponent(() => import('../../components/settings/sections/TmdbSection.vue'))
const MetaTubeSection = lazyComponent(() => import('../../components/settings/sections/MetaTubeSection.vue'))
const NamingSection = lazyComponent(() => import('../../components/settings/sections/NamingSection.vue'))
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
