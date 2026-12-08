<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Database, Download, RotateCcw, Trash2, HardDrive } from '@lucide/vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatBytes, formatDate, formatRelative } from '@/lib/format'
import type { Backup, DeviceRow } from '@/lib/types'

const { t, te } = useI18n()
const toasts = useToasts()

const backups = ref<Backup[]>([])
const total = ref(0)
const usage = ref({ total_bytes: 0, count: 0, last_success_at: 0 })
const devices = ref<DeviceRow[]>([])
const deviceFilter = ref('')
const page = ref(1)
const perPage = 50
const loading = ref(true)
const error = ref('')
const createOpen = ref(false)
const createDevice = ref('')
const createBusy = ref(false)
const restoreBackup = ref<Backup | null>(null)
const restoreText = ref('')
const restoreReboot = ref(false)
const restoreBusy = ref(false)
const deleteBackup = ref<Backup | null>(null)
const deleteBusy = ref(false)

const pages = computed(() => Math.max(1, Math.ceil(total.value / perPage)))

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const params = new URLSearchParams({ page: String(page.value), per_page: String(perPage) })
    if (deviceFilter.value) params.set('device_id', deviceFilter.value)
    const [list, used] = await Promise.all([
      api<{ items: Backup[]; total: number }>(`/backups?${params.toString()}`),
      api<{ total_bytes: number; count: number; last_success_at: number }>('/backups/usage'),
    ])
    backups.value = list.items ?? []
    total.value = list.total
    usage.value = used
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function loadDevices() {
  try {
    const data = await api<{ items: DeviceRow[] }>('/devices?per_page=1000')
    devices.value = data.items
    if (!createDevice.value && data.items.length) createDevice.value = data.items[0].id
  } catch {
    // the filter simply stays empty
  }
}

function openCreate() {
  createOpen.value = true
}

async function createBackup() {
  if (!createDevice.value) return
  createBusy.value = true
  try {
    await api(`/devices/${createDevice.value}/backups`, { method: 'POST' })
    toasts.success(t('backups.createQueued'))
    createOpen.value = false
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    createBusy.value = false
  }
}

function askRestore(backup: Backup) {
  restoreBackup.value = backup
  restoreText.value = ''
  restoreReboot.value = false
}

async function confirmRestore() {
  if (!restoreBackup.value || restoreText.value.trim() !== 'RESTORE' || !restoreReboot.value) return
  restoreBusy.value = true
  try {
    await api(`/backups/${restoreBackup.value.id}/restore`, {
      method: 'POST',
      body: { confirm: 'RESTORE', reboot: true },
    })
    toasts.success(t('backups.restoreQueued'))
    restoreBackup.value = null
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    restoreBusy.value = false
  }
}

