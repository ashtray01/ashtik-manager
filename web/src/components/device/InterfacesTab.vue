<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw } from '@lucide/vue'
import MetricChart from '@/components/MetricChart.vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import { formatBytes, formatNumber } from '@/lib/format'
import type { Interface, InterfacePoint, MetricSeries } from '@/lib/types'

const props = defineProps<{ deviceID: string; interfaces: Interface[] }>()
const { t } = useI18n()

const range = ref('1h')
const ranges = ['15m', '1h', '6h', '24h', '7d', '30d']
const selected = ref(props.interfaces[0]?.name ?? '')
const series = ref<MetricSeries | null>(null)
const loading = ref(false)
const error = ref('')

function points(key: keyof InterfacePoint): Array<[number, number | null]> {
  const list = selected.value ? (series.value?.interfaces?.[selected.value] ?? []) : []
  return list.map((p) => [p.ts * 1000, p[key] === null || p[key] === undefined ? null : Number(p[key])])
}

const hasHistory = computed(() => points('rx_bps').some(([, value]) => value !== null))

// Keep the X axis on the requested range: a sparse series must not shrink it.
const axisFrom = computed(() => (series.value?.from ?? 0) * 1000)
const axisTo = computed(() => (series.value?.to ?? 0) * 1000)

let requestID = 0
async function load() {
  const id = ++requestID
  if (!selected.value) {
    series.value = null
    loading.value = false
    return
  }
  loading.value = true
  try {
    // The endpoint wraps the series with the list of interfaces that have
    // stored history.
    const data = await api<{ series: MetricSeries }>(
      `/devices/${props.deviceID}/metrics?range=${range.value}&interface=${encodeURIComponent(selected.value)}`,
    )
    if (id !== requestID) return
    series.value = data.series ?? null
    error.value = ''
  } catch (err) {
    if (id === requestID) error.value = errorMessage(err)
  } finally {
    if (id === requestID) loading.value = false
  }
}

let timer: number | undefined
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!loading.value && document.visibilityState === 'visible') void load()
  }, 30_000)
})
onBeforeUnmount(() => window.clearInterval(timer))
watch(() => props.interfaces, (list) => {
  if (!list.some((item) => item.name === selected.value)) selected.value = list[0]?.name ?? ''
})
watch([range, selected, () => props.deviceID], () => {
  series.value = null
  void load()
})
</script>

<template>
  <div class="stack">
    <div v-if="error" class="notice danger">{{ error }}</div>
    <section class="panel">
      <div class="panel-head">
        <span class="panel-title">{{ t('interfaces.title') }}</span>
        <span class="badge">{{ interfaces.length }}</span>
        <span class="spacer" />
        <span class="hint">{{ t('interfaces.selectForCharts') }}</span>
      </div>
      <div v-if="!interfaces.length" class="empty">{{ t('interfaces.noInterfaces') }}</div>
      <div v-else class="table-wrap" style="max-height: 420px">
        <table class="table compact">
          <thead>
            <tr>
              <th>{{ t('interfaces.name') }}</th>
              <th>{{ t('interfaces.type') }}</th>
              <th>{{ t('interfaces.state') }}</th>
              <th>{{ t('interfaces.mac') }}</th>
              <th>{{ t('interfaces.mtu') }}</th>
              <th>{{ t('interfaces.linkSpeed') }}</th>
              <th class="num">{{ t('interfaces.rx') }}</th>
              <th class="num">{{ t('interfaces.tx') }}</th>
              <th class="num">{{ t('interfaces.errors') }}</th>
              <th class="num">{{ t('interfaces.drops') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="iface in interfaces"
              :key="iface.name"
              :class="{ selected: selected === iface.name }"
              style="cursor: pointer"
              @click="selected = iface.name"
            >
              <td><span class="row" style="gap: 6px"><span class="dot" :class="iface.disabled ? 'unknown' : iface.running ? 'online' : 'warning'" /> <strong>{{ iface.name }}</strong></span></td>
              <td>{{ iface.type }}</td>
              <td>{{ iface.disabled ? t('interfaces.disabled') : iface.running ? t('interfaces.running') : '—' }}</td>
              <td class="mono">{{ iface.mac || '—' }}</td>
              <td class="num">{{ iface.mtu || '—' }}</td>
              <td class="num">{{ iface.link_speed_mbps ? `${iface.link_speed_mbps} Mbps` : '—' }}</td>
              <td class="num">{{ iface.rx_bytes !== undefined && iface.rx_bytes !== null ? formatBytes(iface.rx_bytes) : '—' }}</td>
              <td class="num">{{ iface.tx_bytes !== undefined && iface.tx_bytes !== null ? formatBytes(iface.tx_bytes) : '—' }}</td>
              <td class="num">{{ formatNumber((iface.rx_errors ?? 0) + (iface.tx_errors ?? 0)) }}</td>
              <td class="num">{{ formatNumber((iface.rx_drops ?? 0) + (iface.tx_drops ?? 0)) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head">
        <span class="panel-title">{{ t('interfaces.historyFor', { name: selected || '—' }) }}</span>
        <span class="spacer" />
        <select v-model="range" class="select" style="width: auto; height: 28px">
          <option v-for="value in ranges" :key="value" :value="value">{{ t(`time.${value}`) }}</option>
        </select>
        <button class="btn btn-sm" type="button" :disabled="loading" @click="load">
          <RefreshCw :size="14" :class="{ spin: loading }" /> {{ t('common.refresh') }}
        </button>
      </div>
      <div class="panel-body">
        <div v-if="!hasHistory" class="empty">{{ t('interfaces.noHistory') }}</div>
        <div v-else class="chart-grid">
          <div>
            <div class="section-title">{{ t('interfaces.traffic') }}</div>
            <MetricChart
              :series="[
                { name: t('device.rx'), data: points('rx_bps'), area: true },
                { name: t('device.tx'), data: points('tx_bps') },
              ]"
              unit="bitrate"
              :x-min="axisFrom"
              :x-max="axisTo"
            />
          </div>
          <div>
            <div class="section-title">{{ t('interfaces.packetsChart') }}</div>
            <MetricChart
              :series="[
                { name: t('device.rx'), data: points('rx_pps') },
                { name: t('device.tx'), data: points('tx_pps') },
              ]"
              unit="number"
              :x-min="axisFrom"
              :x-max="axisTo"
            />
          </div>
          <div style="grid-column: 1 / -1">
            <div class="section-title">{{ t('interfaces.errorsChart') }}</div>
            <MetricChart
              :series="[
                { name: `${t('device.rx')} ${t('interfaces.errors')}`, data: points('rx_errors') },
                { name: `${t('device.tx')} ${t('interfaces.errors')}`, data: points('tx_errors') },
                { name: `${t('device.rx')} ${t('interfaces.drops')}`, data: points('rx_drops') },
                { name: `${t('device.tx')} ${t('interfaces.drops')}`, data: points('tx_drops') },
              ]"
              unit="number"
              :x-min="axisFrom"
              :x-max="axisTo"
            />
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
