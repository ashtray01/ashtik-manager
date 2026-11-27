<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Radio, Pause, Play } from '@lucide/vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import type { LogEntry } from '@/lib/types'

const props = defineProps<{ deviceID: string }>()
const { t } = useI18n()

const entries = ref<LogEntry[]>([])
const source = ref('cache')
const loading = ref(false)
const error = ref('')
const filter = ref('')
const topic = ref('')
const autoRefresh = ref(false)
let timer: number | undefined

const topics = computed(() => {
  const set = new Set<string>()
  for (const entry of entries.value) {
    for (const topicName of (entry.topics || '').split(',')) {
      const value = topicName.trim()
      if (value) set.add(value)
    }
  }
  return [...set].sort()
})

const filtered = computed(() => {
  const query = filter.value.trim().toLowerCase()
  return entries.value.filter((entry) => {
    if (topic.value && !(entry.topics || '').includes(topic.value)) return false
    if (!query) return true
    return `${entry.topics} ${entry.message}`.toLowerCase().includes(query)
  })
})

function levelOf(entry: LogEntry): string {
  const value = `${entry.topics} ${entry.message}`.toLowerCase()
  if (value.includes('critical') || value.includes('error')) return 'error'
  if (value.includes('warning')) return 'warning'
  return ''
}

async function load(live = false) {
  loading.value = true
  try {
    const query = live ? '?limit=300&live=1' : '?limit=300'
    const data = await api<{ items: LogEntry[]; source: string }>(`/devices/${props.deviceID}/logs${query}`)
    entries.value = data.items ?? []
    source.value = data.source
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function schedule() {
  window.clearInterval(timer)
  if (autoRefresh.value) {
    timer = window.setInterval(() => void load(false), 15000)
  }
}

onMounted(() => void load(false))
watch(autoRefresh, schedule)
watch(
  () => props.deviceID,
  () => void load(false),
)
onBeforeUnmount(() => window.clearInterval(timer))
</script>

<template>
  <div class="stack">
    <div>{{ t('logs.description') }}</div>
    <div class="row row-wrap">
      <input v-model="filter" class="input" style="width: 220px; height: 30px" type="search" :placeholder="t('logs.filter')" />
      <select v-model="topic" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('logs.topicFilter') }}</option>
        <option v-for="value in topics" :key="value" :value="value">{{ value }}</option>
      </select>
      <span class="badge" :class="source === 'live' ? 'badge-success' : ''">{{ source === 'live' ? t('logs.sourceLive') : t('logs.sourceCache') }}</span>
      <span class="spacer" />
      <label class="check small"><input v-model="autoRefresh" type="checkbox" /><span>{{ t('logs.autoRefresh') }}</span></label>
      <button class="btn btn-sm" type="button" :disabled="loading" @click="load(true)">
        <Radio :size="14" /> {{ t('logs.live') }}
      </button>
      <button class="btn btn-sm" type="button" :disabled="loading" @click="load(false)">
        <RefreshCw :size="14" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
      <button class="btn btn-sm" type="button" @click="autoRefresh = !autoRefresh">
        <Play v-if="!autoRefresh" :size="14" />
        <Pause v-else :size="14" />
        {{ autoRefresh ? t('logs.pause') : t('logs.resume') }}
      </button>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>
    <div class="dim xs">{{ filtered.length }} {{ t('logs.lines') }}</div>
    <div v-if="!filtered.length && !loading" class="empty panel">{{ t('logs.empty') }}</div>
    <div v-else class="logs">
      <div class="log-line"><strong>{{ t('logs.timeColumn') }}</strong><strong>{{ t('logs.topicColumn') }}</strong><strong>{{ t('logs.messageColumn') }}</strong></div>
      <div v-for="(entry, index) in filtered" :key="`${entry.received}-${index}`" class="log-line" :class="levelOf(entry)">
        <span class="log-time">{{ entry.time }}</span>
        <span class="log-topic" :title="entry.topics">{{ entry.topics }}</span>
        <span>{{ entry.message }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.logs { display: grid; grid-template-columns: fit-content(22ch) fit-content(26ch) minmax(12ch, 1fr); }
.logs .log-line { grid-column: 1 / -1; grid-template-columns: subgrid; }
.logs .log-topic { white-space: normal; }
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
