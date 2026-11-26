<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload, FileDown, Eye, Check } from '@lucide/vue'
import BaseModal from './BaseModal.vue'
import { api } from '@/lib/api'
import { useToasts, errorMessage } from '@/stores/toasts'
import type { CSVRow } from '@/lib/types'

interface ImportResult {
  created: number
  failed: { line: number; error: string }[]
  devices: unknown[]
}

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  imported: []
}>()

const { t } = useI18n()
const toasts = useToasts()

const csv = ref('')
const rows = ref<CSVRow[]>([])
const selected = ref<number[]>([])
const password = ref('')
const createGroups = ref(true)
const createTags = ref(true)
const previewing = ref(false)
const importing = ref(false)
const error = ref('')
const result = ref<ImportResult | null>(null)
const fileName = ref('')

const stats = computed(() => ({
  total: rows.value.length,
  valid: rows.value.filter((r) => r.valid).length,
  duplicates: rows.value.filter((r) => r.duplicate).length,
}))

const allValidSelected = computed(
  () => rows.value.filter((r) => r.valid && !r.duplicate).every((r) => selected.value.includes(r.line)),
)

watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      csv.value = ''
      rows.value = []
      selected.value = []
      password.value = ''
      result.value = null
      error.value = ''
      fileName.value = ''
    }
  },
)

async function readFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  if (file.size > 2 * 1024 * 1024) {
    error.value = t('common.error') + ': 2 MiB'
    return
  }
  fileName.value = file.name
  csv.value = await file.text()
  rows.value = []
}

async function preview() {
  error.value = ''
  if (!csv.value.trim()) return
  previewing.value = true
  try {
    const data = await api<{ items: CSVRow[]; total: number; valid: number; duplicates: number }>(
      '/devices/import/preview',
      { method: 'POST', body: { csv: csv.value } },
    )
    rows.value = data.items
    selected.value = data.items.filter((row) => row.valid && !row.duplicate).map((row) => row.line)
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    previewing.value = false
  }
}

function toggle(line: number) {
  if (selected.value.includes(line)) {
    selected.value = selected.value.filter((v) => v !== line)
  } else {
    selected.value = [...selected.value, line]
  }
}

function toggleAll() {
  if (allValidSelected.value) {
    selected.value = []
  } else {
    selected.value = rows.value.filter((r) => r.valid && !r.duplicate).map((r) => r.line)
  }
}

