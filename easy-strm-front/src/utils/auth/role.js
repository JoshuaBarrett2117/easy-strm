// 用户角色（第 5 阶段）：后端登录 / 用户信息接口返回 role（admin | user），前端只按角色判断权限，
// 不再依赖 user_name === 'admin'。角色存 localStorage 的 user_role，并提供响应式副本给菜单使用。
import { ref } from 'vue'

export const ROLE_KEY = 'user_role'
export const ROLE_ADMIN = 'admin'

const safeGet = (storage, key) => {
  try {
    return storage?.getItem(key) ?? null
  } catch {
    return null
  }
}

/** 当前保存的角色；未知值视为普通用户（返回 'user'），未保存返回 ''。 */
export const getUserRole = (storage = localStorage) => {
  const role = safeGet(storage, ROLE_KEY)
  if (!role) return ''
  return role === ROLE_ADMIN ? ROLE_ADMIN : 'user'
}

export const isAdminRole = role => role === ROLE_ADMIN

/** 是否管理员：只看角色。 */
export const isAdmin = (storage = localStorage) => isAdminRole(getUserRole(storage))

/** 响应式角色，供侧栏菜单等界面在角色异步补齐后刷新。 */
export const currentRole = ref(typeof localStorage === 'undefined' ? '' : getUserRole())

export const setUserRole = (role, storage = localStorage) => {
  const normalized = role === ROLE_ADMIN ? ROLE_ADMIN : 'user'
  storage.setItem(ROLE_KEY, normalized)
  currentRole.value = normalized
  return normalized
}

export const clearUserRole = (storage = localStorage) => {
  storage.removeItem(ROLE_KEY)
  currentRole.value = ''
}

let pending = null

/**
 * 已登录但本地没有角色（升级前登录的会话）时，读取一次 /user/info 补齐；并发调用共用同一个请求。
 * fetchInfo 返回 axios 响应（data.data.role）。读取失败不抛出，保持“无角色 = 非管理员”。
 */
export const ensureUserRole = async (fetchInfo, storage = localStorage) => {
  if (!safeGet(storage, 'token')) return ''
  const existing = getUserRole(storage)
  if (existing) return existing
  if (!pending) {
    pending = Promise.resolve()
      .then(() => fetchInfo())
      .then(response => {
        const role = response?.data?.data?.role
        return role ? setUserRole(role, storage) : ''
      })
      .catch(() => '')
      .finally(() => { pending = null })
  }
  return pending
}
