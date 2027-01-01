import { defineAsyncComponent, h } from 'vue'
import { message } from './feedback'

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

/**
 * 按需加载的弹窗通过 ref 调用方法（如 openCreate）时，先等它挂载完成。
 * 首次打开要下载 chunk，约 2 秒内拿不到就返回 null（调用方按可选链处理）。
 */
export const waitForRef = async (target, { tries = 120, interval = 16 } = {}) => {
  for (let i = 0; i < tries && !target.value; i += 1) {
    await new Promise(resolve => setTimeout(resolve, interval))
  }
  return target.value
}

/**
 * 弹窗/抽屉的按需加载：它们浮在页面之上，加载期间不在原位置放占位块；
 * 下载失败时给一次提示（发版后的旧 chunk 由路由层自动刷新处理）。
 */
export const lazyDialog = (loader) => defineAsyncComponent({
  loader: () => loader().catch((error) => {
    message.error('弹窗加载失败，请刷新页面重试')
    throw error
  })
})
