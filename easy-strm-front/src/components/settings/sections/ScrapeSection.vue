<template>
  <SettingsBlock title="刮削" :dirty="dirty" :saving="saving" :loading="loading" @save="save" @reset="reset">
    <n-form :model="model" label-placement="top">
      <n-form-item label="整理后同步刮削">
        <div class="w-full">
          <n-switch v-model:value="model.scrape_enabled_on_organize"><template #checked>开启</template><template #unchecked>关闭</template></n-switch>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">整理成功后自动对本地目标文件执行刮削。</p>
        </div>
      </n-form-item>
      <n-form-item label="生成 NFO">
        <div class="w-full">
          <n-switch v-model:value="model.scrape_write_nfo"><template #checked>开启</template><template #unchecked>关闭</template></n-switch>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">关闭后只生成图片侧车，不写入 NFO 文件。</p>
        </div>
      </n-form-item>
      <n-form-item label="下载海报">
        <n-switch v-model:value="model.scrape_write_poster"><template #checked>开启</template><template #unchecked>关闭</template></n-switch>
      </n-form-item>
      <n-form-item label="下载背景图">
        <n-switch v-model:value="model.scrape_write_fanart"><template #checked>开启</template><template #unchecked>关闭</template></n-switch>
      </n-form-item>
      <n-form-item label="下载剧照">
        <div class="w-full">
          <n-switch v-model:value="model.scrape_write_thumb"><template #checked>开启</template><template #unchecked>关闭</template></n-switch>
          <p class="mt-1 text-xs text-slate-400 dark:text-slate-500">剧照仅对剧集分集生效。</p>
        </div>
      </n-form-item>
    </n-form>
  </SettingsBlock>
</template>

<script setup>
import { onMounted } from 'vue'
import { NForm, NFormItem, NSwitch, useMessage } from 'naive-ui'
import SettingsBlock from './SettingsBlock.vue'
import { useSystemConfigSection } from '../../../composables/useSettingsSection'
import { SCRAPE_FIELDS } from '../../../utils/settingsForm'

const emit = defineEmits(['dirty-change'])
const { model, dirty, saving, loading, load, save, reset } = useSystemConfigSection(SCRAPE_FIELDS, { emit, message: useMessage() })
onMounted(load)
defineExpose({ reset })
</script>
