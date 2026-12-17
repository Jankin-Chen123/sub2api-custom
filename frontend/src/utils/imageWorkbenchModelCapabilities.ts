import type { ImageWorkbenchQuality, ImageModelOptions, ImageChannel } from '@/api'

export function isImageWorkbenchQuality(value: unknown): value is Exclude<ImageWorkbenchQuality, 'auto'> {
  return typeof value === 'string' && ['low', 'medium', 'high', 'xhigh', 'max'].includes(value)
}

export function resolveImageChannel(models: ImageModelOptions[], model: string, channel: ImageChannel) {
  return models.find(entry => entry.model === model)?.channels.find(entry => entry.channel === channel)
}
