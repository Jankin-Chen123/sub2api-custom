<template>
  <div class="min-w-0 space-y-4 p-5 sm:p-6">
    <div class="flex flex-wrap items-center gap-3">
      <label class="relative w-full sm:min-w-48 sm:max-w-xs sm:flex-1">
        <Icon name="search" size="sm" class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" aria-hidden="true" />
        <input v-model="query" class="input w-full pl-9 text-sm" type="search" :placeholder="label('search')" :aria-label="label('search')" />
      </label>
      <select v-if="monitorMode !== 'off'" class="input min-w-0 max-w-full flex-1 sm:max-w-60" :value="scope"
        :aria-label="label('monitor')" data-test="monitor" @change="choose">
        <option value="">{{ label('allMonitors') }}</option>
        <option v-if="scope && !selected" :value="scope" disabled>#{{ scope }}</option>
        <option v-for="m in monitors" :key="m.id" :value="String(m.id)">{{ m.name }} (#{{ m.id }})</option>
      </select>
      <select v-model="model" class="input min-w-0 max-w-full flex-1 sm:max-w-52" :aria-label="health('modelFilter')" data-test="model">
        <option value="">{{ health('allModels') }}</option>
        <option v-for="name in models" :key="name" :value="name">{{ name }}</option>
      </select>
      <button type="button" class="btn btn-secondary btn-sm ml-auto gap-2" data-test="refresh" :title="label('refreshHint')" :disabled="loading" @click="reload">
        <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />{{ label('refresh') }}
      </button>
    </div>
    <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
      {{ label('combinedHint') }} {{ label(monitorMode ? 'probeHint_' + monitorMode : 'probeHint') }}
    </p>
    <div v-if="summary.total || state" class="flex flex-wrap items-center gap-2 text-xs" role="group" :aria-label="label('probeSummary')">
      <span class="mr-1 text-gray-500 dark:text-gray-400">{{ label('probeSummary') }}</span>
      <button v-for="key in states" :key="key" type="button" class="state-filter"
        :aria-pressed="state === key" :data-test="'filter-' + key" :disabled="!summary[key] && state !== key"
        @click="state = state === key ? '' : key">
        <span class="h-1.5 w-1.5 rounded-full" :class="dots[key]" aria-hidden="true"></span>
        {{ health('states.' + key) }} <strong class="tabular-nums">{{ summary[key] }}</strong>
      </button>
    </div>
    <p v-if="error" role="alert" class="text-sm text-amber-700">{{ label(accounts ? 'stale' : 'failedLoad') }}</p>
    <p v-if="listFailed" role="alert" class="text-sm text-amber-700">{{ label('listError') }}</p>
    <p v-if="probeFailed" role="alert" class="text-sm text-amber-700">{{ health('loadError') }}</p>
    <p v-if="missing" role="alert" class="text-sm text-amber-700">{{ label('missingMonitor') }}</p>
    <div v-if="!visible.length" class="py-8 text-center text-sm text-gray-500" role="status">
      {{ loading ? t('common.loading') : label(query || model || scope || state ? 'none' : 'emptyMetrics') }}
      <button v-if="!loading && (query || model || scope || state)" type="button" class="ml-2 text-primary-700" @click="clear">{{ label('reset') }}</button>
    </div>
    <template v-else>
      <RoutePerformance :rows="visible.slice(0, limit)" :show-probes="monitorMode !== 'off'" :loading-probes="probeBusy" />
      <button v-if="visible.length > limit" type="button" class="btn btn-secondary btn-sm" @click="limit += 50">
        {{ label('more') }} ({{ limit }} / {{ visible.length }})
      </button>
      <p v-if="monitorMode !== 'off'" class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ health('sampleHint') }}</p>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { channelMonitorAPI, type AccountHealthItem, type AccountHealthState, type ChannelMonitor } from '@/api/admin/channelMonitor'
import Icon from '@/components/icons/Icon.vue'
import { accountMetrics } from './accountMetrics'
import { useRouteStatus } from './useRouteStatus'
import RoutePerformance from './RoutePerformance.vue'

const props = defineProps<{ monitorMode?: 'v1' | 'v2' | 'off' }>()
const { t } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const health = (key: string) => t('admin.channelMonitor.accountHealth.' + key)
const route = useRoute()
const router = useRouter()
const query = ref('')
const model = ref('')
const state = ref<AccountHealthState | ''>('')
const limit = ref(50)
const states = ['healthy', 'degraded', 'unhealthy', 'unknown'] as const
const dots = { healthy: 'bg-emerald-500', degraded: 'bg-amber-500', unhealthy: 'bg-red-500', unknown: 'bg-gray-400' }
const probeState = (p: AccountHealthItem) => p.stale ? 'unknown' : p.health_state
const monitors = shallowRef<Pick<ChannelMonitor, 'id' | 'name'>[]>([])
const probes = shallowRef<AccountHealthItem[]>([])
const scope = computed(() => props.monitorMode === 'off' ? '' : String(route.query.monitor ?? ''))
const selected = computed(() => monitors.value.find(m => String(m.id) === scope.value))
const listFailed = ref(false)
const listBusy = ref(false)
const probeFailed = ref(false)
const probeBusy = ref(false)
const missing = computed(() => scope.value && !listBusy.value && !listFailed.value && !selected.value)
let listRequest: AbortController | undefined
let probeRequest: AbortController | undefined

