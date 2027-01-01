<template>
  <div class="flex min-h-[50vh] items-center justify-center p-4">
    <EmptyState title="页面不存在" :description="`没有找到 ${path}，可能是链接写错了或页面已经调整。`" :icon="CompassOutline">
      <div class="flex flex-wrap justify-center gap-2">
        <n-button type="primary" @click="router.push('/dashboard/home')">回到首页</n-button>
        <n-button @click="router.back()">返回上一页</n-button>
      </div>
    </EmptyState>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton } from 'naive-ui'
import { CompassOutline } from '@vicons/ionicons5'
import EmptyState from '../components/common/EmptyState.vue'

const route = useRoute()
const router = useRouter()
const path = computed(() => route.fullPath)
</script>