async function doImport() {
  error.value = ''
  importing.value = true
  try {
    result.value = await api<ImportResult>('/devices/import', {
      method: 'POST',
      body: {
        csv: csv.value,
        selected: selected.value,
        password: password.value,
        create_groups: createGroups.value,
        create_tags: createTags.value,
      },
    })
    toasts.success(t('csv.result', { created: result.value.created, failed: result.value.failed.length }))
    emit('imported')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <BaseModal
    :model-value="modelValue"
    :title="t('csv.title')"
    width="wide"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="error" class="notice danger" style="margin-bottom: 12px">{{ error }}</div>

    <div v-if="result" class="stack">
      <div class="notice info">{{ t('csv.result', { created: result.created, failed: result.failed.length }) }}</div>
      <div v-if="result.failed.length" class="panel">
        <div class="panel-head">{{ t('csv.errors') }}</div>
        <div class="table-wrap">
          <table class="table compact">
            <thead><tr><th>{{ t('csv.line') }}</th><th>{{ t('common.error') }}</th></tr></thead>
            <tbody>
              <tr v-for="failure in result.failed" :key="failure.line">
                <td class="num">{{ failure.line }}</td>
                <td class="wrap">{{ failure.error }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <div v-else class="stack">
      <div class="row row-wrap">
        <a class="btn" href="/api/devices/import/template">
          <FileDown :size="15" /> {{ t('csv.template') }}
        </a>
        <label class="btn" style="cursor: pointer">
          <Upload :size="15" /> {{ t('csv.uploadFile') }}
          <input type="file" accept=".csv,text/csv,text/plain" style="display: none" @change="readFile" />
        </label>
        <span v-if="fileName" class="muted small">{{ fileName }}</span>
      </div>

      <div class="field">
        <label class="label" for="csv-data">{{ t('csv.paste') }}</label>
        <textarea
          id="csv-data"
          v-model="csv"
          class="textarea"
          rows="7"
          placeholder="name,host,port,username,group,tags,description&#10;office-rb,192.168.88.1,22,admin,Office,core;web,Main router"
        />
        <span class="hint">{{ t('csv.passwordNotStored') }}</span>
      </div>

      <div class="row">
        <button class="btn" type="button" :disabled="previewing || !csv.trim()" @click="preview">
          <span v-if="previewing" class="spinner" />
          <Eye v-else :size="15" /> {{ t('csv.preview') }}
        </button>
        <span v-if="rows.length" class="muted small">
          {{ stats.total }} · {{ t('csv.valid') }}: {{ stats.valid }} · {{ t('csv.duplicate') }}: {{ stats.duplicates }}
        </span>
      </div>

      <div v-if="rows.length" class="panel">
        <div class="table-wrap" style="max-height: 320px">
          <table class="table compact">
            <thead>
              <tr>
                <th style="width: 34px">
                  <input type="checkbox" :checked="allValidSelected" @change="toggleAll" />
                </th>
                <th class="num">{{ t('csv.line') }}</th>
                <th>{{ t('common.name') }}</th>
                <th>{{ t('common.host') }}</th>
                <th>{{ t('devices.group') }}</th>
                <th>{{ t('devices.tags') }}</th>
                <th>{{ t('common.status') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in rows" :key="row.line" :class="{ dim: !row.valid || row.duplicate }">
                <td>
                  <input
                    type="checkbox"
                    :checked="selected.includes(row.line)"
                    :disabled="!row.valid || row.duplicate"
                    @change="toggle(row.line)"
                  />
                </td>
                <td class="num">{{ row.line }}</td>
                <td>
                  <span v-if="row.errors.length" class="status status-degraded" :title="row.errors.join('; ')">!</span>
                  {{ row.name || '—' }}
                </td>
                <td class="mono">{{ row.host || '—' }}:{{ row.port }}</td>
                <td>{{ row.group || '—' }}</td>
                <td>
                  <span v-for="tag in row.tags" :key="tag" class="tag">{{ tag }}</span>
                  <span v-if="!row.tags.length">—</span>
                </td>
                <td>
                  <span v-if="row.duplicate" class="badge badge-warning">{{ t('csv.duplicate') }}</span>
                  <span v-else-if="!row.valid" class="badge badge-danger">{{ t('csv.invalid') }}</span>
                  <span v-else class="badge badge-success">{{ t('csv.valid') }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="rows.length" class="form-grid two">
        <div class="field">
          <label class="label" for="csv-pass">{{ t('csv.password') }}</label>
          <input id="csv-pass" v-model="password" class="input" type="password" autocomplete="new-password" />
          <span class="hint">{{ t('csv.passwordHint') }}</span>
        </div>
        <div class="stack">
          <label class="check"><input v-model="createGroups" type="checkbox" /><span>{{ t('csv.createGroups') }}</span></label>
          <label class="check"><input v-model="createTags" type="checkbox" /><span>{{ t('csv.createTags') }}</span></label>
        </div>
      </div>
    </div>

    <template #footer>
      <button class="btn" type="button" @click="emit('update:modelValue', false)">
        {{ result ? t('common.close') : t('common.cancel') }}
      </button>
      <button
        v-if="!result"
        class="btn btn-primary"
        type="button"
        :disabled="importing || selected.length === 0"
        @click="doImport"
      >
        <span v-if="importing" class="spinner" />
        <Check v-else :size="15" />
        {{ importing ? t('csv.importing') : t('csv.import') }}
      </button>
    </template>
  </BaseModal>
</template>
