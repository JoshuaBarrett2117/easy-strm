import { createRouter, createWebHistory } from 'vue-router'
import { createAuthGuard } from './guard'
import { fetchUserInfo } from '../utils/api/auth'
import { legacyRoutes } from './legacy'
import { installNavigationFeedback } from './navigationFeedback'
import { loadingBar, message } from '../utils/ui/feedback'

const ShareHub = () => import('../views/share-hub/ShareHub.vue')
const FilesPage = () => import('../views/files/FilesPage.vue')
const RecognitionPage = () => import('../views/recognition/RecognitionPage.vue')
const ScheduledTasks = () => import('../views/ScheduledTasks.vue')
const Login = () => import('../views/Login.vue')
const Dashboard = () => import('../views/Dashboard.vue')
const Cloud115 = () => import('../views/Cloud115.vue')
const Settings = () => import('../views/Settings.vue')
const DashboardHome = () => import('../views/dashboard/DashboardHome.vue')
const TaskCenter = () => import('../views/dashboard/TaskCenter.vue')
const SystemLogs = () => import('../views/dashboard/SystemLogs.vue')
const NetworkCenter = () => import('../views/dashboard/NetworkCenter.vue')
const CacheCenter = () => import('../views/dashboard/CacheCenter.vue')
const ResourceAggregation = () => import('../views/ResourceAggregation.vue')
const EmbyManagement = () => import('../views/EmbyManagement.vue')
const EmbyMonitor = () => import('../views/EmbyMonitor.vue')
const NotFound = () => import('../views/NotFound.vue')

// 侧栏分组与图标见 ./menu.js；第 4 阶段合并掉的旧路径在 ./legacy.js 中重定向到新页面对应标签。
export const routes = [
  { path: '/', redirect: '/login' },
  { path: '/login', component: Login, meta: { title: '登录' } },
  {
    path: '/dashboard',
    component: Dashboard,
    redirect: '/dashboard/home',
    children: [
      {
        path: 'home',
        component: DashboardHome,
        meta: {
          title: '仪表盘',
          description: '媒体整理工作台首页，聚合媒体源、STRM、任务与运行状态。'
        }
      },
      {
        path: 'tasks',
        component: TaskCenter,
        meta: {
          title: '任务中心',
          description: '同步、入库、STRM、刷新等资源整理任务的统一追踪入口。'
        }
      },
      {
        path: 'system-logs',
        component: SystemLogs,
        meta: {
          adminOnly: true,
          title: '系统日志',
          description: '日志文件读取、自动刷新与日志保留策略维护。'
        }
      },
      {
        path: 'network',
        component: NetworkCenter,
        meta: {
          title: '网络测试',
          adminOnly: true,
          description: '关键外部站点连通性检测与代理路径观察。'
        }
      },
      {
        path: 'cache',
        component: CacheCenter,
        meta: {
          title: '缓存管理',
          adminOnly: true,
          description: '查看 Redis 与识别/刮削缓存占用，并按类型清理。'
        }
      },
      {
        path: 'cloud115',
        component: Cloud115,
        meta: {
          title: '115 云管理',
          description: '115 账号接入、状态管理与云端能力维护。'
        }
      },
      {
        path: 'emby-management',
        component: EmbyManagement,
        meta: {
          adminOnly: true,
          title: 'Emby 管理',
          description: '管理多个 Emby 实例、用户、媒体库、封面和神医助手任务。'
        }
      },
      {
        path: 'emby-monitor',
        component: EmbyMonitor,
        meta: {
          adminOnly: true,
          title: 'Emby 监控',
          description: '查看 Emby 实时播放、历史排行、活跃热力图和最近入库。'
        }
      },
      {
        path: 'settings',
        component: Settings,
        meta: {
          adminOnly: true,
          title: '系统设置',
          description: '日志、分享任务、代理、刮削、API 与通知配置。'
        }
      },
      {
        path: 'resources/transfer',
        component: ResourceAggregation,
        meta: {
          title: '资源聚合',
          description: '115分享链接一键解析与批量转存、115云下载（ed2k/磁力等离线下载）。'
        }
      }
      ,{ path: 'scheduled-tasks', component: ScheduledTasks, meta: { title: '定时任务管理', description: '统一管理系统定时任务' } }
      ,{ path: 'share-hub', component: ShareHub, meta: { title: '分享库', description: '导入分享、识别与核对媒体、浏览资源库、管理 STRM 播放来源' } }
      ,{ path: 'files', component: FilesPage, meta: { title: '文件', description: '浏览媒体源并识别、整理、刮削；可切换双栏在位置之间复制或移动' } }
      ,{ path: 'recognition', component: RecognitionPage, meta: { title: '识别与命名', description: '整理规则、识别测试、AI 辅助识别、TMDB / MetaTube 数据源与命名模板' } }
      ,...legacyRoutes()
      ,{ path: ':pathMatch(.*)*', component: NotFound, meta: { title: '页面不存在' } }
    ]
  },
  // 其余未知路径交给控制台内的 404 页（未登录时守卫会先转到登录页）
  { path: '/:pathMatch(.*)*', redirect: (to) => `/dashboard/${[].concat(to.params.pathMatch || []).join('/')}` }
]

export const router = createRouter({
  history: createWebHistory(),
  routes
})

router.beforeEach(createAuthGuard(fetchUserInfo))
installNavigationFeedback(router, { loadingBar, message })

export default router
