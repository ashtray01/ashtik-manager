import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { usePrefs } from '@/stores/prefs'

// jsdom has no matchMedia; the "system" theme asks for it.
beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
  localStorage.clear()
  document.documentElement.removeAttribute('data-theme')
  setActivePinia(createPinia())
})

describe('preferences store', () => {
  it('defaults to the system theme and English when nothing is stored', () => {
    const prefs = usePrefs()
    expect(prefs.theme).toBe('system')
    expect(prefs.locale).toBe('en')
    expect(prefs.hasStoredTheme).toBe(false)
  })

  it('persists the chosen theme and applies it to the document', () => {
    const prefs = usePrefs()
    prefs.setTheme('dark')
    expect(prefs.theme).toBe('dark')
    expect(localStorage.getItem('ashtik.theme')).toBe('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')

    prefs.setTheme('light')
    expect(document.documentElement.dataset.theme).toBe('light')
  })

  it('can apply a theme without persisting it', () => {
    const prefs = usePrefs()
    prefs.setTheme('dark', false)
    expect(prefs.theme).toBe('dark')
    expect(localStorage.getItem('ashtik.theme')).toBeNull()
  })

  it('ignores an unknown stored theme', () => {
    localStorage.setItem('ashtik.theme', 'neon')
    setActivePinia(createPinia())
    expect(usePrefs().theme).toBe('system')
  })

  it('remembers the collapsed sidebar', () => {
    const prefs = usePrefs()
    prefs.toggleSidebar()
    expect(localStorage.getItem('ashtik.sidebar.collapsed')).toBe('1')
    expect(usePrefs().sidebarCollapsed).toBe(true)
    prefs.toggleSidebar()
    expect(localStorage.getItem('ashtik.sidebar.collapsed')).toBe('0')
  })

  it('adopts server defaults only when the user has no preference', () => {
    const prefs = usePrefs()
    prefs.applyServerDefaults('dark', 'ru')
    expect(prefs.theme).toBe('dark')
    expect(prefs.locale).toBe('ru')

    // A stored choice wins over the server value.
    prefs.setTheme('light')
    prefs.applyServerDefaults('dark', 'ru')
    expect(prefs.theme).toBe('light')
  })
})
