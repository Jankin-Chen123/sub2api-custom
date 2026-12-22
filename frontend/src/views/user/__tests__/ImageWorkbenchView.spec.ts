import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ImageWorkbenchView from '../ImageWorkbenchView.vue'

const listModels = vi.hoisted(() => vi.fn())
const listJobs = vi.hoisted(() => vi.fn())
const createJob = vi.hoisted(() => vi.fn())
const estimateCost = vi.hoisted(() => vi.fn())
const getJob = vi.hoisted(() => vi.fn())
const getContent = vi.hoisted(() => vi.fn())
const renameJob = vi.hoisted(() => vi.fn())
const deleteJob = vi.hoisted(() => vi.fn())
const showError = vi.hoisted(() => vi.fn())
const showSuccess = vi.hoisted(() => vi.fn())
const getCachedImageWorkbenchBlob = vi.hoisted(() => vi.fn())
const listCachedImageWorkbenchEntries = vi.hoisted(() => vi.fn())
const putCachedImageWorkbenchBlob = vi.hoisted(() => vi.fn())
const deleteCachedImageWorkbenchEntry = vi.hoisted(() => vi.fn())
const loadImageWorkbenchDraft = vi.hoisted(() => vi.fn())
const saveImageWorkbenchDraft = vi.hoisted(() => vi.fn())
const clearImageWorkbenchDraft = vi.hoisted(() => vi.fn())

vi.mock('@/api', () => ({
  imageWorkbenchAPI: { listModels, createJob, estimateCost, listJobs, getJob, getContent, renameJob, deleteJob }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showSuccess })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 42 } })
}))

vi.mock('@/utils/imageWorkbenchCache', () => ({
  getCachedImageWorkbenchBlob,
  listCachedImageWorkbenchEntries,
  putCachedImageWorkbenchBlob,
  deleteCachedImageWorkbenchEntry
}))

