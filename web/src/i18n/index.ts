import { createI18n } from 'vue-i18n'
import en from './en'
import ru from './ru'

export type Locale = 'en' | 'ru'

export function storedLocale(): Locale {
  const raw = localStorage.getItem('ashtik.locale')
  return raw === 'ru' || raw === 'en' ? raw : 'en'
}

export const i18n = createI18n({
  legacy: false,
  locale: storedLocale(),
  fallbackLocale: 'en',
  messages: { en, ru },
  missingWarn: false,
  fallbackWarn: false,
})

export function setLocale(locale: Locale) {
  i18n.global.locale.value = locale
  localStorage.setItem('ashtik.locale', locale)
  document.documentElement.lang = locale
}

export function currentLocale(): Locale {
  return i18n.global.locale.value === 'ru' ? 'ru' : 'en'
}

export function t(key: string, params?: Record<string, unknown>): string {
  return i18n.global.t(key, params ?? {})
}
