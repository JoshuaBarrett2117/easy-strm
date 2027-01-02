<template>
  <div class="app-canvas flex h-screen overflow-hidden">
    <!-- 侧边栏 -->
    <aside
      class="sidebar fixed inset-y-0 left-0 z-40 flex w-[17rem] flex-col overflow-hidden border-r border-[var(--line)] text-slate-800 shadow-2xl shadow-slate-950/20 transition-[width,transform] duration-300 ease-[cubic-bezier(0.22,1,0.36,1)] dark:text-white lg:static lg:translate-x-0 lg:shadow-none"
      :class="[mobileMenuOpen ? 'translate-x-0' : '-translate-x-full', collapsed ? 'lg:w-[4.75rem]' : '']"
      data-testid="sidebar"
    >
      <!-- 品牌 -->
      <div class="relative flex h-[4.5rem] shrink-0 items-center gap-3 px-5" :class="collapsed ? 'lg:justify-center lg:px-0' : ''">
        <div class="pointer-events-none absolute -left-20 -top-28 h-56 w-56 rounded-full bg-indigo-400/20 blur-3xl dark:bg-indigo-500/20"></div>
        <div class="brand-mark relative flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-[0.85rem] text-[13px] font-black tracking-wider text-white ring-1 ring-white/25">
          <span class="relative z-10">ES</span>
          <span class="absolute -right-3 -top-3 h-8 w-8 rounded-full bg-white/30 blur-md"></span>
        </div>
        <div class="relative min-w-0" :class="collapsed ? 'lg:hidden' : ''">
          <div class="truncate text-[15px] font-extrabold tracking-tight text-slate-900 dark:text-white">Easy Stream</div>
          <div class="mt-0.5 text-[10px] font-semibold uppercase tracking-[0.22em] text-slate-400 dark:text-slate-500">Media Workspace</div>
        </div>
        <button
          type="button"
          class="relative ml-auto flex h-8 w-8 items-center justify-center rounded-lg text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-white/[0.06] dark:hover:text-slate-200 lg:hidden"
          aria-label="关闭菜单"
          @click="mobileMenuOpen = false"
        >
          <n-icon size="18" :component="CloseOutline" />
        </button>
      </div>

      <div class="mx-4 h-px bg-gradient-to-r from-transparent via-slate-200 to-transparent dark:via-white/[0.08]" :class="collapsed ? 'lg:mx-3' : ''"></div>

      <!-- 菜单 -->
      <nav class="sidebar-nav relative flex-1 overflow-y-auto px-3 pb-4 pt-4" :class="collapsed ? 'lg:px-2.5' : ''">
        <div v-for="section in menuSections" :key="section.title" class="mb-4 last:mb-0">
          <div
            class="flex items-center gap-2 px-3 pb-2 text-[10.5px] font-bold uppercase tracking-[0.16em] text-slate-400 dark:text-slate-500"
            :class="collapsed ? 'lg:hidden' : ''"
          >
            <span>{{ section.title }}</span>
            <span class="h-px flex-1 bg-slate-200/70 dark:bg-white/[0.05]"></span>
          </div>
          <div v-if="collapsed" class="mx-auto mb-2 hidden h-px w-6 bg-slate-200 dark:bg-white/[0.08] lg:block"></div>
          <n-tooltip
            v-for="item in section.items"
            :key="item.path"
            placement="right"
            :disabled="!collapsed"
          >
            <template #trigger>
              <button
                type="button"
                class="nav-item group relative mb-0.5 flex w-full items-center gap-2.5 rounded-[0.75rem] px-2 py-[0.3rem] text-left text-[13.5px] outline-none transition-[background-color,color,box-shadow] duration-200 focus-visible:ring-2 focus-visible:ring-indigo-400/60"
                :class="[
                  isActive(item.path)
                    ? 'nav-item--active font-semibold text-slate-900 dark:text-white'
                    : 'font-medium text-slate-500 hover:bg-slate-900/[0.04] hover:text-slate-900 dark:text-slate-400 dark:hover:bg-white/[0.045] dark:hover:text-slate-100',
                  collapsed ? 'lg:justify-center lg:px-0' : ''
                ]"
                :aria-label="item.label"
                :aria-current="isActive(item.path) ? 'page' : undefined"
                @click="navigate(item.path)"
              >
                <span
                  v-if="isActive(item.path)"
                  class="absolute -left-3 top-1/2 h-5 w-[3px] -translate-y-1/2 rounded-r-full bg-gradient-to-b from-indigo-400 to-cyan-400"
                  :class="collapsed ? 'lg:-left-2.5' : ''"
                ></span>
                <span
                  class="flex h-7 w-7 shrink-0 items-center justify-center rounded-[0.55rem] transition-all duration-200"
                  :class="isActive(item.path)
                    ? 'brand-mark text-white'
                    : 'text-slate-400 group-hover:scale-105 group-hover:text-slate-700 dark:text-slate-500 dark:group-hover:text-slate-200'"
                >
                  <n-icon size="16" :component="item.icon" />
                </span>
                <span class="truncate" :class="collapsed ? 'lg:hidden' : ''">{{ item.label }}</span>
              </button>
            </template>
            {{ item.label }}
          </n-tooltip>
        </div>
      </nav>

      <!-- 状态卡 -->
      <div
        class="relative mx-3 mb-2 overflow-hidden rounded-2xl border border-[var(--line)] bg-gradient-to-br from-emerald-500/[0.07] via-transparent to-cyan-500/[0.06] p-3"
        :class="collapsed ? 'lg:hidden' : ''"
      >
        <div class="flex items-center gap-2.5" data-testid="system-status-card" :data-level="systemStatus.level" :title="systemStatus.detail">
          <span class="relative flex h-8 w-8 items-center justify-center rounded-xl" :class="statusTone.bg">
            <span v-if="systemStatus.level === 'ok'" class="absolute h-2.5 w-2.5 animate-ping rounded-full bg-emerald-400 opacity-40"></span>
            <span class="relative h-2 w-2 rounded-full" :class="statusTone.dot"></span>
          </span>
          <div class="min-w-0">
            <div class="text-xs font-bold text-slate-700 dark:text-slate-200">{{ systemStatus.title }}</div>
            <div class="mt-0.5 truncate text-[10.5px] text-slate-400 dark:text-slate-500">{{ systemStatus.detail }}</div>
          </div>
        </div>
      </div>

      <!-- 折叠开关（仅桌面端） -->
      <button
        type="button"
        data-testid="sidebar-toggle"
        class="mx-3 mb-3 hidden h-9 items-center justify-center gap-2 rounded-xl text-xs font-semibold text-slate-400 transition-colors hover:bg-slate-900/[0.04] hover:text-slate-700 dark:text-slate-500 dark:hover:bg-white/[0.045] dark:hover:text-slate-200 lg:flex"
        :title="collapsed ? '展开侧栏' : '收起侧栏'"
        @click="toggleCollapsed"
      >
        <n-icon size="16" :component="collapsed ? ChevronForwardOutline : ChevronBackOutline" />
        <span v-if="!collapsed">收起侧栏</span>
      </button>
    </aside>

    <!-- 移动端遮罩 -->
    <transition
      enter-active-class="transition-opacity duration-300"
      leave-active-class="transition-opacity duration-200"
      enter-from-class="opacity-0"
      leave-to-class="opacity-0"
    >
      <div
        v-if="mobileMenuOpen"
        class="fixed inset-0 z-30 bg-slate-950/45 backdrop-blur-sm lg:hidden"
        @click="mobileMenuOpen = false"
      ></div>
    </transition>

    <!-- 主区域 -->
    <div class="flex min-w-0 flex-1 flex-col">
      <!-- 顶栏 -->
      <header class="app-header relative z-20 flex h-[4.5rem] shrink-0 items-center justify-between gap-3 border-b border-[var(--line)] px-3 sm:px-4 lg:px-7">
        <div class="flex min-w-0 items-center gap-3">
          <button
            type="button"
            class="icon-button lg:hidden"
            :title="'菜单'"
            @click="onMenuButton"
          >
            <n-icon size="20" :component="MenuOutline" />
          </button>
          <div class="min-w-0">
            <div class="mb-0.5 hidden items-center gap-1.5 text-[11px] font-medium text-slate-400 dark:text-slate-500 sm:flex">
              <span>Easy Stream</span>
              <n-icon size="11" :component="ChevronForwardOutline" class="text-slate-300 dark:text-slate-600" />
              <span class="text-slate-500 dark:text-slate-400">{{ currentSection }}</span>
            </div>
            <div class="flex min-w-0 items-baseline gap-3">
              <h1 class="truncate text-[17px] font-extrabold leading-tight tracking-tight text-slate-900 dark:text-white sm:text-lg">{{ currentTitle }}</h1>
              <p class="hidden min-w-0 truncate text-xs text-slate-400 dark:text-slate-500 xl:block">{{ currentDescription }}</p>
            </div>
          </div>
        </div>

        <div class="flex shrink-0 items-center gap-1.5 sm:gap-2">
          <n-tooltip trigger="hover">
            <template #trigger><button type="button" class="icon-button" aria-label="STRM 播放记录" @click="playbackVisible = true"><n-icon size="18" :component="PlayCircleOutline" /></button></template>
            STRM 播放记录
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <button
                type="button"
                class="icon-button theme-toggle"
                :aria-label="isDark ? '切换浅色' : '切换深色'"
                @click="toggleTheme"
              >
                <transition name="icon-swap" mode="out-in">
                  <n-icon :key="isDark ? 'sun' : 'moon'" size="18" :component="isDark ? SunnyOutline : MoonOutline" />
                </transition>
              </button>
            </template>
            {{ isDark ? '切换浅色' : '切换深色' }}
          </n-tooltip>
          <n-tooltip v-if="isAdmin" trigger="hover">
            <template #trigger>
              <button type="button" class="icon-button" aria-label="查看系统日志" @click="systemLogsVisible = true">
                <n-icon size="18" :component="ReaderOutline" />
              </button>
            </template>
            查看系统日志
          </n-tooltip>
          <span class="mx-0.5 hidden h-6 w-px bg-[var(--line-strong)] sm:block"></span>
          <n-tooltip trigger="hover">
            <template #trigger>
              <button type="button" class="icon-button" aria-label="修改密码" data-testid="change-password-button" @click="passwordVisible = true">
                <n-icon size="18" :component="KeyOutline" />
              </button>
            </template>
            修改密码
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <button
                type="button"
                class="icon-button hover:!border-red-200 hover:!bg-red-50 hover:!text-red-500 dark:hover:!border-red-500/20 dark:hover:!bg-red-500/10 dark:hover:!text-red-400"
                aria-label="退出登录"
                @click="handleLogout"
              >
                <n-icon size="18" :component="LogOutOutline" />
              </button>
            </template>
            退出登录
          </n-tooltip>
        </div>
      </header>

      <n-modal v-model:show="systemLogsVisible" preset="card" title="系统日志" class="system-logs-modal" :content-style="{ maxHeight: 'calc(100vh - 32px)', overflow: 'hidden' }" :mask-closable="true">
        <SystemLogs />
      </n-modal>
      <PlaybackRecordsDrawer v-model:show="playbackVisible" />
      <ChangePasswordDialog v-model:show="passwordVisible" :forced="passwordForced" @changed="passwordForced = false" />

      <!-- 内容 -->
      <main class="flex-1 overflow-y-auto overscroll-contain px-3 pb-[max(1rem,env(safe-area-inset-bottom))] pt-4 sm:px-5 lg:px-8 lg:pb-8 lg:pt-6">
        <div class="page-content">
          <router-view v-slot="{ Component }">
            <transition name="page-fade" mode="out-in">
              <component :is="Component" />
            </transition>
          </router-view>
        </div>
      </main>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NIcon, NModal, NTooltip } from 'naive-ui'