async function loadMonitors() {
  listRequest?.abort()
  const request = listRequest = new AbortController()
  listBusy.value = true
  listFailed.value = false
  try {
    const results = []
    for (let page = 1; ; page++) {
      const data = await channelMonitorAPI.list({ page, page_size: 100 }, { signal: request.signal })
      if (request.signal.aborted) return
      for (const { id, name, check_mode } of data.items) {
        if (check_mode !== 'quota') results.push({ id, name })
      }
      if (!data.items.length || !(page < data.pages)) break
    }
    monitors.value = results
  } catch {
    if (!request.signal.aborted) listFailed.value = true
  } finally {
    if (!request.signal.aborted) listBusy.value = false
  }
}
async function loadProbes() {
  if (props.monitorMode === 'off' || (scope.value && !selected.value) || probeBusy.value) return
  const request = probeRequest = new AbortController()
  probeBusy.value = true
  try {
    const data = await channelMonitorAPI.listAccountHealth(selected.value?.id, {}, request.signal)
    if (request.signal.aborted) return
    probes.value = data.items ?? []
    probeFailed.value = false
  } catch {
    if (!request.signal.aborted) {
      probeFailed.value = true
      probes.value = []
    }
  } finally {
    if (!request.signal.aborted) probeBusy.value = false
  }
}
watch(() => props.monitorMode, mode => {
  if (mode !== 'off') void loadMonitors()
  else {
    listRequest?.abort()
    listBusy.value = listFailed.value = false
    monitors.value = []
  }
}, { immediate: true })
watch([scope, () => selected.value?.id, () => props.monitorMode === 'off'], () => {
  probeRequest?.abort()
  probes.value = []
  probeBusy.value = probeFailed.value = false
  model.value = state.value = ''
  void loadProbes()
})
const { accounts, performance, busy, error, refresh } = useRouteStatus(loadProbes)
const loading = computed(() => busy.value || probeBusy.value || listBusy.value)
const rows = computed(() => accountMetrics(accounts.value ?? [], performance.value, probes.value)
  .filter(row => !scope.value || row.probes.length))
const models = computed(() => [...new Set([...rows.value.map(r => r.model), ...probes.value.map(p => p.model), ...(model.value ? [model.value] : [])])].sort())
const matches = computed(() => {
  const term = query.value.trim().toLowerCase()
  return rows.value.flatMap(row => {
    const matches = [row.name, row.domain, '#' + row.id, row.model, ...row.aliases, ...row.probes.map(p => p.model)]
    if (term && !matches.some(s => s.toLowerCase().includes(term))) return []
    if (!model.value || model.value === row.model) return [row]
    const probes = row.probes.filter(p => p.model === model.value)
    return probes.length ? [{ ...row, probes }] : []
  })
})
const summary = computed(() => {
  const counts = { total: 0, healthy: 0, degraded: 0, unhealthy: 0, unknown: 0 }
  for (const row of matches.value) {
    for (const probe of row.probes) {
      counts[probeState(probe)]++
      counts.total++
    }
  }
  return counts
})
const visible = computed(() => state.value ? matches.value.flatMap(row => {
  const probes = row.probes.filter(p => probeState(p) === state.value)
  return probes.length ? [{ ...row, probes }] : []
}) : matches.value)
watch([query, model, state, scope], () => { limit.value = 50 })
function reload() {
  if (props.monitorMode !== 'off') void loadMonitors()
  void refresh()
}
function choose(event: Event) {
  const monitor = (event.target as HTMLSelectElement).value
  void router.replace({ query: { view: 'health', monitor: monitor || undefined } })
}
function clear() {
  query.value = model.value = state.value = ''
  if (scope.value) void router.replace({ query: { view: 'health' } })
}
onBeforeUnmount(() => {
  listRequest?.abort()
  probeRequest?.abort()
})
</script>

<style scoped>
.state-filter { @apply inline-flex items-center gap-1.5 rounded-lg border border-gray-200 px-2.5 py-1.5 disabled:opacity-60 dark:border-dark-600; }
.state-filter[aria-pressed="true"] { @apply border-primary-500 bg-primary-50 text-primary-800 dark:bg-primary-900/30 dark:text-primary-200; }
</style>
