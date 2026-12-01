<!-- MediaSourceFormDialog - 新增/编辑媒体源（本地存储 / 115 云盘） -->
<template>
  <n-modal
    v-model:show="dialogVisible"
    preset="card"
    :title="dialogTitle"
    class="w-[92vw] max-w-2xl"
    :mask-closable="false"
  >
    <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
      <div class="grid gap-x-4 sm:grid-cols-2">
        <n-form-item label="名称" path="name">
          <n-input v-model:value="form.name" placeholder="请输入媒体源名称" />
        </n-form-item>
        <n-form-item label="类型" path="source_type">
          <n-radio-group v-model:value="form.source_type" @update:value="handleSourceTypeChange">
            <n-radio value="local">本地存储</n-radio>
            <n-radio value="cloud115">115云盘</n-radio>
          </n-radio-group>
        </n-form-item>
        <n-form-item label="媒体源状态">
          <div class="w-full">
            <n-switch v-model:value="form.enabled">
              <template #checked>启用</template>
              <template #unchecked>停用</template>
            </n-switch>
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">停用后不会启动目录监控或自动整理。</p>
          </div>
        </n-form-item>
        <n-form-item label="路径" path="path" class="sm:col-span-2">
          <TargetFolderPicker
            v-if="form.source_type === 'cloud115'"
            :cloud-115-id="form.cloud115_id || 0"
            :default-path="form.path"
            placeholder="请选择媒体源根目录"
            @update:path="form.path = $event"
          />
          <n-input v-else v-model:value="form.path" placeholder="请输入本地绝对路径" />
        </n-form-item>
        <n-form-item v-if="form.source_type === 'cloud115'" label="关联账号" path="cloud115_id">
          <n-select
            v-model:value="form.cloud115_id"
            placeholder="请选择115账号"
            :options="cloud115Options"
            @update:value="handleCloud115AccountChange"
          />
        </n-form-item>
        <n-form-item v-if="form.source_type === 'cloud115'" label="监控目录" path="watch_path">
          <div class="w-full">
            <TargetFolderPicker
              :cloud-115-id="form.cloud115_id || 0"
              :default-path="form.watch_path"
              placeholder="请选择要轮询的 115 目录"
              @update:path="form.watch_path = $event"
            />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">保存为绝对路径，例如 /影视资源；可以和媒体源根目录不同。</p>
          </div>
        </n-form-item>
        <n-form-item v-if="form.source_type !== 'cloud115'" label="整理目标目录" path="organize_target_path" class="sm:col-span-2">
          <div class="w-full">
            <n-input
              v-model:value="form.organize_target_path"
              placeholder="如 /已整理，留空则使用媒体源路径作为默认目标"
            />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">整理时文件将以此路径为根目录进行分类分发。</p>
          </div>
        </n-form-item>
      </div>

      <n-divider title-placement="left">整理默认配置</n-divider>

      <div class="grid gap-x-4 sm:grid-cols-2">
        <n-form-item label="媒体类型" path="media_type">
          <div class="w-full">
            <n-select v-model:value="form.media_type" :options="mediaTypeOptions" />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">自动整理时默认采用的媒体类型筛选条件。</p>
          </div>
        </n-form-item>
        <n-form-item label="元数据来源" path="metadata_source">
          <div class="w-full">
            <n-select v-model:value="form.metadata_source" :options="metadataSourceOptions" />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">自动跟随系统设置；TMDB 或 MetaTube 会强制该媒体源使用指定来源。剧集固定使用 TMDB。</p>
          </div>
        </n-form-item>
        <n-form-item label="冲突策略" path="conflict_policy">
          <div class="w-full">
            <n-select v-model:value="form.conflict_policy" :options="conflictPolicyOptions" />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">目标已存在同名文件时的默认处理方式。</p>
          </div>
        </n-form-item>
        <n-form-item label="整理方式" path="operation_mode" class="sm:col-span-2">
          <div class="w-full">
            <n-select v-model:value="form.operation_mode" :options="operationModeOptions" />
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">
              {{ form.source_type === 'cloud115' ? '115 云盘不支持硬链接和软链接，保存时会自动回退为安全模式。' : '本地源可选硬链接或软链接以节省磁盘空间。' }}
            </p>
          </div>
        </n-form-item>
      </div>

      <template v-if="form.source_type === 'cloud115'">
        <div class="mb-4 rounded-2xl border border-cyan-500/20 bg-cyan-500/5 p-4">
          <div class="mb-3 flex flex-wrap items-start justify-between gap-3">
            <div>
              <div class="text-sm font-bold text-slate-800 dark:text-white">115自动监控整理</div>
              <div class="mt-1 text-xs leading-relaxed text-slate-500 dark:text-slate-400">监听 115 媒体源中的新增文件，并自动进入整理流程。</div>
            </div>
            <n-tag :type="cloud115FeatureStatus.type" size="small">
              {{ cloud115FeatureStatus.label }}
            </n-tag>
          </div>
          <n-alert
            type="info"
            :closable="false"
            :show-icon="true"
            title="开启后会按轮询间隔扫描 115 目录，只处理新增文件，不影响已有文件。"
            class="mb-4"
          />
          <n-form-item label="整理目标目录" path="organize_target_path">
            <div class="w-full">
              <TargetFolderPicker
                :cloud-115-id="form.cloud115_id || 0"
                :default-path="form.organize_target_path"
                placeholder="请选择整理目标目录"
                @update:path="form.organize_target_path = $event"
              />
              <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">建议为 115 自动监控整理单独设置归档目录，便于后续浏览和复查。</p>
            </div>
          </n-form-item>
          <n-form-item label="目录监控">
            <div class="w-full">
              <n-switch v-model:value="form.watch_enabled" @update:value="handleWatchEnabledChange">
                <template #checked>开启</template>
                <template #unchecked>关闭</template>
              </n-switch>
              <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">开启后会按设定间隔轮询 115 云盘目录，发现新增文件后继续执行自动整理。</p>
            </div>
          </n-form-item>
          <n-form-item label="自动整理">
            <div class="w-full">
              <n-switch v-model:value="form.auto_organize" :disabled="!form.watch_enabled">
                <template #checked>开启</template>
                <template #unchecked>关闭</template>
              </n-switch>
              <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">
                {{ form.watch_enabled ? '发现新增文件后自动创建整理任务，结果可在任务列表中查看。' : '请先开启目录监控，自动整理才会生效。' }}
              </p>
            </div>
          </n-form-item>
          <n-form-item v-if="form.watch_enabled" label="轮询间隔">
            <div class="w-full">
              <div class="flex items-center gap-2">
                <n-input-number
                  v-model:value="form.watch_interval"
                  :min="60"
                  :max="86400"
                  :step="60"
                  class="w-[200px]"
                />
                <span class="text-[13px] text-slate-400 dark:text-slate-500">秒</span>
              </div>
              <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">建议 10 到 30 分钟之间，兼顾及时性和 115 轮询开销。</p>
            </div>
          </n-form-item>
        </div>
      </template>
      <template v-else>
        <n-form-item label="自动整理">
          <div class="w-full">
            <n-switch v-model:value="form.auto_organize">
              <template #checked>开启</template>
              <template #unchecked>关闭</template>
            </n-switch>
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">开启后，监控到新文件时会自动触发整理流程。</p>
          </div>
        </n-form-item>
        <n-form-item label="目录监控">
          <div class="w-full">
            <n-switch v-model:value="form.watch_enabled">
              <template #checked>开启</template>
              <template #unchecked>关闭</template>
            </n-switch>
            <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">本地目录使用 fsnotify 实时监控，115 云盘使用轮询监控。</p>
          </div>
        </n-form-item>
      </template>

      <n-form-item v-if="embyLibraries.length > 0" label="Emby媒体库">
        <div class="w-full">
          <n-select
            v-model:value="form.emby_library_id"
            placeholder="可选：绑定Emby媒体库"
            clearable
            :options="embyLibraryOptions"
          />
          <p class="mt-1 text-xs leading-relaxed text-slate-400 dark:text-slate-500">绑定后，该媒体源整理完成时会自动刷新对应的Emby媒体库。</p>
        </div>
      </n-form-item>
    </n-form>

    <template #action>
      <div class="flex flex-wrap justify-end gap-2">
        <n-button @click="dialogVisible = false">取消</n-button>
        <n-button type="primary" :loading="submitLoading" @click="handleSubmit">确定</n-button>
      </div>
    </template>
  </n-modal>
