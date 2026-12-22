import type { ImageChannelOptions, ImageWorkbenchQuality, ImageModelOptions, ImageChannel } from '@/api'

export function isImageWorkbenchQuality(value: unknown): value is Exclude<ImageWorkbenchQuality, 'auto'> {
  return typeof value === 'string' && ['low', 'medium', 'high', 'xhigh', 'max'].includes(value)
}

export function resolveImageChannel(models: ImageModelOptions[], model: string, channel: ImageChannel) {
  return models.find(entry => entry.model === model)?.channels.find(entry => entry.channel === channel)
}

// Older catalog responses do not carry pixel brackets or presets.
export function workbenchTier(channel: ImageChannelOptions | undefined, quality: string, pixels: number) {
  const premium = quality === 'max' || quality === 'xhigh'
  const limits = (premium && channel?.premium_pixel_limits) || channel?.pixel_limits
  return pixels > (limits?.max_2k ?? 4_500_000) ? '4K' : pixels > (limits?.max_1k ?? 1_500_000) ? '2K' : '1K'
}

export function workbenchPresets(channel?: ImageChannelOptions) {
  return channel?.presets ?? [
    { label: '1K', size: '1024x1024' },
    { label: '2K', size: '2048x2048' },
    { label: '4K', size: '3840x2160' }
  ]
}
