<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Bell, ScrollText, CheckCheck, RefreshCw, ExternalLink } from '@lucide/vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatDate, formatRelative } from '@/lib/format'
import type { AuditEntry, Notification } from '@/lib/types'

const router = useRouter()
const { t, te } = useI18n()
const toasts = useToasts()

const tab = ref<'notifications' | 'audit'>('notifications')
const notifications = ref<Notification[]>([])
const unread = ref(0)
const nTotal = ref(0)
const nPage = ref(1)
const nPerPage = 50
const level = ref('')
const type = ref('')
const unreadOnly = ref(false)
const nLoading = ref(false)

const audit = ref<AuditEntry[]>([])
const aTotal = ref(0)
const aPage = ref(1)
const aPerPage = 100
const auditSearch = ref('')
const auditResult = ref('')
const aLoading = ref(false)

const error = ref('')

const notificationTypes = [
  'update_available', 'update_scheduled', 'update_started', 'update_completed', 'update_failed',
  'queue_paused', 'routerboot_updated', 'routerboot_failed', 'backup_created', 'backup_failed',
  'restore_completed', 'restore_failed', 'device_offline', 'device_online', 'auth_failed',
  'host_key_changed', 'disk_low', 'notification_delivery_failed', 'test',
]

const nPages = computed(() => Math.max(1, Math.ceil(nTotal.value / nPerPage)))
const aPages = computed(() => Math.max(1, Math.ceil(aTotal.value / aPerPage)))

async function loadNotifications(silent = false) {
  if (!silent) nLoading.value = true
  try {
    const params = new URLSearchParams({ page: String(nPage.value), per_page: String(nPerPage) })
    if (level.value) params.set('level', level.value)
    if (type.value) params.set('type', type.value)
    if (unreadOnly.value) params.set('unread', 'true')
    const data = await api<{ items: Notification[]; total: number; unread: number }>(`/notifications?${params.toString()}`)
    notifications.value = data.items ?? []
    nTotal.value = data.total
    unread.value = data.unread
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    nLoading.value = false
  }
}

async function loadAudit(silent = false) {
  if (!silent) aLoading.value = true
  try {
    const params = new URLSearchParams({ page: String(aPage.value), per_page: String(aPerPage) })
    if (auditSearch.value.trim()) params.set('search', auditSearch.value.trim())
    if (auditResult.value) params.set('result', auditResult.value)
    const data = await api<{ items: AuditEntry[]; total: number }>(`/audit?${params.toString()}`)
    audit.value = data.items ?? []
    aTotal.value = data.total
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    aLoading.value = false
  }
}

function setTab(value: 'notifications' | 'audit') {
  tab.value = value
  if (value === 'notifications') void loadNotifications()
  else void loadAudit()
}

async function markRead(item: Notification) {
  if (!item.read_at) {
    try {
      const data = await api<{ unread: number }>(`/notifications/${item.id}/read`, { method: 'POST' })
      item.read_at = Math.floor(Date.now() / 1000)
      unread.value = data.unread
    } catch (err) {
      toasts.push('error', errorMessage(err))
    }
  }
  if (item.device_id) {
    await router.push({ name: 'device', params: { id: item.device_id } })
  } else if (item.job_id) {
    await router.push({ name: 'jobs' })
  }
}