</template>

<script setup>
// 新增 / 编辑媒体源对话框：父组件通过 ref 调用 openCreate() / openEdit(row)，保存成功后发出 saved。
import { computed, ref } from 'vue'
import {
  NAlert,
  NButton,
  NDivider,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NModal,
  NRadio,
  NRadioGroup,
  NSelect,
  NSwitch,
  NTag,
  useMessage
} from 'naive-ui'
import TargetFolderPicker from '../resource/TargetFolderPicker.vue'
import { createMediaSource, updateMediaSource } from '../../utils/api/media'
import { buildMediaSourceForm, cloud115FeatureStatusOf, conflictPolicyOptions, mediaTypeOptions, metadataSourceOptions } from '../../utils/mediaSourceFormat'

const props = defineProps({
  cloud115List: { type: Array, default: () => [] },
  embyLibraries: { type: Array, default: () => [] }
})
const emit = defineEmits(['saved'])
const message = useMessage()

const dialogVisible = ref(false)
const dialogTitle = ref('新增媒体源')
const formRef = ref(null)
const submitLoading = ref(false)
const form = ref(buildMediaSourceForm())

const rules = {
  name: [{ required: true, message: '请输入媒体源名称', trigger: 'blur' }],
  source_type: [{ required: true, message: '请选择类型', trigger: 'change' }],
  path: [{ required: true, message: '请选择或输入路径', trigger: ['blur', 'change'] }]
}

