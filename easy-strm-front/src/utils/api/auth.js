import { api, cookieUtils } from './request'
import { clearUserRole, setUserRole } from '../auth/role'

const clearCredentials = () => {
  localStorage.removeItem('token')
  localStorage.removeItem('user_id')
  localStorage.removeItem('user_name')
  localStorage.removeItem('redirectUrl')
  clearUserRole()
  cookieUtils.removeCookie('token')
}

const handleLoginSuccess = (response) => {
  localStorage.setItem('token', response.token)
  localStorage.setItem('user_id', response.user_id)
  localStorage.setItem('user_name', response.name)
  setUserRole(response.role)
  cookieUtils.setCookie('token', response.token)

  const redirectUrl = localStorage.getItem('redirectUrl')
  if (redirectUrl) {
    localStorage.removeItem('redirectUrl')
    window.location.replace(redirectUrl)
  } else {
    window.location.replace('/dashboard/home')
  }
}

export const login = (data, options = {}) => {
  return api.post('/login', data, {
    skipGlobalErrorMessage: options.skipGlobalErrorMessage || false
  }).then(response => {
    handleLoginSuccess(response.data)
    return response
  })
}

/** 当前用户信息（含 role），用于补齐升级前登录会话的角色。 */
export const fetchUserInfo = () => api.get('/user/info', { skipGlobalErrorMessage: true })

export const logout = () => {
  clearCredentials()
  window.location.replace('/login')
}
