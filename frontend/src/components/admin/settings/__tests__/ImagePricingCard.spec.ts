import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ImagePricingCard from '../ImagePricingCard.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(), update: vi.fn(), groups: vi.fn(), success: vi.fn(), error: vi.fn()
}))
vi.mock('@/api', () => ({
  adminAPI: {
    settings: { getImagePricing: mocks.get, updateImagePricing: mocks.update },
    groups: { getAllIncludingInactive: mocks.groups }
  }
}))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: mocks.success, showError: mocks.error }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const rows = [
  { key: 'gpt-image-2/web', channel: 'web', model: 'gpt-image-2', tier: '', cost: .01, automatic: .03 },
  { key: 'gpt-image-2/upscale', channel: 'upscale', model: 'gpt-image-2', tier: '', cost: .015, automatic: .036 },
  { key: 'gpt-image-9/native/4K/premium', channel: 'native', model: 'gpt-image-9', tier: '4K', premium: true, cost: .44, automatic: .528 }
]
const web = '[data-testid="price-gpt-image-2/web"]'
const save = '[data-testid="save-image-pricing"]'
const model = '[data-testid="price-model"]'
const group = '[data-testid="pricing-group-8"]'

beforeEach(() => {
  vi.clearAllMocks()
  mocks.groups.mockResolvedValue([{ id: 8, platform: 'openai', name: 'Test group' }, { id: 9, platform: 'gemini', name: 'Other' }])
  mocks.get.mockResolvedValue({ settings: { default_mode: 'system', group_modes: {}, prices: {} }, rows })
  mocks.update.mockImplementation(async settings => ({ settings, rows }))
})

describe('ImagePricingCard', () => {
  it('loads on demand, switches default and group modes, and persists final prices', async () => {
    const wrapper = mount(ImagePricingCard, { props: { active: false } })
    expect(mocks.get).not.toHaveBeenCalled()
    await wrapper.setProps({ active: true })
    await flushPromises()
    expect(wrapper.get(web).attributes('placeholder')).toBe('0.03')
    expect(wrapper.find('[data-testid="pricing-group-9"]').exists()).toBe(false)
    await wrapper.get('input[value="group"]').setValue()
    await wrapper.get(group).setValue('system')
    await wrapper.get(web).setValue('0.044')
    expect(wrapper.text()).toContain('$0.034')
    await wrapper.get(model).setValue('gpt-image-9')
    await wrapper.get('[data-testid="price-gpt-image-9/native/4K/premium"]').setValue('0.6')
    await wrapper.setProps({ active: false })
    await wrapper.setProps({ active: true })
    expect(mocks.get).toHaveBeenCalledTimes(1)
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith({
      default_mode: 'group', group_modes: { 8: 'system' },
      prices: { 'gpt-image-2/web': .044, 'gpt-image-9/native/4K/premium': .6 }
    })
    expect(mocks.success).toHaveBeenCalledOnce()
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get(group).setValue('')
    await wrapper.get('[data-testid="reset-price-model"]').trigger('click')
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenLastCalledWith({ default_mode: 'group', group_modes: {}, prices: { 'gpt-image-2/web': .044 } })
  })

  it('blocks undercost prices across models and keeps edits after a failed save', async () => {
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    await wrapper.get(web).setValue('0.009')
    await wrapper.get(model).setValue('gpt-image-9')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toContain('below')
    await wrapper.get(model).setValue('gpt-image-2')
    await wrapper.get(web).setValue('0.045')
    mocks.update.mockRejectedValueOnce(new Error('offline'))
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(mocks.error).toHaveBeenCalledOnce()
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    expect((wrapper.get(web).element as HTMLInputElement).value).toBe('0.045')
  })

  it('shows the range of actual supplier costs, automatic prices and margins', async () => {
    const variants = [{ cost: 0.01, automatic: 0.03 }, { cost: 0.02, automatic: 0.06 }]
    mocks.get.mockResolvedValueOnce({ settings: { default_mode: 'system', group_modes: {}, prices: {} },
      rows: [{ ...rows[0], ...variants[1], variants }] })
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    expect(wrapper.get(web).attributes('placeholder')).toBe('$0.03 – $0.06')
    expect(wrapper.text()).toContain('$0.01 – $0.02')
    expect(wrapper.text()).toContain('$0.02 – $0.04')
    await wrapper.get(web).setValue('0.05')
    expect(wrapper.text()).toContain('$0.03 – $0.04')
    await wrapper.get(web).setValue('0.015')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('updates cost after a route check without discarding a manual price draft', async () => {
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    await wrapper.get(web).setValue('0.04')
    mocks.get.mockResolvedValueOnce({ rows: [{ ...rows[0], cost: 0.05 }] })
    wrapper.vm.refresh()
    await flushPromises()
    expect((wrapper.get(web).element as HTMLInputElement).value).toBe('0.04')
    expect(wrapper.get(web).attributes('min')).toBe('0.05')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('imagePricing.unsaved')
    wrapper.unmount()
  })

  it('only discards edits for withdrawn channels with explicit confirmation', async () => {
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    await wrapper.get(web).setValue('0.04')
    await wrapper.get(group).setValue('group')
    mocks.get.mockResolvedValueOnce({ rows: rows.slice(1) })
    wrapper.vm.refresh()
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('gpt-image-2/web')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="discard-unavailable"]').trigger('click')
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith({ default_mode: 'system', group_modes: { 8: 'group' }, prices: {} })
    wrapper.unmount()
  })

  it('explains why there is no model selection after all channels are withdrawn', async () => {
    mocks.get.mockResolvedValueOnce({ settings: { default_mode: 'system', group_modes: {}, prices: {} }, rows: [] })
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    expect(wrapper.find(model).exists()).toBe(false)
    expect(wrapper.text()).toContain('imagePricing.empty')
    wrapper.unmount()
  })

  it('keeps existing group exceptions when the group list is unavailable', async () => {
    mocks.groups.mockRejectedValueOnce(new Error('offline'))
    mocks.get.mockResolvedValueOnce({ settings: { default_mode: 'system', group_modes: { 42: 'group' }, prices: {} }, rows })
    const wrapper = mount(ImagePricingCard, { props: { active: true } })
    await flushPromises()
    await wrapper.get(web).setValue('0.05')
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(expect.objectContaining({ group_modes: { 42: 'group' } }))
  })
})
