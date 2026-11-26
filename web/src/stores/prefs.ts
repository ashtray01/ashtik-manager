import { defineStore } from 'pinia'
import { setLocale, type Locale } from '@/i18n'

export type ThemeChoice = 'light' | 'dark' | 'system'

const THEME_KEY = 'ashtik.theme'
const LOCALE_KEY = 'ashtik.locale'
const SIDEBAR_KEY = 'ashtik.sidebar.collapsed'

function storedTheme(): ThemeChoice | null {
  const raw = localStorage.getItem(THEME_KEY)
  return raw === 'light' || raw === 'dark' || raw === 'system' ? raw : null
}

function storedLocaleValue(): Locale | null {
  const raw = localStorage.getItem(LOCALE_KEY)
  return raw === 'ru' || raw === 'en' ? raw : null
}

export const usePrefs = defineStore('prefs', {
  state: () => ({
    theme: (storedTheme() ?? 'system') as ThemeChoice,
    locale: (storedLocaleValue() ?? 'en') as Locale,
    sidebarCollapsed: localStorage.getItem(SIDEBAR_KEY) === '1',
    hasStoredTheme: storedTheme() !== null,
    hasStoredLocale: storedLocaleValue() !== null,
  }),
  getters: {
    resolvedTheme(state): 'light' | 'dark' {
      if (state.theme === 'system') {
        return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
      }
      return state.theme
    },
  },
  actions: {
    applyTheme() {
      document.documentElement.dataset.theme = this.resolvedTheme
    },
    setTheme(theme: ThemeChoice, persist = true) {
      this.theme = theme
      if (persist) {
        this.hasStoredTheme = true
        localStorage.setItem(THEME_KEY, theme)
      }
      this.applyTheme()
    },
    setLocale(locale: Locale, persist = true) {
      this.locale = locale
      if (persist) {
        this.hasStoredLocale = true
      }
      setLocale(locale)
    },
    applyServerDefaults(theme: string, locale: string) {
      if (!this.hasStoredTheme) {
        this.setTheme(theme === 'light' || theme === 'dark' ? theme : 'system', false)
      } else {
        this.applyTheme()
      }
      if (!this.hasStoredLocale) {
        this.setLocale(locale === 'ru' ? 'ru' : 'en', false)
      }
    },
    toggleSidebar() {
      this.sidebarCollapsed = !this.sidebarCollapsed
      localStorage.setItem(SIDEBAR_KEY, this.sidebarCollapsed ? '1' : '0')
    },
    init() {
      this.applyTheme()
      setLocale(this.locale)
    },
  },
})