async function confirmDelete() {
  if (!deleteBackup.value) return
  deleteBusy.value = true
  try {
    await api(`/backups/${deleteBackup.value.id}`, { method: 'DELETE' })
    deleteBackup.value = null
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

function reasonLabel(reason: string): string {
  const key = `backups.reason.${reason}`
  return te(key) ? t(key) : reason
}

function resultLabel(result: string): string {
  const key = `backups.result.${result}`
  return te(key) ? t(key) : result
}

function resultBadge(result: string): string {
  if (result === 'success') return 'badge-success'
  if (result === 'failed') return 'badge-danger'
  return ''
}

watch(deviceFilter, () => {
  page.value = 1
  void load()
})
watch(page, () => void load())

let timer: number | undefined
const unsubscribers: Array<() => void> = []
onMounted(() => {
  void Promise.all([load(), loadDevices()])
  for (const topic of ['job', 'notification']) {
    unsubscribers.push(
      realtime.on(topic, () => {
        window.clearTimeout(timer)
        timer = window.setTimeout(() => void load(true), 2000)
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
      <h1 class="page-title">{{ t('backups.title') }}</h1>
      <div class="page-sub">{{ t('backups.usageSummary', { count: usage.count, size: formatBytes(usage.total_bytes) }) }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="loading" @click="load()">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
      <button class="btn btn-primary" type="button" :disabled="!devices.length" @click="openCreate">
        <Database :size="15" /> {{ t('backups.create') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="summary-grid">
    <div class="stat">
      <div class="stat-label">{{ t('backups.count') }}</div>
      <div class="stat-value">{{ usage.count }}</div>
    </div>
    <div class="stat">
      <div class="stat-label">{{ t('backups.usage') }}</div>
      <div class="stat-value">{{ formatBytes(usage.total_bytes) }}</div>
    </div>
    <div class="stat">
      <div class="stat-label">{{ t('backups.lastSuccess') }}</div>
      <div class="stat-value" style="font-size: 15px">
        {{ usage.last_success_at ? formatRelative(usage.last_success_at) : t('common.never') }}
      </div>
    </div>
  </div>

  <div class="panel">
    <div class="panel-head">
      <HardDrive :size="15" class="dim" />
      <span class="panel-title">{{ t('backups.list') }}</span>
      <span class="spacer" />
      <select v-model="deviceFilter" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('common.all') }}</option>
        <option v-for="item in devices" :key="item.id" :value="item.id">{{ item.name }}</option>
      </select>
    </div>
    <div v-if="loading && !backups.length" class="panel-body"><div class="skeleton" style="height: 160px" /></div>
    <div v-else-if="!backups.length" class="empty">{{ t('backups.noBackups') }}</div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead><tr><th>{{ t('backups.created') }}</th><th>{{ t('common.name') }}</th><th>{{ t('common.reason') }}</th><th>{{ t('common.version') }}</th><th class="num">{{ t('common.size') }}</th><th>{{ t('common.status') }}</th><th>{{ t('backups.files') }}</th><th /></tr></thead>
        <tbody>
          <tr v-for="backup in backups" :key="backup.id">
            <td>
              <div>{{ formatDate(backup.created_at) }}</div>
              <div class="dim xs">{{ formatRelative(backup.created_at) }}</div>
            </td>
            <td>
              <RouterLink :to="{ name: 'device', params: { id: backup.device_id }, query: { tab: 'backups' } }">{{ backup.device_name || backup.device_id }}</RouterLink>
            </td>
            <td><span class="badge">{{ reasonLabel(backup.reason) }}</span></td>
            <td class="mono">{{ backup.ros_version || '—' }}</td>
            <td class="num">{{ formatBytes(backup.size) }}</td>
            <td><span class="badge" :class="resultBadge(backup.result)">{{ resultLabel(backup.result) }}</span></td>
            <td>
              <a v-if="backup.has_binary" class="badge badge-info" :href="`/api/backups/${backup.id}/download?format=binary`"><Download :size="10" /> .backup</a>
              <a v-if="backup.has_export" class="badge" :href="`/api/backups/${backup.id}/download?format=export`"><Download :size="10" /> .rsc</a>
            </td>
            <td class="actions-cell">
              <button class="btn btn-sm" type="button" :disabled="backup.result !== 'success'" @click="askRestore(backup)">
                <RotateCcw :size="13" /> {{ t('backups.restore') }}
              </button>
              <button class="icon-btn" type="button" :title="t('common.delete')" @click="deleteBackup = backup">
                <Trash2 :size="14" />
              </button>
            </td>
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

  <BaseModal v-model="createOpen" :title="t('backups.create')" width="narrow">
    <div class="field">
      <label class="label" for="bk-device">{{ t('common.name') }}</label>
      <select id="bk-device" v-model="createDevice" class="select">
        <option v-for="item in devices" :key="item.id" :value="item.id">{{ item.name }}</option>
      </select>
    </div>
    <template #footer>
      <button class="btn" type="button" @click="createOpen = false">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" type="button" :disabled="createBusy || !createDevice" @click="createBackup">
        <span v-if="createBusy" class="spinner" /> {{ t('backups.create') }}
      </button>
    </template>
  </BaseModal>

  <BaseModal
    :model-value="Boolean(restoreBackup)"
    :title="t('backups.restoreTitle', { name: restoreBackup?.device_name || '' })"
    width="narrow"
    @update:model-value="restoreBackup = null"
  >
    <div class="notice danger" style="margin-bottom: 12px">{{ t('backups.restoreWarning') }}</div>
    <div class="kv" style="margin-bottom: 12px">
      <dt>{{ t('backups.created') }}</dt><dd>{{ formatDate(restoreBackup?.created_at) }}</dd>
      <dt>{{ t('common.version') }}</dt><dd class="mono">{{ restoreBackup?.ros_version || '—' }}</dd>
    </div>
    <div class="field">
      <label class="label" for="pg-restore">{{ t('backups.restoreConfirmLabel') }}</label>
      <input id="pg-restore" v-model="restoreText" class="input mono" autocomplete="off" />
    </div>
    <label class="check" style="margin-top: 10px">
      <input v-model="restoreReboot" type="checkbox" />
      <span>{{ t('backups.restoreReboot') }}</span>
    </label>
    <template #footer>
      <button class="btn" type="button" @click="restoreBackup = null">{{ t('common.cancel') }}</button>
      <button class="btn btn-danger" type="button" :disabled="restoreBusy || restoreText.trim() !== 'RESTORE' || !restoreReboot" @click="confirmRestore">
        <span v-if="restoreBusy" class="spinner" /> {{ t('backups.restore') }}
      </button>
    </template>
  </BaseModal>

  <ConfirmDialog
    :model-value="Boolean(deleteBackup)"
    :title="t('common.delete')"
    :message="t('backups.deleteConfirm')"
    :confirm-label="t('common.delete')"
    :busy="deleteBusy"
    danger
    @update:model-value="deleteBackup = null"
    @confirm="confirmDelete"
  />
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
