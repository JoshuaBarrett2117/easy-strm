// 全局路由守卫：未登录只能去登录页，已登录访问登录页回首页，adminOnly 页面仅管理员角色可见。
import { ensureUserRole, isAdmin } from '../utils/auth/role'

/** 返回需要重定向的路径；放行时返回 null。storage 默认 localStorage，便于测试注入。 */
export const resolveAuthRedirect = (to, storage = localStorage) => {
  const token = storage.getItem('token')
  const isLoginPage = to.path === '/login'
  if (!token && !isLoginPage) return '/login'
  if (token && isLoginPage) return '/dashboard/home'
  if (to.meta?.adminOnly && !isAdmin(storage)) return '/dashboard/home'
  return null
}

/** 生成守卫：先补齐升级前会话缺失的角色（只请求一次），再判断重定向。 */
export const createAuthGuard = (fetchInfo, storage = localStorage) => async (to) => {
  if (to.path !== '/login' && fetchInfo) await ensureUserRole(fetchInfo, storage)
  const redirect = resolveAuthRedirect(to, storage)
  return redirect || true
}

export const authGuard = (to, from, next) => {
  const redirect = resolveAuthRedirect(to)
  if (redirect) next(redirect)
  else next()
}
