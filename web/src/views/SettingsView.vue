<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Save,
  Download,
  Upload,
  Plus,
  Pencil,
  Trash2,
  Send,
  RefreshCw,
  Info,
} from '@lucide/vue'
import ChannelEditor from '@/components/ChannelEditor.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatBytes, formatDate, formatUptime } from '@/lib/format'
import type { Channel, SystemInfoResponse } from '@/lib/types'

interface SettingsResponse {
  values: Record<string, string>
  defaults: Record<string, string>
  timezone: string
  version: { version: string; commit?: string; build_time?: string }
}

const { t, te } = useI18n()
const toasts = useToasts()

const tabs = ['general', 'monitoring', 'updates', 'backups', 'security', 'notifications', 'channels', 'system', 'transfer'] as const
type Tab = (typeof tabs)[number]

const activeTab = ref<Tab>('general')
const values = reactive<Record<string, string>>({})
const original = ref('')
const version = ref<{ version: string; commit?: string }>({ version: '' })
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const channels = ref<Channel[]>([])
const channelEditorOpen = ref(false)
const editingChannel = ref<Channel | null>(null)
const deleteChannel = ref<Channel | null>(null)
const deleteChannelBusy = ref(false)
const system = ref<SystemInfoResponse | null>(null)
const systemLoading = ref(false)
const importBusy = ref(false)

const timezones = (() => {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
  try {
    return intl.supportedValuesOf?.('timeZone') ?? ['UTC', 'Europe/Moscow', 'Europe/Berlin', 'Asia/Almaty', 'America/New_York']
  } catch {
    return ['UTC', 'Europe/Moscow', 'Europe/Berlin', 'Asia/Almaty', 'America/New_York']
  }
})()

const dirty = computed(() => JSON.stringify(values) !== original.value)

function setBool(key: string, event: Event) {
  values[key] = (event.target as HTMLInputElement).checked ? 'true' : 'false'
}

const weekdays = [
  { value: 1, key: 'mon' },
  { value: 2, key: 'tue' },
  { value: 3, key: 'wed' },
  { value: 4, key: 'thu' },
  { value: 5, key: 'fri' },
  { value: 6, key: 'sat' },
  { value: 7, key: 'sun' },
]

const weekdayList = computed(() =>
  (values['updates.allowed_weekdays'] || '')
    .split(',')
    .map((v) => Number(v.trim()))
    .filter((v) => v >= 1 && v <= 7),
)

function toggleWeekday(day: number) {
  const set = new Set(weekdayList.value)
  if (set.has(day)) set.delete(day)
  else set.add(day)
  values['updates.allowed_weekdays'] = [...set].sort((a, b) => a - b).join(',')
}

