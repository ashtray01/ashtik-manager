<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  RefreshCw,
  Database,
  Download,
  RotateCcw,
  Trash2,
  FileDiff,
  History,
  Eye,
} from '@lucide/vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatBytes, formatDate, formatRelative } from '@/lib/format'
import type { Backup, ConfigSnapshot, Device, DiffLine } from '@/lib/types'

const props = defineProps<{ device: Device }>()
const { t, te } = useI18n()
const toasts = useToasts()

const backups = ref<Backup[]>([])
const total = ref(0)
const snapshots = ref<ConfigSnapshot[]>([])
const loading = ref(false)
const error = ref('')
const restoreBackup = ref<Backup | null>(null)
const restoreText = ref('')
const restoreReboot = ref(false)
const restoreBusy = ref(false)
const deleteBackup = ref<Backup | null>(null)
const deleteBusy = ref(false)
const selectedSnapshots = ref<string[]>([])
const diffLines = ref<DiffLine[]>([])
const diffOpen = ref(false)
const diffLoading = ref(false)
const viewSnapshot = ref<ConfigSnapshot | null>(null)
const snapshotContent = ref('')
const snapshotLoading = ref(false)

const selectedValid = computed(() => selectedSnapshots.value.length === 2)

async function load() {
  loading.value = true
  try {
    const [list, snaps] = await Promise.all([
      api<{ items: Backup[]; total: number }>(`/backups?device_id=${encodeURIComponent(props.device.id)}&per_page=50`),
      api<{ items: ConfigSnapshot[] }>(`/devices/${props.device.id}/snapshots?per_page=50`),
    ])
    backups.value = list.items ?? []
    total.value = list.total
    snapshots.value = snaps.items ?? []
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)

async function createBackup() {
  try {
    await api(`/devices/${props.device.id}/backups`, { method: 'POST' })
    toasts.success(t('backups.createQueued'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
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
    await load()
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

function toggleSnapshot(id: string) {
  if (selectedSnapshots.value.includes(id)) {
    selectedSnapshots.value = selectedSnapshots.value.filter((v) => v !== id)
  } else if (selectedSnapshots.value.length < 2) {
    selectedSnapshots.value = [...selectedSnapshots.value, id]
  }
}

async function compare() {
  if (!selectedValid.value) return
  diffLoading.value = true
  diffOpen.value = true
  try {
    const data = await api<{ lines: DiffLine[] }>(
      `/snapshots/diff?a=${encodeURIComponent(selectedSnapshots.value[0])}&b=${encodeURIComponent(selectedSnapshots.value[1])}`,
    )
    diffLines.value = data.lines ?? []
  } catch (err) {
    toasts.push('error', errorMessage(err))
    diffLines.value = []
  } finally {
    diffLoading.value = false
  }
}

async function openSnapshot(snapshot: ConfigSnapshot) {
  viewSnapshot.value = snapshot
  snapshotLoading.value = true
  snapshotContent.value = ''
  try {
    const data = await api<ConfigSnapshot>(`/snapshots/${snapshot.id}`)
    snapshotContent.value = data.content ?? ''
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    snapshotLoading.value = false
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

function lineClass(line: DiffLine): string {
  return line.kind
}
</script>

<template>
  <div class="stack">
    <div class="row row-wrap">
      <button class="btn btn-primary" type="button" @click="createBackup">
        <Database :size="15" /> {{ t('backups.create') }}
      </button>
      <button class="btn" type="button" :disabled="loading" @click="load">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
      <span class="spacer" />
      <span class="dim small">{{ total }} {{ t('backups.count').toLowerCase() }}</span>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>

    <section class="panel">
      <div class="panel-head"><Database :size="15" class="dim" /><span class="panel-title">{{ t('backups.list') }}</span></div>
      <div v-if="!backups.length" class="empty">{{ t('backups.noBackups') }}</div>
      <div v-else class="table-wrap">
        <table class="table compact">
          <thead>
            <tr><th>{{ t('backups.created') }}</th><th>{{ t('common.reason') }}</th><th>{{ t('common.version') }}</th><th class="num">{{ t('common.size') }}</th><th>{{ t('common.status') }}</th><th>{{ t('backups.files') }}</th><th /></tr>
          </thead>
          <tbody>
            <tr v-for="backup in backups" :key="backup.id">
              <td>
                <div>{{ formatDate(backup.created_at) }}</div>
                <div class="dim xs">{{ formatRelative(backup.created_at) }}</div>
              </td>
              <td><span class="badge">{{ reasonLabel(backup.reason) }}</span></td>
              <td class="mono">{{ backup.ros_version || '—' }}</td>
              <td class="num">{{ formatBytes(backup.size) }}</td>
              <td><span class="badge" :class="resultBadge(backup.result)">{{ resultLabel(backup.result) }}</span></td>
              <td>
                <a v-if="backup.has_binary" class="badge badge-info" :href="`/api/backups/${backup.id}/download?format=binary`">
                  <Download :size="10" /> .backup
                </a>
                <a v-if="backup.has_export" class="badge" :href="`/api/backups/${backup.id}/download?format=export`">
                  <Download :size="10" /> .rsc
                </a>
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
    </section>

    <section class="panel">
      <div class="panel-head">
        <History :size="15" class="dim" />
        <span class="panel-title">{{ t('backups.snapshots') }}</span>
        <span class="spacer" />
        <span class="hint">{{ t('backups.snapshotSelectHint') }}</span>
        <button class="btn btn-sm" type="button" :disabled="!selectedValid || diffLoading" @click="compare">
          <FileDiff :size="14" /> {{ t('backups.compare') }}
        </button>
      </div>
      <div v-if="!snapshots.length" class="empty">{{ t('backups.noSnapshots') }}</div>
      <table v-else class="table compact">
        <thead><tr><th style="width: 34px" /><th>{{ t('backups.created') }}</th><th>{{ t('common.reason') }}</th><th class="num">{{ t('common.size') }}</th><th class="mono">{{ t('backups.sha') }}</th><th /></tr></thead>
        <tbody>
          <tr v-for="snapshot in snapshots" :key="snapshot.id" :class="{ selected: selectedSnapshots.includes(snapshot.id) }">
            <td><input type="checkbox" :checked="selectedSnapshots.includes(snapshot.id)" @change="toggleSnapshot(snapshot.id)" /></td>
            <td>{{ formatDate(snapshot.created_at) }}</td>
            <td><span class="badge">{{ reasonLabel(snapshot.reason) }}</span></td>
            <td class="num">{{ formatBytes(snapshot.size) }}</td>
            <td class="mono truncate" style="max-width: 150px" :title="snapshot.sha256">{{ snapshot.sha256.slice(0, 16) }}…</td>
            <td class="actions-cell">
              <button class="icon-btn" type="button" :title="t('backups.viewSnapshot')" @click="openSnapshot(snapshot)">
                <Eye :size="14" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </section>

    <BaseModal
      :model-value="Boolean(restoreBackup)"
      :title="t('backups.restoreTitle', { name: device.name })"
      width="narrow"
      @update:model-value="restoreBackup = null"
    >
      <div class="notice danger" style="margin-bottom: 12px">{{ t('backups.restoreWarning') }}</div>
      <div class="kv" style="margin-bottom: 12px">
        <dt>{{ t('backups.created') }}</dt><dd>{{ formatDate(restoreBackup?.created_at) }}</dd>
        <dt>{{ t('common.version') }}</dt><dd class="mono">{{ restoreBackup?.ros_version || '—' }}</dd>
      </div>
      <div class="field">
        <label class="label" for="restore-text">{{ t('backups.restoreConfirmLabel') }}</label>
        <input id="restore-text" v-model="restoreText" class="input mono" autocomplete="off" />
      </div>
      <label class="check" style="margin-top: 10px">
        <input v-model="restoreReboot" type="checkbox" />
        <span>{{ t('backups.restoreReboot') }}</span>
      </label>
      <template #footer>
        <button class="btn" type="button" @click="restoreBackup = null">{{ t('common.cancel') }}</button>
        <button
          class="btn btn-danger"
          type="button"
          :disabled="restoreBusy || restoreText.trim() !== 'RESTORE' || !restoreReboot"
          @click="confirmRestore"
        >
          <span v-if="restoreBusy" class="spinner" /> {{ t('backups.restore') }}
        </button>
      </template>
    </BaseModal>

    <BaseModal :model-value="diffOpen" :title="t('backups.compareTitle')" width="wide" @update:model-value="diffOpen = false">
      <div v-if="diffLoading" class="empty">{{ t('common.loading') }}</div>
      <div v-else-if="!diffLines.length" class="empty">{{ t('backups.diffEmpty') }}</div>
      <div v-else class="diff">
        <div v-for="(line, index) in diffLines" :key="index" class="diff-line" :class="lineClass(line)">
          <span class="ln">{{ line.old_no ?? '' }}</span>
          <span class="ln">{{ line.new_no ?? '' }}</span>
          <span>{{ line.text }}</span>
        </div>
      </div>
    </BaseModal>

    <BaseModal :model-value="Boolean(viewSnapshot)" :title="t('backups.viewSnapshot')" width="wide" @update:model-value="viewSnapshot = null">
      <div v-if="snapshotLoading" class="empty">{{ t('common.loading') }}</div>
      <pre v-else class="diff" style="margin: 0; padding: 10px; max-height: 65vh; white-space: pre">{{ snapshotContent }}</pre>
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
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
