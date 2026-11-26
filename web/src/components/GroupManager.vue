<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus, Pencil, Trash2, Tags, FolderTree } from '@lucide/vue'
import BaseModal from './BaseModal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import type { Group, Tag } from '@/lib/types'

const props = defineProps<{ modelValue: boolean; groups: Group[]; tags: Tag[] }>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  changed: []
}>()

const { t } = useI18n()
const toasts = useToasts()

const tab = ref<'groups' | 'tags'>('groups')
const groupForm = ref({ id: 0, name: '', description: '', color: '#2f6feb' })
const tagForm = ref({ id: 0, name: '', color: '#6b7480' })
const busy = ref(false)
const error = ref('')
const deleteTarget = ref<{ kind: 'group' | 'tag'; id: number; name: string } | null>(null)
const deleteBusy = ref(false)

watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      resetForms()
      error.value = ''
    }
  },
)

function resetForms() {
  groupForm.value = { id: 0, name: '', description: '', color: '#2f6feb' }
  tagForm.value = { id: 0, name: '', color: '#6b7480' }
}

function editGroup(group: Group) {
  groupForm.value = { id: group.id, name: group.name, description: group.description, color: group.color || '#2f6feb' }
}

function editTag(tag: Tag) {
  tagForm.value = { id: tag.id, name: tag.name, color: tag.color || '#6b7480' }
}

