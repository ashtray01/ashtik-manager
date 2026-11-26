<script setup lang="ts">
import BaseModal from './BaseModal.vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title: string
    message: string
    confirmLabel?: string
    busy?: boolean
    danger?: boolean
  }>(),
  { confirmLabel: '', busy: false, danger: false },
)
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  confirm: []
}>()
const { t } = useI18n()

function cancel() {
  emit('update:modelValue', false)
}
</script>

<template>
  <BaseModal
    :model-value="props.modelValue"
    :title="title"
    width="narrow"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <p style="margin: 0; white-space: pre-line">{{ message }}</p>
    <template #footer>
      <button class="btn" type="button" :disabled="busy" @click="cancel">{{ t('common.cancel') }}</button>
      <button
        class="btn"
        :class="danger ? 'btn-danger' : 'btn-primary'"
        type="button"
        :disabled="busy"
        @click="emit('confirm')"
      >
        <span v-if="busy" class="spinner" />
        {{ confirmLabel || t('common.confirm') }}
      </button>
    </template>
  </BaseModal>
</template>
