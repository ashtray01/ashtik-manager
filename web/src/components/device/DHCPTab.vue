<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw } from '@lucide/vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import type { DHCPLease, DHCPServer } from '@/lib/types'

const props = defineProps<{ deviceID: string }>()
const { t } = useI18n()

const servers = ref<DHCPServer[]>([])
const leases = ref<DHCPLease[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  try {
    const data = await api<{ servers: DHCPServer[]; leases: DHCPLease[] }>(`/devices/${props.deviceID}/dhcp`)
    servers.value = data.servers ?? []
    leases.value = data.leases ?? []
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="stack">
    <div class="row">
      <span class="page-sub">{{ t('dhcp.title') }}</span>
      <span class="spacer" />
      <button class="btn" type="button" :disabled="loading" @click="load">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>

    <section class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('dhcp.servers') }}</span><span class="spacer" /><span class="badge">{{ servers.length }}</span></div>
      <div v-if="!servers.length" class="empty">{{ t('dhcp.noServers') }}</div>
      <table v-else class="table compact">
        <thead><tr><th>{{ t('common.name') }}</th><th>{{ t('network.interface') }}</th><th>{{ t('dhcp.pool') }}</th><th>{{ t('dhcp.leaseTime') }}</th><th>{{ t('common.status') }}</th><th>{{ t('interfaces.comment') }}</th></tr></thead>
        <tbody>
          <tr v-for="server in servers" :key="server.name">
            <td><strong>{{ server.name }}</strong></td>
            <td>{{ server.interface }}</td>
            <td class="mono">{{ server.pool }}</td>
            <td>{{ server.lease_time }}</td>
            <td><span class="badge" :class="server.disabled ? '' : 'badge-success'">{{ server.disabled ? t('common.disabled') : t('common.enabled') }}</span></td>
            <td class="truncate" style="max-width: 220px">{{ server.comment || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('dhcp.leases') }}</span><span class="spacer" /><span class="badge">{{ leases.length }}</span></div>
      <div v-if="!leases.length" class="empty">{{ t('dhcp.noLeases') }}</div>
      <div v-else class="table-wrap" style="max-height: 420px">
        <table class="table compact">
          <thead><tr><th>{{ t('dhcp.address') }}</th><th>{{ t('dhcp.mac') }}</th><th>{{ t('dhcp.hostname') }}</th><th>{{ t('dhcp.status') }}</th><th>{{ t('dhcp.server') }}</th><th>{{ t('dhcp.expires') }}</th><th>{{ t('interfaces.comment') }}</th></tr></thead>
          <tbody>
            <tr v-for="lease in leases" :key="`${lease.address}-${lease.mac}`">
              <td class="mono">{{ lease.address }}</td>
              <td class="mono">{{ lease.mac }}</td>
              <td>{{ lease.hostname || '—' }}</td>
              <td><span class="badge" :class="lease.status === 'bound' ? 'badge-success' : ''">{{ lease.status }}</span></td>
              <td>{{ lease.server }}</td>
              <td>{{ lease.expires_in || '—' }}</td>
              <td class="truncate" style="max-width: 180px">{{ lease.comment || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
