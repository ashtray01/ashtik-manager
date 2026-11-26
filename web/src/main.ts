import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { router } from './router'
import { i18n } from './i18n'
import { usePrefs } from './stores/prefs'
import { useAuth } from './stores/auth'
import './styles/base.css'

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(i18n)

const prefs = usePrefs(pinia)
prefs.init()

const media = window.matchMedia('(prefers-color-scheme: dark)')
media.addEventListener('change', () => {
  if (prefs.theme === 'system') prefs.applyTheme()
})

window.addEventListener('ashtik:unauthorized', () => {
  const auth = useAuth(pinia)
  if (auth.authenticated) {
    auth.reset()
    void router.replace({ name: 'login', query: { reason: 'expired' } })
  }
})

app.use(router)
app.mount('#app')
