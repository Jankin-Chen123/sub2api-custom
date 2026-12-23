import type { AdaptiveTuning } from '@/api/admin/adaptiveScheduler'

export function defaultTuning(): AdaptiveTuning {
  return { slow_seconds: [5, 10, 15, 30], min_gain_percent: 30, hold_minutes: 5, window_minutes: 30, exploration_percent: 5 }
}

export const tuningFields = [
  { key: 'min_gain_percent', label: 'minGain', min: 5, max: 90, unit: 'percent' },
  { key: 'hold_minutes', label: 'holdMinutes', min: 1, max: 60, unit: 'minutes' },
  { key: 'window_minutes', label: 'windowMinutes', min: 5, max: 120, unit: 'minutes' },
  { key: 'exploration_percent', label: 'explorationPercent', min: 0, max: 20, unit: 'percent' }
] as const
