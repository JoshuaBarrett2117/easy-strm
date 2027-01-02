import { api, cookieUtils } from './request'
import { clearUserRole, setUserRole } from '../auth/role'

/** 仍在使用初始密码时置为 '1'，控制台据此强制弹出修改密码。 */
export const MUST_CHANGE_PASSWORD_KEY = 'must_change_password'

const storeToken = (token) => {
  localStorage.setItem('token', token)
  cookieUtils.setCookie('token', token)
}

const clearCredentials = () => {
  localStorage.removeItem('token')
  localStorage.removeItem('user_id')
  localStorage.removeItem('user_name')
  localStorage.removeItem('redirectUrl')
  localStorage.removeItem(MUST_CHANGE_PASSWORD_KEY)
  clearUserRole()
  cookieUtils.removeCookie('token')
}

const handleLoginSuccess = (response) => {
  storeToken(response.token)
  localStorage.setItem('user_id', response.user_id)
  localStorage.setItem('user_name', response.name)
  setUserRole(response.role)
  if (response.must_change_password) localStorage.setItem(MUST_CHANGE_PASSWORD_KEY, '1')
  else localStorage.removeItem(MUST_CHANGE_PASSWORD_KEY)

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

/**
 * 修改当前用户密码（明文提交，后端存 bcrypt）。成功后旧 token 失效，改用返回的新 token。
 */
export const changePassword = ({ oldPassword, newPassword }) => api.put('/user/password', {
  old_password: oldPassword,
  new_password: newPassword
}, { skipGlobalErrorMessage: true }).then(response => {
  if (response.data?.token) storeToken(response.data.token)
  localStorage.removeItem(MUST_CHANGE_PASSWORD_KEY)
  return response.data
})

export const logout = () => {
  clearCredentials()
  window.location.replace('/login')
}