import {
  ChevronBackOutline,
  CloseOutline,
  ChevronForwardOutline,
  MenuOutline,
  MoonOutline,
  SunnyOutline,
  LogOutOutline,
  PlayCircleOutline,
  ReaderOutline,
  KeyOutline
} from '@vicons/ionicons5'
import { useTheme } from '../composables/useTheme'
import { showConfirmDialog } from '../utils/ui/messageBox'
import { MUST_CHANGE_PASSWORD_KEY, logout } from '../utils/api/auth'
import { usePolling } from '../composables/usePolling'
import { SYSTEM_STATUS_INTERVAL, fetchSystemStatus, summarizeSystemStatus } from '../utils/systemStatus'
import ChangePasswordDialog from '../components/common/ChangePasswordDialog.vue'
import { SIDEBAR_COLLAPSED_KEY, isMenuItemActive, sectionTitleFor, visibleMenuSections } from '../router/menu'
import { currentRole, isAdminRole } from '../utils/auth/role'
import SystemLogs from './dashboard/SystemLogs.vue'
import PlaybackRecordsDrawer from '../components/dashboard/PlaybackRecordsDrawer.vue'

const route = useRoute()
const router = useRouter()
const { isDark, toggleTheme } = useTheme()

const mobileMenuOpen = ref(false)
const systemLogsVisible = ref(false)
const playbackVisible = ref(false)

