<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ShieldCheck, Eye, EyeOff, Globe } from '@lucide/vue'
import { useAuth } from '@/stores/auth'
import { usePrefs } from '@/stores/prefs'
import { errorMessage } from '@/stores/toasts'

const { t } = useI18n()
const router = useRouter()
const auth = useAuth()
const prefs = usePrefs()

const token = ref('')
const username = ref('admin')
const password = ref('')
const confirm = ref('')
const showPassword = ref(false)
const busy = ref(false)
const error = ref('')

async function submit() {
  error.value = ''
  if (password.value.length < 12) {
    error.value = t('auth.passwordHint')
    return
  }
  if (password.value !== confirm.value) {
    error.value = t('auth.passwordMismatch')
    return
  }
  busy.value = true
  try {
    await auth.setup(username.value.trim(), password.value, token.value.trim())
    await router.replace({ name: 'dashboard' })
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
          <div class="auth-title">{{ t('setup.title') }}</div>
          <div class="auth-sub">{{ auth.instanceName }}</div>
        </div>
        <span class="spacer" />
        <button class="icon-btn" :title="t('app.language')" @click="prefs.setLocale(prefs.locale === 'ru' ? 'en' : 'ru')">
          <Globe :size="16" />
        </button>
      </div>

      <div class="notice info" style="margin-bottom: 16px">
        <ShieldCheck :size="16" />
        <div>
          <div>{{ t('setup.description') }}</div>
          <div class="hint" style="margin-top: 4px">{{ t('setup.tokenHint') }}</div>
        </div>
      </div>

      <form class="auth-form" @submit.prevent="submit">
        <div class="field">
          <label class="label" for="setup-token">{{ t('setup.token') }}</label>
          <input id="setup-token" v-model="token" class="input mono" type="password" autocomplete="off" required />
        </div>
        <div class="field">
          <label class="label" for="setup-user">{{ t('setup.username') }}</label>
          <input id="setup-user" v-model="username" class="input" type="text" autocomplete="username" required maxlength="64" />
        </div>
        <div class="field">
          <label class="label" for="setup-pass">{{ t('setup.password') }}</label>
          <div class="row">
            <input
              id="setup-pass"
              v-model="password"
              class="input"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="new-password"
              required
            />
            <button class="icon-btn" type="button" :title="showPassword ? t('auth.hidePassword') : t('auth.showPassword')" @click="showPassword = !showPassword">
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </div>
          <span class="hint">{{ t('auth.passwordHint') }}</span>
        </div>
        <div class="field">
          <label class="label" for="setup-confirm">{{ t('setup.confirmPassword') }}</label>
          <input id="setup-confirm" v-model="confirm" class="input" :type="showPassword ? 'text' : 'password'" autocomplete="new-password" required />
        </div>
        <div v-if="error" class="field-error">{{ error }}</div>
        <button class="btn btn-primary btn-block" type="submit" :disabled="busy">
          <span v-if="busy" class="spinner" />
          {{ busy ? t('setup.creating') : t('setup.create') }}
        </button>
      </form>
      <div class="auth-footer">{{ t('setup.securityNote') }}</div>
    </div>
  </div>
</template>
