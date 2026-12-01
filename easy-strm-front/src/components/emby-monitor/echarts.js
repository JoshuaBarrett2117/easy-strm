// 按需注册 ECharts：只引入观影监控用到的折线图、热力图与网格/提示框/连续型视觉映射，
// 不引入 legend、分段型 visualMap 等未使用的组件，缩小 EmbyMonitor 页面的 chunk。
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { HeatmapChart, LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent, VisualMapContinuousComponent } from 'echarts/components'

use([CanvasRenderer, HeatmapChart, LineChart, GridComponent, TooltipComponent, VisualMapContinuousComponent])

export default VChart
