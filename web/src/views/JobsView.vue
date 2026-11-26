<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Ban, CheckCircle2, Info, ListChecks } from '@lucide/vue'
import StatusBadge from '@/components/StatusBadge.vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatDate, formatRelative } from '@/lib/format'
import type { Job, JobEvent } from '@/lib/types'

const route = useRoute()
const { t, te } = useI18n()
const toasts = useToasts()

const jobs = ref<Job[]>([])
const total = ref(0)
const page = ref(1)
const perPage = 50
const status = ref('')
const type = ref('')
const active = ref(false)
const deviceID = ref('')
const loading = ref(true)
const error = ref('')
const detailOpen = ref(false)
const selected = ref<Job | null>(null)
const events = ref<JobEvent[]>([])
const detailLoading = ref(false)
const actionBusy = ref(false)
const confirmAction = ref<'' | 'cancel' | 'acknowledge'>('')

const jobTypes = ['check_updates', 'install_routeros', 'upgrade_routerboot', 'create_backup', 'restore_backup', 'reboot', 'refresh_info']
const jobStatuses = ['pending', 'scheduled', 'running', 'waiting_for_device', 'verifying', 'completed', 'failed', 'cancelled', 'requires_attention']

const pages = computed(() => Math.max(1, Math.ceil(total.value / perPage)))

