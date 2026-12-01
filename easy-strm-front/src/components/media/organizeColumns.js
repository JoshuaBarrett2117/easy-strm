// 整理对话框的表格列。render 中读取的 ref 会被表格渲染副作用跟踪，自动响应更新。
import { h } from 'vue'
import { NButton, NIcon, NInput, NTag } from 'naive-ui'
import { CreateOutline } from '@vicons/ionicons5'

/**
 * 预览表格列。
 * @param {object} ctx
 * @param {import('vue').Ref<string>} ctx.editingNewNameKey 正在编辑新文件名的行
 * @param {import('vue').Ref<string>} ctx.updatingPreviewRowKey 正在刷新预览的行
 * @param {(row: object) => string} ctx.getOverrideKey
 * @param {(row: object) => void} ctx.onStartEditNewName
 * @param {(row: object) => void} ctx.onConfirmEditNewName
 * @param {(row: object) => void} ctx.onIdentify 手动识别
 */
export function createPreviewColumns(ctx) {
  return [
    { title: '原文件名', key: 'file_name', minWidth: 220 },
    {
      title: '识别结果',
      key: 'title',
      minWidth: 180,
      render: (row) => h('div', { class: 'flex flex-wrap items-center gap-2' }, [
        h('span', row.title || '-'),
        row.manual_override
          ? h(NTag, { type: 'warning', size: 'small' }, { default: () => '已手动修正' })
          : null,
        row.ai_used
          ? h(NTag, { type: 'info', size: 'small' }, { default: () => 'AI辅助' })
          : null
      ])
    },
    {
      title: '新文件名',
      key: 'new_name',
      minWidth: 220,
      render: (row) => {
        const key = ctx.getOverrideKey(row)
        if (ctx.editingNewNameKey.value === key) {
          return h(NInput, {
            value: row.new_name,
            size: 'small',
            onUpdateValue: (value) => { row.new_name = value },
            onBlur: () => ctx.onConfirmEditNewName(row),
            onKeyup: (event) => {
              if (event.key === 'Enter') ctx.onConfirmEditNewName(row)
            }
          })
        }
        return h('div', { class: 'group flex items-center gap-1' }, [
          h('span', row.new_name),
          h(NButton, {
            size: 'tiny',
            text: true,
            type: 'primary',
            'aria-label': '编辑新文件名',
            class: 'shrink-0 opacity-0 transition-opacity group-hover:opacity-100',
            onClick: () => ctx.onStartEditNewName(row)
          }, { icon: () => h(NIcon, { component: CreateOutline }) })
        ])
      }
    },
    { title: '目标路径', key: 'new_path', minWidth: 260, ellipsis: { tooltip: true } },
    {
      title: '状态',
      key: 'status',
      width: 140,
      align: 'center',
      render: (row) => {
        if (ctx.updatingPreviewRowKey.value === ctx.getOverrideKey(row)) {
          return h(NTag, { type: 'info', size: 'small' }, { default: () => '更新中' })
        }
        if (row.identify_error) {
          return h(NTag, { type: 'error', size: 'small' }, { default: () => '识别失败' })
        }
        if (row.manual_override) {
          return h(NTag, { type: 'warning', size: 'small' }, { default: () => '已修正' })
        }
        if (row.conflict) {
          return h(NTag, { type: 'warning', size: 'small' }, { default: () => '存在冲突' })
        }
        return h(NTag, { type: 'success', size: 'small' }, { default: () => '可执行' })
      }
    },
    {
      title: '操作',
      key: 'actions',
      width: 120,
      align: 'center',
      render: (row) => h(NButton, {
        size: 'small',
        type: row.manual_override ? 'warning' : 'default',
        loading: ctx.updatingPreviewRowKey.value === ctx.getOverrideKey(row),
        onClick: () => ctx.onIdentify(row)
      }, { default: () => (row.manual_override ? '重新修正' : '手动识别') })
    }
  ]
}

export const candidateColumns = [
  { title: '候选视频文件', key: 'file_name', minWidth: 240 },
  { title: '源路径', key: 'file_path', minWidth: 320, ellipsis: { tooltip: true } }
]
