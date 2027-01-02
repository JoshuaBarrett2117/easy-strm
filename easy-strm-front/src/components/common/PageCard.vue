<template>
  <section class="surface-card group rounded-[var(--radius-card)] p-4 transition-[box-shadow,border-color] duration-300 hover:border-[var(--line-strong)] hover:shadow-[var(--shadow-card-hover)] sm:p-5 lg:p-6">
    <div v-if="title || $slots.action" class="mb-4 flex flex-wrap items-center justify-between gap-3 lg:mb-5">
      <div v-if="title" class="min-w-0">
        <div class="flex items-center gap-2.5">
          <span class="h-4 w-[3px] shrink-0 rounded-full bg-gradient-to-b from-indigo-500 to-cyan-400 transition-[height] duration-300 group-hover:h-5"></span>
          <h2 class="truncate text-[15px] font-bold tracking-tight text-slate-900 dark:text-white">{{ title }}</h2>
          <span v-if="subtitle && isTag" class="hidden rounded-md border border-[var(--line)] px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.1em] text-slate-500 dark:text-slate-400 sm:inline">{{ subtitle }}</span>
        </div>
        <p v-if="subtitle && !isTag" class="mt-1 pl-[0.875rem] text-xs leading-5 text-slate-500 dark:text-slate-400">{{ subtitle }}</p>
      </div>
      <div v-if="$slots.action" class="flex flex-wrap items-center gap-2" :class="title ? '' : 'ml-auto'">
        <slot name="action" />
      </div>
    </div>
    <slot />
  </section>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  title: { type: String, default: '' },
  subtitle: { type: String, default: '' }
})

// 英文短标签渲染为徽标，描述性中文副标题渲染为标题下方说明文字
const isTag = computed(() => /^[\x20-\x7E]{1,24}$/.test(props.subtitle))
</script>
