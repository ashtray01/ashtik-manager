<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ArrowLeft,
  RefreshCw,
  Router,
  Pencil,
  Database,
  Activity,
  Trash2,
  ShieldAlert,
  TriangleAlert,
} from '@lucide/vue'
import ActionMenu from '@/components/ActionMenu.vue'
import StatusBadge from '@/components/StatusBadge.vue'
import DeviceForm from '@/components/DeviceForm.vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import OverviewTab from '@/components/device/OverviewTab.vue'
import InterfacesTab from '@/components/device/InterfacesTab.vue'
import NetworkTab from '@/components/device/NetworkTab.vue'
import DHCPTab from '@/components/device/DHCPTab.vue'
import VPNTab from '@/components/device/VPNTab.vue'
import LogsTab from '@/components/device/LogsTab.vue'
import UpdatesTab from '@/components/device/UpdatesTab.vue'
import BackupsTab from '@/components/device/BackupsTab.vue'
import SettingsTab from '@/components/device/SettingsTab.vue'
import { api, ApiError } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatUptime } from '@/lib/format'
import type { DeviceDetail, Group, Snapshot, Tag } from '@/lib/types'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const toasts = useToasts()

const tabs = ['overview', 'interfaces', 'network', 'dhcp', 'vpn', 'logs', 'updates', 'backups', 'settings'] as const
type Tab = (typeof tabs)[number]

const detail = ref<DeviceDetail | null>(null)
const groups = ref<Group[]>([])
const tags = ref<Tag[]>([])
const loading = ref(true)
const error = ref('')
const notFound = ref(false)
const activeTab = ref<Tab>('overview')
const refreshBusy = ref(false)
const editOpen = ref(route.query.edit === '1')
const actionsOpen = ref(false)
const rebootOpen = ref(false)
const rebootText = ref('')
const rebootBusy = ref(false)
const deleteOpen = ref(false)
const deleteBusy = ref(false)

const deviceID = computed(() => String(route.params.id || ''))
const device = computed(() => detail.value?.device)

function tabFromQuery(): Tab {
  const value = String(route.query.tab || '')
  return (tabs as readonly string[]).includes(value) ? (value as Tab) : 'overview'
}

function selectTab(tab: Tab) {
  activeTab.value = tab
  const query = { ...route.query, tab }
  void router.replace({ query })
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    detail.value = await api<DeviceDetail>(`/devices/${deviceID.value}?view=1`)
    error.value = ''
    notFound.value = false
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      notFound.value = true
    } else {
      error.value = errorMessage(err)
    }
  } finally {
    loading.value = false
  }
}

async function loadMeta() {
  try {
    const [groupData, tagData] = await Promise.all([
      api<{ items: Group[] }>('/groups'),
      api<{ items: Tag[] }>('/tags'),
    ])
    groups.value = groupData.items
    tags.value = tagData.items
  } catch {
    // metadata only feeds the edit form
  }
}

