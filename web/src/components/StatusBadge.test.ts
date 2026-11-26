import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import StatusBadge from '@/components/StatusBadge.vue'
import { i18n } from '@/i18n'

function mountBadge(props: { status: string; detail?: string; showLabel?: boolean }) {
  return mount(StatusBadge, {
    props,
    global: { plugins: [i18n] },
  })
}

describe('StatusBadge', () => {
  it('renders the localised label for a known status', () => {
    const wrapper = mountBadge({ status: 'online' })
    expect(wrapper.find('.dot').classes()).toContain('online')
    expect(wrapper.text().length).toBeGreaterThan(0)
  })

  it('falls back to the raw value for an unknown status', () => {
    const wrapper = mountBadge({ status: 'something-new' })
    expect(wrapper.text()).toContain('something-new')
  })

  it('does not rely on colour alone: the label is always present', () => {
    const wrapper = mountBadge({ status: 'offline' })
    expect(wrapper.find('.status').text().trim()).not.toBe('')
  })

  it('can hide the label for dense tables but keeps the tooltip', () => {
    const wrapper = mountBadge({ status: 'degraded', detail: 'auth', showLabel: false })
    expect(wrapper.text()).toBe('')
    expect(wrapper.find('.status').attributes('title')).toBeTruthy()
  })
})
