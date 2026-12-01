import { defineAsyncComponent, h } from 'vue'

// 图表组件异步加载：ECharts（含 zrender）单独成 chunk，进入观影监控页时与页面并行下载，
// 页面本身的 chunk 不再携带 ECharts；加载期间先占位，避免布局跳动。
export const VChart = defineAsyncComponent({
  loader: () => import('./echarts'),
  loadingComponent: { render: () => h('div', { class: 'flex h-full min-h-40 items-center justify-center text-xs text-slate-400' }, '图表加载中…') },
  delay: 200
})
