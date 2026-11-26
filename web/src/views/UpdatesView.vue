<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  RefreshCw,
  Download,
  Pause,
  Play,
  ListChecks,
  Clock,
  ShieldAlert,
} from '@lucide/vue'
import StatusBadge from '@/components/StatusBadge.vue'
import BaseModal from '@/components/BaseModal.vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatDate, formatRelative } from '@/lib/format'
import type { Job, QueueState, UpdateHistoryRow, UpdateInfo } from '@/lib/types'

interface Overview {
  devices: UpdateInfo[]
  queue: Job[]
  queue_state: QueueState
  timezone: string
}

const { t, te } = useI18n()
const toasts = useToasts()

const overview = ref<Overview | null>(null)
const history = ref<UpdateHistoryRow[]>([])
const loading = ref(true)
const error = ref('')
const busy = ref(false)
const installTarget = ref<UpdateInfo | null>(null)
const pauseOpen = ref(false)
const pauseReason = ref('')

const available = computed(() => overview.value?.devices.filter((d) => d.candidate) ?? [])
const autoDevices = computed(() => overview.value?.devices.filter((d) => d.auto_update) ?? [])
const readyDevices = computed(() => available.value.filter((d) => d.in_window) ?? [])
const queuePaused = computed(() => overview.value?.queue_state.paused ?? false)

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const [data, hist] = await Promise.all([
      api<Overview>('/updates/overview'),
      api<{ items: UpdateHistoryRow[] }>('/updates/history?limit=100'),
    ])
    overview.value = data
    history.value = hist.items ?? []
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function checkAll() {
  busy.value = true
  try {
    const result = await api<{ queued: number }>('/updates/check-all', { method: 'POST' })
    toasts.success(t('updates.checkSuccess') + (result.queued ? ` (${result.queued})` : ''))
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    busy.value = false
  }
}

