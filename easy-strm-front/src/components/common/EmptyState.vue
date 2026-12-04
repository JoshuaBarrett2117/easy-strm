<template>
  <div class="relative flex flex-col items-center justify-center overflow-hidden rounded-2xl border border-dashed border-[var(--line-strong)] bg-[var(--surface-sunken)] px-5 py-12 text-center">
    <div class="pointer-events-none absolute left-1/2 top-6 h-24 w-40 -translate-x-1/2 rounded-full bg-indigo-500/10 blur-2xl"></div>
    <div class="relative mb-4 flex h-14 w-14 items-center justify-center rounded-2xl border border-[var(--line)] bg-[var(--surface-solid)] text-indigo-500 shadow-[var(--shadow-card)] dark:text-indigo-300">
      <n-icon size="24" :component="icon || FileTrayOutline" />
    </div>
    <p class="relative text-sm font-semibold text-slate-700 dark:text-slate-200">{{ title }}</p>
    <p v-if="description" class="relative mt-1.5 max-w-sm text-xs leading-5 text-slate-400 dark:text-slate-500">{{ description }}</p>
    <div v-if="$slots.default" class="relative mt-5">
      <slot />
    </div>
  </div>
</template>

<script setup>
import { NIcon } from 'naive-ui'
import { FileTrayOutline } from '@vicons/ionicons5'

defineProps({
  title: { type: String, default: '暂无数据' },
  description: { type: String, default: '' },
  icon: { type: Object, default: null }
})
</script>
