<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Wifi } from '@lucide/vue'
import MetricChart from '@/components/MetricChart.vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import { formatBitrate, formatBytes, formatMs, formatPercent, formatUptime, ratio } from '@/lib/format'
import type { DeviceInfo, MetricPoint, MetricSeries, Snapshot } from '@/lib/types'

const props = defineProps<{ deviceID: string; info?: DeviceInfo; metrics?: Snapshot }>()
const { t } = useI18n()

const range = ref('1h')
const series = ref<MetricSeries | null>(null)
const loading = ref(false)
const error = ref('')
const ranges = ['15m', '1h', '6h', '24h', '7d', '30d']

type Point = [number, number | null]

type NumericKey = 'cpu_load' | 'ping_rtt' | 'ping_loss'

function mapPoints(points: MetricPoint[], key: NumericKey): Point[] {
  return points.map((p) => [
    Number(p.ts) * 1000,
    p.empty_bucket || p.offline || p[key] === null || p[key] === undefined ? null : Number(p[key]),
  ])
}

const allPoints = computed(() => series.value?.points ?? [])
// Empty buckets stay in the series as nulls, so the line breaks on a gap
// instead of silently connecting two distant samples.
const samples = computed(() => allPoints.value.filter(p => !p.empty_bucket))
const cpuPoints = computed(() => mapPoints(allPoints.value, 'cpu_load'))
const pingPoints = computed(() => mapPoints(allPoints.value, 'ping_rtt'))
const lossPoints = computed(() => mapPoints(allPoints.value, 'ping_loss'))
const ramPoints = computed<Point[]>(() =>
  allPoints.value.map((p) => {
    const r = p.empty_bucket || p.offline ? null : ratio(p.ram_used, p.ram_total)
    return [p.ts * 1000, r === null ? null : r]
  }),
)

// The chart axis always covers the requested range, even when the device has
// only a couple of samples or is offline for most of it.
const axisFrom = computed(() => (series.value?.from ?? 0) * 1000)
const axisTo = computed(() => (series.value?.to ?? 0) * 1000)

const cpuSeries = computed(() => [{ name: t('device.cpuLoad'), data: cpuPoints.value, area: true }])
const ramSeries = computed(() => [{ name: t('device.ramUsage'), data: ramPoints.value, area: true }])
const pingSeries = computed(() => [{ name: t('device.ping'), data: pingPoints.value, area: true }])
const lossSeries = computed(() => [{ name: t('device.loss'), data: lossPoints.value, area: true }])

const traffic = computed(() => {
  const entries = Object.values(series.value?.interfaces ?? {})
  if (!entries.length) return { rx: [] as Point[], tx: [] as Point[] }
  const map = new Map<number, { rx: number; tx: number }>()
  for (const points of entries) {
    for (const point of points) {
      const current = map.get(point.ts) ?? { rx: 0, tx: 0 }
      if (typeof point.rx_bps === 'number') current.rx += point.rx_bps
      if (typeof point.tx_bps === 'number') current.tx += point.tx_bps
      map.set(point.ts, current)
    }
  }
  const ts = allPoints.value.length
    ? allPoints.value.map((p) => p.ts)
    : [...map.keys()].sort((a, b) => a - b)
  return {
    rx: ts.map((x) => [x * 1000, map.get(x)?.rx ?? null] as Point),
    tx: ts.map((x) => [x * 1000, map.get(x)?.tx ?? null] as Point),
  }
})

const trafficSeries = computed(() => [
  { name: t('device.rx'), data: traffic.value.rx, area: true },
  { name: t('device.tx'), data: traffic.value.tx },
])

const ramLive = computed(() => ratio(props.metrics?.ram_used, props.metrics?.ram_total))
const diskLive = computed(() => ratio(props.metrics?.disk_used, props.metrics?.disk_total))

let requestID = 0
async function load(silent = false) {
  if (silent && loading.value) return
  const id = ++requestID
  if (!silent) loading.value = true
  try {
    // The endpoint returns the series together with the interfaces that have
    // history, so the whole envelope has to be unpacked.
    const data = await api<{ series: MetricSeries; available_interfaces: string[] }>(
      `/devices/${props.deviceID}/metrics?range=${range.value}`,
    )
    if (id !== requestID) return
    series.value = data.series ?? null
    error.value = ''
  } catch (err) {
    if (!silent && id === requestID) error.value = errorMessage(err)
  } finally {
    if (!silent && id === requestID) loading.value = false
  }
}

let liveTimer: number | undefined
onMounted(() => {
  void load()
  // A quiet reload keeps the charts moving between manual refreshes. The
  // poller writes a sample every poll interval, so 30 s is the default cadence.
  liveTimer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void load(true)
  }, 30_000)
})
onBeforeUnmount(() => window.clearInterval(liveTimer))
watch(range, () => void load())
watch(
  () => props.deviceID,
  () => void load(),
)

function meterClass(value: number | null): string {
  if (value === null) return ''
  return value >= 90 ? 'danger' : value >= 75 ? 'warning' : ''
}
</script>

