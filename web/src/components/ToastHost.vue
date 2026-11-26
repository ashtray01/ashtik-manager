<script setup lang="ts">
import { useToasts } from '@/stores/toasts'
import { Check, Info, AlertTriangle, X, CircleAlert } from '@lucide/vue'

const { toasts, dismiss } = useToasts()
</script>

<template>
  <div class="toast-host" aria-live="polite" aria-atomic="false">
    <div v-for="toast in toasts" :key="toast.id" class="toast" :class="toast.kind" role="status">
      <Check v-if="toast.kind === 'success'" :size="16" />
      <Info v-else-if="toast.kind === 'info'" :size="16" />
      <AlertTriangle v-else-if="toast.kind === 'warning'" :size="16" />
      <CircleAlert v-else :size="16" />
      <div class="toast-text">{{ toast.message }}</div>
      <button class="icon-btn" style="width: 22px; height: 22px" aria-label="Close" @click="dismiss(toast.id)">
        <X :size="14" />
      </button>
    </div>
  </div>
</template>
