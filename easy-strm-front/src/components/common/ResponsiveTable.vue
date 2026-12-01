<template>
  <n-data-table
    v-if="!mobile"
    v-bind="$attrs"
    :columns="columns"
    :data="data"
    :row-key="rowKey"
    :loading="loading"
    :pagination="pagination"
    :checked-row-keys="checkedRowKeys"
  >
    <template v-if="$slots.empty" #empty><slot name="empty" /></template>
  </n-data-table>

  <div v-else class="responsive-card-list" data-testid="responsive-card-list">
    <n-spin :show="!!loading">
      <div v-if="data && data.length" class="space-y-3">
        <div v-if="selectionColumn" class="flex items-center gap-2 px-1 text-xs text-slate-500">
          <n-checkbox :checked="allChecked" :indeterminate="someChecked && !allChecked" @update:checked="toggleAll">本页全选</n-checkbox>
          <span v-if="checkedSet.size">已选 {{ checkedSet.size }} 项</span>
        </div>
        <div
          v-for="(row, index) in data"
          :key="keyOf(row)"
          class="rounded-2xl border border-slate-200 bg-white p-3 shadow-sm dark:border-white/10 dark:bg-ink-900"
          data-testid="responsive-card"
        >
          <div class="flex items-start gap-2">
            <n-checkbox
              v-if="selectionColumn"
              class="mt-0.5"
              :checked="checkedSet.has(keyOf(row))"
              :disabled="isSelectionDisabled(row)"
              @update:checked="checked => toggleRow(row, checked)"
            />
            <div class="min-w-0 flex-1 break-words text-sm font-semibold text-slate-800 dark:text-slate-100">
              <cell-render :column="titleColumn" :row="row" :index="index" />
            </div>
            <n-button v-if="expandColumn && canExpand(row)" text size="small" type="primary" @click="toggleExpand(row)">{{ expanded.has(keyOf(row)) ? '收起' : '展开' }}</n-button>
          </div>
          <dl v-if="fieldColumns.length" class="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs">
            <template v-for="(column, columnIndex) in fieldColumns" :key="column.key || columnIndex">
              <dt class="whitespace-nowrap text-slate-400 dark:text-slate-500">{{ columnTitle(column) }}</dt>
              <dd class="min-w-0 break-words text-slate-600 dark:text-slate-300"><cell-render :column="column" :row="row" :index="index" /></dd>
            </template>
          </dl>
          <div v-if="expandColumn && expanded.has(keyOf(row))" class="mt-3 border-t border-slate-100 pt-3 dark:border-white/5">
            <component :is="() => expandColumn.renderExpand(row, index)" />
          </div>
          <div v-if="actionsColumn" class="mobile-card-actions mt-3 border-t border-slate-100 pt-2 dark:border-white/5">
            <cell-render :column="actionsColumn" :row="row" :index="index" />
          </div>
        </div>
      </div>
      <div v-else class="py-6">
        <slot name="empty"><n-empty description="暂无数据" /></slot>
      </div>
    </n-spin>
    <div v-if="mobilePagination" class="mt-3 flex justify-center">
      <n-pagination
        :page="mobilePagination.page"
        :page-size="mobilePagination.pageSize"
        :item-count="mobilePagination.itemCount"
        :page-count="mobilePagination.pageCount"
        :page-slot="5"
        size="small"
        @update:page="emitPage"
      />
    </div>
  </div>
</template>

<script setup>
// 表格 / 卡片自适应：宽屏渲染 n-data-table（属性与事件原样透传），窄屏（<768px）把同一份 columns 渲染成卡片：
// 标题取 mobileTitle 列（默认第一个非 ID 数据列），其余列为“标签：值”，操作列（key=actions）放在卡片底部；
// 列可用 mobileHidden: true 在卡片中隐藏；selection / expand 列分别变成勾选框与“展开”按钮。
import { computed, defineComponent, ref, useAttrs } from 'vue'
import { NButton, NCheckbox, NDataTable, NEmpty, NPagination, NSpin } from 'naive-ui'
import { useIsMobile } from '../../composables/useIsMobile'

defineOptions({ inheritAttrs: false })

