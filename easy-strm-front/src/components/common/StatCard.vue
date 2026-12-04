<template>
  <article
    class="surface-card group rounded-[var(--radius-card)] p-4 transition-[transform,box-shadow,border-color] duration-300 ease-[cubic-bezier(0.22,1,0.36,1)] hover:-translate-y-0.5 hover:border-[var(--line-strong)] hover:shadow-[var(--shadow-card-hover)] lg:p-5"
    :class="[clickable ? 'cursor-pointer select-none focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-400 active:scale-[0.99]' : '', active ? '!border-indigo-400/70 ring-2 ring-indigo-400/30' : '']"
    :role="clickable ? 'button' : undefined"
    :tabindex="clickable ? 0 : undefined"
    :aria-pressed="clickable ? active : undefined"
    @click="onClick"
    @keydown.enter.prevent="onClick"
    @keydown.space.prevent="onClick"
  >
    <span class="pointer-events-none absolute -right-10 -top-10 h-28 w-28 rounded-full opacity-0 blur-2xl transition-opacity duration-500 group-hover:opacity-100" :class="glowClass"></span>
    <span class="absolute inset-x-5 top-0 h-px bg-gradient-to-r from-transparent via-indigo-400/70 to-transparent opacity-0 transition-opacity group-hover:opacity-100"></span>
    <div class="flex items-start justify-between">
      <div class="min-w-0">
        <p class="text-xs font-semibold text-slate-500 dark:text-slate-400">{{ label }}</p>
        <p class="mt-2 truncate text-[1.75rem] font-extrabold leading-none tracking-[-0.03em] tabular-nums text-slate-900 dark:text-white lg:text-[2rem]">
          {{ value }}
        </p>
        <p v-if="hint" class="mt-2.5 truncate text-xs text-slate-400 dark:text-slate-500">{{ hint }}</p>
      </div>
      <div
        v-if="icon"
        class="relative flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ring-1 ring-inset ring-current/15 transition-transform duration-300 ease-[cubic-bezier(0.34,1.4,0.64,1)] group-hover:-rotate-6 group-hover:scale-110"
        :class="toneClass"
      >
        <n-icon size="20" :component="icon" />
      </div>
    </div>
  </article>
</template>

<script setup>
import { computed } from 'vue'
import { NIcon } from 'naive-ui'

const props = defineProps({
  label: { type: String, required: true },
  value: { type: [String, Number], default: '-' },
  hint: { type: String, default: '' },
  icon: { type: Object, default: null },
  tone: { type: String, default: 'cyan' }, // cyan | green | amber | red | violet | slate
  clickable: { type: Boolean, default: false },
  active: { type: Boolean, default: false }
})

const emit = defineEmits(['click'])
const onClick = () => {
  if (props.clickable) emit('click')
}

const TONES = {
  cyan: 'bg-cyan-500/10 text-cyan-600 dark:text-cyan-400',
  green: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  amber: 'bg-amber-500/10 text-amber-600 dark:text-amber-400',
  red: 'bg-red-500/10 text-red-600 dark:text-red-400',
  violet: 'bg-violet-500/10 text-violet-600 dark:text-violet-400',
  slate: 'bg-slate-500/10 text-slate-600 dark:text-slate-400'
}

const GLOWS = {
  cyan: 'bg-cyan-400/20',
  green: 'bg-emerald-400/20',
  amber: 'bg-amber-400/20',
  red: 'bg-red-400/20',
  violet: 'bg-violet-400/20',
  slate: 'bg-slate-400/15'
}

const toneClass = computed(() => TONES[props.tone] || TONES.cyan)
const glowClass = computed(() => GLOWS[props.tone] || GLOWS.cyan)
</script>
