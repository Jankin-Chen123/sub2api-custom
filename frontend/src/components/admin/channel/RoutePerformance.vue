<template>
  <div v-if="!filtered.length" class="py-10 text-center text-sm text-gray-500">
    {{ label(rows.length ? 'none' : 'noPerformance') }}
    <button v-if="query" type="button" class="ml-2 text-primary-700" @click="$emit('reset')">{{ label('reset') }}</button>
  </div>
  <div v-else class="overflow-hidden rounded-xl border border-gray-200 dark:border-dark-600">
    <div class="metrics hidden bg-gray-50 text-xs text-gray-500 dark:bg-dark-800 dark:text-gray-400 lg:grid">
      <span v-for="key in ['name', 'upstream', 'ttft', 'tps', 'success', 'attempts', 'lastSeen']" :key="key">{{ label(key) }}</span>
    </div>
    <div v-for="{ row, account } in filtered" :key="row.account_id + ':' + row.platform + ':' + row.model" class="metrics grid grid-cols-2 items-center text-sm tabular-nums">
      <div class="min-w-0 break-all">
        <strong>{{ account?.name || '#' + row.account_id }}</strong>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ account?.domain }}</p>
      </div>
      <span class="break-all font-mono text-xs">{{ row.model }}</span>
      <div v-for="metric in performanceMetrics(row, locale)" :key="metric.key">
        <span class="block text-xs text-gray-500 dark:text-gray-400 lg:hidden">{{ label(metric.key) }}</span>
        {{ metric.value }}
      </div>
      <div class="col-span-full text-xs text-gray-500 dark:text-gray-400 lg:col-span-1">
        <span class="mr-1 lg:hidden">{{ label('lastSeen') }}</span>{{ lastSeen(row.last_seen) }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdaptiveModel, RouteAccount } from '@/api/admin/adaptiveScheduler'
import { performanceMetrics } from './routeStatus'

const props = defineProps<{ accounts: RouteAccount[]; rows: AdaptiveModel[]; query: string }>()
defineEmits<{ reset: [] }>()
const { t, locale } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const filtered = computed(() => {
  const byId = new Map(props.accounts.map(a => [a.id, a]))
  const term = props.query.trim().toLowerCase()
  return props.rows.map(row => ({ row, account: byId.get(row.account_id) })).filter(({ row, account }) =>
    !term || [account?.name, account?.domain, row.model, '#' + row.account_id].some(s => s?.toLowerCase().includes(term)) ||
    account?.models.some(m => m.upstream?.toLowerCase() === row.model.toLowerCase() && m.name.toLowerCase().includes(term)))
})
function lastSeen(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString(locale.value, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}
</script>

<style scoped>
.metrics { @apply gap-3 px-4 py-3; }
.metrics + .metrics { @apply border-t border-gray-100 dark:border-dark-700; }
@media (min-width: 1024px) {
  .metrics { grid-template-columns: minmax(0,1.5fr) minmax(0,1.25fr) repeat(4,minmax(0,1fr)) minmax(0,1.25fr); }
}
</style>
