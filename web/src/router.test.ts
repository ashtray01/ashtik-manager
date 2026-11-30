import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  api: mocks.api,
  setCSRFToken: vi.fn(),
}))

vi.mock('@/lib/ws', () => ({
  realtime: { start: vi.fn(), stop: vi.fn() },
}))

import { router } from '@/router'

function sessionInfo(overrides: Record<string, unknown> = {}) {
  return {
    authenticated: false,
    setup_required: false,
    instance_name: 'AshTik Manager',
    version: '1.0.1',
    locale: 'en',
    theme: 'system',
    timezone: 'UTC',
    ...overrides,
  }
}

beforeEach(() => {
  // jsdom has no matchMedia; applying the "system" theme asks for it.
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
  setActivePinia(createPinia())
  mocks.api.mockReset()
})

describe('setup route guard', () => {
  it('sends an unauthenticated visitor to login once setup is complete', async () => {
    mocks.api.mockResolvedValue(sessionInfo())

    await router.push('/setup')

    expect(router.currentRoute.value.name).toBe('login')
  })

  it('sends an authenticated administrator to the dashboard once setup is complete', async () => {
    mocks.api.mockResolvedValue(
      sessionInfo({
        authenticated: true,
        user: { id: 1, username: 'admin' },
        csrf_token: 'csrf',
      }),
    )

    await router.push('/setup')

    expect(router.currentRoute.value.name).toBe('dashboard')
  })

  it('keeps the wizard reachable while setup is still required', async () => {
    mocks.api.mockResolvedValue(sessionInfo({ setup_required: true }))

    await router.push('/setup')

    expect(router.currentRoute.value.name).toBe('setup')
  })
})