async function markAll() {
  try {
    await api('/notifications/read-all', { method: 'POST' })
    unread.value = 0
    notifications.value = notifications.value.map((n) => ({ ...n, read_at: Math.floor(Date.now() / 1000) }))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

function levelLabel(value: string): string {
  const key = `common.${value}`
  return te(key) ? t(key) : value
}

function levelBadge(value: string): string {
  if (value === 'critical') return 'badge-danger'
  if (value === 'warning') return 'badge-warning'
  if (value === 'success') return 'badge-success'
  return 'badge-info'
}

function typeLabel(value: string): string {
  const key = `events.types.${value}`
  return te(key) ? t(key) : value
}

watch([level, type, unreadOnly], () => {
  nPage.value = 1
  void loadNotifications()
})
watch(nPage, () => void loadNotifications())
watch([auditSearch, auditResult], () => {
  aPage.value = 1
  void loadAudit()
})
watch(aPage, () => void loadAudit())

let auditTimer: number | undefined
let nTimer: number | undefined
const unsubscribers: Array<() => void> = []
onMounted(() => {
  void Promise.all([loadNotifications(), loadAudit()])
  unsubscribers.push(
    realtime.on('notification', () => {
      window.clearTimeout(nTimer)
      nTimer = window.setTimeout(() => void loadNotifications(true), 1000)
    }),
    realtime.on('event', () => {
      window.clearTimeout(auditTimer)
      auditTimer = window.setTimeout(() => void loadAudit(true), 1500)
    }),
  )
})
onBeforeUnmount(() => {
  window.clearTimeout(nTimer)
  window.clearTimeout(auditTimer)
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('events.title') }}</h1>
      <div class="page-sub">{{ t('events.notifications') }}: {{ unread }} {{ t('events.unread').toLowerCase() }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="nLoading && aLoading" @click="tab === 'notifications' ? loadNotifications() : loadAudit()">
        <RefreshCw :size="15" /> {{ t('common.refresh') }}
      </button>
      <button v-if="tab === 'notifications'" class="btn" type="button" :disabled="unread === 0" @click="markAll">
        <CheckCheck :size="15" /> {{ t('app.markAllRead') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="tabs">
    <button class="tab" :class="{ active: tab === 'notifications' }" type="button" @click="setTab('notifications')">
      <Bell :size="14" /> {{ t('events.notifications') }}
      <span v-if="unread" class="badge badge-danger badge-sm">{{ unread }}</span>
    </button>
    <button class="tab" :class="{ active: tab === 'audit' }" type="button" @click="setTab('audit')">
      <ScrollText :size="14" /> {{ t('events.audit') }}
    </button>
  </div>

  <div v-if="tab === 'notifications'" class="panel">
    <div class="panel-head" style="flex-wrap: wrap; gap: 8px">
      <select v-model="level" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('events.allLevels') }}</option>
        <option v-for="value in ['info', 'success', 'warning', 'critical']" :key="value" :value="value">{{ levelLabel(value) }}</option>
      </select>
      <select v-model="type" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('events.allTypes') }}</option>
        <option v-for="value in notificationTypes" :key="value" :value="value">{{ typeLabel(value) }}</option>
      </select>
      <label class="check small"><input v-model="unreadOnly" type="checkbox" /><span>{{ t('events.unreadOnly') }}</span></label>
      <span class="spacer" />
      <span class="dim small">{{ nTotal }}</span>
    </div>
    <div v-if="nLoading && !notifications.length" class="panel-body"><div class="skeleton" style="height: 140px" /></div>
    <div v-else-if="!notifications.length" class="empty">{{ t('events.noNotifications') }}</div>
    <div v-else>
      <div
        v-for="item in notifications"
        :key="item.id"
        class="notification-item"
        :class="{ unread: !item.read_at }"
        role="button"
        tabindex="0"
        @click="markRead(item)"
        @keyup.enter="markRead(item)"
      >
        <span class="dot" :class="item.level === 'critical' ? 'danger' : item.level === 'warning' ? 'warning' : item.level === 'success' ? 'success' : 'info'" style="margin-top: 4px" />
        <div style="min-width: 0; flex: 1">
          <div class="row row-wrap" style="gap: 6px">
            <span class="notification-title">{{ item.title }}</span>
            <span class="badge" :class="levelBadge(item.level)">{{ levelLabel(item.level) }}</span>
            <span class="badge badge-sm">{{ typeLabel(item.type) }}</span>
            <span v-if="!item.read_at" class="badge badge-accent badge-sm">{{ t('events.unread') }}</span>
          </div>
          <div class="notification-body">{{ item.body }}</div>
          <div class="row" style="gap: 10px; margin-top: 3px">
            <span class="dim xs">{{ formatDate(item.created_at) }} · {{ formatRelative(item.created_at) }}</span>
            <span v-if="item.device_id" class="dim xs inline"><ExternalLink :size="11" /> {{ t('events.openDevice') }}</span>
            <span v-else-if="item.job_id" class="dim xs inline"><ExternalLink :size="11" /> {{ t('events.openJob') }}</span>
          </div>
        </div>
      </div>
    </div>
    <div class="table-foot">
      <span>{{ t('common.page') }} {{ nPage }} {{ t('common.of') }} {{ nPages }}</span>
      <span class="spacer" />
      <div class="pagination">
        <button class="btn" type="button" :disabled="nPage <= 1" @click="nPage -= 1">‹</button>
        <button class="btn" type="button" :disabled="nPage >= nPages" @click="nPage += 1">›</button>
      </div>
    </div>
  </div>

  <div v-else class="panel">
    <div class="panel-head" style="flex-wrap: wrap; gap: 8px">
      <input v-model="auditSearch" class="input" style="width: 260px; height: 30px" type="search" :placeholder="t('audit.filter')" />
      <select v-model="auditResult" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('common.all') }}</option>
        <option value="success">{{ t('common.success') }}</option>
        <option value="failure">{{ t('common.error') }}</option>
      </select>
      <span class="spacer" />
      <span class="dim small">{{ aTotal }}</span>
    </div>
    <div v-if="aLoading && !audit.length" class="panel-body"><div class="skeleton" style="height: 140px" /></div>
    <div v-else-if="!audit.length" class="empty">{{ t('audit.noRecords') }}</div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead><tr><th>{{ t('common.time') }}</th><th>{{ t('events.actor') }}</th><th>{{ t('events.action') }}</th><th>{{ t('events.target') }}</th><th>{{ t('common.result') }}</th><th>{{ t('events.clientIP') }}</th><th>{{ t('common.details') }}</th></tr></thead>
        <tbody>
          <tr v-for="entry in audit" :key="entry.id">
            <td class="small">{{ formatDate(entry.ts) }}</td>
            <td>{{ entry.actor }}</td>
            <td class="mono">{{ entry.action }}</td>
            <td class="mono truncate" style="max-width: 160px" :title="entry.target">{{ entry.target }}</td>
            <td><span class="badge" :class="entry.result === 'success' ? 'badge-success' : 'badge-danger'">{{ entry.result }}</span></td>
            <td class="mono">{{ entry.client_ip }}</td>
            <td class="truncate" style="max-width: 280px" :title="entry.details">{{ entry.details || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="table-foot">
      <span>{{ t('common.page') }} {{ aPage }} {{ t('common.of') }} {{ aPages }}</span>
      <span class="spacer" />
      <div class="pagination">
        <button class="btn" type="button" :disabled="aPage <= 1" @click="aPage -= 1">‹</button>
        <button class="btn" type="button" :disabled="aPage >= aPages" @click="aPage += 1">›</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
