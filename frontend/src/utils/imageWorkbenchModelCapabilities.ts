import type { ImageWorkbenchModel, ImageWorkbenchQuality } from '@/api'
import { IMAGE_DIMENSION_MAX_PIXELS } from './imageWorkbenchDimensions'

export type SelectableImageWorkbenchQuality = Exclude<ImageWorkbenchQuality, 'auto'>

export interface ImageWorkbenchModelCapabilities {
  value: ImageWorkbenchModel
  label: string
  defaultSize: string
  defaultQuality: SelectableImageWorkbenchQuality
  maxPixels: number
  qualities: readonly SelectableImageWorkbenchQuality[]
  aspectRatios: readonly string[]
}

export const IMAGE_WORKBENCH_MODELS: readonly ImageWorkbenchModelCapabilities[] = [
  imageModel('gpt-image-2', 'GPT Image 2'),
  imageModel('gpt-image-2.5-flare', 'GPT Image 2.5 Flare'),
  imageModel('gpt-image-2.5-sunburst', 'GPT Image 2.5 Sunburst'),
  imageModel('gpt-image-2.6-flare', 'GPT Image 2.6 Flare'),
  imageModel('gpt-image-2.6-sunburst', 'GPT Image 2.6 Sunburst')
]

const MODEL_CAPABILITIES = new Map(IMAGE_WORKBENCH_MODELS.map(model => [model.value, model]))

function imageModel(value: ImageWorkbenchModel, label: string): ImageWorkbenchModelCapabilities {
  return {
    value,
    label,
    defaultSize: '1024x1024',
    defaultQuality: 'medium',
    maxPixels: IMAGE_DIMENSION_MAX_PIXELS,
    qualities: ['low', 'medium', 'high', 'xhigh', 'max'],
    aspectRatios: ['1:1', '16:9', '9:16', '3:2', '2:3', '4:3', '3:4', '21:9']
  }
}

export function imageWorkbenchModelCapabilities(model: ImageWorkbenchModel): ImageWorkbenchModelCapabilities {
  return MODEL_CAPABILITIES.get(model) || IMAGE_WORKBENCH_MODELS[0]!
}

export function isImageWorkbenchQualityAllowed(model: ImageWorkbenchModel, quality: unknown): quality is SelectableImageWorkbenchQuality {
  return imageWorkbenchModelCapabilities(model).qualities.includes(quality as SelectableImageWorkbenchQuality)
}

export function isImageWorkbenchAspectRatioAllowed(model: ImageWorkbenchModel, ratio: unknown): ratio is string {
  return typeof ratio === 'string' && imageWorkbenchModelCapabilities(model).aspectRatios.includes(ratio)
}
