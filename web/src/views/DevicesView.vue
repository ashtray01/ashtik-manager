<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  Plus,
  Upload,
  FolderTree,
  RefreshCw,
  MoreVertical,
  Pencil,
  Trash2,
  ExternalLink,
  ShieldAlert,
  Router,
} from '@lucide/vue'
import StatusBadge from '@/components/StatusBadge.vue'
import DeviceForm from '@/components/DeviceForm.vue'
import CSVImportModal from '@/components/CSVImportModal.vue'
import GroupManager from '@/components/GroupManager.vue'
import BaseModal from '@/components/BaseModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { useToasts, errorMessage } from '@/stores/toasts'
import { formatRelative } from '@/lib/format'
import type { Device, DeviceRow, Group, Tag } from '@/lib/types'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const toasts = useToasts()

const devices = ref<DeviceRow[]>([])
const groups = ref<Group[]>([])
const tags = ref<Tag[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref('')
const search = ref('')
const status = ref('')
const groupID = ref<number | ''>('')
const tagID = ref<number | ''>('')
const critical = ref(false)
const sort = ref('name')
const dir = ref<'asc' | 'desc'>('asc')
const page = ref(1)
const perPage = 50

const formOpen = ref(false)
const editDevice = ref<Device | null>(null)
const csvOpen = ref(false)
const groupsOpen = ref(false)
const actionsDevice = ref<DeviceRow | null>(null)
const deleteDevice = ref<DeviceRow | null>(null)
const deleteBusy = ref(false)

const pages = computed(() => Math.max(1, Math.ceil(total.value / perPage)))
const hasFilters = computed(
  () => Boolean(search.value || status.value || groupID.value || tagID.value || critical.value),
)

function applyRouteQuery() {
  search.value = typeof route.query.search === 'string' ? route.query.search : ''
  status.value = typeof route.query.status === 'string' ? route.query.status : ''
  groupID.value = typeof route.query.group_id === 'string' ? Number(route.query.group_id) || '' : ''
  tagID.value = typeof route.query.tag_id === 'string' ? Number(route.query.tag_id) || '' : ''
  critical.value = route.query.critical === 'true'
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const params = new URLSearchParams()
    if (search.value.trim()) params.set('search', search.value.trim())
    if (status.value) params.set('status', status.value)
    if (groupID.value !== '') params.set('group_id', String(groupID.value))
    if (tagID.value !== '') params.set('tag_id', String(tagID.value))
    if (critical.value) params.set('critical', 'true')
    params.set('sort', sort.value)
    params.set('dir', dir.value)
    params.set('page', String(page.value))
    params.set('per_page', String(perPage))
    const data = await api<{ items: DeviceRow[]; total: number }>(`/devices?${params.toString()}`)
    devices.value = data.items
    total.value = data.total
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err)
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
    // filters degrade quietly
  }
}

let searchTimer: number | undefined
watch(search, () => {
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => {
    page.value = 1
    void load()
  }, 300)
})
watch([status, groupID, tagID, critical], () => {
  page.value = 1
  void load()
})
watch([sort, dir], () => {
  page.value = 1
  void load()
})
watch(page, () => void load())
watch(
  () => route.query.search,
  (value, old) => {
    if (value !== old) {
      search.value = typeof value === 'string' ? value : ''
    }
  },
)

function resetFilters() {
  search.value = ''
  status.value = ''
  groupID.value = ''
  tagID.value = ''
  critical.value = false
}

function toggleSort(key: string) {
  if (sort.value === key) {
    dir.value = dir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sort.value = key
    dir.value = 'asc'
  }
}

function sortMark(key: string): string {
  return sort.value === key ? (dir.value === 'asc' ? '↑' : '↓') : ''
}

function openCreate() {
  editDevice.value = null
  formOpen.value = true
}

function openEdit(device: DeviceRow) {
  editDevice.value = device
  actionsDevice.value = null
  formOpen.value = true
}

function openDevice(device: DeviceRow) {
  void router.push({ name: 'device', params: { id: device.id } })
}

async function onSaved() {
  await Promise.all([load(), loadMeta()])
}

