<template>
  <div class="divide-y divide-gray-200 overflow-hidden rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-700">
    <div class="metrics hidden bg-gray-50 text-xs font-medium text-gray-500 dark:bg-dark-800 dark:text-gray-400 lg:grid" :class="{ single: !showProbes }">
      <span>{{ label('identity') }}</span>
      <span>{{ label('actual') }}</span>
      <span v-if="showProbes">{{ label('probeHeader') }}</span>
    </div>
    <article v-for="row in rows" :key="row.key" class="metrics grid text-sm tabular-nums" :class="{ single: !showProbes }" data-test="metrics-row">
      <div class="min-w-0 break-all">
        <strong>{{ row.name }}</strong>
        <p class="muted mt-1">{{ row.domain || '#' + row.id }}</p>
        <p class="mt-2 font-mono text-xs">{{ row.model }}</p>
      </div>
      <div class="min-w-0">
        <h3 class="heading">{{ label('actual') }}</h3>
        <template v-if="row.traffic">
          <dl class="grid grid-cols-2 gap-x-2 gap-y-3 sm:grid-cols-4">
            <div v-for="metric in performanceMetrics(row.traffic, locale)" :key="metric.key">
              <dt class="muted">{{ label(metric.key) }}</dt>
              <dd class="mt-1 font-medium">{{ metric.value }}</dd>
            </div>
          </dl>
          <p class="muted mt-2">{{ label('lastSeen') }} {{ timestamp(row.traffic.last_seen) }}</p>
        </template>
        <p v-else class="muted">{{ label('noTraffic') }}</p>
      </div>
      <div v-if="showProbes" class="min-w-0">
        <h3 class="heading">{{ label('probeHeader') }}</h3>
        <div v-if="row.probes.length" class="divide-y divide-gray-100 dark:divide-dark-700">
          <section v-for="p in row.probes" :key="[p.group_id,p.provider,p.model].join(':')" class="py-3 first:pt-0 last:pb-0" data-test="probe">
            <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span class="rounded-md px-2 py-0.5 text-xs font-medium" :class="stateClass(p)">
                {{ health('states.' + (p.stale ? 'unknown' : p.health_state)) }}
                <template v-if="!p.stale"> · {{ p.score.toFixed(1) }}</template>
                <template v-else> · {{ health('stale') }}</template>
              </span>
              <span class="muted break-all">{{ t('admin.channelRoutes.groupId', { id: p.group_id }) }}<template v-if="p.model !== row.model"> · {{ p.model }}</template></span>
            </div>
            <dl class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div v-for="field in probeMetrics(p)" :key="field.key">
                <dt class="muted">{{ label(field.key) }}</dt><dd class="mt-0.5">{{ field.value }}</dd>
              </div>
            </dl>
            <p class="muted mt-2">{{ health('columns.lastProbe') }} {{ timestamp(p.last_probe_at) }}</p>
          </section>
        </div>
        <p v-else class="muted">{{ loadingProbes ? t('common.loading') : label('noProbe') }}</p>
      </div>
    </article>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { AccountHealthItem } from '@/api/admin/channelMonitor'
import type { AccountMetrics } from './accountMetrics'
import { performanceMetrics } from './routeStatus'

defineProps<{ rows: AccountMetrics[]; showProbes: boolean; loadingProbes: boolean }>()
const { t, locale } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const health = (key: string) => t('admin.channelMonitor.accountHealth.' + key)
function timestamp(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString(locale.value, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}
function probeMetrics(p: AccountHealthItem) {
  return [
    { key: 'probeLatency', value: p.ewma_latency_ms == null ? '—' : Math.round(p.ewma_latency_ms).toLocaleString(locale.value) + ' ms' },
    { key: 'success', value: (p.ewma_success_rate * 100).toFixed(1) + '%' },
    { key: 'failures', value: p.consecutive_failures },
    { key: 'samples', value: p.sample_count }
  ]
}
function stateClass(p: AccountHealthItem) {
  switch (p.stale ? 'unknown' : p.health_state) {
    case 'healthy': return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-300'
    case 'degraded': return 'bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-300'
    case 'unhealthy': return 'bg-red-100 text-red-800 dark:bg-red-500/15 dark:text-red-300'
    default: return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}
</script>

<style scoped>
.metrics { @apply gap-5 px-4 py-4; }
.muted { @apply text-xs leading-5 text-gray-500 dark:text-gray-400; }
.heading { @apply mb-2 border-t border-gray-100 pt-3 text-xs font-medium dark:border-dark-700 lg:hidden; }
@media (min-width: 1024px) {
  .metrics { grid-template-columns: minmax(0,1fr) minmax(0,2.25fr) minmax(0,2.2fr); }
  .metrics.single { grid-template-columns: minmax(0,1fr) minmax(0,3fr); }
}
</style>