async function refreshNow() {
  refreshBusy.value = true
  try {
    await api(`/devices/${deviceID.value}/refresh`, { method: 'POST' })
    toasts.success(t('device.refreshing'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    refreshBusy.value = false
  }
}

async function checkUpdates() {
  actionsOpen.value = false
  try {
    await api(`/devices/${deviceID.value}/check-updates`, { method: 'POST' })
    toasts.success(t('updates.checkSuccess'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function createBackup() {
  actionsOpen.value = false
  try {
    await api(`/devices/${deviceID.value}/backups`, { method: 'POST' })
    toasts.success(t('backups.createQueued'))
  } catch (err) {
    toasts.push('error', errorMessage(err))
  }
}

async function confirmReboot() {
  if (rebootText.value.trim() !== 'REBOOT') return
  rebootBusy.value = true
  try {
    await api(`/devices/${deviceID.value}/reboot`, { method: 'POST', body: { confirm: 'REBOOT' } })
    toasts.success(t('dashboard.rebootDevice'))
    rebootOpen.value = false
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    rebootBusy.value = false
  }
}

async function confirmDelete() {
  deleteBusy.value = true
  try {
    await api(`/devices/${deviceID.value}`, { method: 'DELETE' })
    toasts.success(t('common.success'))
    await router.replace({ name: 'devices' })
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

function askDelete() {
  actionsOpen.value = false
  deleteOpen.value = true
}

function askReboot() {
  actionsOpen.value = false
  rebootText.value = ''
  rebootOpen.value = true
}

async function onSaved() {
  actionsOpen.value = false
  await load(true)
}

const unsubscribers: Array<() => void> = []
let heartbeat: number | undefined
let statusTimer: number | undefined
onMounted(() => {
  heartbeat = window.setInterval(() => { if (!document.hidden) void load(true) }, 30000)
  activeTab.value = tabFromQuery()
  void Promise.all([load(), loadMeta()])
  unsubscribers.push(
    realtime.on('metrics', (data) => {
      const snapshot = data as Snapshot
      if (detail.value && snapshot.device_id === deviceID.value) {
        detail.value.metrics = snapshot
      }
    }),
    realtime.on('status', (data) => {
      const payload = data as { device_id?: string }
      if (payload.device_id === deviceID.value) {
        window.clearTimeout(statusTimer)
        statusTimer = window.setTimeout(() => void load(true), 1200)
      }
    }),
    realtime.on('update', (data) => {
      if ((data as { device_id?: string })?.device_id === deviceID.value) void load(true)
    }),
    realtime.on('_open', () => void load(true)),
  )
})
onBeforeUnmount(() => {
  window.clearInterval(heartbeat)
  window.clearTimeout(statusTimer)
  for (const unsubscribe of unsubscribers) unsubscribe()
})

watch(deviceID, () => {
  activeTab.value = tabFromQuery()
  void load()
})
watch(
  () => route.query.tab,
  () => {
    activeTab.value = tabFromQuery()
  },
)

const hostKeyBlocked = computed(
  () => Boolean(device.value) && device.value!.monitoring_enabled && (!device.value!.host_key_approved_at || device.value!.host_key_changed_at > 0),
)
</script>

<template>
  <div v-if="notFound" class="empty" style="padding-top: 80px">
    <Router :size="30" />
    <div class="empty-title">{{ t('device.notFound') }}</div>
    <RouterLink class="btn" :to="{ name: 'devices' }">{{ t('common.back') }}</RouterLink>
  </div>

  <div v-else-if="loading && !detail" class="stack">
    <div class="skeleton" style="height: 40px; width: 40%" />
    <div class="skeleton" style="height: 200px" />
  </div>

  <div v-else-if="device" class="stack">
    <div class="page-header" style="margin-bottom: 0">
      <RouterLink class="icon-btn" :to="{ name: 'devices' }" :title="t('common.back')">
        <ArrowLeft :size="17" />
      </RouterLink>
      <div style="min-width: 0">
        <div class="row" style="gap: 8px; flex-wrap: wrap">
          <h1 class="page-title">{{ device.name }}</h1>
          <StatusBadge :status="device.status" :detail="device.status_detail" />
          <span v-if="device.critical" class="badge badge-warning">{{ t('common.critical') }}</span>
        </div>
        <div class="page-sub">
          <span class="mono">{{ device.host }}:{{ device.port }}</span>
          <span v-if="detail?.info?.model"> · {{ detail.info.model }}</span>
          <span v-if="detail?.info?.ros_version"> · RouterOS {{ detail.info.ros_version }}</span>
          <span v-if="detail?.info?.uptime_seconds"> · {{ formatUptime(detail.info.uptime_seconds) }}</span>
        </div>
      </div>
      <span class="spacer" />
      <div class="toolbar">
        <button class="btn" type="button" :disabled="refreshBusy" @click="refreshNow">
          <RefreshCw :size="15" :class="{ spin: refreshBusy }" /> {{ t('device.refresh') }}
        </button>
        <ActionMenu><button class="btn btn-block" type="button" @click="checkUpdates">
          <RefreshCw :size="15" /> {{ t('updates.check') }}
        </button>
        <button class="btn btn-block" type="button" @click="createBackup">
          <Database :size="15" /> {{ t('backups.create') }}
        </button>
        <button class="btn btn-block" type="button" @click="askReboot">
          <Activity :size="15" /> {{ t('dashboard.rebootDevice') }}
        </button>
        <button class="btn btn-block btn-danger" type="button" @click="askDelete">
          <Trash2 :size="15" /> {{ t('common.delete') }}
        </button>
      </ActionMenu>
        <button class="btn btn-primary" type="button" @click="editOpen = true">
          <Pencil :size="15" /> {{ t('common.edit') }}
        </button>
      </div>
    </div>

    <div v-if="error" class="notice danger">{{ error }}</div>
    <div v-if="hostKeyBlocked" class="notice danger">
      <ShieldAlert :size="16" />
      <div>
        {{ device.host_key_changed_at > 0 ? t('devices.fingerprintChanged') : t('devices.notApproved') }}
        <button class="btn btn-sm" style="margin-left: 8px" type="button" @click="selectTab('settings')">
          {{ t('devices.scanFingerprint') }}
        </button>
      </div>
    </div>
    <div v-if="device.last_error" class="notice warning">
      <TriangleAlert :size="16" /> {{ device.last_error }}
    </div>

    <div class="tabs">
      <button
        v-for="tab in tabs"
        :key="tab"
        class="tab"
        :class="{ active: activeTab === tab }"
        type="button"
        @click="selectTab(tab)"
      >
        {{ t(`device.tabs.${tab}`) }}
      </button>
    </div>

    <OverviewTab v-if="activeTab === 'overview'" :device-i-d="deviceID" :info="detail?.info" :metrics="detail?.metrics" />
    <InterfacesTab v-else-if="activeTab === 'interfaces'" :device-i-d="deviceID" :interfaces="detail?.interfaces ?? []" />
    <NetworkTab v-else-if="activeTab === 'network'" :device-i-d="deviceID" />
    <DHCPTab v-else-if="activeTab === 'dhcp'" :device-i-d="deviceID" />
    <VPNTab v-else-if="activeTab === 'vpn'" :device-i-d="deviceID" />
    <LogsTab v-else-if="activeTab === 'logs'" :device-i-d="deviceID" />
    <UpdatesTab
      v-else-if="activeTab === 'updates'"
      :device="device"
      :info="detail?.info"
      :initial="detail?.update"
      @changed="load(true)"
    />
    <BackupsTab v-else-if="activeTab === 'backups'" :device="device" />
    <SettingsTab
      v-else-if="activeTab === 'settings'"
      :device="device"
      @edit="editOpen = true"
      @delete="askDelete"
      @changed="load(true)"
    />

    <DeviceForm v-model="editOpen" :device="device" :groups="groups" :tags="tags" @saved="onSaved" @meta-changed="loadMeta" />



    <BaseModal :model-value="rebootOpen" :title="t('dashboard.rebootDevice')" width="narrow" @update:model-value="rebootOpen = false">
      <p>{{ t('devices.rebootConfirm', { name: device.name }) }}</p>
      <div class="field">
        <label class="label" for="dv-reboot">{{ t('devices.rebootConfirmText') }}</label>
        <input id="dv-reboot" v-model="rebootText" class="input mono" autocomplete="off" />
      </div>
      <template #footer>
        <button class="btn" type="button" @click="rebootOpen = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-danger" type="button" :disabled="rebootBusy || rebootText.trim() !== 'REBOOT'" @click="confirmReboot">
          <span v-if="rebootBusy" class="spinner" /> {{ t('common.confirm') }}
        </button>
      </template>
    </BaseModal>

    <ConfirmDialog
      v-model="deleteOpen"
      :title="t('common.delete')"
      :message="t('devices.deleteConfirm', { name: device.name })"
      :confirm-label="t('common.delete')"
      :busy="deleteBusy"
      danger
      @confirm="confirmDelete"
    />
  </div>
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
