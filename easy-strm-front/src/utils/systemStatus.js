// 侧栏状态卡：读取 /api/system/status（PG、Redis、115 账号、STRM 签名）。
// 用 fetch 而不是全局 axios：Redis 断开时鉴权会返回 401/500，这里只把卡片标红，不触发“登录已过期”跳转。

const ACCOUNT_BAD = (account) => account && account.ok === false

/** 把接口结果归纳为状态卡展示：level = ok | warn | error。 */
export const summarizeSystemStatus = (data, failure = '') => {
  if (failure || !data) {
    return { level: 'error', title: '状态未知', detail: failure || '无法获取服务状态' }
  }
  const checks = data.checks || {}
  const down = ['postgres', 'redis'].filter(name => checks[name] && checks[name].status !== 'ok')
  if (down.length) {
    const label = { postgres: 'PostgreSQL', redis: 'Redis' }
    return { level: 'error', title: '服务异常', detail: `${down.map(name => label[name]).join('、')} 不可用` }
  }
  if (checks.cloud115 && checks.cloud115.status !== 'ok') {
    return { level: 'error', title: '服务异常', detail: '读取 115 账号失败' }
  }
  const bad = (data.accounts || []).filter(ACCOUNT_BAD)
  if (bad.length) {
    return { level: 'warn', title: '账号需处理', detail: `${bad.map(account => account.name || `#${account.id}`).join('、')} 状态异常` }
  }
  const count = (data.accounts || []).length
  return { level: 'ok', title: '服务运行正常', detail: `数据库、Redis 正常 · 115 账号 ${count} 个` }
}

/** 拉取一次状态；失败返回 { data: null, failure }。 */
export const fetchSystemStatus = async (fetchImpl = globalThis.fetch, storage = globalThis.localStorage) => {
  try {
    const token = storage?.getItem?.('token')
    const response = await fetchImpl('/api/system/status', {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
      credentials: 'include',
      cache: 'no-store'
    })
    if (!response.ok) return { data: null, failure: `状态接口返回 ${response.status}` }
    const body = await response.json()
    return { data: body?.data || null, failure: body?.data ? '' : '状态接口无数据' }
  } catch {
    return { data: null, failure: '无法连接后端' }
  }
}

export const SYSTEM_STATUS_INTERVAL = 60 * 1000
