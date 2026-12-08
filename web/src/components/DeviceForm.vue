<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Fingerprint, PlugZap, Plus, ShieldCheck, Save } from '@lucide/vue'
import BaseModal from './BaseModal.vue'
import { api } from '@/lib/api'
import { errorMessage, useToasts } from '@/stores/toasts'
import type { Device, Group, Preview, Tag } from '@/lib/types'

const props = defineProps<{
  modelValue: boolean
  device: Device | null
  groups: Group[]
  tags: Tag[]
}>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [device: Device]
  'meta-changed': []
}>()

const { t } = useI18n()
const toasts = useToasts()

const channels = ['long-term', 'stable', 'testing', 'development']
const weekdays = [
  { value: 1, key: 'mon' },
  { value: 2, key: 'tue' },
  { value: 3, key: 'wed' },
  { value: 4, key: 'thu' },
  { value: 5, key: 'fri' },
  { value: 6, key: 'sat' },
  { value: 7, key: 'sun' },
]

interface FormState {
  name: string
  host: string
  port: number
  username: string
  password: string
  description: string
  group_id: number | null
  tag_ids: number[]
  monitoring_enabled: boolean
  poll_interval: number
  check_interval: number
  info_interval: number
  interface_interval: number
  log_interval: number
  update_check_interval: number
  update_check_time: string
  channel: string
  auto_update: boolean
  update_delay_days: number
  maintenance_start: string
  maintenance_end: string
  allowed_weekdays: number[]
  priority: number
  critical: boolean
  allow_critical_auto: boolean
  routerboot_auto: boolean
  backup_enabled: boolean
  backup_schedule: string
  backup_frequency: string
  backup_weekday: number
  backup_monthday: number
  backup_retention_days: number
  notifications_enabled: boolean
  monitor_interfaces: string
  check_targets: string
}

function emptyForm(): FormState {
  return {
    name: '',
    host: '',
    port: 22,
    username: 'admin',
    password: '',
    description: '',
    group_id: null,
    tag_ids: [],
    monitoring_enabled: true,
    poll_interval: 30,
    check_interval: 15,
    info_interval: 600,
    interface_interval: 60,
    log_interval: 60,
    update_check_interval: 86400,
    update_check_time: '10:00',
    channel: 'long-term',
    auto_update: false,
    update_delay_days: 3,
    maintenance_start: '03:00',
    maintenance_end: '05:00',
    allowed_weekdays: [1, 2, 3, 4, 5, 6, 7],
    priority: 100,
    critical: false,
    allow_critical_auto: false,
    routerboot_auto: false,
    backup_enabled: true,
    backup_schedule: '02:00',
    backup_frequency: '',
    backup_weekday: 0,
    backup_monthday: 0,
    backup_retention_days: 30,
    notifications_enabled: true,
    monitor_interfaces: '',
    check_targets: '',
  }
}

function fromDevice(device: Device): FormState {
  return {
    name: device.name,
    host: device.host,
    port: device.port,
    username: device.username,
    password: '',
    description: device.description,
    group_id: device.group_id ?? null,
    tag_ids: [...device.tag_ids],
    monitoring_enabled: device.monitoring_enabled,
    poll_interval: device.poll_interval,
    check_interval: device.check_interval,
    info_interval: device.info_interval,
    interface_interval: device.interface_interval,
    log_interval: device.log_interval,
    update_check_interval: device.update_check_interval,
    update_check_time: device.update_check_time,
    channel: device.channel,
    auto_update: device.auto_update,
    update_delay_days: device.update_delay_days,
    maintenance_start: device.maintenance_start,
    maintenance_end: device.maintenance_end,
    allowed_weekdays: device.allowed_weekdays
      ? device.allowed_weekdays.split(',').map((v) => Number(v)).filter((v) => v >= 1 && v <= 7)
      : [1, 2, 3, 4, 5, 6, 7],
    priority: device.priority,
    critical: device.critical,
    allow_critical_auto: device.allow_critical_auto,
    routerboot_auto: device.routerboot_auto,
    backup_enabled: device.backup_enabled,
    backup_schedule: device.backup_schedule,
    backup_frequency: device.backup_frequency ?? '',
    backup_weekday: device.backup_weekday ?? 0,
    backup_monthday: device.backup_monthday ?? 0,
    backup_retention_days: device.backup_retention_days,
    notifications_enabled: device.notifications_enabled,
    monitor_interfaces: (device.monitor_interfaces ?? []).join(', '),
    check_targets: (device.check_targets ?? []).join('\n'),
  }
}

