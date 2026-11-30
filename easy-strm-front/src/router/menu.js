// 侧栏菜单：五个分组，每项独立图标（不得重复，见 tests/vitest/menu.spec.js）。
// 第 4 阶段合并后的旧路径不再出现在菜单里，由 ./legacy.js 重定向。
import {
  AlarmOutline,
  CloudDownloadOutline,
  CloudOutline,
  DocumentTextOutline,
  FolderOpenOutline,
  HomeOutline,
  LayersOutline,
  LibraryOutline,
  ListOutline,
  PulseOutline,
  ReaderOutline,
  SettingsOutline,
  SparklesOutline,
  TvOutline,
  WifiOutline
} from '@vicons/ionicons5'

export const menuSections = [
  {
    title: '总览',
    items: [
      { path: '/dashboard/home', label: '仪表盘', icon: HomeOutline },
      { path: '/dashboard/tasks', label: '任务中心', icon: ListOutline },
      { path: '/dashboard/scheduled-tasks', label: '定时任务管理', icon: AlarmOutline }
    ]
  },
  {
    title: '媒体整理',
    items: [
      { path: '/dashboard/files', label: '文件', icon: FolderOpenOutline },
      { path: '/dashboard/recognition', label: '识别与命名', icon: SparklesOutline }
    ]
  },
  {
    title: '115 与分享',
    items: [
      { path: '/dashboard/cloud115', label: '115 云管理', icon: CloudOutline },
      { path: '/dashboard/resources/transfer', label: '资源聚合', icon: CloudDownloadOutline },
      { path: '/dashboard/share-hub', label: '分享库', icon: LibraryOutline }
    ]
  },
  {
    title: 'STRM 与 Emby',
    items: [
      { path: '/dashboard/strm-config', label: 'STRM 配置', icon: DocumentTextOutline },
      { path: '/dashboard/emby-management', label: 'Emby 管理', icon: TvOutline, adminOnly: true },
      { path: '/dashboard/emby-monitor', label: 'Emby 监控', icon: PulseOutline, adminOnly: true }
    ]
  },
  {
    title: '系统',
    items: [
      { path: '/dashboard/settings', label: '系统设置', icon: SettingsOutline },
      { path: '/dashboard/system-logs', label: '系统日志', icon: ReaderOutline },
      { path: '/dashboard/network', label: '网络测试', icon: WifiOutline },
      { path: '/dashboard/cache', label: '缓存管理', icon: LayersOutline }
    ]
  }
]

/** 按权限过滤菜单（非管理员隐藏 adminOnly 项），空分组不显示。 */
export const visibleMenuSections = (isAdmin) => menuSections
  .map(section => ({ ...section, items: section.items.filter(item => !item.adminOnly || isAdmin) }))
  .filter(section => section.items.length > 0)

/** 当前路由所在分组标题。 */
export const sectionTitleFor = (path) => menuSections.find(section => section.items.some(item => item.path === path))?.title || ''

export const SIDEBAR_COLLAPSED_KEY = 'easy-strm:sidebar-collapsed'
