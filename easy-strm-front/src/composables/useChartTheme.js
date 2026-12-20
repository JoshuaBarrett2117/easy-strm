import { computed } from 'vue'
import { useTheme } from './useTheme'

/**
 * 图表主题色：ECharts 画在 canvas 上，不能直接使用 CSS 变量，
 * 这里在渲染时从 html 上读取设计令牌（style.css 中的 --chart-*、--text-* 等）。
 * 依赖 isDark，主题切换后 computed 重新求值，图表 option 随之重建。
 */

const readVar = (style, name, fallback) => style?.getPropertyValue(name).trim() || fallback

export const readChartPalette = () => {
  const style = typeof document !== 'undefined' ? getComputedStyle(document.documentElement) : null
  return {
    text: readVar(style, '--text-muted', '#5b667a'),
    textStrong: readVar(style, '--text', '#121a2c'),
    line: readVar(style, '--line-strong', 'rgba(30, 41, 59, 0.16)'),
    splitLine: readVar(style, '--line', 'rgba(30, 41, 59, 0.09)'),
    splitAreas: [readVar(style, '--surface-muted', '#f5f7fb'), 'transparent'],
    tooltipBg: readVar(style, '--surface-elevated', '#ffffff'),
    lineColor: readVar(style, '--chart-line', '#14b8a6'),
    barColor: readVar(style, '--chart-bar', '#0ea5e9'),
    heat: [
      readVar(style, '--chart-heat-empty', '#eef2f7'),
      readVar(style, '--chart-heat-mid', '#5eead4'),
      readVar(style, '--chart-heat-high', '#0891b2')
    ],
    cellGap: readVar(style, '--chart-cell-gap', '#ffffff')
  }
}

/** 坐标轴通用样式，随主题变化 */
export const axisStyle = palette => ({
  axisLabel: { color: palette.text },
  axisLine: { lineStyle: { color: palette.line } },
  axisTick: { lineStyle: { color: palette.line } },
  splitLine: { lineStyle: { color: palette.splitLine } }
})

export const tooltipStyle = palette => ({
  backgroundColor: palette.tooltipBg,
  borderColor: palette.line,
  textStyle: { color: palette.textStrong }
})

export const useChartTheme = () => {
  const { isDark } = useTheme()
  // isDark 先变、html.dark 随后同步切换；computed 惰性求值发生在下一次渲染，此时类名已生效
  const palette = computed(() => {
    void isDark.value
    return readChartPalette()
  })
  return { isDark, palette }
}
