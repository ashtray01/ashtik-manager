<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  Plus,
  RefreshCw,
  MoreVertical,
  ExternalLink,
  Activity,
  Clock,
  Database,
  ListChecks,
  Bell,
  TriangleAlert,
} from '@lucide/vue'
import StatusBadge from '@/components/StatusBadge.vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import {
  formatBytes,
  formatPercent,
  formatRelative,
  formatUptime,
  ratio,
} from '@/lib/format'
import type { DashboardCounts, DashboardData, DeviceRow, Job } from '@/lib/types'

const { t, te } = useI18n()
const router = useRouter()
const toasts = useToasts()

const data = ref<DashboardData | null>(null)
const loading = ref(true)
const error = ref('')
const search = ref('')
const sortKey = ref<'name' | 'status' | 'cpu' | 'ram' | 'version'>('name')
const sortDir = ref<'asc' | 'desc'>('asc')

const COLUMNS_KEY = 'ashtik.dashboard.columns'
const defaultColumns = { group: true, version: true, cpu: true, ram: true, temp: true, uptime: true, seen: true }
const columns = ref<Record<string, boolean>>({ ...defaultColumns })
try {
  const saved = JSON.parse(localStorage.getItem(COLUMNS_KEY) || '{}') as Record<string, boolean>
  columns.value = { ...defaultColumns, ...saved }
} catch {
  // ignore invalid saved columns
}
watch(columns, (value) => localStorage.setItem(COLUMNS_KEY, JSON.stringify(value)), { deep: true })
const columnsOpen = ref(false)

const actionDevice = ref<DeviceRow | null>(null)
const rebootDevice = ref<DeviceRow | null>(null)
const rebootText = ref('')
const rebootBusy = ref(false)
const deleteDevice = ref<DeviceRow | null>(null)
const deleteBusy = ref(false)

const statusRank: Record<string, number> = {
  host_key_changed: 0,
  auth_failed: 1,
  offline: 2,
  degraded: 3,
  unknown: 4,
  updating: 5,
  rebooting: 6,
  online: 7,
  monitoring_disabled: 8,
}

const filtered = computed(() => {
  const items = (data.value?.devices ?? []).filter((d) => {
    const q = search.value.trim().toLowerCase()
    if (!q) return true
    return [d.name, d.host, d.description, d.group_name, d.info?.model ?? '', d.info?.ros_version ?? '']
      .join(' ')
      .toLowerCase()
      .includes(q)
  })
  const dir = sortDir.value === 'asc' ? 1 : -1
  return [...items].sort((a, b) => {
    switch (sortKey.value) {
      case 'status':
        return ((statusRank[a.status] ?? 9) - (statusRank[b.status] ?? 9)) * dir
      case 'cpu':
        return ((a.metrics?.cpu_load ?? -1) - (b.metrics?.cpu_load ?? -1)) * dir
      case 'ram': {
        const ar = ratio(a.metrics?.ram_used, a.metrics?.ram_total) ?? -1
        const br = ratio(b.metrics?.ram_used, b.metrics?.ram_total) ?? -1
        return (ar - br) * dir
      }
      case 'version':
        return String(a.info?.ros_version ?? '').localeCompare(String(b.info?.ros_version ?? '')) * dir
      default:
        return a.name.localeCompare(b.name) * dir
    }
  })
})

const counts = computed<DashboardCounts>(() => data.value?.counts ?? { devices: 0 })
const pageSubtitle = computed(() => (data.value?.timezone ? `MikroTik RouterOS 7 · ${data.value.timezone}` : 'MikroTik RouterOS 7'))

function toggleSort(key: typeof sortKey.value) {
  if (sortKey.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = key
    sortDir.value = 'asc'
  }
}

