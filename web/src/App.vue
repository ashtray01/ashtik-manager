<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useAuth } from '@/stores/auth'
import AppShell from '@/components/AppShell.vue'
import ToastHost from '@/components/ToastHost.vue'

const route = useRoute()
const auth = useAuth()
const isPublic = computed(() => Boolean(route.meta.public))

onMounted(async () => {
  await auth.init()
})
</script>

<template>
  <div v-if="!auth.ready" class="auth-page">
    <div class="auth-card">
      <div class="skeleton" style="height: 18px; width: 60%; margin-bottom: 12px" />
      <div class="skeleton" style="height: 12px; width: 90%; margin-bottom: 8px" />
      <div class="skeleton" style="height: 12px; width: 70%" />
    </div>
  </div>
  <template v-else-if="isPublic">
    <RouterView />
  </template>
  <AppShell v-else>
    <RouterView />
  </AppShell>
  <ToastHost />
</template>
