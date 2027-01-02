import {
  alertDark, avatarDark, badgeDark, breadcrumbDark, buttonDark, cardDark, checkboxDark, collapseDark,
  commonDark, dataTableDark, datePickerDark, descriptionsDark, dialogDark, dividerDark, drawerDark,
  dropdownDark, emptyDark, formDark, iconDark, inputDark, inputNumberDark, listDark, loadingBarDark,
  messageDark, modalDark, notificationDark, paginationDark, popconfirmDark, popoverDark, progressDark,
  radioDark, rateDark, scrollbarDark, selectDark, spaceDark, spinDark, switchDark, tabsDark, tagDark,
  thingDark, timePickerDark, tooltipDark, treeDark, treeSelectDark, uploadDark
} from 'naive-ui'
// 以下三个没有从 naive-ui 根入口导出，按深路径引入（naive-ui 没有 exports 字段限制）。
import { ellipsisDark } from 'naive-ui/es/ellipsis/styles/index.mjs'
import { imageDark } from 'naive-ui/es/image/styles/index.mjs'
import { skeletonDark } from 'naive-ui/es/skeleton/styles/index.mjs'

/**
 * 只包含项目实际用到的组件深色样式。
 * naive-ui 的 darkTheme 包含全部约 90 个组件（日历、穿梭框、水印……），整包引入会让主包多约 68KB。
 * 组件的内部依赖（如 Select 的 InternalSelection）通过各自主题的 peers 自动带上。
 * 新增使用某个 Naive 组件时，如果深色下样式不对，在这里补上它的 xxxDark。
 */
export const darkTheme = {
  name: 'dark',
  common: commonDark,
  Alert: alertDark,
  Avatar: avatarDark,
  Badge: badgeDark,
  Breadcrumb: breadcrumbDark,
  Button: buttonDark,
  Card: cardDark,
  Checkbox: checkboxDark,
  Collapse: collapseDark,
  DataTable: dataTableDark,
  DatePicker: datePickerDark,
  Descriptions: descriptionsDark,
  Dialog: dialogDark,
  Divider: dividerDark,
  Drawer: drawerDark,
  Dropdown: dropdownDark,
  Ellipsis: ellipsisDark,
  Empty: emptyDark,
  Form: formDark,
  Icon: iconDark,
  Image: imageDark,
  Input: inputDark,
  InputNumber: inputNumberDark,
  List: listDark,
  LoadingBar: loadingBarDark,
  Message: messageDark,
  Modal: modalDark,
  Notification: notificationDark,
  Pagination: paginationDark,
  Popconfirm: popconfirmDark,
  Popover: popoverDark,
  Progress: progressDark,
  Radio: radioDark,
  Rate: rateDark,
  Scrollbar: scrollbarDark,
  Select: selectDark,
  Skeleton: skeletonDark,
  Space: spaceDark,
  Spin: spinDark,
  Switch: switchDark,
  Tabs: tabsDark,
  Tag: tagDark,
  Thing: thingDark,
  TimePicker: timePickerDark,
  Tooltip: tooltipDark,
  Tree: treeDark,
  TreeSelect: treeSelectDark,
  Upload: uploadDark
}
