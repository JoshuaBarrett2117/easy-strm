/**
 * 全局主题定义（v2 视觉体系）
 * - 主操作色：靛紫（Indigo-Violet），媒体状态强调色：青（Cyan）。
 * - 深浅主题共享尺寸、圆角与交互语义，只调整表面、边界与文字对比度。
 * - 与 style.css 中的 CSS 变量保持同一套取值，Tailwind 与 Naive UI 视觉一致。
 */

export const brand = {
  // 深色主题：提亮，保证在深底上的对比度
  primary: '#8f8cff',
  primaryHover: '#a9a7ff',
  primaryPressed: '#7672f2',
  // 浅色主题：加深，保证白底上文字可读
  primaryLight: '#5650e6',
  primaryLightHover: '#6a65f0',
  primaryLightPressed: '#453fd0'
}

const status = {
  success: '#10b981',
  successHover: '#34d399',
  successPressed: '#059669',
  warning: '#f59e0b',
  warningHover: '#fbbf24',
  warningPressed: '#d97706',
  error: '#ef4444',
  errorHover: '#f87171',
  errorPressed: '#dc2626',
  info: '#0ea5e9',
  infoHover: '#38bdf8',
  infoPressed: '#0284c7'
}

const fontFamily = '"Inter var", Inter, "SF Pro Text", -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "HarmonyOS Sans SC", "MiSans", "Hiragino Sans GB", "Microsoft YaHei", sans-serif'
const fontFamilyMono = '"JetBrains Mono", "SF Mono", "Cascadia Code", Menlo, Consolas, "Liberation Mono", monospace'
const easeOut = 'cubic-bezier(0.22, 1, 0.36, 1)'

const shared = {
  common: {
    fontFamily,
    fontFamilyMono,
    fontWeightStrong: '650',
    borderRadius: '10px',
    borderRadiusSmall: '8px',
    heightTiny: '24px',
    heightSmall: '30px',
    heightMedium: '36px',
    heightLarge: '42px',
    heightHuge: '48px',
    fontSizeMedium: '14px',
    cubicBezierEaseInOut: 'cubic-bezier(0.4, 0, 0.2, 1)',
    cubicBezierEaseOut: easeOut
  },
  Button: {
    borderRadiusTiny: '7px',
    borderRadiusSmall: '8px',
    borderRadiusMedium: '10px',
    borderRadiusLarge: '12px',
    paddingMedium: '0 16px',
    paddingLarge: '0 20px',
    fontWeight: '600',
    textColorPrimary: '#ffffff',
    textColorHoverPrimary: '#ffffff',
    textColorPressedPrimary: '#ffffff',
    textColorFocusPrimary: '#ffffff'
  },
  Card: {
    borderRadius: '18px',
    paddingMedium: '20px 22px 22px',
    titleFontSizeMedium: '16px',
    titleFontWeight: '700'
  },
  Dialog: { borderRadius: '18px', padding: '22px 24px', titleFontSize: '17px', titleFontWeight: '700', iconSize: '24px' },
  Modal: { borderRadius: '18px' },
  Drawer: { titleFontWeight: '700', headerPadding: '18px 22px', bodyPadding: '18px 22px', footerPadding: '14px 22px' },
  DataTable: {
    borderRadius: '14px',
    thFontWeight: '650',
    thPaddingMedium: '11px 14px',
    tdPaddingMedium: '12px 14px',
    thPaddingSmall: '8px 12px',
    tdPaddingSmall: '8px 12px'
  },
  Input: { borderRadius: '10px', paddingMedium: '0 12px' },
  InputNumber: { peers: { Input: { borderRadius: '10px' } } },
  Select: { peers: { InternalSelection: { borderRadius: '10px' }, InternalSelectMenu: { borderRadius: '12px' } } },
  DatePicker: { peers: { Input: { borderRadius: '10px' } } },
  Tag: { borderRadius: '999px', fontWeightStrong: '600', heightSmall: '22px', heightMedium: '26px', padding: '0 10px' },
  Alert: { borderRadius: '14px', padding: '13px 16px', iconSize: '20px', titleFontWeight: '650' },
  Tabs: {
    tabFontWeightActive: '650',
    tabFontWeight: '500',
    tabBorderRadius: '9px',
    tabGapMediumSegment: '2px',
    tabPaddingMediumSegment: '6px 14px',
    tabPaddingMediumLine: '10px 2px',
    tabGapMediumLine: '28px',
    tabGapSmallLine: '22px',
    panePaddingMedium: '16px 0 0 0'
  },
  Tooltip: { borderRadius: '9px', padding: '7px 11px' },
  Popover: { borderRadius: '12px', padding: '10px 14px' },
  Dropdown: { borderRadius: '12px', optionHeightMedium: '36px', padding: '6px' },
  Pagination: { itemBorderRadius: '9px', itemFontWeightActive: '650' },
  Progress: { railHeight: '8px' },
  Switch: { railHeightMedium: '22px', railWidthMedium: '42px', buttonHeightMedium: '18px', buttonWidthMedium: '18px' },
  Checkbox: { borderRadius: '6px', sizeMedium: '17px' },
  Message: { borderRadius: '12px', padding: '10px 16px', iconMargin: '0 10px 0 0' },
  Notification: { borderRadius: '16px' },
  Descriptions: { thFontWeight: '600' },
  Empty: { iconSizeMedium: '44px' },
  Collapse: { titleFontWeight: '650' }
}

