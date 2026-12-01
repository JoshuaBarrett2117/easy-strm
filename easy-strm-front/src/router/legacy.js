// 第 4、5 阶段合并后的旧路由：保留为重定向，书签与外部链接继续可用。
// 原有查询参数（share_id、status、media_id 等）原样带上，再补目标标签。

/** 生成 vue-router redirect 函数：跳到 path，并把 extraQuery 合并到原 query 之上。 */
export const redirectWithQuery = (path, extraQuery = {}) => (to) => ({ path, query: { ...(to?.query || {}), ...extraQuery } })

// 旧子路径（相对 /dashboard）→ 新位置
export const LEGACY_REDIRECTS = [
  { path: 'share-records', to: '/dashboard/share-hub', query: { tab: 'import' } },
  { path: 'share-review', to: '/dashboard/share-hub', query: { tab: 'review' } },
  { path: 'share-library', to: '/dashboard/share-hub', query: { tab: 'library' } },
  { path: 'share-selections', to: '/dashboard/share-hub', query: { tab: 'strm' } },
  { path: 'media-manager', to: '/dashboard/files', query: {} },
  { path: 'file-manager', to: '/dashboard/files', query: { layout: 'dual' } },
  { path: 'category-strategy', to: '/dashboard/recognition', query: { tab: 'rules' } },
  { path: 'filename-recognition', to: '/dashboard/recognition', query: { tab: 'test' } },
  { path: 'ai-recognition', to: '/dashboard/recognition', query: { tab: 'ai' } },
  // 第 5 阶段：STRM 配置并入媒体源，STRM 输出在“文件”页的媒体源下编辑
  { path: 'strm-config', to: '/dashboard/files', query: { panel: 'strm' } }
]

export const legacyRoutes = () => LEGACY_REDIRECTS.map(item => ({ path: item.path, redirect: redirectWithQuery(item.to, item.query) }))