vi.mock('@/utils/imageWorkbenchDraft', () => ({
  loadImageWorkbenchDraft,
  saveImageWorkbenchDraft,
  clearImageWorkbenchDraft
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${String(values.time || values.value || values.count || '')}` : key,
      locale: { value: 'zh-CN' }
    })
  }
})

const models = ['gpt-image-2', 'gpt-image-2.6-sunburst'].map(model => ({
  model, channels: [
    { channel: 'web', references: true, mask: true },
    { channel: 'upscale', references: true, mask: true, qualities: ['medium', 'high'], ratios: ['1:1'], resolutions: ['1K','2K','4K'] },
    { channel: 'native', references: true, mask: true, qualities: ['low', 'medium', 'high', 'xhigh', 'max'], ratios: ['1:1','21:9','16:9'], resolutions: ['1K','2K','4K'] }
  ]
}))

const completedJob = {
  id: 'imgjob_completed',
  name: 'a mountain lake at sunset',
  status: 'completed',
  operation: 'generation',
  model: 'gpt-image-2-1k',
  requested_size: '1024x1024',
  actual_size: '1024x1024',
  quality: 'high',
  estimated_cost: 0.01,
  settled_cost: 0.01,
  created_at: '2026-08-04T00:00:00.000Z',
  updated_at: '2026-08-04T00:00:00.000Z'
} as const

async function mountWorkbench(jobs: unknown[] = [], createdJob: unknown = { ...completedJob, id: 'imgjob_created' }) {
  listJobs.mockResolvedValue({ data: jobs, limit: 30, offset: 0 })
  getJob.mockResolvedValue(jobs[0])
  estimateCost.mockResolvedValue({ model: 'gpt-image-2-1k', size_tier: '1K', base_cost: 0.01, rate_multiplier: 1, estimated_cost: 0.01 })
  createJob.mockResolvedValue(createdJob)

  const wrapper = mount(ImageWorkbenchView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        teleport: true,
        CraftIcon: true,
        CraftSparks: true,
        JournalBannerSticker: true,
        Icon: true
      }
    }
  })
  await flushPromises()
  return wrapper
}

async function chooseOption(wrapper: Awaited<ReturnType<typeof mountWorkbench>>, field: string, label: string) {
  const select = wrapper.get(`[data-testid="image-${field}-select"]`)
  await select.get('button').trigger('click')
  const option = select.findAll('[role="option"]').find(item => item.text() === label)
  expect(option, `Missing ${field} option ${label}`).toBeDefined()
  await option!.trigger('click')
}

function setInputFiles(input: HTMLInputElement, files: File[]) {
  Object.defineProperty(input, 'files', { configurable: true, value: files })
}

describe('ImageWorkbenchView', () => {
  beforeEach(() => {
    vi.useRealTimers()
    listModels.mockReset().mockResolvedValue(models)
    listJobs.mockReset()
    createJob.mockReset()
    estimateCost.mockReset()
    getJob.mockReset()
    getContent.mockReset()
    renameJob.mockReset()
    deleteJob.mockReset()
    showError.mockReset()
    showSuccess.mockReset()
    getCachedImageWorkbenchBlob.mockReset()
    listCachedImageWorkbenchEntries.mockReset()
    putCachedImageWorkbenchBlob.mockReset()
    deleteCachedImageWorkbenchEntry.mockReset()
    loadImageWorkbenchDraft.mockReset()
    saveImageWorkbenchDraft.mockReset()
    clearImageWorkbenchDraft.mockReset()
    getCachedImageWorkbenchBlob.mockResolvedValue(null)
    listCachedImageWorkbenchEntries.mockResolvedValue([])
    putCachedImageWorkbenchBlob.mockResolvedValue(undefined)
    deleteCachedImageWorkbenchEntry.mockResolvedValue(undefined)
    deleteJob.mockResolvedValue(undefined)
    loadImageWorkbenchDraft.mockResolvedValue(null)
    saveImageWorkbenchDraft.mockResolvedValue(undefined)
    clearImageWorkbenchDraft.mockResolvedValue(undefined)
  })

  it('uses supplier presets, dropping native parameters when switching to web', async () => {
    listModels.mockResolvedValueOnce([{ ...models[0], channels: [models[0].channels[0], {
      ...models[0].channels[2], max_references: 2,
      presets: [{ label: '2K', size: '2048x1152' }], formats: ['png', 'jpeg', 'webp'], transparent: true,
      pixel_limits: { max_1k: 1000000, max_2k: 4500000 }
    }] }])
    const wrapper = await mountWorkbench()
    const vm = wrapper.vm as any
    expect(vm.form.channel).toBe('web')
    vm.form.channel = 'native'
    await flushPromises()
    expect(vm.maxReferences).toBe(2)
    expect(wrapper.find('[data-testid=image-size-1K]').exists()).toBe(false)
    expect(wrapper.get('[data-testid=image-size-2K]').attributes('aria-pressed')).toBe('true')
    await wrapper.get('[data-testid=image-size-2K]').trigger('click')
    vm.form.outputFormat = 'webp'
    vm.form.transparent = true
    await flushPromises()
    expect(vm.quoteRequest).toMatchObject({ size: '2048x1152', output_format: 'webp', background: 'transparent' })
    vm.form.outputFormat = 'jpeg'
    await flushPromises()
    expect(vm.quoteRequest.background).toBeUndefined()
    vm.form.channel = 'web'
    await flushPromises()
    expect(vm.quoteRequest).toEqual({ model: 'gpt-image-2', channel: 'web' })
    wrapper.unmount()
  })

  it('refreshes the route list without silently replacing a withdrawn channel', async () => {
    vi.useFakeTimers()
    listModels.mockResolvedValueOnce([{ ...models[0], channels: [models[0].channels[2]] }])
    const wrapper = await mountWorkbench()
    try {
      const vm = wrapper.vm as any
      expect(vm.form.channel).toBe('native')
      listModels.mockResolvedValue([{ ...models[0], channels: [models[0].channels[0]] }])
      await vi.advanceTimersByTimeAsync(60_000)
      expect(listModels).toHaveBeenCalledTimes(1)
      window.dispatchEvent(new StorageEvent('storage', { key: 'sub2api:image-routes-updated' }))
      await flushPromises()
      expect(vm.form.channel).toBe('native')
      expect(vm.selectedChannel).toBeUndefined()
      expect(vm.costEstimate).toBeNull()
      expect(wrapper.text()).toContain('imageWorkbench.form.routeChanged')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('restores the workbench draft, including uploaded reference images, for the current tab session', async () => {
    const referenceDataURL = 'data:image/png;base64,aW1hZ2U='
    loadImageWorkbenchDraft.mockResolvedValue({
      form: {
        apiKeyId: 999,
        model: 'gpt-image-2-2k',
        quality: 'high',
        size: '1536x1024',
        aspectRatio: '3:2',
        width: 1536,
        height: 1024,
        prompt: 'a red fox in snow',
        referenceUrls: 'https://example.com/reference.png'
      },
      referenceUrlInput: 'https://example.com/next.png',
      references: [{
        name: 'reference.png',
        type: 'image/png',
        lastModified: 123,
        dataURL: referenceDataURL,
        isFile: true
      }]
    })

    const wrapper = await mountWorkbench()
    const vm = wrapper.vm as any

    expect(loadImageWorkbenchDraft).toHaveBeenCalledWith(42)
    expect(vm.form.model).toBe('gpt-image-2')
    expect(vm.form.quality).toBe('high')
    expect(vm.form.width).toBe(1536)
    expect(vm.form.height).toBe(1024)
    expect(vm.form.prompt).toBe('a red fox in snow')
    expect(vm.form.referenceUrls).toBe('https://example.com/reference.png')
    expect(vm.referenceUrlInput).toBe('https://example.com/next.png')
    expect(vm.referenceDataURLs).toEqual([referenceDataURL])
    expect(vm.referenceFiles[0].name).toBe('reference.png')
    wrapper.unmount()
  })

  it('ignores a stale draft key and estimates using the signed-in session', async () => {
    loadImageWorkbenchDraft.mockResolvedValue({
      form: {
        apiKeyId: 999,
        model: 'gpt-image-2-1k',
        quality: 'auto',
        size: '1024x1024',
        aspectRatio: '',
        width: 1024,
        height: 1024,
        prompt: '',
        referenceUrls: ''
      },
      referenceUrlInput: '',
      references: []
    })

    const wrapper = await mountWorkbench()

    expect(estimateCost).toHaveBeenCalledWith({ model: 'gpt-image-2', channel: 'web' })
    wrapper.unmount()
  })

  it('matches quality, ratio, and pixel controls to the selected model profile', async () => {
    const wrapper = await mountWorkbench()
    expect(wrapper.find('[data-testid="image-quality-select"]').exists()).toBe(false)
    await chooseOption(wrapper, 'channel', 'imageWorkbench.form.channels.native')
    const quality = wrapper.find('[data-testid="image-quality-select"]')

    await quality.get('button').trigger('click')
    const listbox = quality.get('[role="listbox"]')
    expect(listbox.findAll('[role="option"]').map(option => option.text())).toEqual(
      ['low', 'medium', 'high', 'xhigh', 'max'].map(value => 'imageWorkbench.form.qualityOptions.' + value)
    )
    expect(listbox.get('[aria-selected="true"]').text()).toBe('imageWorkbench.form.qualityOptions.medium')
    await listbox.trigger('keydown', { key: 'Escape' })
    expect(quality.get('button').attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-testid="image-ratio-unspecified"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="image-ratio-21-9"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="image-ratio-5-4"]').exists()).toBe(false)
    expect(wrapper.find('input[type="range"]').attributes('max')).toBe('3840')

    await chooseOption(wrapper, 'model', 'gpt-image-2.6-sunburst')
    await wrapper.get('[data-testid="image-size-4K"]').trigger('click')
    await wrapper.get('[data-testid="image-ratio-16-9"]').trigger('click')
    await chooseOption(wrapper, 'quality', 'imageWorkbench.form.qualityOptions.max')
    await flushPromises()
    expect(estimateCost).toHaveBeenLastCalledWith({ model: 'gpt-image-2.6-sunburst', size: '3840x2160', channel: 'native', quality: 'max' })
    await wrapper.get('textarea').setValue('a lake')
    await wrapper.get('textarea').trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({
      model: 'gpt-image-2.6-sunburst', size: '3840x2160', quality: 'max'
    }))
    expect((wrapper.vm as any).selectedModelMaxPixels).toBe(8_294_400)
    expect(wrapper.find('input[type="range"]').attributes('max')).toBe('3840')
    expect((wrapper.vm as any).form.size).toBe('3840x2160')
    wrapper.unmount()
  })

  it('debounces draft persistence while the user edits form fields and references', async () => {
    vi.useFakeTimers()
    const wrapper = await mountWorkbench()
    const vm = wrapper.vm as any
    const referenceDataURL = 'data:image/png;base64,aW1hZ2U='

    vm.form.prompt = 'a quiet lake'
    vm.form.width = 1536
    vm.referenceUrlInput = 'https://example.com/reference.png'
    vm.referenceDataURLs.push(referenceDataURL)
    vm.referenceFiles.push(new File(['image'], 'reference.png', { type: 'image/png' }))
    await vi.advanceTimersByTimeAsync(300)

    expect(saveImageWorkbenchDraft).toHaveBeenCalledWith(42, expect.objectContaining({
      form: expect.objectContaining({ prompt: 'a quiet lake', width: 1536 }),
      referenceUrlInput: 'https://example.com/reference.png',
      references: [expect.objectContaining({ name: 'reference.png', dataURL: referenceDataURL, isFile: true })]
    }))
    wrapper.unmount()
  })

  it('opens directly on model and channel and keeps the catalog on reset', async () => {
    const wrapper = await mountWorkbench()
    expect(listModels.mock.calls).toEqual([[]])
    expect(wrapper.find('form select').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('imageWorkbench.form.apiKey')
    expect(wrapper.get('form .select-trigger').attributes('id')).toBe('studio-model')
    await chooseOption(wrapper, 'channel', 'imageWorkbench.form.channels.native')
    await wrapper.get('form button').trigger('click')
    await flushPromises()
    expect(listModels).toHaveBeenCalledTimes(1)
    expect(estimateCost).toHaveBeenLastCalledWith({ model: 'gpt-image-2', channel: 'web' })
    wrapper.unmount()
  })

  it('keeps history available and stops estimates and submission when loading models fails', async () => {
    listModels.mockRejectedValueOnce(new Error('offline'))
    const wrapper = await mountWorkbench([completedJob])
    expect(wrapper.text()).toContain('imageWorkbench.errors.loadModels')
    expect(wrapper.text()).toContain(completedJob.name)
    await wrapper.get('textarea').setValue('test')
    await wrapper.get('textarea').trigger('keydown', { key: 'Enter', ctrlKey: true })
    expect(estimateCost).not.toHaveBeenCalled()
    expect(createJob).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="retry-workbench"]').trigger('click')
    await flushPromises()
    expect(estimateCost).toHaveBeenCalledWith({ model: 'gpt-image-2', channel: 'web' })
    wrapper.unmount()
  })

  it('keeps failed jobs and completed images together and switches the canvas', async () => {
    const failed = { ...completedJob, id: 'failed', status: 'failed', error: { message: 'Test failure' } }
    const wrapper = await mountWorkbench([failed, completedJob])
    expect(wrapper.findAll('[data-testid="library-item"]')).toHaveLength(2)
    await wrapper.get('[data-testid="select-failed"]').trigger('click')
    expect(wrapper.get('[data-testid="preview-canvas"]').text()).toContain('Test failure')
    await wrapper.get('[data-testid="select-imgjob_completed"]').trigger('click')
    expect((wrapper.vm as any).selectedJobId).toBe(completedJob.id)
    expect(wrapper.get('[data-testid="select-imgjob_completed"]').attributes('aria-pressed')).toBe('true')
    wrapper.unmount()
  })

  it('shows a canvas before any task and switches to the submitted task dimensions', async () => {
    const queuedJob = {
      ...completedJob,
      id: 'imgjob_queued',
      status: 'queued',
      requested_size: '1024x768',
      actual_size: ''
    }
    const wrapper = await mountWorkbench([], queuedJob)

    expect(wrapper.find('[data-testid="preview-canvas"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="preview-canvas"]').text()).toContain('1024x1024')

    ;(wrapper.vm as any).form.width = 1024
    ;(wrapper.vm as any).form.height = 768
    await chooseOption(wrapper, 'channel', 'imageWorkbench.form.channels.native')
    await flushPromises()
    ;(wrapper.vm as any).form.prompt = 'a bird on a branch'
    await (wrapper.vm as any).submitJob()
    await flushPromises()

    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({ size: '1024x768' }))
    expect(wrapper.find('[data-testid="preview-canvas"]').text()).toContain('1024x768')
    expect(wrapper.find('[data-testid="preview-canvas"]').text()).toContain('imageWorkbench.status.queued')
    wrapper.unmount()
  })

  it('uses the prompt-backed artwork name and shows resolution and quality in a single library card', async () => {
    const wrapper = await mountWorkbench([completedJob])

    expect(wrapper.findAll('[data-testid="library-item"]')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('imageWorkbench.preview.batchTitle')
    expect(wrapper.text()).toContain('a mountain lake at sunset')
    await wrapper.get('[data-testid="details-imgjob_completed"]').trigger('click')
    expect(wrapper.find('[data-testid="library-metadata-imgjob_completed"]').text()).toContain('1K')
    expect(wrapper.find('[data-testid="library-metadata-imgjob_completed"]').text()).toContain('imageWorkbench.form.qualityOptions.high')
    wrapper.unmount()
  })

  it('does not use the resolution or model as the title of a legacy unnamed artwork', async () => {
    const unnamedJob = { ...completedJob, name: undefined, model: 'gpt-image-2-4k' as const }
    const wrapper = await mountWorkbench([unnamedJob])

    expect((wrapper.vm as any).jobDisplayName(unnamedJob)).toBe('imageWorkbench.library.untitled')
    expect((wrapper.vm as any).jobDisplayName(unnamedJob)).not.toContain('4K')
    wrapper.unmount()
  })

  it('submits from the prompt with Ctrl/⌘ + Enter and does not send a key', async () => {
    const wrapper = await mountWorkbench()
    const prompt = wrapper.find('textarea')
    await chooseOption(wrapper, 'channel', 'imageWorkbench.form.channels.upscale')
    await wrapper.get('[data-testid="image-size-4K"]').trigger('click')
    await chooseOption(wrapper, 'channel', 'imageWorkbench.form.channels.web')
    await flushPromises()
    await prompt.setValue('a dog under a blue sky')
    await prompt.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()

    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({
      model: 'gpt-image-2',
      prompt: 'a dog under a blue sky',
      operation: 'generation'
    }))
    expect(createJob.mock.calls[0][0]).not.toHaveProperty('api_key_id')
    expect(createJob.mock.calls[0][0].channel).toBe('web')
    expect(createJob.mock.calls[0][0]).not.toHaveProperty('size')
    expect(createJob.mock.calls[0][0]).not.toHaveProperty('quality')
    expect(showSuccess).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('accepts nine reference images added in batches and rejects a tenth reference', async () => {
    const wrapper = await mountWorkbench()
    const referenceInput = wrapper.find('input[type="file"]')
    const input = referenceInput.element as HTMLInputElement
    const vm = wrapper.vm as any
    const files = Array.from({ length: 9 }, (_, index) =>
      new File([`image-${index}`], `${index}.png`, { type: 'image/png' })
    )

    setInputFiles(input, files.slice(0, 5))
    await referenceInput.trigger('change')
    await vi.waitFor(() => expect(vm.referenceDataURLs).toHaveLength(5))
    setInputFiles(input, files.slice(5))
    await referenceInput.trigger('change')
    await vi.waitFor(() => expect(vm.referenceDataURLs).toHaveLength(9))
    expect(vm.referenceCount).toBe(9)
    expect(showError).not.toHaveBeenCalled()

    vm.referenceUrlInput = 'https://example.com/tenth.png'
    await vm.importReferenceUrl()
    expect(showError).toHaveBeenCalledWith('imageWorkbench.errors.tooManyReferences:9')
    expect(vm.form.referenceUrls).toBe('')
    vm.form.prompt = 'combine the reference images'
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(createJob.mock.calls[0][0].images).toHaveLength(9)
    wrapper.unmount()
  })

  it('counts editor images, URLs, and uploaded files toward the same nine-image limit', async () => {
    const wrapper = await mountWorkbench()
    const vm = wrapper.vm as any
    vm.referenceDataURLs = ['data:image/png;base64,aW1hZ2U=']
    vm.form.referenceUrls = 'https://example.com/reference.png'
    const referenceInput = wrapper.find('input[type="file"]')
    setInputFiles(referenceInput.element as HTMLInputElement, Array.from({ length: 7 }, (_, index) =>
      new File(['image'], `${index}.png`, { type: 'image/png' })
    ))
    await referenceInput.trigger('change')
    await vi.waitFor(() => expect(vm.referenceDataURLs).toHaveLength(8))
    expect(vm.referenceCount).toBe(9)
    expect(showError).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps references consistent when two batches finish reading concurrently', async () => {
    const wrapper = await mountWorkbench()
    const vm = wrapper.vm as any
    const uploads = Array.from({ length: 2 }, (_, batch) => {
      const input = document.createElement('input')
      setInputFiles(input, Array.from({ length: 6 }, (_, index) =>
        new File(['image'], `${batch}-${index}.png`, { type: 'image/png' })
      ))
      return vm.onReferenceFiles({ target: input })
    })
    await Promise.all(uploads)
    expect(vm.referenceDataURLs).toHaveLength(6)
    expect(vm.referenceFiles).toHaveLength(6)
    expect(vm.referenceCount).toBe(6)
    expect(showError).toHaveBeenCalledWith('imageWorkbench.errors.tooManyReferences:9')
    wrapper.unmount()
  })

  it('rejects non-image and excessive reference uploads before reading them', async () => {
    const wrapper = await mountWorkbench()
    const referenceInput = wrapper.findAll('input[type="file"]')[0]!
    const input = referenceInput.element as HTMLInputElement
    setInputFiles(input, [new File(['notes'], 'notes.txt', { type: 'text/plain' })])
    await referenceInput.trigger('change')
    expect(showError).toHaveBeenCalledWith('imageWorkbench.errors.invalidReferenceType')

    showError.mockReset()
    setInputFiles(input, Array.from({ length: 10 }, (_, index) => new File(['x'], `${index}.png`, { type: 'image/png' })))
    await referenceInput.trigger('change')
    expect(showError).toHaveBeenCalledWith('imageWorkbench.errors.tooManyReferences:9')
    wrapper.unmount()
  })

  it('keeps the responsive layout hooks and reports a preview failure', async () => {
    getContent.mockRejectedValue(new Error('not found'))
    const wrapper = await mountWorkbench([completedJob])

    await flushPromises()
    expect(wrapper.find('.studio-grid').exists()).toBe(true)
    expect(wrapper.find('[data-testid="reference-toggle"]').exists()).toBe(true)
    expect(showError).toHaveBeenCalledWith('not found')
    wrapper.unmount()
  })

  it('shows a live sync wait time for pending jobs and freezes it after completion', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-08-04T00:00:05.000Z'))
    const pendingJob = {
      ...completedJob,
      id: 'imgjob_pending',
      status: 'in_progress',
      created_at: '2026-08-04T00:00:00.000Z',
      updated_at: '2026-08-04T00:00:00.000Z'
    } as const
    getJob.mockResolvedValue(pendingJob)
    const wrapper = await mountWorkbench([pendingJob])

    await wrapper.get('[data-testid="details-imgjob_pending"]').trigger('click')
    expect(wrapper.text()).toContain('imageWorkbench.preview.syncWait:00:05')
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('imageWorkbench.preview.syncWait:00:07')

    const completed = { ...pendingJob, status: 'completed', updated_at: '2026-08-04T00:00:08.000Z' } as const
    getJob.mockResolvedValue(completed)
    await (wrapper.vm as any).refreshPendingJobs()
    expect(wrapper.text()).toContain('imageWorkbench.preview.syncWait:00:08')
    expect(wrapper.findAll('[data-testid="library-item"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="rename-work-imgjob_pending"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('stores the first authenticated image response and reuses it for previews and downloads', async () => {
    const imageBlob = new Blob(['image-bytes'], { type: 'image/png' })
    getContent.mockResolvedValue(imageBlob)
    const createObjectURL = vi.fn(() => 'blob:preview')
    const revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeObjectURL })
    const wrapper = await mountWorkbench([completedJob])

    expect(getContent).toHaveBeenCalledTimes(1)
    expect(putCachedImageWorkbenchBlob).toHaveBeenCalledWith(42, completedJob, imageBlob)
    await (wrapper.vm as any).loadPreview(completedJob)
    await (wrapper.vm as any).downloadResult(completedJob)

    expect(getContent).toHaveBeenCalledTimes(1)
    expect(createObjectURL).toHaveBeenCalledTimes(2)
    expect(revokeObjectURL).toHaveBeenCalled()
    expect(click).toHaveBeenCalled()
    wrapper.unmount()
    click.mockRestore()
    delete (URL as typeof URL & { createObjectURL?: typeof createObjectURL }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: typeof revokeObjectURL }).revokeObjectURL
  })

  it('restores cached library images after reopening and downloads without fetching image content again', async () => {
    const cachedBlob = new Blob(['persisted-image'], { type: 'image/png' })
    listCachedImageWorkbenchEntries.mockResolvedValue([{ job: completedJob, blob: cachedBlob }])
    getCachedImageWorkbenchBlob.mockResolvedValue(cachedBlob)
    const createObjectURL = vi.fn(() => 'blob:cached-preview')
    const revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURL })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeObjectURL })

    const wrapper = await mountWorkbench([completedJob])
    await (wrapper.vm as any).downloadResult(completedJob)

    expect(listCachedImageWorkbenchEntries).toHaveBeenCalledWith(42)
    expect(getContent).not.toHaveBeenCalled()
    expect(putCachedImageWorkbenchBlob).not.toHaveBeenCalled()
    expect(click).toHaveBeenCalled()
    wrapper.unmount()
    click.mockRestore()
    delete (URL as typeof URL & { createObjectURL?: typeof createObjectURL }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: typeof revokeObjectURL }).revokeObjectURL
  })

  it('submits editor reference images and masks as PNG data URLs', async () => {
    const pngDataURL = 'data:image/png;base64,cG5n'
    const drawImage = vi.fn()
    const closeBitmap = vi.fn()
    const maskCompositeOperations: string[] = []
    const canvasContext = {
      drawImage,
      clearRect: vi.fn(),
      fillRect: vi.fn(),
      save: vi.fn(),
      restore: vi.fn(),
      fillStyle: '',
      get globalCompositeOperation() { return maskCompositeOperations.at(-1) || 'source-over' },
      set globalCompositeOperation(value: string) { maskCompositeOperations.push(value) }
    }
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(canvasContext as unknown as CanvasRenderingContext2D)
    const toDataURL = vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue(pngDataURL)
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue({ width: 1024, height: 1024, close: closeBitmap }))
    getContent.mockResolvedValue(new Blob(['image-bytes'], { type: 'image/jpeg' }))
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:preview') })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })

    const wrapper = await mountWorkbench([completedJob])
    await (wrapper.vm as any).openEditor(completedJob)
    ;(wrapper.vm as any).redrawBrushStrokes()
    ;(wrapper.vm as any).editor.prompt = 'add a flower'
    ;(wrapper.vm as any).editor.hasMarks = true
    await (wrapper.vm as any).submitEditFromEditor()

    expect(toDataURL).toHaveBeenCalledWith('image/png')
    expect(createJob).toHaveBeenCalledWith(expect.objectContaining({
      operation: 'edit',
      images: [pngDataURL],
      mask: pngDataURL
    }))
    expect(drawImage).toHaveBeenCalled()
    expect(closeBitmap).toHaveBeenCalled()
    expect(canvasContext.fillRect).toHaveBeenCalled()
    expect(maskCompositeOperations).toContain('destination-out')
    wrapper.unmount()
    getContext.mockRestore()
    toDataURL.mockRestore()
    vi.unstubAllGlobals()
    delete (URL as typeof URL & { createObjectURL?: () => string }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: () => void }).revokeObjectURL
  })

  it('edits long artwork names outside the thumbnail and respects IME and cancellation', async () => {
    const wrapper = await mountWorkbench([completedJob])
    await wrapper.get('[data-testid="details-imgjob_completed"]').trigger('click')
    await wrapper.get('[data-testid="rename-work-imgjob_completed"]').trigger('click')
    const dialog = wrapper.get('[role="dialog"][aria-modal="true"]')
    const field = dialog.get('textarea[data-testid="work-name-input"]')
    expect(wrapper.get('[data-testid="library-item"]').find('textarea').exists()).toBe(false)
    expect(field.attributes('maxlength')).toBe('80')
    expect((field.element as HTMLTextAreaElement).value).toBe(completedJob.name)
    await field.setValue('   ')
    expect(dialog.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await field.setValue('秋日草地上的金毛幼犬，逆光拍摄，横版封面')
    await field.trigger('keydown', { key: 'Enter', isComposing: true })
    expect(renameJob).not.toHaveBeenCalled()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(wrapper.find('[data-testid="work-name-input"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="library-item"]').text()).toContain(completedJob.name)
    wrapper.unmount()
  })

  it('renames a library artwork without duplicating it', async () => {
    const imageBlob = new Blob(['image-bytes'], { type: 'image/png' })
    getContent.mockResolvedValue(imageBlob)
    renameJob.mockResolvedValue({ ...completedJob, name: '蓝色知更鸟' })
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:preview') })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
    const wrapper = await mountWorkbench([completedJob])

    await wrapper.get('[data-testid="details-imgjob_completed"]').trigger('click')
    await wrapper.find('[data-testid="rename-work-imgjob_completed"]').trigger('click')
    await wrapper.find('[data-testid="work-name-input"]').setValue('蓝色知更鸟')
    await wrapper.find('[data-testid="work-name-input"]').element.closest('form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flushPromises()

    expect(renameJob).toHaveBeenCalledWith('imgjob_completed', '蓝色知更鸟')
    expect(wrapper.get('[data-testid=library-item]').text()).toContain('蓝色知更鸟')
    wrapper.unmount()
    delete (URL as typeof URL & { createObjectURL?: () => string }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: () => void }).revokeObjectURL
  })

  it('selects in place from the library and opens a large preview from the canvas', async () => {
    getContent.mockResolvedValue(new Blob(['image-bytes'], { type: 'image/png' }))
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:preview') })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
    const wrapper = await mountWorkbench([completedJob])

    await wrapper.get('[data-testid="select-imgjob_completed"]').trigger('click')
    expect(wrapper.find('[data-testid="artwork-preview"]').exists()).toBe(false)
    await wrapper.get('[data-testid="open-artwork"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="artwork-preview"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="artwork-preview"] img').attributes('src')).toBe('blob:preview')
    await wrapper.get('[data-testid="artwork-preview"]').trigger('keydown', { key: 'Escape' })
    await vi.waitFor(() => expect(wrapper.find('[data-testid="artwork-preview"]').exists()).toBe(false))
    expect((wrapper.vm as any).selectedJobId).toBe(completedJob.id)
    wrapper.unmount()
    delete (URL as typeof URL & { createObjectURL?: () => string }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: () => void }).revokeObjectURL
  })

  it('deletes a completed artwork from the unified library and clears its cache', async () => {
    getContent.mockResolvedValue(new Blob(['image-bytes'], { type: 'image/png' }))
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:preview') })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const wrapper = await mountWorkbench([completedJob])

    await wrapper.get('[data-testid="details-imgjob_completed"]').trigger('click')
    expect(wrapper.find('[data-testid="delete-library-imgjob_completed"]').exists()).toBe(true)
    await wrapper.find('[data-testid="delete-library-imgjob_completed"]').trigger('click')
    await flushPromises()

    expect(deleteJob).toHaveBeenCalledWith('imgjob_completed')
    expect(deleteCachedImageWorkbenchEntry).toHaveBeenCalledWith(42, 'imgjob_completed')
    expect(wrapper.find('[data-testid="delete-library-imgjob_completed"]').exists()).toBe(false)
    expect(showSuccess).toHaveBeenCalledWith('imageWorkbench.messages.deleted')
    wrapper.unmount()
    confirm.mockRestore()
    delete (URL as typeof URL & { createObjectURL?: () => string }).createObjectURL
    delete (URL as typeof URL & { revokeObjectURL?: () => void }).revokeObjectURL
  })

  it('deletes failed library jobs but keeps deletion disabled while a job is running', async () => {
    const failedJob = { ...completedJob, id: 'imgjob_failed', status: 'failed' as const }
    const runningJob = { ...completedJob, id: 'imgjob_running', status: 'in_progress' as const }
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const wrapper = await mountWorkbench([failedJob, runningJob])

    await wrapper.get('[data-testid="details-imgjob_running"]').trigger('click')
    expect(wrapper.get('[data-testid="delete-library-imgjob_running"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="details-imgjob_failed"]').trigger('click')
    await wrapper.find('[data-testid="delete-library-imgjob_failed"]').trigger('click')
    await flushPromises()

    expect(deleteJob).toHaveBeenCalledWith('imgjob_failed')
    expect(wrapper.find('[data-testid="delete-library-imgjob_failed"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="select-imgjob_running"]').exists()).toBe(true)
    wrapper.unmount()
    confirm.mockRestore()
  })
})