async function confirmDelete() {
  if (!deleteDevice.value) return
  deleteBusy.value = true
  try {
    await api(`/devices/${deleteDevice.value.id}`, { method: 'DELETE' })
    toasts.success(t('common.success'))
    deleteDevice.value = null
    await load(true)
  } catch (err) {
    toasts.push('error', errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

function needsHostKey(device: DeviceRow): boolean {
  return device.monitoring_enabled && (!device.host_key_approved_at || device.host_key_changed_at > 0)
}

let reloadTimer: number | undefined
const unsubscribers: Array<() => void> = []
onMounted(() => {
  applyRouteQuery()
  void Promise.all([load(), loadMeta()])
  if (route.query.add === '1') {
    openCreate()
    const query = { ...route.query }
    delete query.add
    void router.replace({ query })
  }
  for (const topic of ['status', 'notification', 'job']) {
    unsubscribers.push(
      realtime.on(topic, () => {
        window.clearTimeout(reloadTimer)
        reloadTimer = window.setTimeout(() => void load(true), 1500)
      }),
    )
  }
})
onBeforeUnmount(() => {
  window.clearTimeout(searchTimer)
  window.clearTimeout(reloadTimer)
  for (const unsubscribe of unsubscribers) unsubscribe()
})
</script>

<template>
  <div class="page-header">
    <div>
      <h1 class="page-title">{{ t('devices.title') }}</h1>
      <div class="page-sub">{{ total }} {{ t('dashboard.devices').toLowerCase() }}</div>
    </div>
    <span class="spacer" />
    <div class="toolbar">
      <button class="btn" type="button" :disabled="loading" @click="load()">
        <RefreshCw :size="15" /> {{ t('common.refresh') }}
      </button>
      <button class="btn" type="button" @click="csvOpen = true">
        <Upload :size="15" /> {{ t('devices.import') }}
      </button>
      <button class="btn" type="button" @click="groupsOpen = true">
        <FolderTree :size="15" /> {{ t('devices.manageGroups') }}
      </button>
      <button class="btn btn-primary" type="button" @click="openCreate">
        <Plus :size="15" /> {{ t('devices.add') }}
      </button>
    </div>
  </div>

  <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

  <div class="panel">
    <div class="panel-head" style="flex-wrap: wrap; gap: 8px">
      <input
        v-model="search"
        class="input"
        style="width: 220px; height: 30px"
        type="search"
        :placeholder="t('devices.searchPlaceholder')"
      />
      <select v-model="status" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('devices.allStatuses') }}</option>
        <option v-for="value in ['online', 'offline', 'degraded', 'auth_failed', 'host_key_changed', 'monitoring_disabled', 'unknown']" :key="value" :value="value">
          {{ t(`status.${value}`) }}
        </option>
      </select>
      <select v-model="groupID" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('devices.allGroups') }}</option>
        <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
      </select>
      <select v-model="tagID" class="select" style="width: auto; height: 30px">
        <option value="">{{ t('devices.allTags') }}</option>
        <option v-for="tag in tags" :key="tag.id" :value="tag.id">{{ tag.name }}</option>
      </select>
      <label class="check small"><input v-model="critical" type="checkbox" /><span>{{ t('devices.criticalOnly') }}</span></label>
      <button v-if="hasFilters" class="btn btn-ghost btn-sm" type="button" @click="resetFilters">{{ t('common.cancel') }}</button>
    </div>

    <div v-if="loading && !devices.length" class="panel-body"><div class="skeleton" style="height: 180px" /></div>
    <div v-else-if="!devices.length" class="empty">
      <Router :size="26" />
      <div class="empty-title">{{ hasFilters ? t('devices.noMatch') : t('devices.noDevices') }}</div>
      <button v-if="!hasFilters" class="btn btn-primary btn-sm" type="button" @click="openCreate">
        <Plus :size="14" /> {{ t('devices.add') }}
      </button>
    </div>
    <div v-else class="table-wrap">
      <table class="table compact">
        <thead>
          <tr>
            <th class="sortable" @click="toggleSort('name')">{{ t('common.name') }} {{ sortMark('name') }}</th>
            <th class="sortable" @click="toggleSort('status')">{{ t('common.status') }} {{ sortMark('status') }}</th>
            <th class="sortable" @click="toggleSort('group')">{{ t('devices.group') }} {{ sortMark('group') }}</th>
            <th>{{ t('devices.tags') }}</th>
            <th>{{ t('common.version') }}</th>
            <th>{{ t('devices.channel') }}</th>
            <th>{{ t('devices.monitoring') }}</th>
            <th class="sortable" @click="toggleSort('last_seen')">{{ t('devices.lastSeen') }} {{ sortMark('last_seen') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="device in devices" :key="device.id">
            <td>
              <div class="row" style="gap: 6px">
                <RouterLink :to="{ name: 'device', params: { id: device.id } }" style="font-weight: 600">{{ device.name }}</RouterLink>
                <span v-if="device.critical" class="badge badge-warning badge-sm">{{ t('common.critical') }}</span>
                <span v-if="needsHostKey(device)" class="badge badge-danger badge-sm" :title="t('devices.notApproved')">
                  <ShieldAlert :size="10" /> SSH
                </span>
              </div>
              <div class="dim xs mono">{{ device.host }}:{{ device.port }} · {{ device.username }}</div>
            </td>
            <td><StatusBadge :status="device.status" :detail="device.status_detail" /></td>
            <td class="truncate" style="max-width: 130px">{{ device.group_name || '—' }}</td>
            <td>
              <span v-for="tag in device.tags" :key="tag.id" class="tag">{{ tag.name }}</span>
              <span v-if="!device.tags.length" class="dim">—</span>
            </td>
            <td>
              <span class="mono">{{ device.info?.ros_version || '—' }}</span>
              <span v-if="device.candidate" class="badge badge-info badge-sm" style="margin-left: 4px">↑ {{ device.candidate.version }}</span>
            </td>
            <td>{{ device.channel }}</td>
            <td>
              <span class="status">
                <span class="dot" :class="device.monitoring_enabled ? 'online' : 'unknown'" />
                {{ device.monitoring_enabled ? t('common.enabled') : t('common.disabled') }}
              </span>
            </td>
            <td class="dim small">{{ device.last_seen_at ? formatRelative(device.last_seen_at) : t('common.never') }}</td>
            <td class="actions-cell">
              <button class="icon-btn" :title="t('common.actions')" @click="actionsDevice = device">
                <MoreVertical :size="15" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="table-foot">
      <span>{{ t('common.page') }} {{ page }} {{ t('common.of') }} {{ pages }}</span>
      <span class="spacer" />
      <div class="pagination">
        <button class="btn" type="button" :disabled="page <= 1" @click="page = 1">«</button>
        <button class="btn" type="button" :disabled="page <= 1" @click="page -= 1">‹</button>
        <button class="btn" type="button" :disabled="page >= pages" @click="page += 1">›</button>
        <button class="btn" type="button" :disabled="page >= pages" @click="page = pages">»</button>
      </div>
    </div>
  </div>

  <DeviceForm
    v-model="formOpen"
    :device="editDevice"
    :groups="groups"
    :tags="tags"
    @saved="onSaved"
    @meta-changed="loadMeta"
  />

  <CSVImportModal v-model="csvOpen" @imported="onSaved" />
  <GroupManager v-model="groupsOpen" :groups="groups" :tags="tags" @changed="onSaved" />

  <BaseModal
    :model-value="Boolean(actionsDevice)"
    :title="actionsDevice?.name || ''"
    width="narrow"
    @update:model-value="actionsDevice = null"
  >
    <div v-if="actionsDevice" class="stack">
      <button class="btn btn-block" type="button" @click="openDevice(actionsDevice)">
        <ExternalLink :size="15" /> {{ t('dashboard.openDevice') }}
      </button>
      <button class="btn btn-block" type="button" @click="openEdit(actionsDevice)">
        <Pencil :size="15" /> {{ t('common.edit') }}
      </button>
      <button class="btn btn-danger btn-block" type="button" @click="deleteDevice = actionsDevice; actionsDevice = null">
        <Trash2 :size="15" /> {{ t('common.delete') }}
      </button>
    </div>
  </BaseModal>

  <ConfirmDialog
    :model-value="Boolean(deleteDevice)"
    :title="t('common.delete')"
    :message="t('devices.deleteConfirm', { name: deleteDevice?.name || '' })"
    :confirm-label="t('common.delete')"
    :busy="deleteBusy"
    danger
    @update:model-value="deleteDevice = null"
    @confirm="confirmDelete"
  />
</template>
