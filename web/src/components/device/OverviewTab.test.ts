import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import OverviewTab from '@/components/device/OverviewTab.vue'
import { i18n } from '@/i18n'

// The device page crashed on a device that had no metrics because the tab read
// the endpoint response as if it were the series itself. The endpoint wraps the
// series with the list of interfaces that have history, so these tests pin the
// envelope shape.
const envelope = {
  series: {
    from: 1_700_000_000,
    to: 1_700_003_600,
    step: 30,
    points: [
      { ts: 1_700_000_000, cpu_load: null, ram_used: null, ram_total: null, disk_used: null, disk_total: null, temperature: null, ping_rtt: null, ping_loss: null },
      { ts: 1_700_000_030, cpu_load: 12, ram_used: 100, ram_total: 400, disk_used: null, disk_total: null, temperature: null, ping_rtt: null, ping_loss: null },
    ],
    interfaces: {},
  },
  available_interfaces: ['ether1'],
}

vi.mock('@/lib/api', () => ({
  api: vi.fn(async () => envelope),
  ApiError: class extends Error {},
}))

describe('OverviewTab', () => {
  it('reads the series out of the endpoint envelope', async () => {
    const wrapper = mount(OverviewTab, {
      props: { deviceID: 'dev-1' },
      global: { plugins: [i18n], stubs: { MetricChart: true } },
    })
    await flushPromises()

    expect(wrapper.find('.dim.xs').text()).toContain('400')
  })

  it('renders without a series at all when the request fails', async () => {
    const api = await import('@/lib/api')
    vi.mocked(api.api).mockRejectedValueOnce(new Error('boom'))

    const wrapper = mount(OverviewTab, {
      props: { deviceID: 'dev-2' },
      global: { plugins: [i18n], stubs: { MetricChart: true } },
    })
    await flushPromises()

    // The tab must show an error instead of throwing during render.
    expect(wrapper.text()).toContain('boom')
  })

  it('tolerates a response without the points array', async () => {
    const api = await import('@/lib/api')
    vi.mocked(api.api).mockResolvedValueOnce({
      series: { from: 0, to: 0, step: 30 },
      available_interfaces: [],
    } as never)

    const wrapper = mount(OverviewTab, {
      props: { deviceID: 'dev-3' },
      global: { plugins: [i18n], stubs: { MetricChart: true } },
    })
    await flushPromises()

    expect(wrapper.text()).toContain(i18n.global.t('device.noMetrics'))
  })
})