async function checkDevice(device: UpdateInfo) {
  try {
    await api(`/devices/${device.device_id}/check-updates`, { method: 'POST' })
    toasts.success(t('updates.checkSuccess'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function install() {
  if (!installTarget.value?.candidate) return
  busy.value = true
  try {
    await api(`/devices/${installTarget.value.device_id}/install-update`, {
      method: 'POST',
      body: { target_version: installTarget.value.candidate.version, confirm: true },
    })
    toasts.success(t('updates.installQueued'))
    installTarget.value = null
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    busy.value = false
  }
}

async function pauseQueue() {
  busy.value = true
  try {
    await api('/updates/queue/pause', { method: 'POST', body: { reason: pauseReason.value.trim() } })
    pauseOpen.value = false
    pauseReason.value = ''
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    busy.value = false
  }
}

async function resumeQueue() {
  busy.value = true
  try {
    await api('/updates/queue/resume', { method: 'POST' })
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    busy.value = false
  }
}

function targetVersion(job: Job): string {
  const value = job.payload?.target_version
  return typeof value === 'string' ? value : ''
}

function historyKind(kind: string): string {
  const key = `updates.${kind}`
  return te(key) ? t(key) : kind
}

const unsubscribers: Array<() => void> = []
let timer: number | undefined
onMounted(() => {
  void load()
  for (const topic of ['job', 'update', 'status']) {
    unsubscribers.push(
      realtime.on(topic, () => {
        window.clearTimeout(timer)
        timer = window.setTimeout(() => void load(true), 1500)
      }),
    )
  }
})
onBeforeUnmount(() => {
  window.clearTimeout(timer)
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('updates.title') }}</h1>
      <div class="page-sub">{{ overview?.timezone || 'UTC' }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="busy" @click="checkAll">
        <RefreshCw :size="15" :class="{ spin: busy }" /> {{ t('updates.checkAll') }}
      </button>
      <button v-if="!queuePaused" class="btn" type="button" :disabled="busy" @click="pauseOpen = true">
        <Pause :size="15" /> {{ t('updates.pause') }}
      </button>
      <button v-else class="btn btn-primary" type="button" :disabled="busy" @click="resumeQueue">
        <Play :size="15" /> {{ t('updates.resume') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="summary-grid">
    <div class="stat">
      <div class="stat-label">{{ t('updates.available') }}</div>
      <div class="stat-value">{{ available.length }}</div>
    </div>
    <div class="stat">
      <div class="stat-label">{{ t('updates.auto') }}</div>
      <div class="stat-value">{{ autoDevices.length }}</div>
    </div>
    <div class="stat">
      <div class="stat-label">{{ t('updates.ready') }}</div>
      <div class="stat-value">{{ readyDevices.length }}</div>
    </div>
    <div class="stat">
      <div class="stat-label">{{ t('updates.queue') }}</div>
      <div class="stat-value">{{ overview?.queue.length ?? 0 }}</div>
      <div class="stat-sub" :class="queuePaused ? 'status-degraded' : 'status-online'">
        {{ queuePaused ? t('updates.queuePaused') : t('common.enabled') }}
      </div>
    </div>
  </div>

  <div v-if="queuePaused" class="notice warning" style="margin-bottom: 12px">
    <Pause :size="15" /> {{ t('updates.pausedByUser') }}: {{ overview?.queue_state.reason || '—' }}
  </div>

  <section class="panel" style="margin-bottom: 12px">
    <div class="panel-head">
      <ListChecks :size="15" class="dim" />
      <span class="panel-title">{{ t('updates.queue') }}</span>
      <span class="spacer" />
      <RouterLink :to="{ name: 'jobs', query: { active: '1' } }" class="small">{{ t('nav.jobs') }}</RouterLink>
    </div>
    <div v-if="!overview?.queue.length" class="empty" style="padding: 18px">{{ t('updates.queueEmpty') }}</div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead><tr><th class="num">{{ t('updates.queueOrder') }}</th><th>{{ t('common.name') }}</th><th>{{ t('updates.toVersion') }}</th><th>{{ t('updates.readyAt') }}</th><th>{{ t('common.status') }}</th><th>{{ t('jobs.stage') }}</th></tr></thead>
        <tbody>
          <tr v-for="(job, index) in overview.queue" :key="job.id">
            <td class="num">{{ index + 1 }}</td>
            <td><RouterLink :to="{ name: 'device', params: { id: job.device_id } }">{{ job.device_name }}</RouterLink></td>
            <td class="mono">{{ targetVersion(job) || '—' }}</td>
            <td>{{ formatDate(job.scheduled_at) }}</td>
            <td><span class="badge" :class="job.status === 'requires_attention' ? 'badge-danger' : 'badge-info'">{{ t(`jobs.statuses.${job.status}`) }}</span></td>
            <td>{{ job.stage || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section class="panel" style="margin-bottom: 12px">
    <div class="panel-head"><span class="panel-title">{{ t('nav.devices') }}</span><span class="spacer" /><span class="dim small">{{ overview?.devices.length ?? 0 }}</span></div>
    <div v-if="loading && !overview" class="panel-body"><div class="skeleton" style="height: 160px" /></div>
    <div v-else-if="!overview?.devices.length" class="empty">{{ t('devices.noDevices') }}</div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead>
          <tr><th>{{ t('common.name') }}</th><th>{{ t('updates.installed') }}</th><th>{{ t('updates.available') }}</th><th>{{ t('updates.channel') }}</th><th>{{ t('updates.firstSeen') }}</th><th>{{ t('updates.readyAt') }}</th><th>{{ t('updates.auto') }}</th><th>{{ t('common.status') }}</th><th /></tr>
        </thead>
        <tbody>
          <tr v-for="item in overview.devices" :key="item.device_id">
            <td>
              <RouterLink :to="{ name: 'device', params: { id: item.device_id }, query: { tab: 'updates' } }" style="font-weight: 600">{{ item.device_name }}</RouterLink>
              <div class="dim xs mono">{{ item.host }}</div>
            </td>
            <td class="mono">{{ item.installed_version || '—' }}</td>
            <td>
              <span v-if="item.candidate" class="mono" style="font-weight: 600">{{ item.candidate.version }}</span>
              <span v-else class="dim">{{ t('updates.upToDate') }}</span>
            </td>
            <td>
              <span class="badge">{{ item.policy_channel }}</span>
              <span v-if="item.actual_channel && item.actual_channel !== item.policy_channel" class="badge badge-warning" :title="t('updates.channel')">{{ item.actual_channel }}</span>
            </td>
            <td class="small">{{ item.candidate ? formatRelative(item.candidate.first_seen_at) : '—' }}</td>
            <td class="small">{{ item.candidate ? formatDate(item.ready_at) : '—' }}</td>
            <td>
              <span class="badge" :class="item.auto_update ? 'badge-success' : ''">{{ item.auto_update ? t('common.enabled') : t('common.disabled') }}</span>
              <span v-if="item.critical" class="badge badge-warning">{{ t('common.critical') }}</span>
            </td>
            <td>
              <StatusBadge :status="item.status" />
              <span v-if="item.in_window" class="badge badge-success">{{ t('updates.ready') }}</span>
            </td>
            <td class="actions-cell">
              <button class="btn btn-sm" type="button" @click="checkDevice(item)">
                <RefreshCw :size="13" /> {{ t('updates.check') }}
              </button>
              <button class="btn btn-sm btn-primary" type="button" :disabled="!item.candidate" @click="installTarget = item">
                <Download :size="13" /> {{ t('updates.install') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section class="panel">
    <div class="panel-head"><Clock :size="15" class="dim" /><span class="panel-title">{{ t('updates.history') }}</span></div>
    <div v-if="!history.length" class="empty">{{ t('updates.noHistory') }}</div>
    <div v-else class="table-wrap" style="max-height: 380px">
      <table class="table compact">
        <thead><tr><th>{{ t('common.name') }}</th><th>{{ t('updates.kind') }}</th><th>{{ t('updates.fromVersion') }}</th><th>{{ t('updates.toVersion') }}</th><th>{{ t('updates.channel') }}</th><th>{{ t('updates.started') }}</th><th>{{ t('updates.result') }}</th><th>{{ t('jobs.message') }}</th></tr></thead>
        <tbody>
          <tr v-for="row in history" :key="row.id">
            <td>{{ row.device_name || row.device_id }}</td>
            <td>{{ historyKind(row.kind) }}</td>
            <td class="mono">{{ row.from_version || '—' }}</td>
            <td class="mono">{{ row.to_version || '—' }}</td>
            <td>{{ row.channel || '—' }}</td>
            <td>{{ formatDate(row.started_at) }}</td>
            <td><span class="badge" :class="row.result === 'success' ? 'badge-success' : row.result === 'failed' ? 'badge-danger' : ''">{{ row.result }}</span></td>
            <td class="truncate" style="max-width: 260px" :title="row.message">{{ row.message || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <BaseModal :model-value="Boolean(installTarget)" :title="t('updates.install')" width="narrow" @update:model-value="installTarget = null">
    <p>{{ t('updates.installConfirmTitle', { version: installTarget?.candidate?.version || '', name: installTarget?.device_name || '' }) }}</p>
    <div class="notice warning"><ShieldAlert :size="15" /> {{ t('updates.installConfirmText') }}</div>
    <template #footer>
      <button class="btn" type="button" @click="installTarget = null">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" type="button" :disabled="busy" @click="install">
        <span v-if="busy" class="spinner" /> {{ t('updates.confirmInstall') }}
      </button>
    </template>
  </BaseModal>

  <BaseModal v-model="pauseOpen" :title="t('updates.pause')" width="narrow">
    <div class="field">
      <label class="label" for="pause-reason">{{ t('updates.pauseReason') }}</label>
      <input id="pause-reason" v-model="pauseReason" class="input" />
    </div>
    <template #footer>
      <button class="btn" type="button" @click="pauseOpen = false">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" type="button" :disabled="busy" @click="pauseQueue">
        <span v-if="busy" class="spinner" /> {{ t('updates.pause') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
