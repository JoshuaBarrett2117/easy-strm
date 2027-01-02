import { describe, expect, it, vi } from 'vitest'

vi.mock('../../src/router/guard', () => ({ authGuard: () => true, createAuthGuard: () => () => true }))
const { menuSections, visibleMenuSections, sectionTitleFor, isMenuItemActive } = await import('../../src/router/menu')
const { routes } = await import('../../src/router/index')

const items = menuSections.flatMap(section => section.items)

describe('侧栏菜单', () => {
  it('五个分组，顺序固定', () => {
    expect(menuSections.map(section => section.title)).toEqual(['总览', '媒体整理', '115 与分享', 'STRM 与 Emby', '系统'])
  })

  it('每项图标都不重复', () => {
    expect(new Set(items.map(item => item.icon)).size).toBe(items.length)
  })

  it('系统日志在“系统”组；所有业务路由（不含旧路径重定向）都有菜单项', () => {
    expect(sectionTitleFor('/dashboard/system-logs')).toBe('系统')
    const children = routes.find(route => route.path === '/dashboard').children.filter(child => !child.redirect && !child.path.includes(':pathMatch')).map(child => `/dashboard/${child.path}`)
    expect([...new Set(items.map(item => item.path.split('?')[0]))].sort()).toEqual(children.sort())
  })

  it('合并后的入口：分享库、文件、识别与命名各一项，旧入口不在菜单中', () => {
    const paths = items.map(item => item.path)
    expect(paths).toEqual(expect.arrayContaining(['/dashboard/share-hub', '/dashboard/files', '/dashboard/recognition']))
    for (const old of ['strm-config', 'share-records', 'share-review', 'share-library', 'share-selections', 'media-manager', 'file-manager', 'category-strategy', 'filename-recognition', 'ai-recognition']) {
      expect(paths).not.toContain(`/dashboard/${old}`)
    }
    expect(sectionTitleFor('/dashboard/share-hub')).toBe('115 与分享')
    expect(sectionTitleFor('/dashboard/files')).toBe('媒体整理')
  })

  it('非管理员隐藏 Emby 管理与监控、系统设置、系统日志', () => {
    const paths = visibleMenuSections(false).flatMap(section => section.items.map(item => item.path))
    for (const path of ['/dashboard/emby-management', '/dashboard/emby-monitor', '/dashboard/settings', '/dashboard/system-logs', '/dashboard/network', '/dashboard/cache']) expect(paths).not.toContain(path)
    expect(paths).toContain('/dashboard/files?panel=strm')
    expect(visibleMenuSections(true).flatMap(section => section.items).length).toBe(items.length)
  })

  it('仅管理员的菜单项对应路由同样标记 adminOnly（无 403 入口）', () => {
    const children = routes.find(route => route.path === '/dashboard').children
    for (const item of items.filter(entry => entry.adminOnly)) {
      const route = children.find(child => `/dashboard/${child.path}` === item.path.split('?')[0])
      expect(route?.meta?.adminOnly, item.path).toBe(true)
    }
  })

  it('STRM 输出菜单 = 文件页 ?panel=strm，两项高亮互斥', () => {
    expect(sectionTitleFor('/dashboard/files')).toBe('媒体整理')
    const files = { path: '/dashboard/files', query: {} }
    const strm = { path: '/dashboard/files', query: { panel: 'strm', media_source_id: '3' } }
    expect(isMenuItemActive('/dashboard/files', files)).toBe(true)
    expect(isMenuItemActive('/dashboard/files?panel=strm', files)).toBe(false)
    expect(isMenuItemActive('/dashboard/files?panel=strm', strm)).toBe(true)
    expect(isMenuItemActive('/dashboard/files', strm)).toBe(false)
    expect(isMenuItemActive('/dashboard/tasks', files)).toBe(false)
  })
})