const props = defineProps({
  columns: { type: Array, default: () => [] },
  data: { type: Array, default: () => [] },
  rowKey: { type: Function, default: row => row.id },
  loading: { type: Boolean, default: false },
  pagination: { type: [Object, Boolean], default: undefined },
  checkedRowKeys: { type: Array, default: undefined },
  // 测试或特殊场景可强制卡片视图；默认按视口宽度判断
  forceMobile: { type: Boolean, default: false }
})
const attrs = useAttrs()
const viewportMobile = useIsMobile()
const mobile = computed(() => props.forceMobile || viewportMobile.value)

const CellRender = defineComponent({
  props: { column: Object, row: Object, index: Number },
  setup(cellProps) {
    return () => {
      const { column, row, index } = cellProps
      if (!column) return null
      if (typeof column.render === 'function') return column.render(row, index)
      const value = row?.[column.key]
      return value === null || value === undefined || value === '' ? '-' : String(value)
    }
  }
})

const leafColumns = computed(() => props.columns.flatMap(column => (Array.isArray(column.children) ? column.children : [column])))
const selectionColumn = computed(() => leafColumns.value.find(column => column.type === 'selection'))
const expandColumn = computed(() => leafColumns.value.find(column => column.type === 'expand' && typeof column.renderExpand === 'function'))
const actionsColumn = computed(() => leafColumns.value.find(column => column.key === 'actions' || column.key === 'action' || column.mobileActions || (!column.key && column.title === '操作')))
const dataColumns = computed(() => leafColumns.value.filter(column => !column.type && column !== actionsColumn.value && !column.mobileHidden))
const titleColumn = computed(() => dataColumns.value.find(column => column.mobileTitle) || dataColumns.value.find(column => column.key !== 'id') || dataColumns.value[0])
const fieldColumns = computed(() => dataColumns.value.filter(column => column !== titleColumn.value))
const columnTitle = column => (typeof column.title === 'function' ? column.title(column) : column.title)

const keyOf = row => props.rowKey(row)
const checkedSet = computed(() => new Set(props.checkedRowKeys || []))
const isSelectionDisabled = row => (typeof selectionColumn.value?.disabled === 'function' ? selectionColumn.value.disabled(row) : false)
const selectableKeys = computed(() => props.data.filter(row => !isSelectionDisabled(row)).map(keyOf))
const allChecked = computed(() => selectableKeys.value.length > 0 && selectableKeys.value.every(key => checkedSet.value.has(key)))
const someChecked = computed(() => selectableKeys.value.some(key => checkedSet.value.has(key)))
const emitChecked = keys => {
  const handler = attrs['onUpdate:checkedRowKeys'] || attrs['onUpdate:checked-row-keys']
  if (typeof handler === 'function') handler(keys)
  else if (Array.isArray(handler)) handler.forEach(fn => fn(keys))
}
const toggleRow = (row, checked) => {
  const next = new Set(checkedSet.value)
  if (checked) next.add(keyOf(row))
  else next.delete(keyOf(row))
  emitChecked([...next])
}
const toggleAll = checked => {
  const next = new Set(checkedSet.value)
  selectableKeys.value.forEach(key => (checked ? next.add(key) : next.delete(key)))
  emitChecked([...next])
}

const canExpand = row => (typeof expandColumn.value?.expandable === 'function' ? expandColumn.value.expandable(row) : true)
const expanded = ref(new Set())
const toggleExpand = row => {
  const next = new Set(expanded.value)
  const key = keyOf(row)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  expanded.value = next
}

// 远程分页（n-data-table 的 pagination 对象）在卡片视图下用独立分页条；页码变化沿用表格的 update:page 事件。
const mobilePagination = computed(() => {
  const pagination = props.pagination
  if (!pagination || typeof pagination !== 'object') return null
  const itemCount = Number(pagination.itemCount || 0)
  const pageSize = Number(pagination.pageSize || 10)
  if (!pagination.pageCount && itemCount <= pageSize) return null
  return pagination
})
const emitPage = page => {
  const handler = attrs['onUpdate:page']
  if (typeof handler === 'function') handler(page)
  else if (Array.isArray(handler)) handler.forEach(fn => fn(page))
  else if (typeof props.pagination?.onUpdatePage === 'function') props.pagination.onUpdatePage(page)
  else if (typeof props.pagination?.onChange === 'function') props.pagination.onChange(page)
}
</script>

<style scoped>
.mobile-card-actions :deep(> div) {
  flex-wrap: wrap;
  justify-content: flex-start;
}
</style>
