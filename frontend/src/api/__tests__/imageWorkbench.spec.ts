import { beforeEach, describe, expect, it, vi } from 'vitest'
import { apiClient } from '../client'
import { createJob, estimateCost, getCodexPreview, listModels, renameJob } from '../imageWorkbench'

vi.mock('../client', () => ({
  apiClient: { get: vi.fn(), post: vi.fn(), patch: vi.fn() }
}))

describe('image workbench API', () => {
  beforeEach(() => {
    vi.mocked(apiClient.post).mockReset()
    vi.mocked(apiClient.patch).mockReset()
  })

  it('loads the signed-in user catalog without a key or group', async () => {
    const result = { models: [] }
    vi.mocked(apiClient.post).mockResolvedValue({ data: result })
    expect(await listModels()).toEqual(result.models)
    expect(apiClient.post).toHaveBeenCalledWith('/user/image-workbench/prepare')
  })

  it('reuses the caller-provided idempotency key', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ data: { id: 'imgjob_1' } })

    await createJob({
      operation: 'generation',
      model: 'gpt-image-2-2k',
      prompt: 'a dog'
    }, 'stable-submit-key')

    expect(apiClient.post).toHaveBeenCalledWith(
      '/user/image-workbench/jobs',
      expect.objectContaining({ model: 'gpt-image-2-2k' }),
      { headers: { 'Idempotency-Key': 'stable-submit-key' } }
    )
  })

  it('posts a read-only cost estimate without a submission key', async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ data: { estimated_cost: 0.08 } })

    await estimateCost({ model: 'gpt-image-2-4k' })

    expect(apiClient.post).toHaveBeenCalledWith('/user/image-workbench/estimate', {
      model: 'gpt-image-2-4k'
    })
  })

  it('reads an authenticated Codex result as a Blob without submitting a job', async () => {
    const signal = new AbortController().signal
    const blob = new Blob(['image'], { type: 'image/png' })
    vi.mocked(apiClient.get).mockResolvedValue({ data: blob })
    expect(await getCodexPreview('imgjob_1', signal)).toBe(blob)
    expect(apiClient.get).toHaveBeenCalledWith('/user/image-workbench/codex/imgjob_1/content', {
      responseType: 'blob', signal
    })
    expect(apiClient.post).not.toHaveBeenCalled()
  })

  it('renames an owned workbench job', async () => {
    vi.mocked(apiClient.patch).mockResolvedValue({ data: { id: 'imgjob_1', name: 'Blue bird' } })

    await renameJob('imgjob_1', 'Blue bird')

    expect(apiClient.patch).toHaveBeenCalledWith('/user/image-workbench/jobs/imgjob_1', { name: 'Blue bird' })
  })
})
