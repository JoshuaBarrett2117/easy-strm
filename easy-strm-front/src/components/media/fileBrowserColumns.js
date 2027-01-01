// 文件浏览表格：文件类型判断、大小格式化与列定义。
import { h } from 'vue'
import { NButton, NDropdown, NIcon, NTooltip } from 'naive-ui'
import {
  ChevronDownOutline,
  CreateOutline,
  DocumentTextOutline,
  FileTrayFullOutline,
  FolderOpenOutline,
  HeadsetOutline,
  SparklesOutline,
  TrashOutline,
  VideocamOutline
} from '@vicons/ionicons5'

/**
 * 格式化文件大小
 */
export const formatFileSize = (bytes) => {
  if (!bytes || bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

/**
 * 根据文件扩展名获取文件类型
 */
export const getFileType = (filename) => {
  if (!filename) return 'other'
  const ext = filename.split('.').pop()?.toLowerCase() || ''
  const videoExts = ['mp4', 'mkv', 'avi', 'mov', 'wmv', 'flv', 'webm', 'm4v', 'rmvb', 'rm', 'ts', 'm2ts', 'mpg', 'mpeg']
  const audioExts = ['mp3', 'flac', 'wav', 'aac', 'ogg', 'wma', 'm4a', 'ape', 'alac']
  const docExts = ['txt', 'pdf', 'doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'md', 'json', 'xml']
  if (videoExts.includes(ext)) return 'video'
  if (audioExts.includes(ext)) return 'audio'
  if (docExts.includes(ext)) return 'document'
  return 'other'
}

export const renderIcon = (icon) => () => h(NIcon, { component: icon })

/**
 * 文件列表列定义。render 中读取的 ref（isCloud115 / isMobile）会被表格渲染副作用跟踪，自动响应更新。
 * @param {object} ctx
 * @param {import('vue').Ref<boolean>} ctx.isCloud115
 * @param {import('vue').Ref<boolean>} ctx.isMobile
 * @param {(event: string, row: object) => void} ctx.emit 行操作：identify / rename / single-organize / scrape / delete-file
 */
export function createFileBrowserColumns({ isCloud115, isMobile, emit, openDirectory }) {

  const renderRowIcon = (row) => {
    if (row.is_dir) {
      return h(NIcon, { component: FolderOpenOutline, class: 'shrink-0 text-xl text-amber-500' })
    }
    const type = getFileType(row.name)
    if (type === 'video') {
      return h(NIcon, { component: VideocamOutline, class: 'shrink-0 text-lg text-cyan-500' })
    }
    if (type === 'audio') {
      return h(NIcon, { component: HeadsetOutline, class: 'shrink-0 text-lg text-emerald-500' })
    }
    return h(NIcon, { component: DocumentTextOutline, class: 'shrink-0 text-lg text-slate-400' })
  }

  /** 行操作：桌面端按钮组 */
  const renderDesktopRowActions = (row) => {
    const buttons = [
      h(NButton, {
        size: 'small',
        type: 'primary',
        onClick: () => emit('identify', row)
      }, { icon: renderIcon(SparklesOutline), default: () => '识别' }),
      h(NTooltip, { disabled: !isCloud115.value, placement: 'top' }, {
        trigger: () => h(NButton, {
          size: 'small',
          type: 'warning',
          disabled: isCloud115.value,
          onClick: () => emit('rename', row)
        }, { icon: renderIcon(CreateOutline), default: () => '重命名' }),
        default: () => '115 云盘暂不支持单独批量重命名，请使用整理功能'
      })
    ]
    if (row.is_dir || getFileType(row.name) === 'video') {
      buttons.push(h(NButton, {
        size: 'small',
        type: 'success',
        onClick: () => emit('single-organize', row)
      }, { icon: renderIcon(FileTrayFullOutline), default: () => '整理' }))
    }
    if (!isCloud115.value && !row.is_dir && getFileType(row.name) === 'video') {
      buttons.push(h(NButton, {
        size: 'small',
        type: 'info',
        onClick: () => emit('scrape', row)
      }, { icon: renderIcon(DocumentTextOutline), default: () => '刮削' }))
    }
    buttons.push(h(NButton, {
      size: 'small',
      type: 'error',
      onClick: () => emit('delete-file', row)
    }, { icon: renderIcon(TrashOutline), default: () => '删除' }))
    return h('div', { class: 'flex flex-wrap items-center justify-center gap-1' }, buttons)
  }

  /** 行操作：移动端下拉菜单 */
  const buildRowActionOptions = (row) => {
    const options = [
      { label: '识别', key: 'identify', icon: renderIcon(SparklesOutline) },
      { label: '重命名', key: 'rename', disabled: isCloud115.value, icon: renderIcon(CreateOutline) }
    ]
    if (row.is_dir || getFileType(row.name) === 'video') {
      options.push({ label: '整理', key: 'single-organize', icon: renderIcon(FileTrayFullOutline) })
    }
    if (!isCloud115.value && !row.is_dir && getFileType(row.name) === 'video') {
      options.push({ label: '刮削', key: 'scrape', icon: renderIcon(DocumentTextOutline) })
    }
    options.push({ type: 'divider', key: 'divider-delete' })
    options.push({ label: '删除', key: 'delete-file', icon: renderIcon(TrashOutline) })
    return options
  }

  const renderMobileRowActions = (row) => h(NDropdown, {
    trigger: 'click',
    options: buildRowActionOptions(row),
    onSelect: (key) => emit(key, row)
  }, {
    default: () => h(NButton, {
      size: 'small',
      type: 'primary',
      iconPlacement: 'right'
    }, { icon: renderIcon(ChevronDownOutline), default: () => '操作' })
  })

  return [
    { type: 'selection', width: 48 },
    {
      title: '文件名',
      key: 'name',
      minWidth: 300,
      // 目录名单击即可进入（双击整行同样有效），窄屏上不用双击
      render: (row) => (row.is_dir && openDirectory
        ? h('button', {
          type: 'button',
          class: 'flex items-center gap-2 text-left font-medium text-slate-800 hover:text-cyan-600 dark:text-white dark:hover:text-cyan-300',
          title: '进入目录',
          onClick: (event) => { event.stopPropagation(); openDirectory(row) }
        }, [renderRowIcon(row), h('span', { class: 'break-all' }, row.name)])
        : h('div', {
          class: [
            'flex items-center gap-2',
            row.is_dir ? 'cursor-pointer font-medium text-slate-800 dark:text-white' : ''
          ]
        }, [
          renderRowIcon(row),
          h('span', { class: 'break-all' }, row.name)
        ]))
    },
    {
      title: '大小',
      key: 'size',
      width: 110,
      align: 'center',
      render: (row) => (row.is_dir ? '-' : formatFileSize(row.size))
    },
    { title: '修改时间', key: 'modify_time', width: 170, align: 'center' },
    {
      title: 'TMDB识别',
      key: 'tmdb_title',
      minWidth: 200,
      render: (row) => (row.tmdb_title
        ? h('span', row.tmdb_title)
        : h('span', { class: 'text-xs text-slate-400 dark:text-slate-500' }, '未识别'))
    },
    {
      title: '操作',
      key: 'actions',
      width: isMobile.value ? 120 : 360,
      align: 'center',
      fixed: 'right',
      render: (row) => (isMobile.value ? renderMobileRowActions(row) : renderDesktopRowActions(row))
    }
  ]
}
