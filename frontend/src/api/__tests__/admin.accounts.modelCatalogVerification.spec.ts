import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { AccountModelCatalogVerification } from '@/types'

const { get, post } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn()
}))

vi.mock('@/api/client', () => ({
  apiClient: { get, post }
}))

import { getById, verifyUpstreamModelCatalog } from '@/api/admin/accounts'

const verification: AccountModelCatalogVerification = {
  state: 'verified',
  checked_at: '2026-12-15T04:00:00Z',
  mappings: [
    { requested_model: 'friendly-model', upstream_model: 'upstream-model', status: 'listed' }
  ],
  model_cooldowns: [],
  recovered_models: []
}

describe('admin account model catalog verification API', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
  })

  it('preserves the optional summary on account details', async () => {
    const account = { id: 12, model_catalog_verification: verification }
    get.mockResolvedValueOnce({ data: account })
    get.mockResolvedValueOnce({ data: { id: 13 } })

    await expect(getById(12)).resolves.toEqual(account)
    expect(get).toHaveBeenCalledWith('/admin/accounts/12')
    await expect(getById(13)).resolves.not.toHaveProperty('model_catalog_verification')
  })

  it('posts to the saved account without credentials or mapping data', async () => {
    post.mockResolvedValueOnce({ data: verification })
    const { signal } = new AbortController()

    await expect(verifyUpstreamModelCatalog(12, signal)).resolves.toEqual(verification)
    expect(post).toHaveBeenCalledOnce()
    expect(post).toHaveBeenCalledWith('/admin/accounts/12/models/verify-upstream', undefined, { signal })
  })
})
