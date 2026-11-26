<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, ShieldCheck } from '@lucide/vue'
import { api } from '@/lib/api'
import { errorMessage } from '@/stores/toasts'
import type { VPNPeer } from '@/lib/types'

const props = defineProps<{ deviceID: string }>()
const { t } = useI18n()

const peers = ref<VPNPeer[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  try {
    const data = await api<{ items: VPNPeer[] }>(`/devices/${props.deviceID}/vpn`)
    peers.value = data.items ?? []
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
      <div class="notice info" style="flex: 1"><ShieldCheck :size="15" /> {{ t('vpn.note') }}</div>
      <button class="btn" type="button" :disabled="loading" @click="load">
        <RefreshCw :size="15" :class="{ spin: loading }" /> {{ t('common.refresh') }}
      </button>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>
    <section class="panel">
      <div class="panel-head"><span class="panel-title">{{ t('vpn.peers') }}</span><span class="spacer" /><span class="badge">{{ peers.length }}</span></div>
      <div v-if="!peers.length" class="empty">{{ t('vpn.noPeers') }}</div>
      <table v-else class="table compact">
        <thead><tr><th>{{ t('vpn.kind') }}</th><th>{{ t('vpn.name') }}</th><th>{{ t('vpn.interface') }}</th><th>{{ t('vpn.remote') }}</th><th>{{ t('vpn.local') }}</th><th>{{ t('vpn.state') }}</th><th>{{ t('vpn.uptime') }}</th></tr></thead>
        <tbody>
          <tr v-for="peer in peers" :key="`${peer.kind}-${peer.name}-${peer.remote_address}`">
            <td><span class="badge badge-info">{{ peer.kind }}</span></td>
            <td><strong>{{ peer.name }}</strong></td>
            <td>{{ peer.interface }}</td>
            <td class="mono">{{ peer.remote_address || '—' }}</td>
            <td class="mono">{{ peer.local_address || '—' }}</td>
            <td>{{ peer.state || '—' }}</td>
            <td>{{ peer.uptime || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