// 修改密码：仍是初始密码时登录后强制弹出且不可关闭
const readMustChange = () => {
  try { return localStorage.getItem(MUST_CHANGE_PASSWORD_KEY) === '1' } catch { return false }
}
const passwordForced = ref(readMustChange())
const passwordVisible = ref(passwordForced.value)

// 侧栏状态卡：每 60 秒读一次 /api/system/status（页面隐藏时暂停）
const systemStatus = ref({ level: 'ok', title: '正在检查…', detail: '读取服务状态' })
const statusTone = computed(() => ({
  ok: { bg: 'bg-emerald-500/10', dot: 'bg-emerald-400 shadow-[0_0_10px_rgba(52,211,153,0.8)]' },
  warn: { bg: 'bg-amber-500/10', dot: 'bg-amber-400 shadow-[0_0_10px_rgba(251,191,36,0.8)]' },
  error: { bg: 'bg-red-500/10', dot: 'bg-red-500 shadow-[0_0_10px_rgba(239,68,68,0.8)]' }
}[systemStatus.value.level] || {}))
const refreshSystemStatus = async () => {
  const { data, failure } = await fetchSystemStatus()
  systemStatus.value = summarizeSystemStatus(data, failure)
}
usePolling(refreshSystemStatus, SYSTEM_STATUS_INTERVAL, { immediate: true, enabled: true })

