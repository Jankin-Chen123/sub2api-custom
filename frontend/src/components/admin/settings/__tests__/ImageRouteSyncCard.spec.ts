import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ImageRouteSyncCard from '../ImageRouteSyncCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), sync: vi.fn(), success: vi.fn() }))
vi.mock('@/api', () => ({ adminAPI: { settings: { getImageRoutes: mocks.get, syncImageRoutes: mocks.sync } } }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: mocks.success }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const account = { name: 'Test account', account_id: 9, bound: false, models: [] }
const bound = { ...account, bound: true, user_id: 123, models: [{ model: 'gpt-image-2', channels: [{ channel: 'native' }] }] }
const mountCard = () => mount(ImageRouteSyncCard, { props: { active: true }, global: { stubs: { Select: true } } })

describe('Cangyuan route synchronization', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.get.mockResolvedValue([account])
  })

  it('binds only on request and never pre-fills the saved credential', async () => {
    const wrapper = mountCard()
    await flushPromises()
    await wrapper.get('input[inputmode=numeric]').setValue('123')
    await wrapper.get('input[type=password]').setValue('test-access')
    expect(mocks.sync).not.toHaveBeenCalled()
    mocks.get.mockResolvedValue([bound])
    await wrapper.get('fieldset button').trigger('click')
    await flushPromises()
    expect(mocks.sync).toHaveBeenCalledWith(9, 123, 'test-access')
    expect(wrapper.text()).toContain('imageWorkbench.form.channels.native')
    expect(wrapper.emitted('synced')).toHaveLength(1)
    await wrapper.get('button.text-sm').trigger('click')
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    expect((wrapper.get('input[inputmode=numeric]').element as HTMLInputElement).value).toBe('123')
    await wrapper.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(mocks.sync).toHaveBeenLastCalledWith(9, undefined, undefined)
  })

  it('shows read-only sources and warns when using the last good price catalog', async () => {
    const source = { model: 'gpt-image-2', code: 'ID8', channel: 'native', supported: true }
    mocks.get.mockResolvedValue([{ ...bound, sources: [source], next: 1900000000, changes: ['ID4 → ID8'], price_stale: true }])
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.text()).toContain('imageRoutes.next')
    expect(wrapper.text()).toContain('ID4 → ID8')
    expect(wrapper.get('details').text()).toContain('ID8')
    expect(wrapper.find('details input, details button').exists()).toBe(false)
    expect(wrapper.text()).toContain('imageRoutes.stale')
    await wrapper.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(mocks.sync).toHaveBeenCalledOnce()
    expect(mocks.success).not.toHaveBeenCalled()
    expect(wrapper.emitted('synced')).toHaveLength(1)
    wrapper.unmount()
  })

  it('clears rejected credentials and only displays a known error', async () => {
    mocks.sync.mockRejectedValue({ message: 'cangyuan_key_mismatch' })
    const wrapper = mountCard()
    await flushPromises()
    await wrapper.get('input[inputmode=numeric]').setValue('123')
    await wrapper.get('input[type=password]').setValue('test-access')
    await wrapper.get('fieldset button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('cangyuan_key_mismatch')
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    expect(wrapper.emitted('synced')).toBeUndefined()
  })
})