<template>
  <div class="stack">
    <span v-if="metrics?.source" class="badge" style="justify-self:start">{{ t('device.metricSource', { source: metrics.source }) }}</span>
    <div class="live-grid">
      <div class="stat">
        <div class="metric-label">{{ t('device.cpuLoad') }}</div>
        <div class="metric-value">{{ formatPercent(metrics?.cpu_load, 0) }}</div>
        <div class="meter" :class="meterClass(metrics?.cpu_load ?? null)">
          <span :style="{ width: `${Math.min(100, metrics?.cpu_load ?? 0)}%` }" />
        </div>
      </div>
      <div class="stat">
        <div class="metric-label">{{ t('device.ramUsage') }}</div>
        <div class="metric-value">{{ ramLive === null ? '—' : `${Math.round(ramLive)}%` }}</div>
        <div class="stat-sub">{{ formatBytes(metrics?.ram_used) }} / {{ formatBytes(metrics?.ram_total) }}</div>
        <div class="meter" :class="meterClass(ramLive)">
          <span :style="{ width: `${Math.min(100, ramLive ?? 0)}%` }" />
        </div>
      </div>
      <div class="stat">
        <div class="metric-label">{{ t('device.disk') }}</div>
        <div class="metric-value">{{ diskLive === null ? '—' : `${Math.round(diskLive)}%` }}</div>
        <div class="stat-sub">{{ formatBytes(metrics?.disk_used) }} / {{ formatBytes(metrics?.disk_total) }}</div>
        <div class="meter" :class="meterClass(diskLive)">
          <span :style="{ width: `${Math.min(100, diskLive ?? 0)}%` }" />
        </div>
      </div>
      <div class="stat">
        <div class="metric-label">{{ t('device.temperature') }}</div>
        <div class="metric-value">{{ info?.temperature !== undefined && info.temperature !== null ? `${Math.round(info.temperature)}°C` : metrics?.temperature !== undefined && metrics.temperature !== null ? `${Math.round(metrics.temperature)}°C` : '—' }}</div>
        <div class="stat-sub">{{ t('device.uptime') }}: {{ formatUptime(info?.uptime_seconds ?? metrics?.uptime) }}</div>
      </div>
      <div class="stat">
        <div class="metric-label">{{ t('device.ping') }}</div>
        <div class="metric-value">{{ formatMs(metrics?.ping_rtt) }}</div>
        <div class="stat-sub">{{ t('device.loss') }}: {{ formatPercent(metrics?.ping_loss, 0) }}</div>
      </div>
      <div class="stat">
        <div class="metric-label">{{ t('device.rx') }} / {{ t('device.tx') }}</div>
        <div class="metric-value" style="font-size: 15px">{{ formatBitrate(metrics?.rx_bps) }}</div>
        <div class="stat-sub">{{ formatBitrate(metrics?.tx_bps) }}</div>
      </div>
    </div>

    <div class="chart-toolbar">
      <span class="section-title" style="margin: 0">{{ t('device.overviewCharts') }}</span>
      <div class="tabs" style="margin: 0; border: none">
        <button
          v-for="value in ranges"
          :key="value"
          class="tab"
          :class="{ active: range === value }"
          type="button"
          @click="range = value"
        >
          {{ t(`time.${value}`) }}
        </button>
      </div>
      <span class="spacer" />
      <button class="btn btn-sm" type="button" :disabled="loading" @click="load()">
        <RefreshCw :size="14" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>

    <div v-if="error" class="notice danger">{{ error }}</div>
    <div v-if="!samples.length && !loading" class="empty panel">{{ t('device.noMetrics') }}</div>

    <div v-else class="chart-grid">
      <section class="panel chart-card">
        <div class="panel-head"><span class="panel-title">{{ t('device.cpuLoad') }}</span></div>
        <div class="panel-body">
          <MetricChart :series="cpuSeries" unit="percent" :y-max="100" :x-min="axisFrom" :x-max="axisTo" :show-legend="false" />
        </div>
      </section>
      <section class="panel chart-card">
        <div class="panel-head"><span class="panel-title">{{ t('device.ramUsage') }}</span><span class="spacer" /><span class="dim xs">{{ formatBytes(metrics?.ram_total ?? samples.at(-1)?.ram_total) }}</span></div>
        <div class="panel-body">
          <MetricChart :series="ramSeries" unit="percent" :y-max="100" :x-min="axisFrom" :x-max="axisTo" :show-legend="false" />
        </div>
      </section>
      <section class="panel chart-card">
        <div class="panel-head"><span class="panel-title">{{ t('device.ping') }}</span></div>
        <div class="panel-body">
          <MetricChart :series="pingSeries" unit="ms" :x-min="axisFrom" :x-max="axisTo" :show-legend="false" />
        </div>
      </section>
      <section class="panel chart-card">
        <div class="panel-head"><span class="panel-title">{{ t('device.loss') }}</span></div>
        <div class="panel-body">
          <MetricChart :series="lossSeries" unit="percent" :y-max="100" :x-min="axisFrom" :x-max="axisTo" :show-legend="false" />
        </div>
      </section>
      <section v-if="traffic.rx.length" class="panel chart-card" style="grid-column: 1 / -1">
        <div class="panel-head"><Wifi :size="15" class="dim" /><span class="panel-title">{{ t('interfaces.traffic') }}</span></div>
        <div class="panel-body">
          <MetricChart
            :series="trafficSeries"
            unit="bitrate"
            :x-min="axisFrom"
            :x-max="axisTo"
          />
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