function readQuery() {
  active.value = route.query.active === '1'
  if (typeof route.query.status === 'string') status.value = route.query.status
  if (typeof route.query.type === 'string') type.value = route.query.type
  if (typeof route.query.device_id === 'string') deviceID.value = route.query.device_id
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const params = new URLSearchParams({ page: String(page.value), per_page: String(perPage) })
    if (active.value) params.set('active', 'true')
    if (status.value) params.set('status', status.value)
    if (type.value) params.set('type', type.value)
    if (deviceID.value) params.set('device_id', deviceID.value)
    const data = await api<{ items: Job[]; total: number }>(`/jobs?${params.toString()}`)
    jobs.value = data.items ?? []
    total.value = data.total
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function openJob(job: Job) {
  selected.value = job
  detailOpen.value = true
  detailLoading.value = true
  try {
    const data = await api<{ job: Job; events: JobEvent[] }>(`/jobs/${job.id}`)
    selected.value = data.job
    events.value = data.events ?? []
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    detailLoading.value = false
  }
}

async function refreshDetail() {
  if (!selected.value) return
  try {
    const data = await api<{ job: Job; events: JobEvent[] }>(`/jobs/${selected.value.id}`)
    selected.value = data.job
    events.value = data.events ?? []
  } catch {
    // a deleted job simply stops refreshing
  }
}

async function doAction() {
  if (!selected.value || !confirmAction.value) return
  actionBusy.value = true
  try {
    const action = confirmAction.value
    const path = action === 'cancel' ? `/jobs/${selected.value.id}/cancel` : `/jobs/${selected.value.id}/acknowledge`
    const updated = await api<Job>(path, { method: 'POST' })
    selected.value = updated
    confirmAction.value = ''
    await load(true)
    toasts.success(t('common.success'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    actionBusy.value = false
  }
}

function typeLabel(jobType: string): string {
  const key = `jobs.types.${jobType}`
  return te(key) ? t(key) : jobType
}

function statusLabel(value: string): string {
  const key = `jobs.statuses.${value}`
  return te(key) ? t(key) : value
}

function stageLabel(stage: string): string {
  const key = `jobs.stages.${stage}`
  return te(key) ? t(key) : stage
}

function statusBadge(value: string): string {
  if (value === 'completed') return 'badge-success'
  if (value === 'failed') return 'badge-danger'
  if (value === 'requires_attention') return 'badge-danger'
  if (value === 'running' || value === 'verifying') return 'badge-info'
  if (value === 'cancelled') return ''
  return 'badge-warning'
}

function canCancel(job: Job): boolean {
  return ['pending', 'scheduled', 'running', 'waiting_for_device', 'verifying'].includes(job.status) && !job.cancel_requested
}

function canAcknowledge(job: Job): boolean {
  return job.status === 'requires_attention'
}

function json(value: unknown): string {
  if (!value) return ''
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return ''
  }
}

watch([status, type, active, deviceID], () => {
  page.value = 1
  void load()
})
watch(page, () => void load())
watch(
  () => route.query.active,
  () => {
    readQuery()
    page.value = 1
    void load()
  },
)

let interval: number | undefined
function schedulePolling() {
  window.clearInterval(interval)
  interval = window.setInterval(() => {
    if (document.hidden) return
    void load(true)
    if (detailOpen.value) void refreshDetail()
  }, 5000)
}

const unsubscribers: Array<() => void> = []
onMounted(() => {
  readQuery()
  void load()
  schedulePolling()
  unsubscribers.push(
    realtime.on('job', (data) => {
      const payload = data as { id?: string }
      if (selected.value && payload.id === selected.value.id) void refreshDetail()
      void load(true)
    }),
  )
})
onBeforeUnmount(() => {
  window.clearInterval(interval)
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('jobs.title') }}</h1>
      <div class="page-sub">{{ total }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="loading" @click="load()">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="panel">
    <div class="panel-head" style="flex-wrap: wrap; gap: 8px">
      <ListChecks :size="15" class="dim" />
      <select v-model="active" class="select" style="width: auto; height: 30px">
        <option :value="false">{{ t('jobs.all') }}</option>
        <option :value="true">{{ t('jobs.active') }}</option>
      </select>
      <select v-model="status" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('common.all') }}</option>
        <option v-for="value in jobStatuses" :key="value" :value="value">{{ statusLabel(value) }}</option>
      </select>
      <select v-model="type" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('common.all') }}</option>
        <option v-for="value in jobTypes" :key="value" :value="value">{{ typeLabel(value) }}</option>
      </select>
      <span class="spacer" />
      <span class="dim xs">{{ t('jobs.stageBased') }}</span>
    </div>

    <div v-if="loading && !jobs.length" class="panel-body"><div class="skeleton" style="height: 160px" /></div>
    <div v-else-if="!jobs.length" class="empty">
      <ListChecks :size="24" />
      <div class="empty-title">{{ t('jobs.noJobs') }}</div>
    </div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead><tr><th>{{ t('jobs.type') }}</th><th>{{ t('jobs.device') }}</th><th>{{ t('common.status') }}</th><th>{{ t('jobs.stage') }}</th><th>{{ t('jobs.created') }}</th><th>{{ t('jobs.finished') }}</th><th>{{ t('jobs.initiator') }}</th></tr></thead>
        <tbody>
          <tr v-for="job in jobs" :key="job.id" style="cursor: pointer" @click="openJob(job)">
            <td>
              <div style="font-weight: 600">{{ typeLabel(job.type) }}</div>
              <div class="dim xs mono">{{ job.id.slice(0, 8) }}</div>
            </td>
            <td>
              <RouterLink v-if="job.device_id" :to="{ name: 'device', params: { id: job.device_id } }" @click.stop>
                {{ job.device_name || job.device_id }}
              </RouterLink>
              <span v-else class="dim">—</span>
            </td>
            <td>
              <span class="badge" :class="statusBadge(job.status)">{{ statusLabel(job.status) }}</span>
              <span v-if="job.cancel_requested" class="badge badge-warning">{{ t('jobs.cancel') }}</span>
            </td>
            <td>{{ stageLabel(job.stage) || '—' }}</td>
            <td class="small">{{ formatRelative(job.created_at) }}</td>
            <td class="small">{{ job.finished_at ? formatRelative(job.finished_at) : '—' }}</td>
            <td>{{ job.initiator }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="table-foot">
      <span>{{ t('common.page') }} {{ page }} {{ t('common.of') }} {{ pages }}</span>
      <span class="spacer" />
      <div class="pagination">
        <button class="btn" type="button" :disabled="page <= 1" @click="page -= 1">‹</button>
        <button class="btn" type="button" :disabled="page >= pages" @click="page += 1">›</button>
      </div>
    </div>
  </div>

  <BaseModal :model-value="detailOpen" :title="selected ? typeLabel(selected.type) : t('jobs.title')" width="wide" @update:model-value="detailOpen = false">
    <div v-if="detailLoading" class="empty">{{ t('common.loading') }}</div>
    <div v-else-if="selected" class="stack">
      <div class="row row-wrap">
        <span class="badge" :class="statusBadge(selected.status)">{{ statusLabel(selected.status) }}</span>
        <span v-if="selected.stage" class="badge">{{ stageLabel(selected.stage) }}</span>
        <span class="mono dim small">{{ selected.id }}</span>
        <span class="spacer" />
        <button v-if="canCancel(selected)" class="btn btn-sm" type="button" @click="confirmAction = 'cancel'">
          <Ban :size="14" /> {{ t('jobs.cancel') }}
        </button>
        <button v-if="canAcknowledge(selected)" class="btn btn-sm btn-primary" type="button" @click="confirmAction = 'acknowledge'">
          <CheckCircle2 :size="14" /> {{ t('jobs.acknowledge') }}
        </button>
      </div>

      <div v-if="selected.progress > 0" class="meter" style="height: 6px">
        <span :style="{ width: `${Math.min(100, selected.progress)}%` }" />
      </div>

      <div class="detail-grid">
        <div class="detail-item"><div class="detail-label">{{ t('jobs.device') }}</div><div class="detail-value">{{ selected.device_name || selected.device_id || '—' }}</div></div>
        <div class="detail-item"><div class="detail-label">{{ t('jobs.initiator') }}</div><div class="detail-value">{{ selected.initiator }}</div></div>
        <div class="detail-item"><div class="detail-label">{{ t('jobs.created') }}</div><div class="detail-value">{{ formatDate(selected.created_at) }}</div></div>
        <div class="detail-item"><div class="detail-label">{{ t('jobs.started') }}</div><div class="detail-value">{{ selected.started_at ? formatDate(selected.started_at) : '—' }}</div></div>
        <div class="detail-item"><div class="detail-label">{{ t('jobs.finished') }}</div><div class="detail-value">{{ selected.finished_at ? formatDate(selected.finished_at) : '—' }}</div></div>
        <div class="detail-item"><div class="detail-label">{{ t('jobs.message') }}</div><div class="detail-value">{{ selected.message || '—' }}</div></div>
      </div>

      <div v-if="selected.error" class="notice danger"><Info :size="15" /> {{ selected.error }}</div>

      <details v-if="selected.payload">
        <summary class="section-title" style="cursor: pointer; margin-bottom: 0">payload</summary>
        <pre class="diff" style="padding: 10px">{{ json(selected.payload) }}</pre>
      </details>
      <details v-if="selected.result">
        <summary class="section-title" style="cursor: pointer; margin-bottom: 0">result</summary>
        <pre class="diff" style="padding: 10px">{{ json(selected.result) }}</pre>
      </details>

      <div>
        <div class="section-title">{{ t('jobs.events') }}</div>
        <div v-if="!events.length" class="empty" style="padding: 16px">{{ t('jobs.noEvents') }}</div>
        <div v-else class="logs" style="max-height: 260px">
          <div v-for="event in events" :key="event.id" class="log-line" :class="event.level">
            <span class="log-time">{{ formatDate(event.ts) }}</span>
            <span class="log-topic">{{ stageLabel(event.stage) }}</span>
            <span>{{ event.message }}</span>
          </div>
        </div>
      </div>
    </div>
  </BaseModal>

  <ConfirmDialog
    :model-value="Boolean(confirmAction)"
    :title="confirmAction === 'cancel' ? t('jobs.cancel') : t('jobs.acknowledge')"
    :message="confirmAction === 'cancel' ? t('jobs.cancelConfirm') : t('jobs.acknowledgeConfirm')"
    :confirm-label="confirmAction === 'cancel' ? t('jobs.cancel') : t('jobs.acknowledge')"
    :busy="actionBusy"
    :danger="confirmAction === 'cancel'"
    @update:model-value="confirmAction = ''"
    @confirm="doAction"
  />
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