const form = reactive<FormState>(emptyForm())
const busy = ref(false)
const testing = ref(false)
const error = ref('')
const preview = ref<Preview | null>(null)
const approved = ref(false)
const scanResult = ref<Preview | null>(null)
const approving = ref(false)
// showErrors turns on inline messages. It is set by the first save attempt so
// the form does not shout at an administrator who is still typing.
const showErrors = ref(false)
// saveUnverified lets a router that cannot be reached right now be recorded.
// Such a device is saved with monitoring off and no approved host key.
const saveUnverified = ref(false)

// A branch or tag that does not exist yet can be created from here, so adding a
// device does not have to be interrupted to open the branch manager. The new
// entries are kept locally until the parent reloads the lists.
const extraGroups = ref<Group[]>([])
const extraTags = ref<Tag[]>([])
const newGroupName = ref('')
const newTagName = ref('')
const groupCreateOpen = ref(false)
const creatingGroup = ref(false)
const creatingTag = ref(false)

function mergeMeta<T extends { id: number }>(base: T[], extra: T[]): T[] {
  const known = new Set(base.map((item) => item.id))
  return [...base, ...extra.filter((item) => !known.has(item.id))]
}
const allGroups = computed(() => mergeMeta(props.groups, extraGroups.value))
const allTags = computed(() => mergeMeta(props.tags, extraTags.value))

watch(
  () => props.groups,
  () => {
    const known = new Set(props.groups.map((group) => group.id))
    extraGroups.value = extraGroups.value.filter((group) => !known.has(group.id))
  },
)
watch(
  () => props.tags,
  () => {
    const known = new Set(props.tags.map((tag) => tag.id))
    extraTags.value = extraTags.value.filter((tag) => !known.has(tag.id))
  },
)

async function createGroupInline() {
  const name = newGroupName.value.trim()
  if (!name || creatingGroup.value) return
  creatingGroup.value = true
  try {
    const group = await api<Group>('/groups', { method: 'POST', body: { name } })
    extraGroups.value.push(group)
    form.group_id = group.id
    newGroupName.value = ''
    groupCreateOpen.value = false
    toasts.success(t('devices.groupSaved'))
    emit('meta-changed')
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    creatingGroup.value = false
  }
}

async function createTagInline() {
  const name = newTagName.value.trim()
  if (!name || creatingTag.value) return
  creatingTag.value = true
  try {
    const tag = await api<Tag>('/tags', { method: 'POST', body: { name } })
    extraTags.value.push(tag)
    if (!form.tag_ids.includes(tag.id)) form.tag_ids = [...form.tag_ids, tag.id]
    newTagName.value = ''
    toasts.success(t('devices.tagSaved'))
    emit('meta-changed')
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    creatingTag.value = false
  }
}

const editing = computed(() => Boolean(props.device))
const title = computed(() => (editing.value ? t('devices.edit') : t('devices.add')))
const hostChanged = computed(
  () => Boolean(props.device) && (form.host !== props.device?.host || form.port !== props.device?.port),
)

// verified is the gate the specification puts in front of saving: the device
// answered, it is RouterOS 7, and the administrator confirmed the fingerprint.
const verified = computed(() => Boolean(preview.value?.compatible && approved.value))

const fieldValid = computed(() => ({
  name: form.name.trim().length > 0,
  host: form.host.trim().length > 0,
  username: form.username.trim().length > 0,
  port: form.port >= 1 && form.port <= 65535,
  password: editing.value || form.password.length > 0,
}))
const formValid = computed(() => Object.values(fieldValid.value).every(Boolean))

function invalid(field: keyof typeof fieldValid.value): boolean {
  return showErrors.value && !fieldValid.value[field]
}

