<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  LayoutDashboard,
  Router,
  ArrowUpCircle,
  HardDrive,
  ListChecks,
  Bell,
  Settings,
  Menu,
  Search,
  LogOut,
  KeyRound,
  Sun,
  Moon,
  Monitor,
  ChevronLeft,
  ChevronRight,
  Check,
  WifiOff,
  User,
  RefreshCw,
} from '@lucide/vue'
import { useAuth } from '@/stores/auth'
import { usePrefs, type ThemeChoice } from '@/stores/prefs'
import { useSystem } from '@/stores/system'
import { useToasts, errorMessage } from '@/stores/toasts'
import BaseModal from './BaseModal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import { formatRelative } from '@/lib/format'
import type { Notification } from '@/lib/types'

const route = useRoute()
const router = useRouter()
const { t, te } = useI18n()
const auth = useAuth()
const prefs = usePrefs()
const system = useSystem()
const toasts = useToasts()

const navItems = [
  { name: 'dashboard', icon: LayoutDashboard },
  { name: 'devices', icon: Router },
  { name: 'updates', icon: ArrowUpCircle },
  { name: 'backups', icon: HardDrive },
  { name: 'jobs', icon: ListChecks },
  { name: 'events', icon: Bell },
  { name: 'settings', icon: Settings },
] as const

const sidebarOpen = ref(false)
const openMenu = ref<'' | 'notifications' | 'theme' | 'profile'>('')
const search = ref('')
const passwordOpen = ref(false)
const logoutOpen = ref(false)
const logoutBusy = ref(false)
const passwordBusy = ref(false)
const passwordError = ref('')
const passwordForm = ref({ current: '', next: '', confirm: '' })

const title = computed(() => {
  const key = route.meta.titleKey as string | undefined
  return key && te(key) ? t(key) : ''
})

const themeOptions = computed(() => [
  { value: 'light' as ThemeChoice, label: t('app.themeLight'), icon: Sun },
  { value: 'dark' as ThemeChoice, label: t('app.themeDark'), icon: Moon },
  { value: 'system' as ThemeChoice, label: t('app.themeSystem'), icon: Monitor },
])

function toggleMenu(menu: typeof openMenu.value) {
  openMenu.value = openMenu.value === menu ? '' : menu
  if (openMenu.value === 'notifications') {
    void system.loadRecent()
  }
}

function switchLocale() {
  prefs.setLocale(prefs.locale === 'ru' ? 'en' : 'ru')
  document.documentElement.lang = prefs.locale
}

function selectTheme(theme: ThemeChoice) {
  prefs.setTheme(theme)
  openMenu.value = ''
}

function submitSearch() {
  const query = search.value.trim()
  void router.push({ name: 'devices', query: query ? { search: query } : {} })
  sidebarOpen.value = false
}

async function openNotification(item: Notification) {
  try {
    if (!item.read_at) await system.markRead(item.id)
  } catch {
    // reading a notification is best effort
  }
  openMenu.value = ''
  if (item.device_id) {
    void router.push({ name: 'device', params: { id: item.device_id } })
  } else {
    void router.push({ name: 'events' })
  }
}

async function markAllRead() {
  try {
    await system.markAllRead()
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

function openPassword() {
  passwordForm.value = { current: '', next: '', confirm: '' }
  passwordError.value = ''
  passwordOpen.value = true
  openMenu.value = ''
}

async function changePassword() {
  passwordError.value = ''
  if (passwordForm.value.next.length < 12) {
    passwordError.value = t('auth.passwordHint')
    return
  }
  if (passwordForm.value.next !== passwordForm.value.confirm) {
    passwordError.value = t('auth.passwordMismatch')
    return
  }
  passwordBusy.value = true
  try {
    await auth.changePassword(passwordForm.value.current, passwordForm.value.next)
    passwordOpen.value = false
    toasts.success(t('auth.passwordChanged'))
  } catch (err) {
    passwordError.value = errorMessage(err)
  } finally {
    passwordBusy.value = false
  }
}

async function signOut() {
  logoutBusy.value = true
  try {
    await auth.logout()
    logoutOpen.value = false
    await router.replace({ name: 'login' })
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    logoutBusy.value = false
  }
}

function onDocumentClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target?.closest('.menu-wrap')) {
    openMenu.value = ''
  }
}

