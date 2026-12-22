import { apiClient } from './client'

export type ImageWorkbenchModel = string
export type ImageChannel = 'web' | 'upscale' | 'native'
export interface ImageChannelOptions {
  presets?: { label: string; size: string }[]
  pixel_limits?: { max_1k: number; max_2k: number }
  premium_pixel_limits?: { max_1k: number; max_2k: number }
  max_references?: number
  formats?: string[]
  transparent?: boolean
  channel: ImageChannel
  qualities: Exclude<ImageWorkbenchQuality, 'auto'>[] | null
  ratios: string[] | null
  resolutions: string[] | null
  references: boolean
  mask: boolean
}
export interface ImageModelOptions {
  model: string
  channels: ImageChannelOptions[]
}
export interface ImageQuoteRequest {
  output_format?: string
  background?: string
  model: string
  channel?: ImageChannel
  size?: string
  quality?: ImageWorkbenchQuality
}

export async function listModels(): Promise<ImageModelOptions[]> {
  const { data } = await apiClient.post<{ models: ImageModelOptions[] }>('/user/image-workbench/prepare')
  return data.models
}
export type ImageWorkbenchQuality = 'auto' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
export type ImageWorkbenchStatus = 'queued' | 'in_progress' | 'completed' | 'failed' | 'submission_unknown'

export interface ImageWorkbenchJob {
  id: string
  name?: string
  status: ImageWorkbenchStatus
  operation: 'generation' | 'edit'
  model: ImageWorkbenchModel
  requested_size: string
  actual_size: string
  quality?: ImageWorkbenchQuality
  estimated_cost: number
  settled_cost: number
  created_at: string
  updated_at: string
  content_url?: string
  error?: { code: string; message: string }
}

export interface CreateImageWorkbenchJobRequest extends ImageQuoteRequest {
  expected_cost?: number
  operation: 'generation' | 'edit'
  prompt: string
  aspect_ratio?: string
  response_format?: 'url' | 'b64_json'
  images?: string[]
  mask?: string
}

export interface ImageWorkbenchCostEstimate {
  model: ImageWorkbenchModel
  size_tier: '1K' | '2K' | '4K'
  channel: ImageChannel
  estimated_cost: number
}

export interface ImageWorkbenchJobList {
  data: ImageWorkbenchJob[]
  limit: number
  offset: number
}

export async function createJob(payload: CreateImageWorkbenchJobRequest, idempotencyKey = crypto.randomUUID()): Promise<ImageWorkbenchJob> {
  const { data } = await apiClient.post<ImageWorkbenchJob>('/user/image-workbench/jobs', payload, {
    headers: { 'Idempotency-Key': idempotencyKey }
  })
  return data
}

export async function estimateCost(payload: ImageQuoteRequest): Promise<ImageWorkbenchCostEstimate> {
  const { data } = await apiClient.post<ImageWorkbenchCostEstimate>('/user/image-workbench/estimate', payload)
  return data
}

export async function listJobs(limit = 30, offset = 0): Promise<ImageWorkbenchJobList> {
  const { data } = await apiClient.get<ImageWorkbenchJobList>('/user/image-workbench/jobs', {
    params: { limit, offset }
  })
  return data
}

export async function getJob(id: string): Promise<ImageWorkbenchJob> {
  const { data } = await apiClient.get<ImageWorkbenchJob>(`/user/image-workbench/jobs/${encodeURIComponent(id)}`)
  return data
}

export async function getContent(id: string): Promise<Blob> {
  const { data } = await apiClient.get<Blob>(`/user/image-workbench/jobs/${encodeURIComponent(id)}/content`, {
    responseType: 'blob'
  })
  return data
}

export async function getCodexPreview(id: string, signal?: AbortSignal): Promise<Blob> {
  const { data } = await apiClient.get<Blob>(`/user/image-workbench/codex/${encodeURIComponent(id)}/content`, {
    responseType: 'blob',
    signal
  })
  return data
}

export async function renameJob(id: string, name: string): Promise<ImageWorkbenchJob> {
  const { data } = await apiClient.patch<ImageWorkbenchJob>(`/user/image-workbench/jobs/${encodeURIComponent(id)}`, { name })
  return data
}

export async function deleteJob(id: string): Promise<void> {
  await apiClient.delete(`/user/image-workbench/jobs/${encodeURIComponent(id)}`)
}

export const imageWorkbenchAPI = { listModels, createJob, estimateCost, listJobs, getJob, getContent, renameJob, deleteJob }
