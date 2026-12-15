<template>
  <div class="space-y-5 p-5 sm:p-6" data-test="scheduler-stats">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.memoryHint') }}</p>
      <button type="button" class="btn btn-secondary btn-sm gap-2" data-test="refresh" :disabled="busy" @click="refresh">
        <Icon name="refresh" size="sm" aria-hidden="true" />
        {{ t('admin.adaptiveScheduler.refresh') }}
      </button>
    </div>
    <dl class="grid grid-cols-2 gap-x-5 gap-y-4 sm:grid-cols-4">
      <div v-for="metric in metrics" :key="metric">
        <dt class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.' + metric) }}</dt>
        <dd class="mt-1 text-xl font-semibold tabular-nums" :class="{ 'text-emerald-700 dark:text-emerald-400': metric === 'completed', 'text-red-600 dark:text-red-400': metric === 'failed' && telemetry.failed > 0 }">{{ telemetry[metric] ?? 0 }}</dd>
      </div>
    </dl>
    <div class="border-t border-gray-100 pt-5 dark:border-dark-700">
      <h3 class="font-medium">{{ t('admin.adaptiveScheduler.models') }}</h3>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.timingHint') }}</p>
      <p v-if="!telemetry.recent_models?.length" class="mt-3 text-sm">{{ t('admin.adaptiveScheduler.noData') }}</p>
      <ul v-else class="mt-3 divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="row in telemetry.recent_models" :key="row.account_id + ':' + row.platform + ':' + row.model" class="grid gap-2 py-3 text-sm leading-6 sm:grid-cols-3">
          <div class="min-w-0 break-all"><span class="font-medium">{{ row.model }}</span><p class="text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.account') }} #{{ row.account_id }} · {{ row.platform }}</p></div>
          <div><p>{{ t('admin.adaptiveScheduler.semantic') }} {{ milliseconds(row.semantic_ttft_ms) }}</p><p>{{ t('admin.adaptiveScheduler.firstEvent') }} {{ milliseconds(row.first_event_ms) }}</p></div>
          <div><p>{{ t('admin.adaptiveScheduler.sample', { count: row.attempts }) }}</p><p>{{ t('admin.adaptiveScheduler.completed') }} {{ row.completed }} · {{ t('admin.adaptiveScheduler.failed') }} {{ row.failed }} · {{ t('admin.adaptiveScheduler.incomplete') }} {{ row.incomplete }}</p></div>
        </li>
      </ul>
    </div>
    <details class="border-t border-gray-100 pt-4 dark:border-dark-700">
      <summary class="cursor-pointer font-medium">{{ t('admin.adaptiveScheduler.decisionList') }}</summary>
      <p v-if="!telemetry.recent_decisions?.length" class="mt-3 text-sm">{{ t('admin.adaptiveScheduler.noData') }}</p>
      <ol v-else class="mt-3 divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="(row, index) in telemetry.recent_decisions" :key="index" class="space-y-1 py-3 text-sm">
          <p class="flex flex-wrap gap-x-3"><span class="break-all font-medium">{{ row.model }}</span><span>{{ t('admin.adaptiveScheduler.groupId', { id: row.group_id }) }}</span><time>{{ dateTime(row.at) }}</time></p>
          <p class="flex flex-wrap gap-x-3"><span>{{ t('admin.adaptiveScheduler.baseline') }} {{ account(row.baseline_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.proposed') }} {{ account(row.proposed_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.selected') }} {{ account(row.selected_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.' + (row.applied ? 'enforced' : 'observed')) }}</span></p>
          <p class="break-words text-gray-500 dark:text-gray-400">{{ reasonLabel(row.reason) }}</p>
          <p v-if="row.probe_health_used && row.reason !== 'probe_health'" class="text-primary-700 dark:text-primary-300">{{ t('admin.adaptiveScheduler.probeUsed') }}</p>
          <p v-if="row.request_id" class="break-all font-mono text-xs text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.requestId') }} {{ row.request_id }}</p>
        </li>
      </ol>
    </details>
    <details v-if="telemetry.supplier_circuit" class="space-y-4 border-t border-gray-100 pt-4 dark:border-dark-700" data-test="supplier-circuit-telemetry">
      <summary class="cursor-pointer font-medium">{{ t('admin.adaptiveScheduler.supplierCircuit.observations') }}</summary>
      <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div v-for="metric in circuitMetrics" :key="metric">
          <dt class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.' + metric) }}</dt>
          <dd class="mt-1 text-lg font-semibold tabular-nums">{{ telemetry.supplier_circuit[metric] }}</dd>
        </div>
      </dl>
    </details>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { AdaptiveTelemetry } from '@/api/admin/adaptiveScheduler'

defineProps<{ telemetry: AdaptiveTelemetry; busy: boolean }>()
const emit = defineEmits<{ refresh: [] }>()
const { t } = useI18n()
function refresh() { emit('refresh') }
const metrics = ['decisions', 'differences', 'applied', 'attempts', 'completed', 'failed', 'incomplete', 'canceled'] as const
const circuitMetrics = ['tracked_routes', 'open_routes', 'half_open_routes', 'opened', 'would_avoid', 'avoided', 'half_open_attempts', 'recovered'] as const
const reasons = ['probe_health', 'ranked', 'exploration', 'insufficient_evidence', 'cost_guard', 'existing_affinity', 'no_comparable_candidates', 'outside_rollout', 'supplier_open', 'supplier_half_open']

function milliseconds(value?: number) { return value == null || !Number.isFinite(value) ? '—' : (value / 1000).toFixed(2) + ' s' }
function account(id: number) { return id > 0 ? '#' + id : '—' }
function dateTime(value: string) { const date = new Date(value); return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString() }
function reasonLabel(value: string) {
  return reasons.includes(value) ? t('admin.adaptiveScheduler.reasons.' + value) : t('admin.adaptiveScheduler.reasonFallback')
}
</script>
