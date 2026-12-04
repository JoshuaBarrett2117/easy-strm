<!-- 首页“待处理”区：四类事项各显示数量，点击跳转到对应页面并带筛选。 -->
<template>
  <PageCard title="待处理" subtitle="Needs attention">
    <template #action>
      <span v-if="!loading && total === 0 && !hasError" class="text-xs font-bold text-emerald-600 dark:text-emerald-400">一切正常</span>
      <n-button size="tiny" quaternary :loading="loading" @click="load">刷新</n-button>
    </template>
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <router-link
        v-for="item in items"
        :key="item.key"
        :to="item.to"
        :data-testid="`pending-${item.key}`"
        class="pending-item group flex items-center justify-between gap-3 rounded-xl border px-4 py-3.5 transition-all duration-200 hover:-translate-y-0.5 hover:shadow-[var(--shadow-card-hover)] active:scale-[0.99]"
        :class="item.count ? toneClass(item.tone) : 'border-[var(--line)] bg-[var(--surface-sunken)] hover:bg-[var(--surface-solid)]'"
      >
        <span class="min-w-0">
          <strong class="block text-sm text-slate-700 dark:text-slate-100">{{ item.label }}</strong>
          <small class="mt-0.5 block truncate text-[11px]" :class="item.error ? 'text-red-500' : 'text-slate-400 dark:text-slate-500'">{{ item.hint }}</small>
        </span>
        <span class="shrink-0 text-2xl font-extrabold tracking-tight tabular-nums transition-transform duration-300 group-hover:scale-110" :class="item.count ? 'text-slate-800 dark:text-white' : 'text-slate-300 dark:text-slate-600'">
          {{ item.count === null ? '—' : item.count }}
        </span>
      </router-link>
    </div>
  </PageCard>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { NButton } from 'naive-ui'
import PageCard from '../common/PageCard.vue'
import { getDashboardPending } from '../../utils/api/dashboard'
import { PENDING_ORDER, mapPendingItems, pendingTotal, unwrapPending } from '../../utils/pending'

const items = ref(mapPendingItems({}))
const loading = ref(false)
const total = computed(() => pendingTotal(items.value))
const hasError = computed(() => items.value.some(item => item.error))

const toneClass = (tone) => ({
  red: 'border-red-200 bg-red-500/10 hover:bg-red-500/15 dark:border-red-400/20',
  amber: 'border-amber-200 bg-amber-500/10 hover:bg-amber-500/15 dark:border-amber-400/20',
  cyan: 'border-cyan-200 bg-cyan-500/10 hover:bg-cyan-500/15 dark:border-cyan-400/20',
  violet: 'border-violet-200 bg-violet-500/10 hover:bg-violet-500/15 dark:border-violet-400/20'
}[tone] || '')

const load = async () => {
  loading.value = true
  try {
    const response = await getDashboardPending()
    items.value = mapPendingItems(unwrapPending(response))
  } catch {
    items.value = mapPendingItems({ items: PENDING_ORDER.map(key => ({ key, error: '读取失败' })) })
  } finally {
    loading.value = false
  }
}

onMounted(load)
defineExpose({ load })
</script>
