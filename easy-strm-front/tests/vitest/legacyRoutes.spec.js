import { describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { LEGACY_REDIRECTS, legacyRoutes, redirectWithQuery } from '../../src/router/legacy'

vi.mock('../../src/router/guard', () => ({ authGuard: () => true, createAuthGuard: () => () => true }))
const { routes } = await import('../../src/router/index')

const Stub = { render: () => null }
const makeRouter = () => createRouter({
  history: createMemoryHistory(),
  routes: [{
    path: '/dashboard',
    component: Stub,
    children: [
      { path: 'share-hub', component: Stub },
      { path: 'files', component: Stub },
      { path: 'recognition', component: Stub },
      ...legacyRoutes()
    ]
  }]
})

describe('旧路由重定向', () => {
  it('redirectWithQuery 保留原查询参数，目标标签覆盖旧 tab', () => {
    const redirect = redirectWithQuery('/dashboard/share-hub', { tab: 'review' })
    expect(redirect({ query: { share_id: '8', tab: 'x' } })).toEqual({ path: '/dashboard/share-hub', query: { share_id: '8', tab: 'review' } })
    expect(redirect({})).toEqual({ path: '/dashboard/share-hub', query: { tab: 'review' } })
  })

  it('每个旧路径都注册在 /dashboard 下，目标页面存在', () => {
    const children = routes.find(route => route.path === '/dashboard').children
    const paths = children.map(child => child.path)
    for (const item of LEGACY_REDIRECTS) {
      const child = children.find(entry => entry.path === item.path)
      expect(child, item.path).toBeTruthy()
      expect(typeof child.redirect).toBe('function')
      expect(paths).toContain(item.to.replace('/dashboard/', ''))
    }
  })

  it.each([
    ['/dashboard/share-records?share_id=3', '/dashboard/share-hub', { tab: 'import', share_id: '3' }],
    ['/dashboard/share-review?share_id=8&media_id=3', '/dashboard/share-hub', { tab: 'review', share_id: '8', media_id: '3' }],
    ['/dashboard/share-library', '/dashboard/share-hub', { tab: 'library' }],
    ['/dashboard/share-selections', '/dashboard/share-hub', { tab: 'strm' }],
    ['/dashboard/media-manager', '/dashboard/files', {}],
    ['/dashboard/file-manager', '/dashboard/files', { layout: 'dual' }],
    ['/dashboard/category-strategy', '/dashboard/recognition', { tab: 'rules' }],
    ['/dashboard/filename-recognition', '/dashboard/recognition', { tab: 'test' }],
    ['/dashboard/ai-recognition', '/dashboard/recognition', { tab: 'ai' }],
    ['/dashboard/strm-config', '/dashboard/files', { panel: 'strm' }]
  ])('%s → %s', async (from, path, query) => {
    const router = makeRouter()
    await router.push(from)
    expect(router.currentRoute.value.path).toBe(path)
    expect(router.currentRoute.value.query).toEqual(query)
  })
})
