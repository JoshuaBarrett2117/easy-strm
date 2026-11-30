<!-- 设置分块外壳：标题、说明、内容、本块独立的保存/重置按钮与“未保存”标记。 -->
<template>
  <section class="settings-block max-w-2xl" :aria-label="title">
    <div class="mb-4 flex flex-wrap items-center gap-2">
      <h2 class="text-base font-bold text-slate-800 dark:text-white">{{ title }}</h2>
      <n-tag v-if="dirty" type="warning" size="small" round data-testid="settings-dirty">未保存</n-tag>
    </div>
    <p v-if="description" class="-mt-2 mb-4 text-sm text-slate-500 dark:text-slate-400">{{ description }}</p>
    <n-spin :show="loading">
      <slot />
    </n-spin>
    <div v-if="!hideActions" class="mt-6 flex flex-wrap gap-2">
      <n-button type="primary" :loading="saving" :disabled="loading || (!dirty && !alwaysSavable)" data-testid="settings-save" @click="emit('save')">
        <template #icon><n-icon :component="CheckmarkOutline" /></template>
        {{ saveText }}
      </n-button>
      <n-button :disabled="!dirty || saving" @click="emit('reset')">
        <template #icon><n-icon :component="RefreshOutline" /></template>
        重置
      </n-button>
      <slot name="actions" />
    </div>
  </section>
</template>

<script setup>
import { NButton, NIcon, NSpin, NTag } from 'naive-ui'
import { CheckmarkOutline, RefreshOutline } from '@vicons/ionicons5'

defineProps({
  title: { type: String, required: true },
  description: { type: String, default: '' },
  dirty: Boolean,
  saving: Boolean,
  loading: Boolean,
  hideActions: Boolean,
  // 例如密钥只在填写时才算修改、但允许“保存并应用”重新加载服务
  alwaysSavable: Boolean,
  saveText: { type: String, default: '保存' }
})
const emit = defineEmits(['save', 'reset'])
</script>