watch(
  () => route.fullPath,
  () => {
    sidebarOpen.value = false
    openMenu.value = ''
  },
)

onMounted(() => {
  system.start()
  document.addEventListener('click', onDocumentClick)
})

onBeforeUnmount(() => {
  system.stop()
  document.removeEventListener('click', onDocumentClick)
})
</script>

<template>
  <div class="app-shell" :class="{ collapsed: prefs.sidebarCollapsed }">
    <div v-if="sidebarOpen" class="sidebar-backdrop" @click="sidebarOpen = false" />
    <aside class="sidebar" :class="{ open: sidebarOpen, collapsed: prefs.sidebarCollapsed }">
      <div class="brand">
        <span class="brand-mark">A</span>
        <span class="brand-name">AshTik</span>
      </div>
      <nav class="nav" aria-label="Main">
        <RouterLink
          v-for="item in navItems"
          :key="item.name"
          :to="{ name: item.name }"
          class="nav-link"
          :title="t(`nav.${item.name}`)"
          @click="sidebarOpen = false"
        >
          <component :is="item.icon" :size="17" />
          <span class="nav-label">{{ t(`nav.${item.name}`) }}</span>
        </RouterLink>
      </nav>
      <div class="sidebar-footer">
        <div>{{ auth.instanceName }}</div>
        <div v-if="auth.version" class="mono">v{{ auth.version }}</div>
      </div>
    </aside>

    <div class="main">
      <header class="topbar">
        <button class="icon-btn mobile-menu" :title="t('app.menu')" @click="sidebarOpen = !sidebarOpen">
          <Menu :size="18" />
        </button>
        <button
          class="icon-btn hide-sm"
          :title="prefs.sidebarCollapsed ? t('app.expand') : t('app.collapse')"
          @click="prefs.toggleSidebar()"
        >
          <ChevronRight v-if="prefs.sidebarCollapsed" :size="17" />
          <ChevronLeft v-else :size="17" />
        </button>
        <div class="topbar-title">{{ title }}</div>
        <div class="topbar-spacer" />
        <div class="global-search">
          <Search :size="14" />
          <input
            v-model="search"
            type="search"
            :placeholder="t('app.searchPlaceholder')"
            :aria-label="t('common.search')"
            @keyup.enter="submitSearch"
          />
        </div>
        <div class="topbar-actions">
          <span v-if="!system.connected" class="dim" :title="t('app.connectionLost')">
            <WifiOff :size="15" />
          </span>
          <RouterLink
            class="icon-btn"
            :to="{ name: 'jobs', query: { active: '1' } }"
            :title="t('app.activeJobs')"
          >
            <ListChecks :size="17" />
            <span v-if="system.activeJobs > 0" class="badge-count">{{ system.activeJobs }}</span>
          </RouterLink>

          <div class="menu-wrap">
            <button
              class="icon-btn"
              :class="{ active: openMenu === 'notifications' }"
              :title="t('app.notifications')"
              @click.stop="toggleMenu('notifications')"
            >
              <Bell :size="17" />
              <span v-if="system.unread > 0" class="badge-count">{{ system.unread > 99 ? '99+' : system.unread }}</span>
            </button>
            <div v-if="openMenu === 'notifications'" class="popover" style="width: 340px; padding: 0" @click.stop>
              <div class="panel-head">
                <span class="panel-title">{{ t('app.notifications') }}</span>
                <span class="spacer" />
                <button class="btn btn-ghost btn-sm" type="button" @click="markAllRead">
                  {{ t('app.markAllRead') }}
                </button>
              </div>
              <div v-if="system.recent.length === 0" class="empty" style="padding: 20px">
                {{ t('app.noNotifications') }}
              </div>
              <div style="max-height: 360px; overflow: auto">
                <div
                  v-for="item in system.recent"
                  :key="item.id"
                  class="notification-item"
                  :class="{ unread: !item.read_at }"
                  role="button"
                  tabindex="0"
                  @click="openNotification(item)"
                  @keyup.enter="openNotification(item)"
                >
                  <span
                    class="dot"
                    :class="item.level === 'critical' ? 'danger' : item.level === 'warning' ? 'warning' : 'info'"
                  />
                  <div style="min-width: 0">
                    <div class="notification-title truncate">{{ item.title }}</div>
                    <div class="notification-body">{{ item.body }}</div>
                    <div class="dim xs">{{ formatRelative(item.created_at) }}</div>
                  </div>
                </div>
              </div>
              <div class="panel-head" style="border-bottom: none; border-top: 1px solid var(--border)">
                <RouterLink :to="{ name: 'events' }" class="small">{{ t('app.viewAll') }}</RouterLink>
              </div>
            </div>
          </div>

          <div class="menu-wrap">
            <button
              class="icon-btn"
              :class="{ active: openMenu === 'theme' }"
              :title="t('app.theme')"
              @click.stop="toggleMenu('theme')"
            >
              <Sun v-if="prefs.resolvedTheme === 'light'" :size="17" />
              <Moon v-else :size="17" />
            </button>
            <div v-if="openMenu === 'theme'" class="popover" @click.stop>
              <div class="popover-title">{{ t('app.theme') }}</div>
              <button
                v-for="option in themeOptions"
                :key="option.value"
                class="popover-item"
                type="button"
                @click="selectTheme(option.value)"
              >
                <component :is="option.icon" :size="15" />
                <span style="flex: 1">{{ option.label }}</span>
                <Check v-if="prefs.theme === option.value" :size="14" />
              </button>
            </div>
          </div>

          <button class="icon-btn" style="width: 36px; font-size: 11px; font-weight: 700" :title="t('app.language')" @click="switchLocale">
            {{ prefs.locale.toUpperCase() }}
          </button>

          <div class="menu-wrap">
            <button
              class="icon-btn"
              :class="{ active: openMenu === 'profile' }"
              :title="t('app.profile')"
              @click.stop="toggleMenu('profile')"
            >
              <User :size="17" />
            </button>
            <div v-if="openMenu === 'profile'" class="popover" @click.stop>
              <div class="popover-title">{{ auth.user?.username }}</div>
              <button class="popover-item" type="button" @click="openPassword">
                <KeyRound :size="15" /> {{ t('app.changePassword') }}
              </button>
              <button class="popover-item danger" type="button" @click="openMenu = ''; logoutOpen = true">
                <LogOut :size="15" /> {{ t('app.logout') }}
              </button>
            </div>
          </div>
        </div>
      </header>

      <main class="content">
        <slot />
      </main>
    </div>

    <BaseModal v-model="passwordOpen" :title="t('auth.changeTitle')">
      <form class="stack" @submit.prevent="changePassword">
        <div class="field">
          <label class="label" for="pw-current">{{ t('auth.currentPassword') }}</label>
          <input id="pw-current" v-model="passwordForm.current" class="input" type="password" autocomplete="current-password" required />
        </div>
        <div class="field">
          <label class="label" for="pw-new">{{ t('auth.newPassword') }}</label>
          <input id="pw-new" v-model="passwordForm.next" class="input" type="password" autocomplete="new-password" required />
          <span class="hint">{{ t('auth.passwordHint') }}</span>
        </div>
        <div class="field">
          <label class="label" for="pw-confirm">{{ t('auth.confirmPassword') }}</label>
          <input id="pw-confirm" v-model="passwordForm.confirm" class="input" type="password" autocomplete="new-password" required />
        </div>
        <div v-if="passwordError" class="field-error">{{ passwordError }}</div>
      </form>
      <template #footer>
        <button class="btn" type="button" @click="passwordOpen = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="button" :disabled="passwordBusy" @click="changePassword">
          <RefreshCw v-if="passwordBusy" :size="14" class="spin" />
          {{ t('auth.change') }}
        </button>
      </template>
    </BaseModal>

    <ConfirmDialog
      v-model="logoutOpen"
      :title="t('app.logout')"
      :message="t('app.signOutConfirm')"
      :confirm-label="t('app.logout')"
      :busy="logoutBusy"
      @confirm="signOut"
    />
  </div>
</template>
