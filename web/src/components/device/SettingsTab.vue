<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Pencil,
  KeyRound,
  Fingerprint,
  ShieldCheck,
  Link2,
  Trash2,
  Save,
} from '@lucide/vue'
import BaseModal from '@/components/BaseModal.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatDate, formatRelative } from '@/lib/format'
import type { Device, DeviceRow, Preview } from '@/lib/types'

const props = defineProps<{ device: Device }>()
const emit = defineEmits<{ edit: []; delete: []; changed: [] }>()
const { t } = useI18n()
const toasts = useToasts()

const WEEKDAY_KEYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const

function scheduleLabel(value: Device): string {
  const time = value.backup_schedule || '—'
  if (value.backup_frequency === 'weekly') {
    const key = value.backup_weekday >= 1 && value.backup_weekday <= 7
      ? WEEKDAY_KEYS[value.backup_weekday - 1]
      : null
    const day = key ? t(`devices.weekdaysShort.${key}`) : t('devices.backupWeekdayInherit')
    return `${t('devices.backupFrequencyWeekly')} (${day}), ${time}`
  }
  if (value.backup_frequency === 'monthly') {
    const day = value.backup_monthday > 0 ? value.backup_monthday : t('devices.backupMonthdayInherit')
    return `${t('devices.backupFrequencyMonthly')} (${day}), ${time}`
  }
  if (value.backup_frequency === 'daily') {
    return `${t('devices.backupFrequencyDaily')}, ${time}`
  }
  return `${t('devices.backupFrequencyInherit')}, ${time}`
}

const snmpVersion = ref('')
const community = ref('public')
const storedVersion = ref('')
const snmpStatus = ref('loading')
const snmpLast = ref(0)
let snmpTimer: number | undefined
const snmpUser = ref('')
const snmpAuth = ref('')
const snmpPrivacy = ref('')
const snmpBusy = ref(false)
async function loadSNMP(reset = false) {
  const id = props.device.id
  try {
    const result = await api<{version:string; state:string; last_success:number}>(`/devices/${id}/snmp`)
    if (id !== props.device.id) return
    storedVersion.value = result.version
    snmpStatus.value = result.state
    snmpLast.value = result.last_success
    if (reset) {
      snmpVersion.value = result.version
      community.value = result.version ? '' : 'public'
    }
  } catch {
    if (id === props.device.id) snmpStatus.value = 'unavailable'
  }
}
watch(() => props.device.id, () => {
  snmpUser.value = snmpAuth.value = snmpPrivacy.value = ''
  snmpStatus.value = 'loading'
  void loadSNMP(true)
}, { immediate: true })
onMounted(() => { snmpTimer = window.setInterval(() => { if (!document.hidden) void loadSNMP() }, 2500) })
onBeforeUnmount(() => window.clearInterval(snmpTimer))
async function saveSNMP() {
  snmpBusy.value = true
  try {
    await api(`/devices/${props.device.id}/snmp`, {method:'PUT', body:{
      version:snmpVersion.value, community:community.value, username:snmpUser.value,
      auth:snmpAuth.value, privacy:snmpPrivacy.value,
    }})
    snmpAuth.value = snmpPrivacy.value = ''
    await loadSNMP(true)
    toasts.success(t('common.success'))
  } catch (err) { toasts.push('error', errorMessage(err)) }
  finally { snmpBusy.value = false }
}

const passwordOpen = ref(false)
const password = ref('')
const passwordBusy = ref(false)
const passwordError = ref('')
const scanResult = ref<Preview | null>(null)
const scanning = ref(false)
const approving = ref(false)
const dependenciesOpen = ref(false)
const allDevices = ref<DeviceRow[]>([])
const dependsOn = ref<string[]>([])
const dependenciesBusy = ref(false)
const dependenciesError = ref('')

function needsHostKey(device: Device): boolean {
  return device.monitoring_enabled && (!device.host_key_approved_at || device.host_key_changed_at > 0)
}

