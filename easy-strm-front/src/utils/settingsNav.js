// 系统设置左侧二级导航。识别相关配置（TMDB / MetaTube / 命名模板）已移到“识别与命名”页。
export const SETTINGS_NAV = [
  {
    title: '基础',
    items: [
      { name: 'general', label: '日志与任务历史' },
      { name: 'share', label: '分享任务' },
      { name: 'proxy', label: '网络代理' }
    ]
  },
  {
    title: '媒体处理',
    items: [
      { name: 'scrape', label: '刮削' },
      { name: 'mdc', label: 'MDC-NG' },
      { name: 'recognition', label: '识别与命名' }
    ]
  },
  {
    title: '接入与推送',
    items: [
      { name: 'api', label: 'API 配置' },
      { name: 'notify', label: '通知' },
      { name: 'telegram', label: 'Telegram' },
      { name: 'wecom', label: '企业微信' }
    ]
  }
]

export const SETTINGS_SECTIONS = SETTINGS_NAV.flatMap(group => group.items.map(item => item.name))
export const DEFAULT_SETTINGS_SECTION = 'general'

// 旧版设置页标签名 → 新分块（旧链接 ?tab=basic 等仍可用）
const LEGACY_TABS = { basic: 'general', notification: 'notify', naming: 'recognition', tmdb: 'recognition', metatube: 'recognition' }

export const resolveSettingsSection = (value) => {
  const name = Array.isArray(value) ? value[0] : value
  if (SETTINGS_SECTIONS.includes(name)) return name
  return LEGACY_TABS[name] || DEFAULT_SETTINGS_SECTION
}

// 识别与命名页的标签
export const RECOGNITION_TABS = [
  { name: 'rules', label: '整理规则' },
  { name: 'test', label: '识别测试' },
  { name: 'ai', label: 'AI 辅助识别' },
  { name: 'tmdb', label: 'TMDB' },
  { name: 'metatube', label: 'MetaTube' },
  { name: 'naming', label: '命名模板' }
]
export const resolveRecognitionTab = (value) => {
  const name = Array.isArray(value) ? value[0] : value
  return RECOGNITION_TABS.some(tab => tab.name === name) ? name : 'rules'
}
