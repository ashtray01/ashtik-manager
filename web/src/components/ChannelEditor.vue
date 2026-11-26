<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Send } from '@lucide/vue'
import BaseModal from './BaseModal.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import type { Channel } from '@/lib/types'

const props = defineProps<{ modelValue: boolean; channel: Channel | null }>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: []
}>()
const { t, te } = useI18n()
const toasts = useToasts()

const eventOptions = [
  'update_available',
  'update_scheduled',
  'update_started',
  'update_completed',
  'update_failed',
  'queue_paused',
  'routerboot_updated',
  'routerboot_failed',
  'backup_created',
  'backup_failed',
  'restore_completed',
  'restore_failed',
  'device_offline',
  'device_online',
  'auth_failed',
  'host_key_changed',
  'disk_low',
  'notification_delivery_failed',
  'test',
]

const kind = ref<'smtp' | 'telegram' | 'webhook'>('smtp')
const name = ref('')
const enabled = ref(true)
const minLevel = ref('info')
const events = ref<string[]>([])
const busy = ref(false)
const testing = ref(false)
const error = ref('')
const headersText = ref('{}')

const smtp = reactive({ host: '', port: 587, tls_mode: 'starttls', username: '', password: '', from: '', recipients: '' })
const telegram = reactive({ bot_token: '', chat_id: '', proxy_url: '' })
const webhook = reactive({ url: '', method: 'POST', timeout_seconds: 10, secret: '' })

const editing = computed(() => Boolean(props.channel))
const title = computed(() => (editing.value ? t('channels.edit') : t('channels.add')))

function stringValue(config: Record<string, unknown>, key: string): string {
  const value = config[key]
  return typeof value === 'string' ? value : value === undefined || value === null ? '' : String(value)
}

function numberValue(config: Record<string, unknown>, key: string, fallback: number): number {
  const value = Number(config[key])
  return Number.isFinite(value) && value > 0 ? value : fallback
}

function reset() {
  const channel = props.channel
  kind.value = (channel?.kind as typeof kind.value) || 'smtp'
  name.value = channel?.name || ''
  enabled.value = channel?.enabled ?? true
  minLevel.value = channel?.min_level || 'info'
  events.value = [...(channel?.events ?? [])]
  error.value = ''
  headersText.value = '{}'
  const config = (channel?.config ?? {}) as Record<string, unknown>
  smtp.host = stringValue(config, 'host')
  smtp.port = numberValue(config, 'port', 587)
  smtp.tls_mode = stringValue(config, 'tls_mode') || 'starttls'
  smtp.username = stringValue(config, 'username')
  smtp.password = ''
  smtp.from = stringValue(config, 'from')
  smtp.recipients = Array.isArray(config.recipients) ? config.recipients.join(', ') : ''
  telegram.bot_token = ''
  telegram.chat_id = stringValue(config, 'chat_id')
  telegram.proxy_url = stringValue(config, 'proxy_url')
  webhook.url = stringValue(config, 'url')
  webhook.method = stringValue(config, 'method') || 'POST'
  webhook.timeout_seconds = numberValue(config, 'timeout_seconds', 10)
  webhook.secret = ''
  if (config.headers && typeof config.headers === 'object') {
    headersText.value = '{}'
  }
}

watch(
  () => [props.modelValue, props.channel] as const,
  ([open]) => {
    if (open) reset()
  },
  { immediate: true },
)

function buildConfig(): Record<string, unknown> | null {
  error.value = ''
  if (kind.value === 'smtp') {
    if (!smtp.host || !smtp.from) {
      error.value = t('common.required')
      return null
    }
    const config: Record<string, unknown> = {
      host: smtp.host,
      port: smtp.port,
      tls_mode: smtp.tls_mode,
      username: smtp.username,
      from: smtp.from,
      recipients: smtp.recipients.split(',').map((v) => v.trim()).filter(Boolean),
    }
    if (smtp.password) config.password = smtp.password
    return config
  }
  if (kind.value === 'telegram') {
    if (!telegram.chat_id) {
      error.value = t('common.required')
      return null
    }
    const config: Record<string, unknown> = { chat_id: telegram.chat_id }
    if (telegram.bot_token) config.bot_token = telegram.bot_token
    if (telegram.proxy_url) config.proxy_url = telegram.proxy_url
    return config
  }
  if (!webhook.url) {
    error.value = t('common.required')
    return null
  }
  const config: Record<string, unknown> = {
    url: webhook.url,
    method: webhook.method,
    timeout_seconds: webhook.timeout_seconds,
  }
  try {
    const headers = JSON.parse(headersText.value || '{}') as unknown
    if (headers && typeof headers === 'object') {
      config.headers = headers
    }
  } catch {
    error.value = t('channels.webhook.headers') + ': JSON'
    return null
  }
  if (webhook.secret) config.secret = webhook.secret
  return config
}

