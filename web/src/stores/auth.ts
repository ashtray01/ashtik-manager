import { defineStore } from 'pinia'
import { api, setCSRFToken } from '@/lib/api'
import { realtime } from '@/lib/ws'
import { setFormatContext } from '@/lib/format'
import { usePrefs } from './prefs'
import type { SessionInfo } from '@/lib/types'

interface LoginResponse {
  user: { id: number; username: string }
  csrf_token: string
  expires_at: number
}

export const useAuth = defineStore('auth', {
  state: () => ({
    ready: false,
    authenticated: false,
    setupRequired: true,
    user: null as { id: number; username: string } | null,
    csrf: '',
    instanceName: 'AshTik Manager',
    version: '',
    locale: 'en',
    theme: 'system',
    timezone: 'UTC',
  }),
  actions: {
    applySession(session: SessionInfo) {
      this.setupRequired = session.setup_required
      this.authenticated = session.authenticated
      this.user = session.user ?? null
      this.instanceName = session.instance_name || 'AshTik Manager'
      this.version = session.version || ''
      this.locale = session.locale || 'en'
      this.theme = session.theme || 'system'
      this.timezone = session.timezone || 'UTC'
      this.csrf = session.csrf_token || ''
      setCSRFToken(this.csrf)
      setFormatContext(this.locale, this.timezone)
      const prefs = usePrefs()
      prefs.applyServerDefaults(this.theme, this.locale)
      if (this.authenticated) {
        realtime.start()
      } else {
        realtime.stop()
      }
    },
    async init() {
      if (this.ready) return
      try {
        const session = await api<SessionInfo>('/auth/session')
        this.applySession(session)
      } catch {
        this.setupRequired = false
        this.authenticated = false
      } finally {
        this.ready = true
      }
    },
    async login(username: string, password: string) {
      const result = await api<LoginResponse>('/auth/login', {
        method: 'POST',
        body: { username, password },
      })
      this.authenticated = true
      this.setupRequired = false
      this.user = result.user
      this.csrf = result.csrf_token
      setCSRFToken(this.csrf)
      realtime.start()
      await this.refreshSession()
    },
    async setup(username: string, password: string, token: string) {
      const result = await api<LoginResponse>('/setup', {
        method: 'POST',
        body: { username, password, token },
      })
      this.authenticated = true
      this.setupRequired = false
      this.user = result.user
      this.csrf = result.csrf_token
      setCSRFToken(this.csrf)
      realtime.start()
      await this.refreshSession()
    },
    async refreshSession() {
      const session = await api<SessionInfo>('/auth/session')
      this.applySession(session)
    },
    async logout() {
      try {
        await api('/auth/logout', { method: 'POST' })
      } finally {
        this.reset()
      }
    },
    async changePassword(currentPassword: string, newPassword: string) {
      await api('/auth/password', {
        method: 'POST',
        body: { current_password: currentPassword, new_password: newPassword },
      })
    },
    reset() {
      this.authenticated = false
      this.user = null
      this.csrf = ''
      setCSRFToken('')
      realtime.stop()
    },
  },
})
