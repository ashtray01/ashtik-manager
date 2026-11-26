<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Eye, EyeOff, LogIn, Globe } from '@lucide/vue'
import { useAuth } from '@/stores/auth'
import { usePrefs } from '@/stores/prefs'
import { errorMessage } from '@/stores/toasts'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuth()
const prefs = usePrefs()

const username = ref('')
const password = ref('')
const showPassword = ref(false)
const busy = ref(false)
const error = ref('')
const expired = computed(() => route.query.reason === 'expired')

async function submit() {
  error.value = ''
  busy.value = true
  try {
    await auth.login(username.value.trim(), password.value)
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : ''
    await router.replace(redirect.startsWith('/') ? redirect : { name: 'dashboard' })
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="auth-page">
    <div class="auth-card">
      <div class="auth-head">
        <span class="brand-mark" style="width: 32px; height: 32px">A</span>
        <div>
          <div class="auth-title">{{ t('auth.title') }}</div>
          <div class="auth-sub">{{ auth.instanceName }}</div>
        </div>
        <span class="spacer" />
        <button class="icon-btn" :title="t('app.language')" @click="prefs.setLocale(prefs.locale === 'ru' ? 'en' : 'ru')">
          <Globe :size="16" />
        </button>
      </div>

      <div v-if="expired" class="notice warning" style="margin-bottom: 16px">{{ t('auth.sessionExpired') }}</div>

      <form class="auth-form" @submit.prevent="submit">
        <div class="field">
          <label class="label" for="login-user">{{ t('auth.username') }}</label>
          <input id="login-user" v-model="username" class="input" type="text" autocomplete="username" required autofocus />
        </div>
        <div class="field">
          <label class="label" for="login-pass">{{ t('auth.password') }}</label>
          <div class="row">
            <input
              id="login-pass"
              v-model="password"
              class="input"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="current-password"
              required
            />
            <button class="icon-btn" type="button" :title="showPassword ? t('auth.hidePassword') : t('auth.showPassword')" @click="showPassword = !showPassword">
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </div>
        </div>
        <div v-if="error" class="field-error" role="alert">{{ error }}</div>
        <button class="btn btn-primary btn-block" type="submit" :disabled="busy">
          <span v-if="busy" class="spinner" />
          <LogIn v-else :size="15" />
          {{ busy ? t('auth.loggingIn') : t('auth.login') }}
        </button>
      </form>
      <div class="auth-footer">{{ auth.instanceName }}<span v-if="auth.version"> · v{{ auth.version }}</span></div>
    </div>
  </div>
</template>