async function saveGroup() {
  error.value = ''
  if (!groupForm.value.name.trim()) {
    error.value = t('common.required')
    return
  }
  busy.value = true
  try {
    const payload = { name: groupForm.value.name.trim(), description: groupForm.value.description.trim(), color: groupForm.value.color }
    if (groupForm.value.id) {
      await api(`/groups/${groupForm.value.id}`, { method: 'PUT', body: payload })
    } else {
      await api('/groups', { method: 'POST', body: payload })
    }
    toasts.success(t('devices.groupSaved'))
    resetForms()
    emit('changed')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

async function saveTag() {
  error.value = ''
  if (!tagForm.value.name.trim()) {
    error.value = t('common.required')
    return
  }
  busy.value = true
  try {
    const payload = { name: tagForm.value.name.trim(), color: tagForm.value.color }
    if (tagForm.value.id) {
      await api(`/tags/${tagForm.value.id}`, { method: 'PUT', body: payload })
    } else {
      await api('/tags', { method: 'POST', body: payload })
    }
    toasts.success(t('devices.tagSaved'))
    resetForms()
    emit('changed')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleteBusy.value = true
  try {
    const base = deleteTarget.value.kind === 'group' ? '/groups' : '/tags'
    await api(`${base}/${deleteTarget.value.id}`, { method: 'DELETE' })
    deleteTarget.value = null
    emit('changed')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    deleteBusy.value = false
  }
}
</script>

<template>
  <BaseModal
    :model-value="modelValue"
    :title="t('devices.manageGroups')"
    width="wide"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>
    <div class="tabs">
      <button class="tab" :class="{ active: tab === 'groups' }" type="button" @click="tab = 'groups'">
        <FolderTree :size="14" /> {{ t('devices.groups') }} ({{ groups.length }})
      </button>
      <button class="tab" :class="{ active: tab === 'tags' }" type="button" @click="tab = 'tags'">
        <Tags :size="14" /> {{ t('devices.tags') }} ({{ tags.length }})
      </button>
    </div>

    <div v-if="tab === 'groups'" class="form-grid" style="grid-template-columns: 280px minmax(0, 1fr); align-items: start">
      <div class="stack">
        <div class="form-section">
          <div class="form-section-title">{{ groupForm.id ? t('common.edit') : t('devices.addGroup') }}</div>
          <div class="stack">
            <div class="field">
              <label class="label" for="gm-name">{{ t('devices.groupName') }}</label>
              <input id="gm-name" v-model="groupForm.name" class="input" maxlength="100" />
            </div>
            <div class="field">
              <label class="label" for="gm-desc">{{ t('devices.groupDescription') }}</label>
              <input id="gm-desc" v-model="groupForm.description" class="input" maxlength="300" />
            </div>
            <div class="field">
              <label class="label" for="gm-color">{{ t('devices.color') }}</label>
              <input id="gm-color" v-model="groupForm.color" class="input" type="color" style="width: 60px; padding: 2px" />
            </div>
            <div class="row">
              <button class="btn btn-primary" type="button" :disabled="busy" @click="saveGroup">
                <Plus v-if="!groupForm.id" :size="14" /> {{ t('common.save') }}
              </button>
              <button v-if="groupForm.id" class="btn" type="button" @click="resetForms">{{ t('common.cancel') }}</button>
            </div>
          </div>
        </div>
      </div>
      <div class="panel">
        <div v-if="!groups.length" class="empty">{{ t('devices.noGroups') }}</div>
        <table v-else class="table">
          <thead><tr><th>{{ t('common.name') }}</th><th>{{ t('devices.description') }}</th><th class="num">{{ t('dashboard.devices') }}</th><th /></tr></thead>
          <tbody>
            <tr v-for="group in groups" :key="group.id">
              <td><span class="dot" :style="{ background: group.color || 'var(--neutral)' }" /> {{ group.name }}</td>
              <td class="truncate" style="max-width: 220px">{{ group.description }}</td>
              <td class="num">{{ group.device_count }}</td>
              <td class="actions-cell">
                <button class="icon-btn" type="button" :title="t('common.edit')" @click="editGroup(group)"><Pencil :size="14" /></button>
                <button class="icon-btn" type="button" :title="t('common.delete')" @click="deleteTarget = { kind: 'group', id: group.id, name: group.name }"><Trash2 :size="14" /></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-else class="form-grid" style="grid-template-columns: 280px minmax(0, 1fr); align-items: start">
      <div class="form-section">
        <div class="form-section-title">{{ tagForm.id ? t('common.edit') : t('devices.addTag') }}</div>
        <div class="stack">
          <div class="field">
            <label class="label" for="gm-tag">{{ t('common.name') }}</label>
            <input id="gm-tag" v-model="tagForm.name" class="input" maxlength="50" />
          </div>
          <div class="field">
            <label class="label" for="gm-tag-color">{{ t('devices.color') }}</label>
            <input id="gm-tag-color" v-model="tagForm.color" class="input" type="color" style="width: 60px; padding: 2px" />
          </div>
          <div class="row">
            <button class="btn btn-primary" type="button" :disabled="busy" @click="saveTag">
              <Plus v-if="!tagForm.id" :size="14" /> {{ t('common.save') }}
            </button>
            <button v-if="tagForm.id" class="btn" type="button" @click="resetForms">{{ t('common.cancel') }}</button>
          </div>
        </div>
      </div>
      <div class="panel">
        <div v-if="!tags.length" class="empty">{{ t('devices.noTags') }}</div>
        <table v-else class="table">
          <thead><tr><th>{{ t('common.name') }}</th><th /></tr></thead>
          <tbody>
            <tr v-for="tag in tags" :key="tag.id">
              <td><span class="tag" :style="{ background: tag.color || 'var(--panel-3)' }">{{ tag.name }}</span></td>
              <td class="actions-cell">
                <button class="icon-btn" type="button" :title="t('common.edit')" @click="editTag(tag)"><Pencil :size="14" /></button>
                <button class="icon-btn" type="button" :title="t('common.delete')" @click="deleteTarget = { kind: 'tag', id: tag.id, name: tag.name }"><Trash2 :size="14" /></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <ConfirmDialog
      :model-value="Boolean(deleteTarget)"
      :title="t('common.delete')"
      :message="deleteTarget?.kind === 'group' ? t('devices.deleteGroupConfirm', { name: deleteTarget?.name }) : t('devices.deleteTagConfirm', { name: deleteTarget?.name })"
      :busy="deleteBusy"
      danger
      @update:model-value="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </BaseModal>
</template>
