import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { getCodexPreview } from '@/api/imageWorkbench'
import CodexImagePreviewView from '../CodexImagePreviewView.vue'

const id = 'imgjob_1234567890abcdef1234567890abcdef'
const route = reactive({ params: { id } })
const original = new Blob(['original'], { type: 'image/png' })

vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/imageWorkbench', () => ({ getCodexPreview: vi.fn() }))

function render() {
  return mount(CodexImagePreviewView, { global: { stubs: { RouterLink: true } } })
}

describe('Codex private image preview', () => {
  beforeEach(() => {
    route.params.id = id
    vi.mocked(getCodexPreview).mockReset()
    vi.stubGlobal('URL', { createObjectURL: vi.fn(() => 'blob:test'), revokeObjectURL: vi.fn() })
  })

  afterEach(() => vi.unstubAllGlobals())

  it('shows the original, downloads it without a second request, releases it on unmount', async () => {
    vi.mocked(getCodexPreview).mockResolvedValue(original)
    const wrapper = render()
    await flushPromises()
    expect(getCodexPreview).toHaveBeenCalledWith(id, expect.any(AbortSignal))
    expect(wrapper.get('img').attributes('src')).toBe('blob:test')
    expect(wrapper.get('a[download]').attributes('href')).toBe('blob:test')
    expect(wrapper.get('a[download]').attributes('download')).toBe(id + '.png')
    expect(getCodexPreview).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:test')
  })

  it.each([404, 410])('handles expired or inaccessible results (%s) without offering generation', async (status) => {
    vi.mocked(getCodexPreview).mockRejectedValue({ status })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('imageWorkbench.codex.unavailable')
    expect(wrapper.find('a[download]').exists()).toBe(false)
    expect(wrapper.find('img').exists()).toBe(false)
    wrapper.unmount()
  })

  it('rejects malformed IDs before making a request', async () => {
    route.params.id = '../another/path'
    const wrapper = render()
    await flushPromises()
    expect(getCodexPreview).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('imageWorkbench.codex.unavailable')
    wrapper.unmount()
  })

  it('does not show a stale response after changing jobs', async () => {
    let finish!: (image: Blob) => void
    vi.mocked(getCodexPreview).mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockRejectedValueOnce({ status: 410 })
    const wrapper = render()
    route.params.id = 'imgjob_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
    await flushPromises()
    finish(original)
    await flushPromises()
    expect(vi.mocked(getCodexPreview).mock.calls[0][1]?.aborted).toBe(true)
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('imageWorkbench.codex.unavailable')
    wrapper.unmount()
  })

  it('offers a read-only retry on a non-image response', async () => {
    vi.mocked(getCodexPreview).mockResolvedValueOnce(new Blob(['error'], { type: 'text/html' })).mockResolvedValueOnce(original)
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('imageWorkbench.codex.failed')
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get('img').attributes('src')).toBe('blob:test')
    expect(getCodexPreview).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})
