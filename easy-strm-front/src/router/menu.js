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
      { path: '/dashboard/files?panel=strm', label: 'STRM 输出', icon: DocumentTextOutline },
      { path: '/dashboard/emby-management', label: 'Emby 管理', icon: TvOutline, adminOnly: true },
      { path: '/dashboard/emby-monitor', label: 'Emby 监控', icon: PulseOutline, adminOnly: true }
    ]
  },
  {
    title: '系统',
    items: [
      { path: '/dashboard/settings', label: '系统设置', icon: SettingsOutline, adminOnly: true },
      { path: '/dashboard/system-logs', label: '系统日志', icon: ReaderOutline, adminOnly: true },
      { path: '/dashboard/network', label: '网络测试', icon: WifiOutline, adminOnly: true },
      { path: '/dashboard/cache', label: '缓存管理', icon: LayersOutline, adminOnly: true }
    ]
  }
]

/** 按权限过滤菜单（非管理员隐藏 adminOnly 项），空分组不显示。 */
export const visibleMenuSections = (isAdmin) => menuSections
  .map(section => ({ ...section, items: section.items.filter(item => !item.adminOnly || isAdmin) }))
  .filter(section => section.items.length > 0)

/** 当前路由所在分组标题。 */
export const sectionTitleFor = (path) => menuSections.find(section => section.items.some(item => item.path.split('?')[0] === path))?.title || ''

/**
 * 菜单项是否高亮：菜单路径可带查询参数（如 STRM 输出 = 文件页 ?panel=strm），
 * 带查询的项要求查询参数一致；同路径的无查询项在这些查询存在时不高亮。
 */
export const isMenuItemActive = (itemPath, route) => {
  const [path, search = ''] = String(itemPath).split('?')
  if (!route || route.path !== path) return false
  const expected = Object.fromEntries(new URLSearchParams(search))
  const query = route.query || {}
  if (Object.keys(expected).length) return Object.entries(expected).every(([key, value]) => String(query[key] ?? '') === value)
  const siblings = menuSections.flatMap(section => section.items).filter(item => item.path.startsWith(path + '?'))
  return !siblings.some(item => isMenuItemActive(item.path, route))
}

export const SIDEBAR_COLLAPSED_KEY = 'easy-strm:sidebar-collapsed'