export const themeOverridesDark = {
  ...shared,
  common: {
    ...shared.common,
    primaryColor: brand.primary,
    primaryColorHover: brand.primaryHover,
    primaryColorPressed: brand.primaryPressed,
    primaryColorSuppl: brand.primaryHover,
    bodyColor: '#07090f',
    cardColor: '#0e121c',
    modalColor: '#111623',
    popoverColor: '#161c2b',
    tableColor: 'rgba(14, 18, 28, 0.6)',
    tableHeaderColor: 'rgba(255, 255, 255, 0.03)',
    inputColor: 'rgba(255, 255, 255, 0.035)',
    inputColorDisabled: 'rgba(255, 255, 255, 0.02)',
    actionColor: 'rgba(255, 255, 255, 0.03)',
    hoverColor: 'rgba(255, 255, 255, 0.06)',
    tagColor: 'rgba(255, 255, 255, 0.06)',
    borderColor: 'rgba(255, 255, 255, 0.09)',
    dividerColor: 'rgba(255, 255, 255, 0.07)',
    textColorBase: '#eef1f8',
    textColor1: '#eef1f8',
    textColor2: '#c3cadb',
    textColor3: '#8590a6',
    placeholderColor: '#5f6a80'
  },
  DataTable: {
    ...shared.DataTable,
    thColor: 'rgba(255, 255, 255, 0.03)',
    tdColor: 'transparent',
    tdColorHover: 'rgba(143, 140, 255, 0.07)',
    tdColorStriped: 'rgba(255, 255, 255, 0.018)',
    borderColor: 'rgba(255, 255, 255, 0.06)'
  },
  // 深色主题下实心主按钮使用更饱和的靛紫，保证白字对比度（WCAG AA）
  Button: {
    ...shared.Button,
    colorPrimary: '#625bf0',
    colorHoverPrimary: '#7069fa',
    colorPressedPrimary: '#5049dc',
    colorFocusPrimary: '#7069fa',
    borderPrimary: '1px solid #625bf0',
    borderHoverPrimary: '1px solid #7069fa',
    borderPressedPrimary: '1px solid #5049dc',
    borderFocusPrimary: '1px solid #7069fa'
  },
  Tooltip: { ...shared.Tooltip, color: '#1d2436', textColor: '#eef1f8' },
  Tabs: { ...shared.Tabs, colorSegment: 'rgba(255, 255, 255, 0.045)', tabColorSegment: 'rgba(255, 255, 255, 0.09)' }
}

export const themeOverridesLight = {
  ...shared,
  common: {
    ...shared.common,
    primaryColor: brand.primaryLight,
    primaryColorHover: brand.primaryLightHover,
    primaryColorPressed: brand.primaryLightPressed,
    primaryColorSuppl: brand.primaryLightHover,
    // 浅色主题统一状态色；深色主题沿用 Naive 深色默认值（更亮，配深色按钮文字）
    successColor: status.success,
    successColorHover: status.successHover,
    successColorPressed: status.successPressed,
    successColorSuppl: status.successHover,
    warningColor: status.warning,
    warningColorHover: status.warningHover,
    warningColorPressed: status.warningPressed,
    warningColorSuppl: status.warningHover,
    errorColor: status.error,
    errorColorHover: status.errorHover,
    errorColorPressed: status.errorPressed,
    errorColorSuppl: status.errorHover,
    infoColor: status.info,
    infoColorHover: status.infoHover,
    infoColorPressed: status.infoPressed,
    infoColorSuppl: status.infoHover,
    bodyColor: '#f4f6fb',
    cardColor: '#ffffff',
    modalColor: '#ffffff',
    popoverColor: '#ffffff',
    tableColor: '#ffffff',
    tableHeaderColor: '#f7f8fc',
    inputColor: '#ffffff',
    inputColorDisabled: '#f3f5f9',
    actionColor: '#f8f9fc',
    hoverColor: 'rgba(86, 80, 230, 0.06)',
    tagColor: '#f1f3f8',
    borderColor: 'rgba(30, 41, 59, 0.13)',
    dividerColor: 'rgba(30, 41, 59, 0.08)',
    textColorBase: '#121a2c',
    textColor1: '#121a2c',
    textColor2: '#3f4a5f',
    textColor3: '#7a8599',
    placeholderColor: '#a2abbb'
  },
  DataTable: {
    ...shared.DataTable,
    thColor: '#f7f8fc',
    tdColorHover: 'rgba(86, 80, 230, 0.045)',
    tdColorStriped: '#fafbfd',
    borderColor: 'rgba(30, 41, 59, 0.07)'
  },
  Tooltip: { ...shared.Tooltip, color: '#121a2c', textColor: '#f4f6fb' },
  Tabs: { ...shared.Tabs, colorSegment: '#eef0f6', tabColorSegment: '#ffffff' }
}