async function changePassword() {
  passwordError.value = ''
  if (!password.value) {
    passwordError.value = t('common.required')
    return
  }
  passwordBusy.value = true
  try {
    await api(`/devices/${props.device.id}/password`, {
      method: 'POST',
      body: { password: password.value },
    })
    passwordOpen.value = false
    password.value = ''
    toasts.success(t('devices.passwordChanged'))
    emit('changed')
  } catch (err) {
    passwordError.value = errorMessage(err)
  } finally {
    passwordBusy.value = false
  }
}

async function scan() {
  scanning.value = true
  try {
    scanResult.value = await api<Preview>(`/devices/${props.device.id}/scan-hostkey`, { method: 'POST' })
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    scanning.value = false
  }
}

async function approve() {
  if (!scanResult.value) return
  approving.value = true
  try {
    await api(`/devices/${props.device.id}/approve-hostkey`, {
      method: 'POST',
      body: { fingerprint: scanResult.value.fingerprint },
    })
    toasts.success(t('devices.approveSuccess'))
    scanResult.value = null
    emit('changed')
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    approving.value = false
  }
}

async function openDependencies() {
  dependenciesOpen.value = true
  dependenciesError.value = ''
  try {
    const [devices, deps] = await Promise.all([
      api<{ items: DeviceRow[] }>('/devices?per_page=1000'),
      api<{ items: Device[] }>(`/devices/${props.device.id}/dependencies`),
    ])
    allDevices.value = devices.items.filter((d) => d.id !== props.device.id)
    dependsOn.value = (deps.items ?? []).map((d) => d.id)
  } catch (err) {
    dependenciesError.value = errorMessage(err)
  }
}

async function saveDependencies() {
  dependenciesBusy.value = true
  dependenciesError.value = ''
  try {
    await api(`/devices/${props.device.id}/dependencies`, {
      method: 'PUT',
      body: { depends_on: dependsOn.value },
    })
    dependenciesOpen.value = false
    toasts.success(t('devices.dependenciesSaved'))
  } catch (err) {
    dependenciesError.value = errorMessage(err)
  } finally {
    dependenciesBusy.value = false
  }
}

onMounted(() => {
  // no initial network work: the parent already loaded the device
})
</script>

