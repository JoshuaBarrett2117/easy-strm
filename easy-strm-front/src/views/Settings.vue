<!--
  系统设置：左侧二级导航，每个分块独立加载、独立保存（只提交本块字段）。
  有未保存修改时，切换分块、离开页面或刷新都会先确认。当前分块写在 URL ?section=。
-->
<template>
  <div class="settings-page grid gap-4 lg:grid-cols-[200px_minmax(0,1fr)]">
    <nav class="surface-card settings-nav rounded-2xl p-2 lg:p-3" aria-label="设置分类">
      <div v-for="group in nav" :key="group.title" class="settings-nav-group">
        <div class="px-2 pb-1 pt-2 text-[11px] font-bold uppercase tracking-[0.12em] text-slate-400">{{ group.title }}</div>
        <button
          v-for="item in group.items"
          :key="item.name"
          type="button"
          class="settings-nav-item"
          :class="{ active: current === item.name }"
          :data-testid="`settings-nav-${item.name}`"
          @click="select(item.name)"
        >
          {{ item.label }}
          <span v-if="current === item.name && dirty" class="dirty-dot" title="有未保存的修改"></span>
        </button>
      </div>
    </nav>

    <PageCard class="min-w-0">
      <component :is="sectionComponent" v-if="sectionComponent" :key="current" @dirty-change="setDirty" />
      <section v-else class="max-w-2xl" aria-label="识别与命名">
        <h2 class="mb-2 text-base font-bold text-slate-800 dark:text-white">识别与命名</h2>
        <p class="mb-4 text-sm text-slate-500 dark:text-slate-400">TMDB、MetaTube、命名模板已与整理规则、识别测试、AI 辅助识别合并到“识别与命名”页。</p>
        <div class="flex flex-wrap gap-2">
          <router-link v-for="tab in recognitionLinks" :key="tab.name" :to="{ path: '/dashboard/recognition', query: { tab: tab.name } }">
            <n-button secondary>{{ tab.label }} →</n-button>
          </router-link>
        </div>
      </section>
    </PageCard>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { NButton } from 'naive-ui'
import PageCard from '../components/common/PageCard.vue'
import NotificationTaskScope from '../components/settings/NotificationTaskScope.vue'
import GeneralSection from '../components/settings/sections/GeneralSection.vue'
import ShareTaskSection from '../components/settings/sections/ShareTaskSection.vue'
import ProxySection from '../components/settings/sections/ProxySection.vue'
import ScrapeSection from '../components/settings/sections/ScrapeSection.vue'
import MdcSection from '../components/settings/sections/MdcSection.vue'
import ApiSection from '../components/settings/sections/ApiSection.vue'
import TelegramSection from '../components/settings/sections/TelegramSection.vue'
import WeComSection from '../components/settings/sections/WeComSection.vue'
import { useQuerySection } from '../composables/useQuerySection'
import { RECOGNITION_TABS, SETTINGS_NAV, resolveSettingsSection } from '../utils/settingsNav'

const nav = SETTINGS_NAV
const components = {
  general: GeneralSection,
  share: ShareTaskSection,
  proxy: ProxySection,
  scrape: ScrapeSection,
  mdc: MdcSection,
  api: ApiSection,
  notify: NotificationTaskScope,
  telegram: TelegramSection,
  wecom: WeComSection,
  recognition: null
}
const recognitionLinks = RECOGNITION_TABS.filter(tab => ['tmdb', 'metatube', 'naming'].includes(tab.name))
const { current, dirty, select, setDirty } = useQuerySection('section', resolveSettingsSection)
const sectionComponent = computed(() => components[current.value])
</script>

<style scoped>
.settings-nav-item {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  margin: 2px 0;
  padding: 8px 10px;
  border: 0;
  border-radius: 10px;
  background: transparent;
  color: inherit;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}
.settings-nav-item:hover {
  background: rgba(99, 102, 241, 0.08);
}
.settings-nav-item.active {
  background: rgba(99, 102, 241, 0.14);
  color: var(--brand, #4f46e5);
  font-weight: 700;
}
.dirty-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #f59e0b;
}
@media (max-width: 1023px) {
  .settings-nav {
    display: flex;
    gap: 4px;
    overflow-x: auto;
  }
  .settings-nav-group {
    display: flex;
    align-items: center;
    gap: 2px;
    flex: none;
  }
  .settings-nav-group > div {
    display: none;
  }
  .settings-nav-item {
    width: auto;
    white-space: nowrap;
  }
}
</style>
