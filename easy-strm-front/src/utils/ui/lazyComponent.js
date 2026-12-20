import { defineAsyncComponent, h } from 'vue'

/**
 * 页面内分块（标签页、可切换布局）的按需加载：只有切到对应分块时才下载其代码。
 * 加载超过 delay 才显示占位，避免快速网络下闪烁；chunk 下载失败（如发版后旧 chunk 已不存在）时提示刷新。
 */
const placeholder = (text) => ({
  name: 'LazyPlaceholder',
  render: () => h('div', { class: 'flex min-h-40 items-center justify-center text-xs text-slate-400 dark:text-slate-500' }, text)
})

export const lazyComponent = (loader, { delay = 200 } = {}) => defineAsyncComponent({
  loader,
  loadingComponent: placeholder('加载中…'),
  errorComponent: placeholder('模块加载失败，请刷新页面重试'),
  delay
})
