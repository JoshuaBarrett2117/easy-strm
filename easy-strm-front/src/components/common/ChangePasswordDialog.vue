<template>
  <n-modal
    :show="show"
    preset="card"
    title="修改密码"
    class="max-w-md"
    :closable="!forced"
    :mask-closable="!forced"
    :close-on-esc="!forced"
    data-testid="change-password-dialog"
    @update:show="onUpdateShow"
  >
    <n-alert v-if="forced" type="warning" :show-icon="true" class="mb-4">
      当前仍在使用初始密码，请先修改密码再继续使用。
    </n-alert>
    <n-form ref="formRef" :model="form" :rules="rules" label-placement="top" @submit.prevent="submit">
      <n-form-item label="旧密码" path="oldPassword">
        <n-input v-model:value="form.oldPassword" type="password" show-password-on="click" autocomplete="current-password" placeholder="请输入当前密码" />
      </n-form-item>
      <n-form-item label="新密码" path="newPassword">
        <n-input v-model:value="form.newPassword" type="password" show-password-on="click" autocomplete="new-password" placeholder="至少 6 位" />
      </n-form-item>
      <n-form-item label="确认新密码" path="confirmPassword">
        <n-input v-model:value="form.confirmPassword" type="password" show-password-on="click" autocomplete="new-password" placeholder="再次输入新密码" @keyup.enter="submit" />
      </n-form-item>
    </n-form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button v-if="!forced" @click="onUpdateShow(false)">取消</n-button>
        <n-button v-else quaternary @click="logout">退出登录</n-button>
        <n-button type="primary" :loading="saving" data-testid="change-password-submit" @click="submit">保存</n-button>
      </div>
    </template>
  </n-modal>
</template>

<script setup>
import { ref, watch } from 'vue'
import { NAlert, NButton, NForm, NFormItem, NInput, NModal } from 'naive-ui'
import { changePassword, logout } from '../../utils/api/auth'
import { message } from '../../utils/ui/feedback'

const props = defineProps({
  show: { type: Boolean, default: false },
  // 仍是初始密码：不可关闭，只能修改或退出登录
  forced: { type: Boolean, default: false }
})
const emit = defineEmits(['update:show', 'changed'])

const formRef = ref(null)
const saving = ref(false)
const empty = () => ({ oldPassword: '', newPassword: '', confirmPassword: '' })
const form = ref(empty())

const rules = {
  oldPassword: [{ required: true, message: '请输入旧密码', trigger: 'blur' }],
  newPassword: [
    { required: true, message: '请输入新密码', trigger: 'blur' },
    { min: 6, message: '新密码至少 6 位', trigger: 'blur' }
  ],
  confirmPassword: [{
    trigger: ['blur', 'input'],
    validator: (_, value) => (value === form.value.newPassword ? true : new Error('两次输入的新密码不一致'))
  }]
}

watch(() => props.show, (visible) => { if (visible) form.value = empty() })

const onUpdateShow = (value) => {
  if (!value && props.forced) return
  emit('update:show', value)
}

const submit = () => {
  if (saving.value) return
  formRef.value?.validate(async (errors) => {
    if (errors) return
    saving.value = true
    try {
      await changePassword({ oldPassword: form.value.oldPassword, newPassword: form.value.newPassword })
      message.success('密码已修改')
      emit('changed')
      emit('update:show', false)
    } catch (error) {
      message.error(error.response?.data?.error || error.message || '修改密码失败')
    } finally {
      saving.value = false
    }
  })
}
</script>
