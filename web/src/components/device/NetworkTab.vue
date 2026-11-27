<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Info } from '@lucide/vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import type { IPAddressRow, RouteRow } from '@/lib/types'

const props = defineProps<{ deviceID: string }>()
const { t } = useI18n()

const ipv4 = ref<IPAddressRow[]>([])
const ipv6 = ref<IPAddressRow[]>([])
const routes = ref<RouteRow[]>([])
const routes6 = ref<RouteRow[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  try {
    const data = await api<{ ipv4: IPAddressRow[]; ipv6: IPAddressRow[]; routes: RouteRow[]; routes6: RouteRow[] }>(
      `/devices/${props.deviceID}/ip`,
    )
    ipv4.value = data.ipv4 ?? []
    ipv6.value = data.ipv6 ?? []
    routes.value = data.routes ?? []
    routes6.value = data.routes6 ?? []
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)

function addressTable<T>(items: T[], title: string, empty: string) {
  return { items, title, empty }
}
</script>

<template>
  <div class="stack">
    <div class="row">
      <div class="notice info" style="flex: 1"><Info :size="15" /> {{ t('network.readOnly') }}</div>
      <button class="btn" type="button" :disabled="loading" @click="load">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>

    <div class="chart-grid">
      <section v-for="table in [addressTable(ipv4, t('network.ipv4'), t('network.noAddresses')), addressTable(ipv6, t('network.ipv6'), t('network.noAddresses'))]" :key="table.title" class="panel" style="grid-column: 1 / -1">
        <div class="panel-head"><span class="panel-title">{{ table.title }}</span><span class="spacer" /><span class="badge">{{ table.items.length }}</span></div>
        <div v-if="!table.items.length" class="empty">{{ table.empty }}</div>
        <div v-else class="table-wrap" style="max-height: 300px">
          <table class="table compact">
            <thead><tr><th>{{ t('network.address') }}</th><th>{{ t('network.network') }}</th><th>{{ t('network.interface') }}</th><th>{{ t('common.status') }}</th><th>{{ t('interfaces.comment') }}</th></tr></thead>
            <tbody>
              <tr v-for="row in table.items" :key="row.address + row.interface">
                <td class="mono">{{ row.address }}</td>
                <td class="mono">{{ row.network }}</td>
                <td>{{ row.interface }}</td>
                <td>
                  <span v-if="row.disabled" class="badge">{{ t('network.disabled') }}</span>
                  <span v-if="row.dynamic" class="badge badge-info">{{ t('network.dynamic') }}</span>
                </td>
                <td class="truncate" style="max-width: 180px">{{ row.comment || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section v-for="table in [addressTable(routes, t('network.routes'), t('network.noRoutes')), addressTable(routes6, t('network.routes6'), t('network.noRoutes'))]" :key="table.title" class="panel" style="grid-column: 1 / -1">
        <div class="panel-head"><span class="panel-title">{{ table.title }}</span><span class="spacer" /><span class="badge">{{ table.items.length }}</span></div>
        <div v-if="!table.items.length" class="empty">{{ table.empty }}</div>
        <div v-else class="table-wrap" style="max-height: 300px">
          <table class="table compact">
            <thead><tr><th>{{ t('network.address') }}</th><th>{{ t('network.gateway') }}</th><th class="num">{{ t('network.distance') }}</th><th>{{ t('network.table') }}</th><th>{{ t('common.status') }}</th><th>{{ t('interfaces.comment') }}</th></tr></thead>
            <tbody>
              <tr v-for="row in table.items" :key="`${row.dst_address}-${row.gateway}-${row.table}`">
                <td class="mono">{{ row.dst_address }}</td>
                <td class="mono">{{ row.gateway }}</td>
                <td class="num">{{ row.distance }}</td>
                <td>{{ row.table || 'main' }}</td>
                <td>
                  <span v-if="row.active" class="badge badge-success">{{ t('network.active') }}</span>
                  <span v-if="row.dynamic" class="badge badge-info">{{ t('network.dynamic') }}</span>
                  <span v-if="row.disabled" class="badge">{{ t('network.disabled') }}</span>
                </td>
                <td class="truncate" style="max-width: 180px">{{ row.comment || '—' }}</td>
              </tr>
            </tbody>
          </table>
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