const draftKey = 'ashtik.new-device.v1'
function readDraft(): FormState {
  const defaults = emptyForm()
  try {
    const saved = JSON.parse(localStorage.getItem(draftKey) || '{}')
    for (const [key, initial] of Object.entries(defaults)) {
      const value = saved[key]
      if (key === 'password') continue
      const valid = Array.isArray(initial) ? Array.isArray(value) && value.every(Number.isInteger)
        : initial === null ? Number.isInteger(value) : typeof initial === typeof value
      if (valid) Object.assign(defaults, { [key]: value })
    }
  } catch { /* Browser storage may be unavailable. */ }
  return defaults
}
watch(form, () => {
  if (props.device || !props.modelValue) return
  try { localStorage.setItem(draftKey, JSON.stringify({ ...form, password: undefined })) } catch { /* Storage unavailable. */ }
})

function resetState() {
  Object.assign(form, props.device ? fromDevice(props.device) : readDraft())
  error.value = ''
  preview.value = null
  approved.value = false
  scanResult.value = null
  busy.value = false
  testing.value = false
  showErrors.value = false
  saveUnverified.value = false
}

watch(
  () => [props.modelValue, props.device?.id] as const,
  ([open]) => {
    if (open) resetState()
  },
  { immediate: true },
)

function validate(): boolean {
  error.value = ''
  showErrors.value = true
  if (!formValid.value) {
    error.value = t('common.fixFields')
    return false
  }
  if (!editing.value && !verified.value && !saveUnverified.value) {
    error.value = t('devices.testRequired')
    return false
  }
  if (!editing.value && saveUnverified.value && !verified.value && form.monitoring_enabled) {
    // Nothing can be polled before the fingerprint is approved.
    form.monitoring_enabled = false
  }
  return true
}

async function testConnection() {
  error.value = ''
  if (!form.host.trim() || !form.username.trim() || !form.password) {
    error.value = t('common.required')
    return
  }
  testing.value = true
  approved.value = false
  preview.value = null
  try {
    preview.value = await api<Preview>('/devices/test-connection', {
      method: 'POST',
      body: {
        host: form.host.trim(),
        port: form.port,
        username: form.username.trim(),
        password: form.password,
      },
    })
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    testing.value = false
  }
}

async function scanFingerprint() {
  if (!props.device) return
  error.value = ''
  try {
    scanResult.value = await api<Preview>(`/devices/${props.device.id}/scan-hostkey`, { method: 'POST' })
  } catch (err) {
    error.value = errorMessage(err)
  }
}

async function approveFingerprint() {
  if (!props.device || !scanResult.value) return
  approving.value = true
  try {
    await api(`/devices/${props.device.id}/approve-hostkey`, {
      method: 'POST',
      body: { fingerprint: scanResult.value.fingerprint },
    })
    emit('saved', props.device)
    emit('update:modelValue', false)
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    approving.value = false
  }
}

function splitList(value: string): string[] {
  return value
    .split(/[\n,]+/)
    .map((v) => v.trim())
    .filter(Boolean)
}