<template>
  <div class="stack">
    <form class="panel panel-body row row-wrap snmp-form" @submit.prevent="saveSNMP">
      <label>SNMP <select v-model="snmpVersion" class="select"><option value="">{{ t('common.disabled') }}</option><option>1</option><option>2c</option><option>3</option></select></label>
      <label v-if="snmpVersion && snmpVersion !== '3'">Community <input v-model="community" class="input" type="password" autocomplete="new-password" :placeholder="storedVersion ? t('device.snmpKeep') : 'public'" /></label>
      <template v-if="snmpVersion === '3'">
        <label>{{ t('devices.fields.username') }} <input v-model="snmpUser" class="input" required /></label>
        <label>Auth (SHA) <input v-model="snmpAuth" class="input" type="password" minlength="8" autocomplete="new-password" required /></label>
        <label>Privacy (AES) <input v-model="snmpPrivacy" class="input" type="password" minlength="8" autocomplete="new-password" required /></label>
      </template>
      <button class="btn" :disabled="snmpBusy || snmpStatus === 'loading'"><span v-if="snmpBusy" class="spinner" />{{ t('common.save') }}</button>
      <div class="hint snmp-status" role="status">
        {{ t(`device.snmpState.${snmpStatus}`) }}
        <span v-if="snmpLast"> · {{ t('device.snmpLast', { time: formatDate(snmpLast) }) }}</span>
      </div>
    </form>
    <div class="row row-wrap">
      <button class="btn btn-primary" type="button" @click="emit('edit')">
        <Pencil :size="15" /> {{ t('devices.edit') }}
      </button>
      <button class="btn" type="button" @click="passwordOpen = true">
        <KeyRound :size="15" /> {{ t('devices.changePassword') }}
      </button>
      <button class="btn" type="button" @click="scan">
        <Fingerprint :size="15" /> {{ t('devices.scanFingerprint') }}
      </button>
      <button class="btn" type="button" @click="openDependencies">
        <Link2 :size="15" /> {{ t('devices.dependencies') }}
      </button>
      <span class="spacer" />
      <button class="btn btn-danger" type="button" @click="emit('delete')">
        <Trash2 :size="15" /> {{ t('common.delete') }}
      </button>
    </div>

    <div v-if="needsHostKey(device)" class="notice danger">
      <ShieldCheck :size="16" />
      {{ device.host_key_changed_at > 0 ? t('devices.fingerprintChanged') : t('devices.notApproved') }}
    </div>

    <div class="chart-grid">
      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('devices.general') }}</span></div>
        <div class="panel-body">
          <div class="detail-grid">
            <div class="detail-item"><div class="detail-label">{{ t('common.name') }}</div><div class="detail-value">{{ device.name }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('common.host') }}</div><div class="detail-value mono">{{ device.host }}:{{ device.port }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.fields.username') }}</div><div class="detail-value mono">{{ device.username }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.group') }}</div><div class="detail-value">{{ device.group_name || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.tags') }}</div><div class="detail-value"><span v-for="tag in device.tags" :key="tag.id" class="tag">{{ tag.name }}</span><span v-if="!device.tags.length">—</span></div></div>
            <div class="detail-item" style="grid-column: 1 / -1"><div class="detail-label">{{ t('devices.description') }}</div><div class="detail-value">{{ device.description || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.password') }}</div><div class="detail-value">{{ device.has_password ? t('devices.passwordSet') : t('devices.passwordNotSet') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.created') }}</div><div class="detail-value">{{ formatDate(device.created_at) }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.lastSeen') }}</div><div class="detail-value">{{ device.last_seen_at ? formatRelative(device.last_seen_at) : t('common.never') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.consecutiveFailures') }}</div><div class="detail-value">{{ device.consecutive_failures }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.statusDetail') }}</div><div class="detail-value">{{ device.status_detail || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('device.statusSince') }}</div><div class="detail-value">{{ formatRelative(device.status_since) }}</div></div>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('devices.updatePolicy') }}</span></div>
        <div class="panel-body">
          <div class="detail-grid">
            <div class="detail-item"><div class="detail-label">{{ t('devices.channel') }}</div><div class="detail-value">{{ device.channel }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.autoUpdate') }}</div><div class="detail-value">{{ device.auto_update ? t('common.yes') : t('common.no') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.updateDelay') }}</div><div class="detail-value">{{ device.update_delay_days }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.priority') }}</div><div class="detail-value">{{ device.priority }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.critical') }}</div><div class="detail-value">{{ device.critical ? t('common.yes') : t('common.no') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.allowCriticalAuto') }}</div><div class="detail-value">{{ device.allow_critical_auto ? t('common.yes') : t('common.no') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.weekdays') }}</div><div class="detail-value">{{ device.allowed_weekdays || '—' }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.maintenanceStart') }} — {{ t('devices.maintenanceEnd') }}</div><div class="detail-value mono">{{ device.maintenance_start }} — {{ device.maintenance_end }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.routerbootAuto') }}</div><div class="detail-value">{{ device.routerboot_auto ? t('common.yes') : t('common.no') }}</div></div>
            <div class="detail-item"><div class="detail-label">{{ t('devices.notificationsEnabled') }}</div><div class="detail-value">{{ device.notifications_enabled ? t('common.yes') : t('common.no') }}</div></div>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('devices.credentials') }}</span></div>
        <div class="panel-body stack">
          <div class="detail-item">
            <div class="detail-label">{{ t('devices.fingerprint') }}</div>
            <div class="detail-value mono" style="word-break: break-all">{{ device.host_key_fingerprint || t('devices.notApproved') }}</div>
            <div class="hint" style="margin-top: 6px">{{ t('devices.fingerprintHint') }}</div>
          </div>
          <div v-if="scanResult" class="notice info" style="display: block">
            <div class="mono" style="word-break: break-all">{{ scanResult.fingerprint }}</div>
            <button
              v-if="scanResult.fingerprint !== device.host_key_fingerprint"
              class="btn btn-primary btn-sm"
              style="margin-top: 8px"
              type="button"
              :disabled="approving"
              @click="approve"
            >
              <ShieldCheck :size="14" /> {{ t('devices.approve') }}
            </button>
            <span v-else class="badge badge-success" style="margin-top: 8px">{{ t('devices.approveSuccess') }}</span>
          </div>
          <div class="row">
            <button class="btn btn-sm" type="button" :disabled="scanning" @click="scan">
              <span v-if="scanning" class="spinner" />
              <Fingerprint v-else :size="14" /> {{ t('devices.scanFingerprint') }}
            </button>
            <button class="btn btn-sm" type="button" @click="passwordOpen = true">
              <KeyRound :size="14" /> {{ t('devices.changePassword') }}
            </button>
          </div>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span class="panel-title">{{ t('devices.intervals') }}</span></div>
        <div class="panel-body">
          <div class="kv">
            <dt>{{ t('devices.pollInterval') }}</dt><dd>{{ device.poll_interval }} s</dd>
            <dt>{{ t('devices.checkInterval') }}</dt><dd>{{ device.check_interval }} s</dd>
            <dt>{{ t('devices.infoInterval') }}</dt><dd>{{ device.info_interval }} s</dd>
            <dt>{{ t('devices.interfaceInterval') }}</dt><dd>{{ device.interface_interval }} s</dd>
            <dt>{{ t('devices.logInterval') }}</dt><dd>{{ device.log_interval }} s</dd>
            <dt>{{ t('devices.updateCheckInterval') }}</dt><dd>{{ device.update_check_interval }} s · {{ device.update_check_time }}</dd>
            <dt>{{ t('devices.backupSchedule') }}</dt><dd>{{ scheduleLabel(device) }} · {{ device.backup_retention_days }} d</dd>
            <dt>{{ t('devices.monitorInterfaces') }}</dt><dd>{{ device.monitor_interfaces.length ? device.monitor_interfaces.join(', ') : '—' }}</dd>
            <dt>{{ t('devices.checkTargets') }}</dt><dd>{{ device.check_targets.length ? device.check_targets.join(', ') : '—' }}</dd>
          </div>
        </div>
      </section>
    </div>

    <BaseModal v-model="passwordOpen" :title="t('devices.changePassword')" width="narrow">
      <div v-if="passwordError" class="notice danger" style="margin-bottom: 12px">{{ passwordError }}</div>
      <div class="field">
        <label class="label" for="dev-pass">{{ t('devices.password') }}</label>
        <input id="dev-pass" v-model="password" class="input" type="password" autocomplete="new-password" />
      </div>
      <template #footer>
        <button class="btn" type="button" @click="passwordOpen = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="button" :disabled="passwordBusy" @click="changePassword">
          <span v-if="passwordBusy" class="spinner" /> {{ t('common.save') }}
        </button>
      </template>
    </BaseModal>

    <BaseModal v-model="dependenciesOpen" :title="t('devices.dependencies')" @update:model-value="dependenciesError = ''">
      <p class="muted small">{{ t('devices.dependenciesHint') }}</p>
      <div v-if="dependenciesError" class="notice danger" style="margin-bottom: 12px">{{ dependenciesError }}</div>
      <div v-if="!allDevices.length" class="empty">{{ t('devices.noDevices') }}</div>
      <div v-else style="max-height: 50vh; overflow: auto">
        <label v-for="item in allDevices" :key="item.id" class="check" style="padding: 5px 0">
          <input v-model="dependsOn" type="checkbox" :value="item.id" />
          <span>
            {{ item.name }}
            <span class="hint">{{ item.host }} · {{ item.status }}</span>
          </span>
        </label>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="dependenciesOpen = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="button" :disabled="dependenciesBusy" @click="saveDependencies">
          <span v-if="dependenciesBusy" class="spinner" />
          <Save v-else :size="15" /> {{ t('common.save') }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
.snmp-form { align-items: end; }
.snmp-form label { display: grid; gap: 4px; }
.snmp-status { flex-basis: 100%; }
</style>