// 桌面端侧栏折叠状态，记在 localStorage
const readCollapsed = () => {
  try { return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === '1' } catch { return false }
}
const collapsed = ref(readCollapsed())
const toggleCollapsed = () => {
  collapsed.value = !collapsed.value
  try { localStorage.setItem(SIDEBAR_COLLAPSED_KEY, collapsed.value ? '1' : '0') } catch { /* 隐私模式等不可写时只在本次会话生效 */ }
}

// 顶栏菜单按钮：移动端开关抽屉；桌面端（≥1024px）切换折叠
const onMenuButton = () => {
  if (typeof window !== 'undefined' && window.matchMedia?.('(min-width: 1024px)').matches) toggleCollapsed()
  else mobileMenuOpen.value = !mobileMenuOpen.value
}

const isAdmin = computed(() => isAdminRole(currentRole.value))
const menuSections = computed(() => visibleMenuSections(isAdmin.value))
const isActive = (path) => isMenuItemActive(path, route)

const currentTitle = computed(() => route.meta?.title || '控制台')
const currentDescription = computed(() => route.meta?.description || '')
const currentSection = computed(() => sectionTitleFor(route.path) || '工作台')

watch(() => route.path, () => {
  mobileMenuOpen.value = false
})

// Esc 关闭移动端菜单
const onKeydown = (event) => {
  if (event.key === 'Escape' && mobileMenuOpen.value) mobileMenuOpen.value = false
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))

const navigate = (path) => {
  mobileMenuOpen.value = false
  if (route.path !== path) {
    router.push(path)
  }
}

const handleLogout = () => {
  showConfirmDialog('确定要退出当前登录状态吗？', '退出登录', {
    confirmButtonText: '退出',
    cancelButtonText: '取消',
    type: 'warning'
  }).then(() => {
    logout()
  }).catch(() => {})
}
</script>

<style scoped>
.sidebar {
  background: var(--sidebar-bg);
  backdrop-filter: blur(20px) saturate(150%);
  -webkit-backdrop-filter: blur(20px) saturate(150%);
}

.app-header {
  background: var(--header-bg);
  backdrop-filter: blur(18px) saturate(160%);
  -webkit-backdrop-filter: blur(18px) saturate(160%);
}

.nav-item--active {
  background: linear-gradient(90deg, var(--brand-soft), transparent 92%);
  box-shadow: inset 0 0 0 1px var(--line);
}

.nav-item--active :deep(.brand-mark) {
  box-shadow: 0 6px 14px -6px rgba(86, 80, 230, 0.7), inset 0 1px 0 rgba(255, 255, 255, 0.3);
}

.sidebar-nav {
  scrollbar-width: none;
  mask-image: linear-gradient(to bottom, transparent 0, #000 12px, #000 calc(100% - 20px), transparent 100%);
}

.sidebar-nav::-webkit-scrollbar {
  display: none;
}

.icon-swap-enter-active,
.icon-swap-leave-active {
  transition: opacity 160ms ease, transform 220ms cubic-bezier(0.22, 1, 0.36, 1);
}

.icon-swap-enter-from {
  opacity: 0;
  transform: rotate(-90deg) scale(0.6);
}

.icon-swap-leave-to {
  opacity: 0;
  transform: rotate(90deg) scale(0.6);
}
</style>
