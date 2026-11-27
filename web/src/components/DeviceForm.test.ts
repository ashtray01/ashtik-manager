import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DeviceForm from '@/components/DeviceForm.vue'
import { i18n } from '@/i18n'

vi.mock('@/lib/api', () => ({
  api: vi.fn(async () => ({})),
  ApiError: class extends Error {},
}))

// The save button used to stay disabled until a connection test had succeeded,
// so an administrator who filled the form had no way to learn what was missing.
function mountForm() {
  return mount(DeviceForm, {
    props: { modelValue: true, device: null, groups: [], tags: [] },
    global: {
      plugins: [i18n],
      stubs: { BaseModal: { template: '<div><slot /><slot name="footer" /></div>' } },
    },
  })
}

function saveButton(wrapper: ReturnType<typeof mountForm>) {
  return wrapper.findAll('button').find((b) => b.text().includes(i18n.global.t('devices.createDevice')))
}

describe('DeviceForm', () => {
  it('keeps the save button clickable so validation can explain itself', async () => {
    const wrapper = mountForm()
    await flushPromises()
    const button = saveButton(wrapper)
    expect(button).toBeDefined()
    expect(button?.attributes('disabled')).toBeUndefined()
  })

  it('highlights the required fields and says what to fix', async () => {
    const wrapper = mountForm()
    await flushPromises()

    // A new device starts with empty name, host and password.
    await saveButton(wrapper)!.trigger('click')
    await flushPromises()

    const invalid = wrapper.findAll('.is-invalid')
    expect(invalid.length).toBeGreaterThan(0)
    expect(wrapper.text()).toContain(i18n.global.t('common.fixFields'))
    expect(wrapper.text()).toContain(i18n.global.t('common.required'))
  })

  it('asks for the connection test once the fields are filled', async () => {
    const wrapper = mountForm()
    await flushPromises()

    await wrapper.find('#df-name').setValue('gw-1')
    await wrapper.find('#df-host').setValue('192.0.2.10')
    await wrapper.find('#df-user').setValue('admin')
    await wrapper.find('#df-pass').setValue('Some-Password-1')
    await saveButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(wrapper.findAll('.is-invalid')).toHaveLength(0)
    expect(wrapper.text()).toContain(i18n.global.t('devices.testRequired'))
  })

  it('offers an explicit way to record an unreachable router', async () => {
    const wrapper = mountForm()
    await flushPromises()

    await wrapper.find('#df-name').setValue('gw-1')
    await wrapper.find('#df-host').setValue('192.0.2.10')
    await wrapper.find('#df-user').setValue('admin')
    await wrapper.find('#df-pass').setValue('Some-Password-1')

    const unverified = wrapper
      .findAll('input[type="checkbox"]')
      .find((box) => box.element.parentElement?.textContent?.includes(i18n.global.t('devices.saveUnverified')))
    expect(unverified).toBeDefined()
    await unverified!.setValue(true)
    await flushPromises()

    expect(wrapper.text()).toContain(i18n.global.t('devices.saveUnverifiedHint'))
  })
})

it('restores the new device draft after remounting without restoring the password', async () => {
  localStorage.clear()
  const form = mountForm()
  await form.get('#df-name').setValue('remote-branch')
  await form.get('#df-pass').setValue('secret-example')
  form.unmount()
  const restored = mountForm()
  expect((restored.get('#df-name').element as HTMLInputElement).value).toBe('remote-branch')
  expect((restored.get('#df-pass').element as HTMLInputElement).value).toBe('')
  expect(localStorage.getItem('ashtik.new-device.v1')).not.toContain('secret-example')
})
