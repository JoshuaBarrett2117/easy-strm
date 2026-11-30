<template>
  <SettingsBlock title="命名模板" description="整理时目标路径的命名模板（Jinja 风格），点击标签插入变量。" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="电影命名模板">
        <div class="w-full">
          <n-input v-model:value="model.movie_naming_template" placeholder="{{ title }}{% if year %} ({{ year }}){% endif %}/{{ title }}{% if year %} ({{ year }}){% endif %}{{ fileExt }}" />
          <div class="mt-2 flex flex-wrap gap-2">
            <n-tag v-for="tag in movieTemplateTags" :key="tag" size="small" class="cursor-pointer transition-transform hover:-translate-y-0.5" @click="model.movie_naming_template += tag">{{ tag }}</n-tag>
          </div>
        </div>
      </n-form-item>
      <n-form-item label="电视剧命名模板">
        <div class="w-full">
          <n-input v-model:value="model.tv_naming_template" placeholder="{{ title }}/Season {{ '%02d'|format(season|int) }}/{{ title }} - S{{ '%02d'|format(season|int) }}E{{ '%02d'|format(episode|int) }}{{ fileExt }}" />
          <div class="mt-2 flex flex-wrap gap-2">
            <n-tag v-for="tag in tvTemplateTags" :key="tag" size="small" class="cursor-pointer transition-transform hover:-translate-y-0.5" @click="model.tv_naming_template += tag">{{ tag }}</n-tag>
          </div>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted } from 'vue'
import { NForm, NFormItem, NInput, NTag, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSystemConfigSection } from '../../../composables/useSettingsSection'
import { NAMING_FIELDS } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const movieTemplateTags = ['{{ title }}', '{{ en_title }}', '{{ year }}', '{{ tmdbid }}', '{{ videoFormat }}', '{{ fileExt }}']
const tvTemplateTags = ['{{ title }}', '{{ en_title }}', '{{ season }}', '{{ episode }}', '{{ year }}', '{{ tmdbid }}', '{{ videoFormat }}', '{{ source }}', '{{ codec }}', '{{ fileExt }}']
const { model, dirty, saving, loading, load, save, reset } = useSystemConfigSection(NAMING_FIELDS, { emit, message: useMessage() })
onMounted(load)
defineExpose({ reset })
</script>