function payload(): Record<string, unknown> {
  return {
    kind: kind.value,
    name: name.value.trim() || kind.value,
    enabled: enabled.value,
    min_level: minLevel.value,
    events: events.value,
    config: buildConfig() ?? {},
  }
}

async function save() {
  if (!name.value.trim()) {
    error.value = t('common.required')
    return
  }
  const config = buildConfig()
  if (!config) return
  busy.value = true
  try {
    const body = {
      kind: kind.value,
      name: name.value.trim(),
      enabled: enabled.value,
      min_level: minLevel.value,
      events: events.value,
      config,
    }
    if (props.channel) {
      await api(`/notification-channels/${props.channel.id}`, { method: 'PUT', body })
    } else {
      await api('/notification-channels', { method: 'POST', body })
    }
    emit('saved')
    emit('update:modelValue', false)
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

async function test() {
  const config = buildConfig()
  if (!config) return
  testing.value = true
  try {
    if (props.channel) {
      await api(`/notification-channels/${props.channel.id}/test`, {
        method: 'POST',
        body: { kind: kind.value, config },
      })
    } else {
      await api('/notification-channels/test', {
        method: 'POST',
        body: { kind: kind.value, name: name.value || kind.value, config },
      })
    }
    toasts.success(t('channels.testSuccess'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    testing.value = false
  }
}

function eventLabel(event: string): string {
  const key = `events.types.${event}`
  return te(key) ? t(key) : event
}

function levelLabel(level: string): string {
  const key = `common.${level}`
  return te(key) ? t(key) : level
}
</script>

<template>
  <BaseModal :model-value="modelValue" :title="title" width="wide" @update:model-value="emit('update:modelValue', $event)">
    <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>
    <form class="stack" @submit.prevent="save">
      <div class="form-grid two">
        <div class="field">
          <label class="label" for="ch-name">{{ t('channels.name') }}</label>
          <input id="ch-name" v-model="name" class="input" maxlength="100" />
        </div>
        <div class="field">
          <label class="label" for="ch-kind">{{ t('channels.kind') }}</label>
          <select id="ch-kind" v-model="kind" class="select" :disabled="editing">
            <option value="smtp">SMTP</option>
            <option value="telegram">Telegram</option>
            <option value="webhook">Webhook</option>
          </select>
        </div>
        <div class="field">
          <label class="label" for="ch-level">{{ t('channels.minLevel') }}</label>
          <select id="ch-level" v-model="minLevel" class="select">
            <option v-for="level in ['info', 'success', 'warning', 'critical']" :key="level" :value="level">{{ levelLabel(level) }}</option>
          </select>
        </div>
        <label class="check" style="align-self: end; padding-bottom: 6px">
          <input v-model="enabled" type="checkbox" />
          <span>{{ t('channels.enabled') }}</span>
        </label>
      </div>

      <fieldset class="form-section">
        <div class="form-section-title">{{ t('channels.events') }}</div>
        <div class="checks-grid">
          <label v-for="event in eventOptions" :key="event" class="check">
            <input v-model="events" type="checkbox" :value="event" />
            <span>{{ eventLabel(event) }}</span>
          </label>
        </div>
        <div class="hint" style="margin-top: 6px">{{ t('channels.eventsHint') }}</div>
      </fieldset>

      <fieldset v-if="kind === 'smtp'" class="form-section">
        <div class="form-section-title">SMTP</div>
        <div class="form-grid two">
          <div class="field"><label class="label" for="smtp-host">{{ t('channels.smtp.host') }}</label><input id="smtp-host" v-model="smtp.host" class="input" /></div>
          <div class="field"><label class="label" for="smtp-port">{{ t('channels.smtp.port') }}</label><input id="smtp-port" v-model.number="smtp.port" class="input" type="number" min="1" max="65535" /></div>
          <div class="field"><label class="label" for="smtp-user">{{ t('channels.smtp.username') }}</label><input id="smtp-user" v-model="smtp.username" class="input" autocomplete="off" /></div>
          <div class="field"><label class="label" for="smtp-pass">{{ t('channels.smtp.password') }}</label><input id="smtp-pass" v-model="smtp.password" class="input" type="password" autocomplete="new-password" /><span class="hint">{{ t('channels.secretsKept') }}</span></div>
          <div class="field"><label class="label" for="smtp-from">{{ t('channels.smtp.from') }}</label><input id="smtp-from" v-model="smtp.from" class="input" type="email" /></div>
          <div class="field">
            <label class="label" for="smtp-tls">{{ t('channels.smtp.tlsMode') }}</label>
            <select id="smtp-tls" v-model="smtp.tls_mode" class="select">
              <option value="starttls">{{ t('channels.smtp.starttls') }}</option>
              <option value="implicit">{{ t('channels.smtp.implicit') }}</option>
              <option value="none">{{ t('channels.smtp.none') }}</option>
            </select>
          </div>
          <div class="field" style="grid-column: 1 / -1"><label class="label" for="smtp-to">{{ t('channels.smtp.recipients') }}</label><input id="smtp-to" v-model="smtp.recipients" class="input" placeholder="admin@example.com, noc@example.com" /></div>
        </div>
      </fieldset>

      <fieldset v-else-if="kind === 'telegram'" class="form-section">
        <div class="form-section-title">Telegram</div>
        <div class="form-grid two">
          <div class="field"><label class="label" for="tg-token">{{ t('channels.telegram.token') }}</label><input id="tg-token" v-model="telegram.bot_token" class="input mono" type="password" autocomplete="new-password" /><span class="hint">{{ t('channels.secretsKept') }}</span></div>
          <div class="field"><label class="label" for="tg-chat">{{ t('channels.telegram.chatID') }}</label><input id="tg-chat" v-model="telegram.chat_id" class="input mono" /></div>
          <div class="field"><label class="label" for="tg-proxy">{{ t('channels.telegram.proxy') }}</label><input id="tg-proxy" v-model="telegram.proxy_url" class="input mono" placeholder="http://proxy:3128" /></div>
        </div>
      </fieldset>

      <fieldset v-else class="form-section">
        <div class="form-section-title">Webhook</div>
        <div class="form-grid two">
          <div class="field" style="grid-column: 1 / -1"><label class="label" for="wh-url">{{ t('channels.webhook.url') }}</label><input id="wh-url" v-model="webhook.url" class="input mono" placeholder="https://example.com/hooks/ashtik" /></div>
          <div class="field">
            <label class="label" for="wh-method">{{ t('channels.webhook.method') }}</label>
            <select id="wh-method" v-model="webhook.method" class="select">
              <option>POST</option><option>PUT</option><option>PATCH</option>
            </select>
          </div>
          <div class="field"><label class="label" for="wh-timeout">{{ t('channels.webhook.timeout') }}</label><input id="wh-timeout" v-model.number="webhook.timeout_seconds" class="input" type="number" min="1" max="60" /></div>
          <div class="field" style="grid-column: 1 / -1"><label class="label" for="wh-headers">{{ t('channels.webhook.headers') }}</label><textarea id="wh-headers" v-model="headersText" class="textarea" rows="3" placeholder='{"Authorization": "Bearer ..."}' /></div>
          <div class="field"><label class="label" for="wh-secret">{{ t('channels.webhook.secret') }}</label><input id="wh-secret" v-model="webhook.secret" class="input" type="password" autocomplete="new-password" /><span class="hint">{{ t('channels.secretsKept') }}</span></div>
        </div>
      </fieldset>
    </form>

    <template #footer>
      <button class="btn" type="button" :disabled="testing" @click="test">
        <span v-if="testing" class="spinner" />
        <Send v-else :size="15" />
        {{ testing ? t('channels.testing') : t('channels.test') }}
      </button>
      <span class="spacer" />
      <button class="btn" type="button" @click="emit('update:modelValue', false)">{{ t('common.cancel') }}</button>
      <button class="btn btn-primary" type="button" :disabled="busy" @click="save">
        <span v-if="busy" class="spinner" /> {{ t('common.save') }}
      </button>
    </template>
  </BaseModal>
</template>