const operationModeOptions = computed(() => [
  { label: '移动文件', value: 'move' },
  { label: '复制文件', value: 'copy' },
  { label: '硬链接', value: 'hardlink', disabled: form.value.source_type === 'cloud115' },
  { label: '软链接', value: 'symlink', disabled: form.value.source_type === 'cloud115' }
])
const cloud115Options = computed(() => props.cloud115List.map(account => ({ label: account.name, value: account.id })))
const embyLibraryOptions = computed(() => [
  { label: '不绑定', value: '' },
  ...props.embyLibraries.map(lib => ({
    label: lib.Name || lib.name || lib.LibraryOptions?.Name || lib.LibraryOptions?.name || lib.ItemId || lib.Id,
    value: String(lib.ItemId || lib.Id || lib.id || '')
  }))
])
const cloud115FeatureStatus = computed(() => cloud115FeatureStatusOf(form.value))

const resetForm = () => {
  form.value = buildMediaSourceForm()
  formRef.value?.restoreValidation()
}

const openCreate = () => {
  dialogTitle.value = '新增媒体源'
  resetForm()
  dialogVisible.value = true
}

const openEdit = row => {
  dialogTitle.value = '编辑媒体源'
  form.value = buildMediaSourceForm(row)
  dialogVisible.value = true
}

defineExpose({ openCreate, openEdit })

const handleSubmit = () => {
  if (!formRef.value) return
  formRef.value.validate(async errors => {
    if (errors) return
    if (!form.value.watch_enabled) form.value.auto_organize = false
    if (form.value.source_type === 'cloud115' && form.value.watch_enabled && !String(form.value.watch_path || '').trim()) {
      message.error('请先填写监控目录')
      return
    }
    submitLoading.value = true
    try {
      const response = form.value.id ? await updateMediaSource(form.value.id, form.value) : await createMediaSource(form.value)
      const savedSource = response?.data?.data?.data
      if (form.value.enabled && form.value.watch_enabled && savedSource?.watch_running === false) {
        message.warning('配置已保存，但监控未启动，请检查目录、账号或后端日志')
      } else {
        message.success(form.value.id ? '编辑成功' : '新增成功')
      }
      dialogVisible.value = false
      emit('saved', savedSource)
      resetForm()
    } catch (error) {
      console.error('[MediaSourceFormDialog] 提交媒体源失败:', error)
      message.error(error.response?.data?.error || error.message || (form.value.id ? '编辑失败' : '新增失败'))
    } finally {
      submitLoading.value = false
    }
  }).catch(() => {})
}

const handleSourceTypeChange = () => {
  form.value.cloud115_id = null
  form.value.path = ''
  form.value.watch_path = ''
  form.value.organize_target_path = ''
  if (form.value.source_type !== 'cloud115') return
  if (!form.value.watch_interval || form.value.watch_interval < 60) form.value.watch_interval = 1800
  if (!['move', 'copy'].includes(form.value.operation_mode)) form.value.operation_mode = 'move'
}

const handleCloud115AccountChange = () => {
  form.value.path = ''
  form.value.watch_path = ''
  form.value.organize_target_path = ''
}

const handleWatchEnabledChange = enabled => {
  if (!enabled) form.value.auto_organize = false
}
</script>
