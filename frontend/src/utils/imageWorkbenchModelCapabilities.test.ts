import { describe, expect, it } from 'vitest'
import { isImageWorkbenchQuality, resolveImageChannel } from './imageWorkbenchModelCapabilities'
import type { ImageModelOptions } from '@/api'

describe('image channel capabilities', () => {
  const models: ImageModelOptions[] = [{ model: 'gpt-image-9-new', channels: [
    { channel: 'native', references: true, mask: false, qualities: ['high'], ratios: ['1:1'], resolutions: ['1K'] }
  ] }]
  it('exposes only the channels and options supplied by the server', () => {
    expect(resolveImageChannel(models, 'gpt-image-9-new', 'native')?.qualities).toEqual(['high'])
    expect(resolveImageChannel(models, 'gpt-image-9-new', 'web')).toBeUndefined()
    expect(resolveImageChannel(models, 'gpt-image-2', 'native')).toBeUndefined()
    expect(isImageWorkbenchQuality('auto')).toBe(false)
    expect(isImageWorkbenchQuality('max')).toBe(true)
  })
})
