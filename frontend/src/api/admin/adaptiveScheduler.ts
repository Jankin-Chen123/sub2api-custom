import { apiClient } from '../client'

export type AdaptiveMode = 'off' | 'shadow' | 'enforce'
export type AdaptiveProfile = 'economy' | 'balanced' | 'speed'
export interface AdaptivePolicyRule {
  mode: AdaptiveMode
  profile: AdaptiveProfile
  rollout_percent: number
  max_cost_premium_percent: number
}
export interface AdaptivePolicy extends AdaptivePolicyRule {
  group_overrides?: Record<string, AdaptivePolicyRule>
  supplier_circuit?: SupplierCircuitPolicy
}
export interface SupplierCircuitPolicy {
  mode: AdaptiveMode
  rollout_percent: number
}
export interface SupplierCircuitTelemetry {
  tracked_routes: number
  open_routes: number
  half_open_routes: number
  opened: number
  would_avoid: number
  avoided: number
  half_open_attempts: number
  recovered: number
}
export interface AdaptiveDecision {
  at: string
  request_id?: string
  group_id: number
  platform: string
  model: string
  protocol: string
  mode: AdaptiveMode
  profile: AdaptiveProfile
  candidate_count: number
  baseline_account_id: number
  proposed_account_id: number
  selected_account_id: number
  applied: boolean
  probe_health_used?: boolean
  exploration: boolean
  reason: string
}
export interface AdaptiveModel {
  account_id: number
  platform: string
  model: string
  attempts: number
  completed: number
  failed: number
  incomplete: number
  canceled: number
  ignored: number
  semantic_ttft_ms?: number
  first_event_ms?: number
  duration_ms?: number
  cache_read_ratio?: number
  last_seen: string
}
export interface AdaptiveTelemetry {
  attempts: number
  completed: number
  failed: number
  incomplete: number
  canceled: number
  ignored: number
  decisions: number
  differences: number
  applied: number
  explorations: number
  tracked_series: number
  recent_decisions: AdaptiveDecision[]
  recent_models: AdaptiveModel[]
  supplier_circuit?: SupplierCircuitTelemetry
}
export interface AdaptiveSchedulerState {
  policy: AdaptivePolicy
  telemetry: AdaptiveTelemetry
  legacy_health_mode?: 'enabled' | 'shadow'
  config_error?: 'invalid_policy' | 'unavailable'
}

export const adaptiveSchedulerAPI = {
  async get(): Promise<AdaptiveSchedulerState> {
    const { data } = await apiClient.get<AdaptiveSchedulerState>('/admin/settings/adaptive-scheduler')
    return data
  },
  async update(policy: Partial<AdaptivePolicy>): Promise<AdaptiveSchedulerState> {
    const { data } = await apiClient.put<AdaptiveSchedulerState>('/admin/settings/adaptive-scheduler', policy)
    return data
  }
}