function sortMark(key: typeof sortKey.value): string {
  if (sortKey.value !== key) return ''
  return sortDir.value === 'asc' ? '↑' : '↓'
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    data.value = await api<DashboardData>('/dashboard')
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

let reloadTimer: number | undefined
function scheduleReload() {
  window.clearTimeout(reloadTimer)
  reloadTimer = window.setTimeout(() => void load(true), 1500)
}

const unsubscribers: Array<() => void> = []
onMounted(() => {
  void load()
  for (const topic of ['metrics', 'status', 'job', 'update', 'event']) {
    unsubscribers.push(realtime.on(topic, scheduleReload))
  }
  unsubscribers.push(realtime.on('_open', scheduleReload))
})
onBeforeUnmount(() => {
  window.clearTimeout(reloadTimer)
  for (const unsubscribe of unsubscribers) unsubscribe()
})

function openDevice(device: DeviceRow) {
  void router.push({ name: 'device', params: { id: device.id } })
}

function openActions(device: DeviceRow) {
  actionDevice.value = device
}

async function runAction(path: string, messageKey: string) {
  const device = actionDevice.value
  if (!device) return
  try {
    await api(path, { method: 'POST' })
    actionDevice.value = null
    toasts.success(t(messageKey))
    scheduleReload()
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function createBackup() {
  if (!actionDevice.value) return
  await runAction(`/devices/${actionDevice.value.id}/backups`, 'backups.createQueued')
}

async function checkUpdates() {
  if (!actionDevice.value) return
  await runAction(`/devices/${actionDevice.value.id}/check-updates`, 'updates.checkSuccess')
}

async function refreshDevice() {
  if (!actionDevice.value) return
  await runAction(`/devices/${actionDevice.value.id}/refresh`, 'device.refreshing')
}

function askReboot() {
  rebootDevice.value = actionDevice.value
  rebootText.value = ''
  actionDevice.value = null
}

async function confirmReboot() {
  if (!rebootDevice.value || rebootText.value.trim() !== 'REBOOT') return
  rebootBusy.value = true
  try {
    await api(`/devices/${rebootDevice.value.id}/reboot`, {
      method: 'POST',
      body: { confirm: 'REBOOT' },
    })
    toasts.success(t('dashboard.rebootDevice'))
    rebootDevice.value = null
    scheduleReload()
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    rebootBusy.value = false
  }
}

function askDelete() {
  deleteDevice.value = actionDevice.value
  actionDevice.value = null
}

async function confirmDelete() {
  if (!deleteDevice.value) return
  deleteBusy.value = true
  try {
    await api(`/devices/${deleteDevice.value.id}`, { method: 'DELETE' })
    toasts.success(t('common.success'))
    deleteDevice.value = null
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

function targetVersion(job: Job): string {
  const value = job.payload?.target_version
  return typeof value === 'string' ? value : ''
}

function openEvent(deviceID?: string) {
  if (deviceID) {
    void router.push({ name: 'device', params: { id: deviceID } })
  } else {
    void router.push({ name: 'events' })
  }
}
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('dashboard.title') }}</h1>
      <div class="page-sub">{{ pageSubtitle }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="loading" @click="load()">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
      <RouterLink class="btn btn-primary" :to="{ name: 'devices', query: { add: '1' } }">
        <Plus :size="15" /> {{ t('dashboard.addDevice') }}
      </RouterLink>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="summary-grid">
    <RouterLink class="stat" :to="{ name: 'devices' }">
      <div class="stat-label">{{ t('dashboard.devices') }}</div>
      <div class="stat-value">{{ counts.devices ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'devices', query: { status: 'online' } }">
      <div class="stat-label">{{ t('dashboard.online') }}</div>
      <div class="stat-value status-online">{{ counts.online ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'devices', query: { status: 'offline' } }">
      <div class="stat-label">{{ t('dashboard.offline') }}</div>
      <div class="stat-value status-offline">{{ counts.offline ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'devices', query: { status: 'degraded' } }">
      <div class="stat-label">{{ t('dashboard.errors') }}</div>
      <div class="stat-value" :class="(counts.errors ?? 0) > 0 ? 'status-degraded' : ''">{{ counts.errors ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'updates' }">
      <div class="stat-label">{{ t('dashboard.updates') }}</div>
      <div class="stat-value" :class="(counts.updates_available ?? 0) > 0 ? 'status-updating' : ''">{{ counts.updates_available ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'jobs', query: { active: '1' } }">
      <div class="stat-label">{{ t('dashboard.activeJobs') }}</div>
      <div class="stat-value">{{ counts.active_jobs ?? 0 }}</div>
    </RouterLink>
    <RouterLink class="stat" :to="{ name: 'backups' }">
      <div class="stat-label">{{ t('dashboard.backupSize') }}</div>
      <div class="stat-value">{{ formatBytes(data?.backups.total_bytes ?? 0) }}</div>
      <div class="stat-sub">{{ data?.backups.count ?? 0 }} {{ t('backups.title').toLowerCase() }}</div>
    </RouterLink>
  </div>

  <div style="display: grid; grid-template-columns: minmax(0, 1fr) 330px; gap: 12px; align-items: start" class="dashboard-grid">
    <section class="panel">
      <div class="panel-head">
        <span class="panel-title">{{ t('dashboard.table') }}</span>
        <span class="spacer" />
        <input
          v-model="search"
          class="input"
          style="width: 180px; height: 28px"
          type="search"
          :placeholder="t('dashboard.searchPlaceholder')"
        />
        <div class="menu-wrap">
          <button class="icon-btn" :title="t('dashboard.columns')" @click.stop="columnsOpen = !columnsOpen">
            <MoreVertical :size="16" />
          </button>
          <div v-if="columnsOpen" class="popover" @click.stop>
            <div class="popover-title">{{ t('dashboard.columns') }}</div>
            <label v-for="(label, key) in {
              group: t('devices.group'),
              version: t('common.version'),
              cpu: t('device.cpuLoad'),
              ram: t('device.ramUsage'),
              temp: t('device.temperature'),
              uptime: t('device.uptime'),
              seen: t('devices.lastSeen'),
            }" :key="key" class="popover-item" style="cursor: pointer">
              <input v-model="columns[key as string]" type="checkbox" />
              <span>{{ label }}</span>
            </label>
          </div>
        </div>
      </div>
      <div v-if="loading && !data" class="panel-body">
        <div class="skeleton" style="height: 200px" />
      </div>
      <div v-else-if="filtered.length === 0" class="empty">
        <Activity :size="22" />
        <div class="empty-title">{{ data?.devices.length ? t('common.noData') : t('dashboard.noDevices') }}</div>
        <RouterLink v-if="!data?.devices.length" class="btn btn-primary btn-sm" :to="{ name: 'devices', query: { add: '1' } }">
          <Plus :size="14" /> {{ t('dashboard.addDevice') }}
        </RouterLink>
      </div>
      <div v-else class="table-wrap" style="max-height: calc(100vh - 330px)">
        <table class="table compact">
          <thead>
            <tr>
              <th class="sortable" @click="toggleSort('name')">{{ t('common.name') }} {{ sortMark('name') }}</th>
              <th class="sortable" @click="toggleSort('status')">{{ t('common.status') }} {{ sortMark('status') }}</th>
              <th v-if="columns.group">{{ t('devices.group') }}</th>
              <th v-if="columns.version" class="sortable" @click="toggleSort('version')">{{ t('common.version') }} {{ sortMark('version') }}</th>
              <th v-if="columns.cpu" class="num sortable" @click="toggleSort('cpu')">{{ t('device.cpuLoad') }} {{ sortMark('cpu') }}</th>
              <th v-if="columns.ram" class="num sortable" @click="toggleSort('ram')">{{ t('device.ramUsage') }} {{ sortMark('ram') }}</th>
              <th v-if="columns.temp" class="num">{{ t('device.temperature') }}</th>
              <th v-if="columns.uptime">{{ t('device.uptime') }}</th>
              <th v-if="columns.seen">{{ t('devices.lastSeen') }}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="device in filtered" :key="device.id" @dblclick="openDevice(device)">
              <td>
                <div class="row" style="gap: 6px">
                  <RouterLink :to="{ name: 'device', params: { id: device.id } }" style="font-weight: 600">{{ device.name }}</RouterLink>
                  <span v-if="device.critical" class="badge badge-warning badge-sm">{{ t('common.critical') }}</span>
                  <span v-if="device.candidate" class="badge badge-info badge-sm">↑ {{ device.candidate.version }}</span>
                </div>
                <div class="dim xs mono">{{ device.host }}:{{ device.port }}</div>
              </td>
              <td><StatusBadge :status="device.status" :detail="device.status_detail" /></td>
              <td v-if="columns.group" class="truncate" style="max-width: 120px">{{ device.group_name || '—' }}</td>
              <td v-if="columns.version" class="mono">{{ device.info?.ros_version || '—' }}</td>
              <td v-if="columns.cpu" class="num">{{ formatPercent(device.metrics?.cpu_load, 0) }}</td>
              <td v-if="columns.ram" class="num">
                {{ Math.round(ratio(device.metrics?.ram_used, device.metrics?.ram_total) ?? 0) }}%
              </td>
              <td v-if="columns.temp" class="num">{{ device.info?.temperature !== undefined ? `${Math.round(device.info.temperature)}°C` : '—' }}</td>
              <td v-if="columns.uptime" class="mono">{{ formatUptime(device.info?.uptime_seconds) }}</td>
              <td v-if="columns.seen" class="dim small">{{ device.last_seen_at ? formatRelative(device.last_seen_at) : t('common.never') }}</td>
              <td class="actions-cell">
                <button class="icon-btn" :title="t('common.actions')" @click="openActions(device)">
                  <MoreVertical :size="15" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <div class="stack">
      <section class="panel">
        <div class="panel-head">
          <ListChecks :size="15" class="dim" />
          <span class="panel-title">{{ t('updates.queue') }}</span>
          <span v-if="data?.queue.state.paused" class="badge badge-warning">{{ t('updates.queuePaused') }}</span>
          <span class="spacer" />
          <RouterLink :to="{ name: 'updates' }" class="small">{{ t('common.details') }}</RouterLink>
        </div>
        <div v-if="!data?.queue.items.length" class="empty" style="padding: 18px">{{ t('dashboard.queueEmpty') }}</div>
        <div v-else>
          <div v-for="(job, index) in data.queue.items.slice(0, 6)" :key="job.id" class="queue-item">
            <span class="queue-pos">{{ index + 1 }}</span>
            <div style="min-width: 0; flex: 1">
              <div class="truncate">{{ job.device_name }}</div>
              <div class="dim xs">
                <span v-if="targetVersion(job)" class="mono">{{ targetVersion(job) }}</span>
                · {{ formatRelative(job.scheduled_at) }}
              </div>
            </div>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <Clock :size="15" class="dim" />
          <span class="panel-title">{{ t('dashboard.upcoming') }}</span>
        </div>
        <div v-if="!data?.upcoming.length" class="empty" style="padding: 18px">{{ t('dashboard.noUpcoming') }}</div>
        <div v-else>
          <div v-for="item in data.upcoming" :key="`${item.device_id}-${item.at}`" class="queue-item">
            <Clock :size="14" class="dim" />
            <div style="min-width: 0; flex: 1">
              <RouterLink :to="{ name: 'device', params: { id: item.device_id } }" class="truncate">{{ item.device_name }}</RouterLink>
              <div class="dim xs mono">{{ item.version }} · {{ formatRelative(item.at) }}</div>
            </div>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <Database :size="15" class="dim" />
          <span class="panel-title">{{ t('dashboard.icmp') }}</span>
        </div>
        <div class="panel-body">
          <div class="small">
            <span :class="data?.icmp_available ? 'status-online' : 'status-degraded'">
              {{ data?.icmp_available ? t('dashboard.icmpAvailable') : t('dashboard.icmpUnavailable') }}
            </span>
          </div>
          <div class="dim xs" style="margin-top: 6px">
            {{ t('dashboard.lastBackup') }}: {{ data?.backups.last_created_at ? formatRelative(data.backups.last_created_at) : t('common.never') }}
          </div>
        </div>
      </section>
    </div>
  </div>

  <section class="panel" style="margin-top: 12px">
    <div class="panel-head">
      <Bell :size="15" class="dim" />
      <span class="panel-title">{{ t('dashboard.recentEvents') }}</span>
      <span class="spacer" />
      <RouterLink :to="{ name: 'events' }" class="small">{{ t('app.viewAll') }}</RouterLink>
    </div>
    <div v-if="!data?.recent_events.length" class="empty" style="padding: 18px">{{ t('dashboard.noEvents') }}</div>
    <div v-else>
      <div
        v-for="event in data.recent_events"
        :key="event.id"
        class="notification-item"
        role="button"
        tabindex="0"
        @click="openEvent(event.device_id)"
        @keyup.enter="openEvent(event.device_id)"
      >
        <span
          class="dot"
          :class="event.level === 'critical' ? 'danger' : event.level === 'warning' ? 'warning' : event.level === 'success' ? 'success' : 'info'"
          style="margin-top: 4px"
        />
        <div style="min-width: 0">
          <div class="notification-title">
            {{ event.title }}
            <span class="badge badge-sm" style="margin-left: 4px">{{ te(`events.types.${event.type}`) ? t(`events.types.${event.type}`) : event.type }}</span>
          </div>
          <div class="notification-body">{{ event.body }}</div>
          <div class="dim xs">{{ formatRelative(event.created_at) }}</div>
        </div>
      </div>
    </div>
  </section>

  <BaseModal :model-value="Boolean(actionDevice)" :title="actionDevice?.name || ''" width="narrow" @update:model-value="actionDevice = null">
    <div class="stack" v-if="actionDevice">
      <button class="btn btn-block" type="button" @click="openDevice(actionDevice)">
        <ExternalLink :size="15" /> {{ t('dashboard.openDevice') }}
      </button>
      <button class="btn btn-block" type="button" @click="refreshDevice">
        <RefreshCw :size="15" /> {{ t('dashboard.refreshDevice') }}
      </button>
      <button class="btn btn-block" type="button" @click="checkUpdates">
        <RefreshCw :size="15" /> {{ t('dashboard.checkUpdates') }}
      </button>
      <button class="btn btn-block" type="button" @click="createBackup">
        <Database :size="15" /> {{ t('dashboard.createBackup') }}
      </button>
      <button class="btn btn-block" type="button" @click="askReboot">
        <Activity :size="15" /> {{ t('dashboard.rebootDevice') }}
      </button>
      <button class="btn btn-danger btn-block" type="button" @click="askDelete">
        <TriangleAlert :size="15" /> {{ t('dashboard.deleteDevice') }}
      </button>
    </div>
  </BaseModal>

  <BaseModal :model-value="Boolean(rebootDevice)" :title="t('dashboard.rebootDevice')" width="narrow" @update:model-value="rebootDevice = null">
    <p>{{ t('devices.rebootConfirm', { name: rebootDevice?.name || '' }) }}</p>
    <label class="label" for="reboot-confirm">{{ t('devices.rebootConfirmText') }}</label>
    <input id="reboot-confirm" v-model="rebootText" class="input mono" autocomplete="off" />
    <template #footer>
      <button class="btn" type="button" @click="rebootDevice = null">{{ t('common.cancel') }}</button>
      <button class="btn btn-danger" type="button" :disabled="rebootBusy || rebootText.trim() !== 'REBOOT'" @click="confirmReboot">
        <span v-if="rebootBusy" class="spinner" /> {{ t('common.confirm') }}
      </button>
    </template>
  </BaseModal>

  <ConfirmDialog
    :model-value="Boolean(deleteDevice)"
    :title="t('dashboard.deleteDevice')"
    :message="t('devices.deleteConfirm', { name: deleteDevice?.name || '' })"
    :confirm-label="t('common.delete')"
    :busy="deleteBusy"
    danger
    @update:model-value="deleteDevice = null"
    @confirm="confirmDelete"
  />
</template>

<style scoped>
@media (max-width: 1100px) {
  .dashboard-grid {
    grid-template-columns: minmax(0, 1fr) !important;
  }
}
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
