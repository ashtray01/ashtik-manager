<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    status: string
    detail?: string
    showLabel?: boolean
  }>(),
  { detail: '', showLabel: true },
)

const { t, te } = useI18n()

const label = computed(() => {
  const key = `status.${props.status}`
  return te(key) ? t(key) : props.status
})

const detailLabel = computed(() => {
  if (!props.detail) return ''
  const key = `status.detail.${props.detail}`
  return te(key) ? t(key) : props.detail
})

const dotClass = computed(() => props.status || 'unknown')
</script>

<template>
  <span class="status" :class="`status-${status}`" :title="detailLabel || label">
    <span class="dot" :class="dotClass" />
    <span v-if="showLabel">{{ label }}</span>
  </span>
</template>