async function save() {
  if (!validate()) return
  busy.value = true
  error.value = ''
  // A device saved without verification keeps monitoring off; the payload must
  // not claim otherwise.
  const unverified = !editing.value && !verified.value
  const payload: Record<string, unknown> = {
    name: form.name.trim(),
    host: form.host.trim(),
    port: form.port,
    username: form.username.trim(),
    description: form.description.trim(),
    group_id: form.group_id,
    clear_group: form.group_id === null,
    tag_ids: form.tag_ids,
    monitoring_enabled: unverified ? false : form.monitoring_enabled,
    poll_interval: form.poll_interval,
    check_interval: form.check_interval,
    info_interval: form.info_interval,
    interface_interval: form.interface_interval,
    log_interval: form.log_interval,
    update_check_interval: form.update_check_interval,
    update_check_time: form.update_check_time,
    channel: form.channel,
    auto_update: form.auto_update,
    update_delay_days: form.update_delay_days,
    maintenance_start: form.maintenance_start,
    maintenance_end: form.maintenance_end,
    allowed_weekdays: form.allowed_weekdays.join(','),
    priority: form.priority,
    critical: form.critical,
    allow_critical_auto: form.allow_critical_auto,
    routerboot_auto: form.routerboot_auto,
    backup_enabled: form.backup_enabled,
    backup_schedule: form.backup_schedule,
    backup_frequency: form.backup_frequency,
    backup_weekday: form.backup_weekday,
    backup_monthday: form.backup_monthday,
    backup_retention_days: form.backup_retention_days,
    notifications_enabled: form.notifications_enabled,
    monitor_interfaces: splitList(form.monitor_interfaces),
    check_targets: splitList(form.check_targets),
  }
  if (form.password) payload.password = form.password
  if (!editing.value && !unverified && preview.value) {
    payload.host_key = preview.value.host_key
    payload.host_key_fingerprint = preview.value.fingerprint
  }
  try {
    const saved = editing.value && props.device
      ? await api<Device>(`/devices/${props.device.id}`, { method: 'PUT', body: payload })
      : await api<Device>('/devices', { method: 'POST', body: payload })
    if (!editing.value) {
      try { localStorage.removeItem(draftKey) } catch { /* Storage unavailable. */ }
    }
    emit('saved', saved)
    emit('update:modelValue', false)
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseModal
    :model-value="modelValue"
    :title="title"
    width="wide"
    :close-on-overlay="false"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>
    <div v-if="hostChanged" class="notice warning" style="margin-bottom: 12px">
      {{ t('devices.fingerprintChanged') }}
    </div>

    <form class="stack" @submit.prevent="save">
      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.connection') }}</div>
        <div class="form-grid two connection-grid">
          <div class="field">
            <label class="label" for="df-host">{{ t('devices.fields.host') }}</label>
            <input
              id="df-host"
              v-model="form.host"
              class="input mono"
              :class="{ 'is-invalid': invalid('host') }"
              :aria-invalid="invalid('host')"
              required
              placeholder="192.168.88.1"
            />
            <span v-if="invalid('host')" class="field-error">{{ t('common.required') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-port">{{ t('devices.fields.port') }}</label>
            <input
              id="df-port"
              v-model.number="form.port"
              class="input"
              :class="{ 'is-invalid': invalid('port') }"
              :aria-invalid="invalid('port')"
              type="number"
              min="1"
              max="65535"
              required
            />
            <span v-if="invalid('port')" class="field-error">{{ t('devices.portRange') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-user">{{ t('devices.fields.username') }}</label>
            <input
              id="df-user"
              v-model="form.username"
              class="input"
              :class="{ 'is-invalid': invalid('username') }"
              :aria-invalid="invalid('username')"
              required
              maxlength="64"
              autocomplete="off"
            />
            <span v-if="invalid('username')" class="field-error">{{ t('common.required') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-pass">{{ t('devices.fields.password') }}</label>
            <input
              id="df-pass"
              v-model="form.password"
              class="input"
              :class="{ 'is-invalid': invalid('password') }"
              :aria-invalid="invalid('password')"
              type="password"
              autocomplete="new-password"
              :required="!editing"
            />
            <span v-if="invalid('password')" class="field-error">{{ t('common.required') }}</span>
            <span v-else class="hint">{{ editing ? t('devices.passwordKeep') : t('devices.passwordNotSet') }}</span>
          </div>
        </div>
      </fieldset>
      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.deviceDetails') }}</div>
        <div class="form-grid two">
          <div class="field">
            <label class="label" for="df-name">{{ t('devices.fields.name') }}</label>
            <input
              id="df-name"
              v-model="form.name"
              class="input"
              :class="{ 'is-invalid': invalid('name') }"
              :aria-invalid="invalid('name')"
              required
              maxlength="100"
            />
            <span v-if="invalid('name')" class="field-error">{{ t('common.required') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-group">{{ t('devices.fields.group') }}</label>
            <div class="row" style="gap: 6px">
              <select id="df-group" v-model="form.group_id" class="select" style="flex: 1">
                <option :value="null">{{ t('devices.noGroup') }}</option>
                <option v-for="group in allGroups" :key="group.id" :value="group.id">{{ group.name }}</option>
              </select>
              <button
                class="btn"
                type="button"
                :title="t('devices.addGroup')"
                :aria-label="t('devices.addGroup')"
                @click="groupCreateOpen = !groupCreateOpen"
              >
                <Plus :size="15" />
              </button>
            </div>
            <div v-if="groupCreateOpen" class="row" style="gap: 6px; margin-top: 6px">
              <input
                v-model="newGroupName"
                class="input"
                :placeholder="t('devices.groupName')"
                maxlength="100"
                @keydown.enter.prevent="createGroupInline"
              />
              <button
                class="btn btn-primary"
                type="button"
                :disabled="creatingGroup || !newGroupName.trim()"
                @click="createGroupInline"
              >
                {{ t('common.create') }}
              </button>
            </div>
          </div>
          <div class="field">
            <label class="label" for="df-description">{{ t('devices.fields.description') }}</label>
            <input id="df-description" v-model="form.description" class="input" maxlength="500" />
          </div>
          <div class="field" style="grid-column: 1 / -1">
            <span class="label">{{ t('devices.fields.tags') }}</span>
            <div class="checks-grid">
              <label v-for="tag in allTags" :key="tag.id" class="check">
                <input v-model="form.tag_ids" type="checkbox" :value="tag.id" />
                <span>{{ tag.name }}</span>
              </label>
              <span v-if="!allTags.length" class="hint">{{ t('common.none') }}</span>
            </div>
            <div class="row" style="gap: 6px; margin-top: 6px">
              <input
                v-model="newTagName"
                class="input"
                style="max-width: 240px"
                :placeholder="t('devices.tagName')"
                maxlength="64"
                @keydown.enter.prevent="createTagInline"
              />
              <button
                class="btn"
                type="button"
                :disabled="creatingTag || !newTagName.trim()"
                @click="createTagInline"
              >
                <Plus :size="14" /> {{ t('devices.addTag') }}
              </button>
            </div>
          </div>
        </div>
      </fieldset>

      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.fingerprint') }}</div>
        <div v-if="editing">
          <div class="kv" style="margin-bottom: 10px">
            <dt>{{ t('devices.fingerprint') }}</dt>
            <dd class="mono">{{ device?.host_key_fingerprint || t('devices.notApproved') }}</dd>
          </div>
          <button class="btn" type="button" @click="scanFingerprint">
            <Fingerprint :size="15" /> {{ t('devices.scanFingerprint') }}
          </button>
          <div v-if="scanResult" class="notice info" style="margin-top: 10px; display: block">
            <div class="mono" style="word-break: break-all">{{ scanResult.fingerprint }}</div>
            <div class="hint" style="margin: 6px 0">{{ t('devices.fingerprintHint') }}</div>
            <button
              v-if="scanResult.fingerprint !== device?.host_key_fingerprint"
              class="btn btn-primary btn-sm"
              type="button"
              :disabled="approving"
              @click="approveFingerprint"
            >
              <ShieldCheck :size="14" /> {{ t('devices.approve') }}
            </button>
            <span v-else class="badge badge-success">{{ t('devices.approveSuccess') }}</span>
          </div>
        </div>
        <div v-else>
          <p class="hint" style="margin: 0 0 8px">{{ t('devices.testRequired') }}</p>
          <div class="row row-wrap">
            <button class="btn" type="button" :disabled="testing || !form.password" @click="testConnection">
              <span v-if="testing" class="spinner" />
              <PlugZap v-else :size="15" />
              {{ testing ? t('devices.testing') : t('devices.testConnection') }}
            </button>
            <span v-if="!form.password" class="hint">{{ t('devices.passwordNotSet') }}</span>
          </div>
          <div v-if="preview" class="notice" :class="preview.compatible ? 'info' : 'danger'" style="margin-top: 10px; display: block">
            <div class="kv">
              <dt>{{ t('common.model') }}</dt>
              <dd>{{ preview.model || preview.board_name || '—' }}</dd>
              <dt>{{ t('devices.serial') }}</dt>
              <dd class="mono">{{ preview.serial || '—' }}</dd>
              <dt>{{ t('common.version') }}</dt>
              <dd class="mono">{{ preview.version }}</dd>
              <dt>{{ t('devices.fingerprint') }}</dt>
              <dd class="mono" style="word-break: break-all">{{ preview.fingerprint }}</dd>
            </div>
            <p v-if="preview.message" class="small" style="margin: 8px 0 0">{{ preview.message }}</p>
            <label v-if="preview.compatible" class="check" style="margin-top: 10px">
              <input v-model="approved" type="checkbox" />
              <span>{{ t('devices.fingerprintHint') }}</span>
            </label>
          </div>

          <!-- A router that cannot be reached right now can still be recorded;
               it is saved with monitoring off and no approved host key. -->
          <label v-if="!preview" class="check" style="margin-top: 10px">
            <input v-model="saveUnverified" type="checkbox" />
            <span>{{ t('devices.saveUnverified') }}</span>
          </label>
          <div v-if="saveUnverified && !preview" class="notice warning" style="margin-top: 8px; display: block">
            {{ t('devices.saveUnverifiedHint') }}
          </div>
        </div>
      </fieldset>

      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.monitoring') }}</div>
        <div class="form-grid">
          <label class="check" style="grid-column: 1 / -1">
            <input v-model="form.monitoring_enabled" type="checkbox" />
            <span>{{ t('devices.monitoringEnabled') }}</span>
          </label>
          <div class="field">
            <label class="label" for="df-poll">{{ t('devices.pollInterval') }}</label>
            <input id="df-poll" v-model.number="form.poll_interval" class="input" type="number" min="10" />
          </div>
          <div class="field">
            <label class="label" for="df-check">{{ t('devices.checkInterval') }}</label>
            <input id="df-check" v-model.number="form.check_interval" class="input" type="number" min="5" />
          </div>
          <div class="field">
            <label class="label" for="df-info">{{ t('devices.infoInterval') }}</label>
            <input id="df-info" v-model.number="form.info_interval" class="input" type="number" min="60" />
          </div>
          <div class="field">
            <label class="label" for="df-iface">{{ t('devices.interfaceInterval') }}</label>
            <input id="df-iface" v-model.number="form.interface_interval" class="input" type="number" min="10" />
          </div>
          <div class="field">
            <label class="label" for="df-log">{{ t('devices.logInterval') }}</label>
            <input id="df-log" v-model.number="form.log_interval" class="input" type="number" min="10" />
          </div>
          <div class="field">
            <label class="label" for="df-mint">{{ t('devices.monitorInterfaces') }}</label>
            <input id="df-mint" v-model="form.monitor_interfaces" class="input mono" placeholder="ether1, ether2" />
            <span class="hint">{{ t('devices.monitorInterfacesHint') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-targets">{{ t('devices.checkTargets') }}</label>
            <textarea id="df-targets" v-model="form.check_targets" class="textarea" rows="3" placeholder="1.1.1.1&#10;8.8.8.8" />
            <span class="hint">{{ t('devices.checkTargetsHint') }}</span>
          </div>
        </div>
      </fieldset>

      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.updatePolicy') }}</div>
        <div class="form-grid">
          <div class="field">
            <label class="label" for="df-channel">{{ t('devices.channel') }}</label>
            <select id="df-channel" v-model="form.channel" class="select">
              <option v-for="channel in channels" :key="channel" :value="channel">{{ channel }}</option>
            </select>
          </div>
          <div class="field">
            <label class="label" for="df-checktime">{{ t('devices.updateCheckTime') }}</label>
            <input id="df-checktime" v-model="form.update_check_time" class="input" type="time" />
          </div>
          <div class="field">
            <label class="label" for="df-checkint">{{ t('devices.updateCheckInterval') }}</label>
            <input id="df-checkint" v-model.number="form.update_check_interval" class="input" type="number" min="300" />
          </div>
          <div class="field">
            <label class="label" for="df-delay">{{ t('devices.updateDelay') }}</label>
            <input id="df-delay" v-model.number="form.update_delay_days" class="input" type="number" min="0" />
          </div>
          <div class="field">
            <label class="label" for="df-priority">{{ t('devices.priority') }}</label>
            <input id="df-priority" v-model.number="form.priority" class="input" type="number" min="1" max="1000" />
          </div>
          <div class="field">
            <label class="label" for="df-win-start">{{ t('devices.maintenanceStart') }}</label>
            <input id="df-win-start" v-model="form.maintenance_start" class="input" type="time" />
          </div>
          <div class="field">
            <label class="label" for="df-win-end">{{ t('devices.maintenanceEnd') }}</label>
            <input id="df-win-end" v-model="form.maintenance_end" class="input" type="time" />
          </div>
          <div class="field" style="grid-column: 1 / -1">
            <span class="label">{{ t('devices.weekdays') }}</span>
            <div class="checks-grid">
              <label v-for="day in weekdays" :key="day.value" class="check">
                <input v-model="form.allowed_weekdays" type="checkbox" :value="day.value" />
                <span>{{ t(`devices.weekdaysShort.${day.key}`) }}</span>
              </label>
            </div>
          </div>
          <label class="check"><input v-model="form.auto_update" type="checkbox" /><span>{{ t('devices.autoUpdate') }}</span></label>
          <label class="check" :title="t('devices.criticalHint')"><input v-model="form.critical" type="checkbox" /><span>{{ t('devices.critical') }}</span></label>
          <label class="check" :class="{ dim: !form.critical }">
            <input v-model="form.allow_critical_auto" type="checkbox" :disabled="!form.critical" />
            <span>{{ t('devices.allowCriticalAuto') }}</span>
          </label>
          <label class="check"><input v-model="form.routerboot_auto" type="checkbox" /><span>{{ t('devices.routerbootAuto') }}</span></label>
        </div>
      </fieldset>

      <fieldset class="form-section">
        <div class="form-section-title">{{ t('devices.backupEnabled') }} · {{ t('devices.notificationsEnabled') }}</div>
        <div class="form-grid">
          <label class="check"><input v-model="form.backup_enabled" type="checkbox" /><span>{{ t('devices.backupEnabled') }}</span></label>
          <div class="field">
            <label class="label" for="df-backup-time">{{ t('devices.backupSchedule') }}</label>
            <input id="df-backup-time" v-model="form.backup_schedule" class="input" type="time" />
          </div>
          <div class="field">
            <label class="label" for="df-backup-freq">{{ t('devices.backupFrequency') }}</label>
            <select id="df-backup-freq" v-model="form.backup_frequency" class="select">
              <option value="">{{ t('devices.backupFrequencyInherit') }}</option>
              <option value="daily">{{ t('devices.backupFrequencyDaily') }}</option>
              <option value="weekly">{{ t('devices.backupFrequencyWeekly') }}</option>
              <option value="monthly">{{ t('devices.backupFrequencyMonthly') }}</option>
            </select>
          </div>
          <div v-if="form.backup_frequency === 'weekly'" class="field">
            <label class="label" for="df-backup-weekday">{{ t('devices.backupWeekday') }}</label>
            <select id="df-backup-weekday" v-model.number="form.backup_weekday" class="select">
              <option :value="0">{{ t('devices.backupWeekdayInherit') }}</option>
              <option v-for="day in weekdays" :key="day.value" :value="day.value">
                {{ t(`devices.weekdaysShort.${day.key}`) }}
              </option>
            </select>
          </div>
          <div v-if="form.backup_frequency === 'monthly'" class="field">
            <label class="label" for="df-backup-monthday">{{ t('devices.backupMonthday') }}</label>
            <input id="df-backup-monthday" v-model.number="form.backup_monthday" class="input" type="number" min="0" max="31" />
            <span class="hint">{{ t('devices.backupMonthdayHint') }}</span>
          </div>
          <div class="field">
            <label class="label" for="df-backup-ret">{{ t('devices.backupRetention') }}</label>
            <input id="df-backup-ret" v-model.number="form.backup_retention_days" class="input" type="number" min="1" />
          </div>
          <label class="check"><input v-model="form.notifications_enabled" type="checkbox" /><span>{{ t('devices.notificationsEnabled') }}</span></label>
        </div>
      </fieldset>
    </form>

    <template #footer>
      <button class="btn" type="button" @click="emit('update:modelValue', false)">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" type="button" :disabled="busy" @click="save">
        <span v-if="busy" class="spinner" />
        <Save v-else :size="15" />
        {{ editing ? t('devices.saveDevice') : t('devices.createDevice') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.checks-grid { display: flex; flex-wrap: wrap; gap: .45rem .9rem; }
.form-section { padding: 12px; }
.form-grid { gap: 8px 12px; }
@media (min-width: 720px) {
  .form-grid.two { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .form-grid.connection-grid { grid-template-columns: minmax(0, 2fr) minmax(75px, .65fr) repeat(2, minmax(0, 1.3fr)); }
}
</style>
