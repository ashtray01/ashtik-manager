<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Download, ArrowUpCircle, Clock, ShieldAlert } from '@lucide/vue'
import BaseModal from '@/components/BaseModal.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatDate, formatRelative } from '@/lib/format'
import type { Device, DeviceInfo, UpdateHistoryRow, UpdateInfo } from '@/lib/types'

const props = defineProps<{ device: Device; info?: DeviceInfo; initial?: UpdateInfo }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()
const toasts = useToasts()

const update = ref<UpdateInfo | null>(props.initial ?? null)
const history = ref<UpdateHistoryRow[]>([])
const loading = ref(false)
const error = ref('')
const action = ref<'' | 'install' | 'routerboot' | 'rollback'>('')
const busy = ref(false)

const previous = computed(() => history.value.find(row => row.kind === 'routeros'))
const routerbootAvailable = computed(
  () =>
    Boolean(props.info?.routerboard) &&
    Boolean(props.info?.routerboot_upgrade) &&
    props.info?.routerboot_current !== props.info?.routerboot_upgrade,
)

async function load() {
  loading.value = true
  try {
    const [info, hist] = await Promise.all([
      api<UpdateInfo>(`/devices/${props.device.id}/update`),
      api<{ items: UpdateHistoryRow[] }>(`/devices/${props.device.id}/updates/history?limit=50`),
    ])
    update.value = info
    history.value = hist.items ?? []
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.initial, (current) => {
  if (current) update.value = current
})

async function checkNow() {
  try {
    await api(`/devices/${props.device.id}/check-updates`, { method: 'POST' })
    toasts.success(t('updates.checkSuccess'))
    emit('changed')
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function confirmAction() {
  if (!action.value) return
  busy.value = true
  try {
    if (action.value === 'rollback') {
      await api(`/devices/${props.device.id}/reboot`, {method: 'POST', body: {confirm:'ROLLBACK', rollback_version:previous.value?.from_version}})
      toasts.success(t('updates.rollbackQueued'))
    } else if (action.value === 'install') {
      await api(`/devices/${props.device.id}/install-update`, {
        method: 'POST',
        body: { target_version: update.value?.candidate?.version ?? '', confirm: true },
      })
      toasts.success(t('updates.installQueued'))
    } else {
      await api(`/devices/${props.device.id}/routerboot-upgrade`, {
        method: 'POST',
        body: { confirm: true },
      })
      toasts.success(t('updates.routerbootQueued'))
    }
    action.value = ''
    emit('changed')
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    busy.value = false
  }
}

function resultBadge(result: string): string {
  if (result === 'success' || result === 'completed') return 'badge-success'
  if (result === 'failed') return 'badge-danger'
  return ''
}
</script>

<template>
  <div class="stack">
    <div class="row row-wrap">
      <button class="btn" type="button" :disabled="loading" @click="checkNow">
        <RefreshCw :size="15" /> {{ t('updates.check') }}
      </button>
      <button
        class="btn btn-primary"
        type="button"
        :disabled="!update?.candidate"
        @click="action = 'install'"
      >
        <Download :size="15" /> {{ t('updates.install') }}
      </button>
      <button v-if="previous && previous.from_version !== update?.installed_version && (!info?.disk_total || info.disk_total >= 60 * 1024 * 1024)" class="btn" @click="action = 'rollback'">{{ t('updates.rollback') }} · {{ previous.from_version }}</button>
      <button class="btn" type="button" :disabled="!routerbootAvailable" @click="action = 'routerboot'">
        <ArrowUpCircle :size="15" /> {{ t('updates.routerbootUpgrade') }}
      </button>
      <span class="spacer" />
      <button class="btn btn-sm" type="button" :disabled="loading" @click="load">
        <RefreshCw :size="14" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>
    <div v-if="info?.disk_total && info.disk_total < 60 * 1024 * 1024" class="notice">{{ t('updates.smallFlash') }}</div>
    <div v-if="error" class="notice danger">{{ error }}</div>

    <div class="chart-grid">
      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('updates.installedNow') }}</span></div>
        <div class="panel-body">
          <div class="detail-grid">
            <div class="detail-item"><div class="detail-label">{{ t('device.rosVersion') }}</div><div class="detail-value mono">{{ update?.installed_version || info?.ros_version || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.policyChannel') }}</div><div class="detail-value">{{ update?.policy_channel || device.channel }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.deviceChannel') }}</div><div class="detail-value">{{ update?.actual_channel || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.auto') }}</div><div class="detail-value">{{ device.auto_update ? t('common.yes') : t('common.no') }}</div></div>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('updates.available') }}</span></div>
        <div class="panel-body">
          <div v-if="!update?.candidate" class="empty" style="padding: 8px">{{ t('updates.upToDate') }}</div>
          <div v-else class="detail-grid">
            <div class="detail-item"><div class="detail-label">{{ t('common.version') }}</div><div class="detail-value mono">{{ update.candidate.version }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.firstSeen') }}</div><div class="detail-value">{{ formatRelative(update.candidate.first_seen_at) }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.readyAt') }}</div><div class="detail-value">{{ formatDate(update.ready_at) }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.nextWindow') }}</div><div class="detail-value">{{ update.next_window ? formatDate(update.next_window) : '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('common.status') }}</div><div class="detail-value"><span class="badge" :class="update.in_window ? 'badge-success' : 'badge-warning'">{{ update.in_window ? t('updates.ready') : t('updates.waitingDelay') }}</span></div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.critical') }}</div><div class="detail-value">{{ update.critical ? t('common.yes') : t('common.no') }}</div></div>
          </div>
        </div>
      </section>

      <section v-if="info?.routerboard" class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('updates.routerboot') }}</span></div>
        <div class="panel-body">
          <div class="detail-grid">
            <div class="detail-item"><div class="detail-label">{{ t('device.routerboot') }}</div><div class="detail-value mono">{{ info.routerboot_current || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.available') }}</div><div class="detail-value mono">{{ info.routerboot_upgrade || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('updates.auto') }}</div><div class="detail-value">{{ device.routerboot_auto ? t('common.yes') : t('common.no') }}</div></div>
          </div>
        </div>
      </section>
    </div>

    <section class="panel">
      <div class="panel-head"><Clock :size="15" class="dim" /><span class="panel-title">{{ t('updates.history') }}</span></div>
      <div v-if="!history.length" class="empty">{{ t('updates.noHistory') }}</div>
      <div v-else class="table-wrap">
        <table class="table compact">
          <thead><tr><th>{{ t('updates.kind') }}</th><th>{{ t('updates.fromVersion') }}</th><th>{{ t('updates.toVersion') }}</th><th>{{ t('updates.channel') }}</th><th>{{ t('updates.started') }}</th><th>{{ t('updates.finished') }}</th><th>{{ t('updates.result') }}</th><th>{{ t('jobs.message') }}</th></tr></thead>
          <tbody>
            <tr v-for="row in history" :key="row.id">
              <td>{{ t(`jobs.types.${row.kind}`) === `jobs.types.${row.kind}` ? row.kind : t(`jobs.types.${row.kind}`) }}</td>
              <td class="mono">{{ row.from_version || '—' }}</td>
              <td class="mono">{{ row.to_version || '—' }}</td>
              <td>{{ row.channel || '—' }}</td>
              <td class="small">{{ formatDate(row.started_at) }}</td>
              <td class="small">{{ row.finished_at ? formatDate(row.finished_at) : '—' }}</td>
              <td><span class="badge" :class="resultBadge(row.result)">{{ row.result || '—' }}</span></td>
              <td class="truncate" style="max-width: 260px" :title="row.message">{{ row.message || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <BaseModal :model-value="Boolean(action)" :title="action === 'rollback' ? t('updates.rollback') : t('updates.install')" width="narrow" @update:model-value="action = ''">
      <div v-if="action === 'install'">
        <p>{{ t('updates.installConfirmTitle', { version: update?.candidate?.version || '', name: device.name }) }}</p>
        <div class="notice warning"><ShieldAlert :size="15" /> {{ t('updates.installConfirmText') }}</div>
      </div>
      <p v-else-if="action === 'rollback'">{{ t('updates.rollbackConfirm', {version: previous?.from_version}) }}</p>
      <div v-else>
        <p>{{ t('updates.routerbootConfirm', { name: device.name }) }}</p>
        <div class="notice warning"><ShieldAlert :size="15" /> {{ t('updates.installConfirmText') }}</div>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="action = ''">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="button" :disabled="busy" @click="confirmAction">
          <span v-if="busy" class="spinner" />
          {{ action === 'install' ? t('updates.confirmInstall') : t('common.confirm') }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