async function loadSettings() {
  loading.value = true
  try {
    const data = await api<SettingsResponse>('/settings')
    for (const key of Object.keys(values)) delete values[key]
    Object.assign(values, data.values)
    original.value = JSON.stringify(values)
    version.value = data.version
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function saveSettings() {
  saving.value = true
  error.value = ''
  try {
    const data = await api<{ values: Record<string, string> }>('/settings', {
      method: 'PUT',
      body: { values: { ...values } },
    })
    Object.assign(values, data.values)
    original.value = JSON.stringify(values)
    toasts.success(t('settings.saved'))
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    saving.value = false
  }
}

async function loadChannels() {
  try {
    const data = await api<{ items: Channel[] }>('/notification-channels')
    channels.value = data.items ?? []
  } catch (err) {
    error.value = errorMessage(err)
  }
}

async function loadSystem() {
  systemLoading.value = true
  try {
    system.value = await api<SystemInfoResponse>('/system')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    systemLoading.value = false
  }
}

function openChannel(channel: Channel | null) {
  editingChannel.value = channel
  channelEditorOpen.value = true
}

async function testChannel(channel: Channel) {
  try {
    await api(`/notification-channels/${channel.id}/test`, {
      method: 'POST',
      body: { kind: channel.kind, name: channel.name, config: {} },
    })
    toasts.success(t('channels.testSuccess'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function confirmDeleteChannel() {
  if (!deleteChannel.value) return
  deleteChannelBusy.value = true
  try {
    await api(`/notification-channels/${deleteChannel.value.id}`, { method: 'DELETE' })
    deleteChannel.value = null
    await loadChannels()
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteChannelBusy.value = false
  }
}

async function importSettings(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  importBusy.value = true
  error.value = ''
  try {
    const parsed = JSON.parse(await file.text()) as { values?: Record<string, string> } | Record<string, string>
    const imported = 'values' in parsed && parsed.values ? parsed.values : (parsed as Record<string, string>)
    const result = await api<{ applied: number; skipped: number; values: Record<string, string> }>('/settings/import', {
      method: 'POST',
      body: { values: imported },
    })
    Object.assign(values, result.values)
    original.value = JSON.stringify(values)
    toasts.success(t('settings.importSuccess', { applied: result.applied, skipped: result.skipped }))
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    importBusy.value = false
    input.value = ''
  }
}

function systemEntries(): Array<[string, string]> {
  if (!system.value) return []
  return Object.entries(system.value.database ?? {}).map(([key, value]) => [key, String(value)])
}

function channelKindLabel(kind: string): string {
  return kind.toUpperCase()
}

function tabLabel(tab: Tab): string {
  const key = `settings.tabs.${tab}`
  return te(key) ? t(key) : tab
}

async function selectTab(tab: Tab) {
  activeTab.value = tab
  if (tab === 'channels') await loadChannels()
  if (tab === 'system') await loadSystem()
}

onMounted(async () => {
  await Promise.all([loadSettings(), loadChannels()])
})
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('settings.title') }}</h1>
      <div class="page-sub" v-if="version.version">
        v{{ version.version }}<template v-if="version.commit"> · {{ version.commit.slice(0, 8) }}</template>
      </div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <span v-if="dirty" class="badge badge-warning">{{ t('common.apply') }}?</span>
      <button class="btn btn-primary" type="button" :disabled="saving || !dirty" @click="saveSettings">
        <span v-if="saving" class="spinner" />
        <Save v-else :size="15" />
        {{ t('common.save') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="tabs">
    <button
      v-for="tab in tabs"
      :key="tab"
      class="tab"
      :class="{ active: activeTab === tab }"
      type="button"
      @click="selectTab(tab)"
    >
      {{ tabLabel(tab) }}
    </button>
  </div>

  <div v-if="loading" class="panel"><div class="panel-body"><div class="skeleton" style="height: 200px" /></div></div>

  <template v-else>
    <div v-if="activeTab === 'general'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.tabs.general') }}</span></div>
      <div class="panel-body">
        <div class="form-grid two">
          <div class="field">
            <label class="label" for="st-name">{{ t('settings.instanceName') }}</label>
            <input id="st-name" v-model="values['instance.name']" class="input" maxlength="100" />
          </div>
          <div class="field">
            <label class="label" for="st-tz">{{ t('settings.timezone') }}</label>
            <input id="st-tz" v-model="values['instance.timezone']" class="input mono" list="timezone-list" />
            <datalist id="timezone-list">
              <option v-for="zone in timezones" :key="zone" :value="zone" />
            </datalist>
          </div>
          <div class="field">
            <label class="label" for="st-locale">{{ t('settings.language') }}</label>
            <select id="st-locale" v-model="values['ui.locale']" class="select">
              <option value="ru">Русский</option>
              <option value="en">English</option>
            </select>
          </div>
          <div class="field">
            <label class="label" for="st-theme">{{ t('settings.theme') }}</label>
            <select id="st-theme" v-model="values['ui.theme']" class="select">
              <option value="system">{{ t('app.themeSystem') }}</option>
              <option value="light">{{ t('app.themeLight') }}</option>
              <option value="dark">{{ t('app.themeDark') }}</option>
            </select>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="activeTab === 'monitoring'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.monitoringIntervals') }}</span></div>
      <div class="panel-body">
        <div class="form-section-title">{{ t('settings.monitoringIntervals') }}</div>
        <div class="form-grid">
          <div class="field"><label class="label" for="st-poll">{{ t('settings.pollInterval') }}</label><input id="st-poll" v-model="values['monitoring.poll_interval']" class="input" type="number" min="5" /></div>
          <div class="field"><label class="label" for="st-check">{{ t('settings.checkInterval') }}</label><input id="st-check" v-model="values['monitoring.check_interval']" class="input" type="number" min="5" /></div>
          <div class="field"><label class="label" for="st-info">{{ t('settings.infoInterval') }}</label><input id="st-info" v-model="values['monitoring.info_interval']" class="input" type="number" min="60" /></div>
          <div class="field"><label class="label" for="st-iface">{{ t('settings.interfaceInterval') }}</label><input id="st-iface" v-model="values['monitoring.interface_interval']" class="input" type="number" min="10" /></div>
          <div class="field"><label class="label" for="st-log">{{ t('settings.logInterval') }}</label><input id="st-log" v-model="values['monitoring.log_interval']" class="input" type="number" min="10" /></div>
          <div class="field"><label class="label" for="st-ret">{{ t('settings.retention') }}</label><input id="st-ret" v-model="values['monitoring.retention_days']" class="input" type="number" min="1" /></div>
          <div class="field"><label class="label" for="st-parallel">{{ t('settings.maxParallel') }}</label><input id="st-parallel" v-model="values['monitoring.max_parallel_polls']" class="input" type="number" min="1" /></div>
          <label class="check" style="align-self: end; padding-bottom: 6px">
            <input type="checkbox" :checked="values['icmp.enabled'] === 'true'" @change="setBool('icmp.enabled', $event)" />
            <span>ICMP</span>
          </label>
        </div>

        <div class="form-section-title" style="margin-top: 18px">{{ t('settings.ssh') }}</div>
        <div class="form-grid">
          <div class="field"><label class="label" for="st-dial">{{ t('settings.dialTimeout') }}</label><input id="st-dial" v-model="values['ssh.dial_timeout_seconds']" class="input" type="number" min="1" /></div>
          <div class="field"><label class="label" for="st-cmd">{{ t('settings.commandTimeout') }}</label><input id="st-cmd" v-model="values['ssh.command_timeout_seconds']" class="input" type="number" min="1" /></div>
        </div>
        <div class="notice info" style="margin-top: 12px"><Info :size="15" /> {{ t('settings.noRestart') }}</div>
      </div>
    </div>

    <div v-else-if="activeTab === 'updates'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.updateDefaults') }}</span></div>
      <div class="panel-body">
        <div class="form-grid">
          <div class="field">
            <label class="label" for="st-channel">{{ t('settings.defaultChannel') }}</label>
            <select id="st-channel" v-model="values['updates.default_channel']" class="select">
              <option v-for="channel in ['long-term', 'stable', 'testing', 'development']" :key="channel" :value="channel">{{ channel }}</option>
            </select>
          </div>
          <div class="field"><label class="label" for="st-checktime">{{ t('settings.checkTime') }}</label><input id="st-checktime" v-model="values['updates.check_time']" class="input" type="time" /></div>
          <div class="field"><label class="label" for="st-checkint">{{ t('settings.updateCheckInterval') }}</label><input id="st-checkint" v-model="values['updates.check_interval']" class="input" type="number" min="300" /></div>
          <div class="field"><label class="label" for="st-delay">{{ t('settings.delayDays') }}</label><input id="st-delay" v-model="values['updates.update_delay_days']" class="input" type="number" min="0" /></div>
          <div class="field"><label class="label" for="st-winstart">{{ t('settings.windowStart') }}</label><input id="st-winstart" v-model="values['updates.maintenance_start']" class="input" type="time" /></div>
          <div class="field"><label class="label" for="st-winend">{{ t('settings.windowEnd') }}</label><input id="st-winend" v-model="values['updates.maintenance_end']" class="input" type="time" /></div>
          <div class="field"><label class="label" for="st-verify">{{ t('settings.verifyTimeout') }}</label><input id="st-verify" v-model="values['updates.verify_timeout_minutes']" class="input" type="number" min="1" /></div>
        </div>
        <div class="field" style="margin-top: 12px">
          <span class="label">{{ t('settings.weekdays') }}</span>
          <div class="checks-grid">
            <label v-for="day in weekdays" :key="day.value" class="check">
              <input type="checkbox" :checked="weekdayList.includes(day.value)" @change="toggleWeekday(day.value)" />
              <span>{{ t(`devices.weekdaysShort.${day.key}`) }}</span>
            </label>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="activeTab === 'backups'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.backupDefaults') }}</span></div>
      <div class="panel-body">
        <div class="form-grid">
          <div class="field">
            <label class="label" for="st-bfreq">{{ t('settings.backupFrequency') }}</label>
            <select id="st-bfreq" v-model="values['backups.schedule_frequency']" class="select">
              <option value="daily">{{ t('devices.backupFrequencyDaily') }}</option>
              <option value="weekly">{{ t('devices.backupFrequencyWeekly') }}</option>
              <option value="monthly">{{ t('devices.backupFrequencyMonthly') }}</option>
            </select>
          </div>
          <div v-if="values['backups.schedule_frequency'] === 'weekly'" class="field">
            <label class="label" for="st-bweekday">{{ t('settings.backupWeekday') }}</label>
            <select id="st-bweekday" v-model="values['backups.schedule_weekday']" class="select">
              <option v-for="day in weekdays" :key="day.value" :value="String(day.value)">
                {{ t(`devices.weekdaysShort.${day.key}`) }}
              </option>
            </select>
          </div>
          <div v-if="values['backups.schedule_frequency'] === 'monthly'" class="field">
            <label class="label" for="st-bmonthday">{{ t('settings.backupMonthday') }}</label>
            <input id="st-bmonthday" v-model="values['backups.schedule_monthday']" class="input" type="number" min="1" max="31" />
          </div>
          <div class="field"><label class="label" for="st-bret">{{ t('settings.backupRetention') }}</label><input id="st-bret" v-model="values['backups.default_retention_days']" class="input" type="number" min="1" /></div>
          <div class="field"><label class="label" for="st-bkeep">{{ t('settings.keepSuccessful') }}</label><input id="st-bkeep" v-model="values['backups.keep_last_successful']" class="input" type="number" min="1" /></div>
        </div>
        <div class="hint" style="margin-top: 10px">{{ t('settings.backupScheduleNote') }}</div>
        <div class="hint">{{ t('backups.retentionNote') }}</div>
      </div>
    </div>

    <div v-else-if="activeTab === 'security'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.tabs.security') }}</span></div>
      <div class="panel-body">
        <div class="form-grid">
          <div class="field"><label class="label" for="st-ttl">{{ t('settings.sessionTTL') }}</label><input id="st-ttl" v-model="values['security.session_ttl_hours']" class="input" type="number" min="1" /></div>
          <label class="check" style="align-self: end; padding-bottom: 6px">
            <input type="checkbox" :checked="values['security.secure_cookies'] === 'true'" @change="setBool('security.secure_cookies', $event)" />
            <span>{{ t('settings.secureCookies') }}<span class="hint">{{ t('settings.secureCookiesHint') }}</span></span>
          </label>
        </div>
        <div class="notice warning" style="margin-top: 12px"><Info :size="15" /> {{ t('settings.criticalNote') }}</div>
        <div class="hint" style="margin-top: 10px">{{ t('settings.sshNote') }}</div>
      </div>
    </div>

    <div v-else-if="activeTab === 'notifications'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.tabs.notifications') }}</span></div>
      <div class="panel-body">
        <div class="form-grid">
          <div class="field"><label class="label" for="st-nret">{{ t('settings.notificationRetention') }}</label><input id="st-nret" v-model="values['notifications.retention_days']" class="input" type="number" min="1" /></div>
          <label class="check" style="align-self: end; padding-bottom: 6px">
            <input type="checkbox" :checked="values['notifications.allow_private_webhooks'] === 'true'" @change="setBool('notifications.allow_private_webhooks', $event)" />
            <span>{{ t('settings.allowPrivateWebhooks') }}<span class="hint">{{ t('settings.allowPrivateWebhooksHint') }}</span></span>
          </label>
        </div>
      </div>
    </div>

    <div v-else-if="activeTab === 'channels'" class="panel">
      <div class="panel-head">
        <span class="panel-title">{{ t('channels.title') }}</span>
        <span class="spacer" />
        <button class="btn btn-primary btn-sm" type="button" @click="openChannel(null)">
          <Plus :size="14" /> {{ t('channels.add') }}
        </button>
      </div>
      <div v-if="!channels.length" class="empty">{{ t('channels.noChannels') }}</div>
      <table v-else class="table compact">
        <thead><tr><th>{{ t('channels.name') }}</th><th>{{ t('channels.kind') }}</th><th>{{ t('common.status') }}</th><th>{{ t('channels.minLevel') }}</th><th>{{ t('channels.events') }}</th><th>{{ t('common.updated') }}</th><th /></tr></thead>
        <tbody>
          <tr v-for="channel in channels" :key="channel.id">
            <td><strong>{{ channel.name }}</strong></td>
            <td><span class="badge badge-info">{{ channelKindLabel(channel.kind) }}</span></td>
            <td><span class="badge" :class="channel.enabled ? 'badge-success' : ''">{{ channel.enabled ? t('common.enabled') : t('common.disabled') }}</span></td>
            <td>{{ t(`common.${channel.min_level}`) }}</td>
            <td>{{ channel.events.length ? channel.events.length : t('common.all') }}</td>
            <td class="small">{{ formatDate(channel.updated_at) }}</td>
            <td class="actions-cell">
              <button class="icon-btn" type="button" :title="t('channels.test')" @click="testChannel(channel)"><Send :size="14" /></button>
              <button class="icon-btn" type="button" :title="t('common.edit')" @click="openChannel(channel)"><Pencil :size="14" /></button>
              <button class="icon-btn" type="button" :title="t('common.delete')" @click="deleteChannel = channel"><Trash2 :size="14" /></button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-else-if="activeTab === 'system'" class="panel">
      <div class="panel-head">
        <span class="panel-title">{{ t('settings.system') }}</span>
        <span class="spacer" />
        <button class="btn btn-sm" type="button" :disabled="systemLoading" @click="loadSystem">
          <RefreshCw :size="14" :class="{ spin: systemLoading }" /> {{ t('common.refresh') }}
        </button>
      </div>
      <div class="panel-body">
        <div v-if="!system" class="empty">{{ t('common.loading') }}</div>
        <div v-else class="chart-grid">
          <div>
            <div class="section-title">{{ t('settings.system') }}</div>
            <div class="kv">
              <dt>{{ t('settings.version') }}</dt><dd class="mono">{{ system.version.version }}</dd>
              <dt>{{ t('settings.hostname') }}</dt><dd class="mono">{{ system.hostname }}</dd>
              <dt>{{ t('settings.uptime') }}</dt><dd>{{ formatUptime(system.uptime_seconds) }}</dd>
              <dt>{{ t('settings.timezone') }}</dt><dd>{{ system.timezone }}</dd>
              <dt>listen</dt><dd class="mono">{{ system.listen_addr }}</dd>
              <dt>ICMP</dt><dd>{{ system.icmp_available ? t('dashboard.icmpAvailable') : t('dashboard.icmpUnavailable') }}</dd>
              <dt>{{ t('settings.session') }}</dt><dd>{{ system.sessions.ttl_hours }} h · secure: {{ system.sessions.secure_cookies ? t('common.yes') : t('common.no') }}</dd>
              <dt>{{ t('settings.activeJobs') }}</dt><dd>{{ system.active_jobs }}</dd>
              <dt>{{ t('updates.queue') }}</dt><dd>{{ system.queue.paused ? t('updates.queuePaused') : t('common.enabled') }}</dd>
            </div>
          </div>
          <div>
            <div class="section-title">{{ t('settings.storage') }}</div>
            <div class="kv">
              <dt>{{ t('backups.count') }}</dt><dd>{{ system.backups.count }}</dd>
              <dt>{{ t('backups.usage') }}</dt><dd>{{ formatBytes(system.backups.total_bytes) }}</dd>
              <dt>data</dt><dd class="mono">{{ system.paths.data }}</dd>
              <dt>backups</dt><dd class="mono">{{ system.paths.backups }}</dd>
            </div>
            <div class="section-title" style="margin-top: 14px">{{ t('settings.database') }}</div>
            <div class="kv">
              <dt v-for="entry in systemEntries()" :key="entry[0]">{{ entry[0] }}</dt>
              <dd v-for="entry in systemEntries()" :key="`${entry[0]}-value`" class="mono">{{ entry[1] }}</dd>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="activeTab === 'transfer'" class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('settings.tabs.transfer') }}</span></div>
      <div class="panel-body stack">
        <div class="row row-wrap">
          <a class="btn" href="/api/settings/export"><Download :size="15" /> {{ t('settings.export') }}</a>
          <label class="btn" style="cursor: pointer">
            <Upload :size="15" /> {{ t('settings.import') }}
            <input type="file" accept="application/json,.json" style="display: none" :disabled="importBusy" @change="importSettings" />
          </label>
          <span v-if="importBusy" class="spinner" />
        </div>
        <div class="notice info">{{ t('settings.importHint') }}</div>
        <div class="hint">{{ t('settings.noRestart') }}</div>
      </div>
    </div>
  </template>

  <ChannelEditor v-model="channelEditorOpen" :channel="editingChannel" @saved="loadChannels" />

  <ConfirmDialog
    :model-value="Boolean(deleteChannel)"
    :title="t('common.delete')"
    :message="t('channels.deleteConfirm', { name: deleteChannel?.name || '' })"
    :confirm-label="t('common.delete')"
    :busy="deleteChannelBusy"
    danger
    @update:model-value="deleteChannel = null"
    @confirm="confirmDeleteChannel"
  />
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
