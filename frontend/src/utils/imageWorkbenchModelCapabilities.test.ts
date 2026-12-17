import { describe, expect, it } from 'vitest'
import {
  IMAGE_WORKBENCH_MODELS,
  imageWorkbenchModelCapabilities,
  isImageWorkbenchAspectRatioAllowed,
  isImageWorkbenchQualityAllowed
} from './imageWorkbenchModelCapabilities'

describe('image workbench model capabilities', () => {
  it('offers the base models independently of size', () => {
    expect(IMAGE_WORKBENCH_MODELS.map(model => model.value)).toEqual([
      'gpt-image-2', 'gpt-image-2.5-flare', 'gpt-image-2.5-sunburst',
      'gpt-image-2.6-flare', 'gpt-image-2.6-sunburst'
    ])
  })

  it.each(IMAGE_WORKBENCH_MODELS)('uses the documented controls for $value', model => {
    expect(model.qualities).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
    expect(model.qualities).not.toContain('auto')
    expect(model.aspectRatios).toEqual(['1:1', '16:9', '9:16', '3:2', '2:3', '4:3', '3:4', '21:9'])
    expect(isImageWorkbenchQualityAllowed(model.value, 'max')).toBe(true)
    expect(isImageWorkbenchQualityAllowed(model.value, 'auto')).toBe(false)
    expect(isImageWorkbenchAspectRatioAllowed(model.value, '21:9')).toBe(true)
    expect(isImageWorkbenchAspectRatioAllowed(model.value, '5:4')).toBe(false)
  })

  it.each(IMAGE_WORKBENCH_MODELS)('allows 4K for $value', model => {
    expect(imageWorkbenchModelCapabilities(model.value).maxPixels).toBe(8_294_400)
  })
})
