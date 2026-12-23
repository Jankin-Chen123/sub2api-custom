<template>
  <div class="p-5 sm:p-6" data-test="channel-route-status">
    <p class="mb-4 text-sm leading-6 text-gray-500 dark:text-gray-400">{{ label(performanceOnly ? 'performanceHint' : 'overviewHint') }}</p>
    <div class="mb-5 flex flex-wrap items-center gap-3">
      <div v-if="!performanceOnly" class="flex w-full rounded-lg bg-gray-100 p-1 dark:bg-dark-900 sm:w-auto">
        <button v-for="v in views" :key="v" type="button" class="view" :data-test="'view-' + v" :aria-pressed="view === v" @click="view = v">
          {{ label(v) }}
        </button>
      </div>
      <label class="relative w-full sm:ml-auto sm:w-auto sm:min-w-[13rem] sm:max-w-xs sm:flex-1">
        <Icon name="search" size="sm" class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" aria-hidden="true" />
        <input v-model="query" type="search" class="input w-full pl-9 text-sm" :placeholder="label('search')" :aria-label="label('search')" @keydown.enter.prevent />
      </label>
      <label v-if="!performanceOnly" class="inline-flex cursor-pointer items-center gap-2 whitespace-nowrap text-sm">
        <input v-model="issues" type="checkbox" class="h-4 w-4 rounded border-gray-300 accent-primary-600" />
        {{ label('issues') }}
      </label>
      <button type="button" class="btn btn-secondary btn-sm ml-auto gap-2 sm:ml-0" :title="label('refreshHint')" data-test="refresh" :disabled="busy" @click="refresh">
        <Icon name="refresh" size="sm" :class="{ 'animate-spin': busy }" aria-hidden="true" />
        {{ label('refresh') }}
      </button>
    </div>
    <p v-if="error" role="alert" class="mb-4 text-sm text-amber-700 dark:text-amber-400">{{ label(accounts ? 'stale' : 'failedLoad') }}</p>
    <p v-if="!accounts && busy" class="py-8 text-center text-sm" role="status">{{ t('common.loading') }}</p>
    <RoutePerformance v-if="performanceOnly && accounts" :rows="performance" :accounts="accounts" :query="query" @reset="query = ''" />
    <div v-else-if="accounts && !groups.length" class="py-10 text-center text-sm text-gray-500">
      {{ label(!accounts.length ? 'empty' : 'none') }}
      <button v-if="query || issues" type="button" class="ml-2 text-primary-700 dark:text-primary-300" @click="query = ''; issues = false">{{ label('reset') }}</button>
    </div>
    <div v-if="!performanceOnly" class="space-y-4">
      <section v-for="group in groups" :key="view + group.key" class="overflow-hidden rounded-xl border border-gray-200 dark:border-dark-600" data-test="route-group">
        <button v-if="view !== 'account'" type="button" class="group-heading" :aria-expanded="!closed.has(groupKey(group))" @click="toggle(closed, groupKey(group))">
          <Icon name="chevronDown" size="sm" class="shrink-0 transition-transform" :class="{ '-rotate-90': closed.has(groupKey(group)) }" aria-hidden="true" />
          <span class="min-w-0 break-all text-left font-semibold">{{ group.title || label('unknownDomain') }}</span>
          <RouteBadge class="ml-auto shrink-0" :value="group.summary" />
        </button>
        <div v-if="!closed.has(groupKey(group))">
          <div class="row-layout hidden text-xs text-gray-500 dark:text-gray-400 md:grid" :class="view">
            <span v-for="column in columns[view]" :key="column">{{ label(column) }}</span>
          </div>
          <div v-for="row in group.rows" :key="row.account.id" class="row-wrap">
            <div class="row-layout grid items-center text-sm" :class="view">
              <span v-if="view === 'model'" class="break-all text-gray-500 dark:text-gray-400">{{ domain(row) }}</span>
              <button v-if="view !== 'line'" type="button" class="inline-flex min-w-0 items-center gap-2 text-left font-medium hover:text-primary-700" :aria-expanded="isOpen(group, row)" @click="toggle(expanded, rowKey(group, row))">
                <Icon name="chevronDown" size="sm" class="shrink-0" :class="{ '-rotate-90': !isOpen(group, row) }" aria-hidden="true" />
                <span class="break-all">{{ accountName(row) }}</span>
              </button>
              <span v-else class="break-all font-medium">{{ accountName(row) }}</span>
              <span v-if="view === 'account'" class="break-all text-gray-500 dark:text-gray-400">{{ domain(row) }}</span>
              <RouteBadge :value="view === 'model' ? eligibility(row.models[0], row.models[0]) : row.account.schedule" />
              <button v-if="view !== 'line'" type="button" class="w-fit text-left" :aria-expanded="isOpen(group, row)" @click="toggle(expanded, rowKey(group, row))">
                <span class="mr-1 text-xs text-gray-500 md:hidden">{{ label('health') }}</span>
                <RouteBadge :value="view === 'model' ? health(row.models[0]) : accountHealth(row)" />
              </button>
              <div v-if="view === 'line' || (view === 'account' && isOpen(group, row))" class="flex min-w-0 flex-wrap items-center gap-2 max-md:col-span-full" :class="{ 'col-span-full pt-1': view === 'account' }">
                <span v-if="!row.models.length" class="text-xs text-gray-500">{{ label('noModels') }}</span>
                <button v-for="model in shownModels(group, row)" :key="model.name" type="button" class="max-w-full" data-test="route-model"
                  :aria-expanded="selected(group, row)?.name === model.name" @click="select(group, row, model)">
                  <RouteBadge :value="modelStatus(model)" :name="model.name" :selected="selected(group, row)?.name === model.name" />
                </button>
                <button v-if="view === 'line' && visibleCount(row) < row.models.length" type="button" class="py-1 text-xs font-medium text-primary-700 dark:text-primary-300" @click="toggle(expanded, rowKey(group, row))">
                  {{ label(isOpen(group, row) ? 'less' : 'more') }}
                </button>
              </div>
              <div v-if="selected(group, row)" class="col-span-full">
                <RouteModelDetail :account="row.account" :model="selected(group, row)!" :performance="modelPerformance(row.account, selected(group, row)!)" @close="closeDetails(group, row)" />
              </div>
            </div>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, shallowRef, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { adaptiveSchedulerAPI, type AdaptiveModel, type RouteAccount, type RouteModel } from '@/api/admin/adaptiveScheduler'
import { accountHealth, eligibility, health, isIssue, modelStatus, routeGroups, type RouteGroup, type RouteRow, type RouteView } from './routeStatus'
import RoutePerformance from './RoutePerformance.vue'
import RouteBadge from './RouteBadge.vue'
import RouteModelDetail from './RouteModelDetail.vue'

defineProps<{ performanceOnly?: boolean }>()
const performance = shallowRef<AdaptiveModel[]>([])
function modelPerformance(account: RouteAccount, model: RouteModel) {
  const name = (model.upstream || model.name).toLowerCase()
  return performance.value.find(row => row.account_id === account.id && row.model.toLowerCase() === name)
}
const { t } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const views = ['line', 'account', 'model'] as const
const columns = { line: ['name', 'schedule', 'models'], account: ['name', 'domain', 'schedule', 'health'], model: ['domain', 'name', 'schedule', 'health'] }
const view = ref<RouteView>('line')
const query = ref('')
const issues = ref(false)
const accounts = shallowRef<RouteAccount[] | null>(null)
const groups = computed(() => routeGroups(accounts.value ?? [], view.value, query.value, issues.value))
const expanded = reactive(new Set<string>())
const closed = reactive(new Set<string>())
const details = reactive(new Map<string, string>())
const busy = ref(false)
const error = ref(false)

const domain = (row: RouteRow) => row.account.domain || label('unknownDomain')
const accountName = (row: RouteRow) => row.account.name || t('admin.channelRoutes.accountFallback', { id: row.account.id })
const groupKey = (group: RouteGroup) => view.value + ':' + group.key
const rowKey = (group: RouteGroup, row: RouteRow) => groupKey(group) + ':' + row.account.id
const isOpen = (group: RouteGroup, row: RouteRow) => expanded.has(rowKey(group, row))
function toggle(set: Set<string>, key: string) {
  if (set.has(key)) set.delete(key)
  else set.add(key)
}
function visibleCount(row: RouteRow) {
  if (row.account.schedule !== 'eligible') return 3
  return Math.max(3, row.models.filter(m => isIssue(modelStatus(m))).length)
}
function shownModels(group: RouteGroup, row: RouteRow) {
  return isOpen(group, row) ? row.models : row.models.slice(0, visibleCount(row))
}
function selected(group: RouteGroup, row: RouteRow) {
  if (view.value !== 'line' && !isOpen(group, row)) return
  if (view.value === 'model') return row.models[0]
  const name = details.get(rowKey(group, row))
  if (name) return shownModels(group, row).find(m => m.name === name)
}
function select(group: RouteGroup, row: RouteRow, model: RouteModel) {
  const key = rowKey(group, row)
  if (details.get(key) === model.name) details.delete(key)
  else details.set(key, model.name)
}
function closeDetails(group: RouteGroup, row: RouteRow) {
  if (view.value === 'model') expanded.delete(rowKey(group, row))
  else details.delete(rowKey(group, row))
}

let controller: AbortController | undefined
let timer: ReturnType<typeof setInterval> | undefined
async function refresh() {
  if (busy.value || document.hidden) return
  const request = new AbortController()
  controller = request
  busy.value = true
  try {
    const data = await adaptiveSchedulerAPI.status(request.signal)
    if (request.signal.aborted) return
    if (!Array.isArray(data.accounts)) throw new Error('Invalid status')
    accounts.value = data.accounts
    performance.value = data.recent_models ?? []
    error.value = false
  } catch {
    if (!request.signal.aborted) error.value = true
  } finally {
    if (controller === request) busy.value = false
  }
}
function stop() {
  clearInterval(timer)
  controller?.abort()
  controller = undefined
  busy.value = false
  document.removeEventListener('visibilitychange', onVisibility)
}
function onVisibility() {
  if (!document.hidden) void refresh()
}
onMounted(() => {
  void refresh()
  timer = setInterval(refresh, 30000)
  document.addEventListener('visibilitychange', onVisibility)
})
onBeforeUnmount(stop)
</script>

<style scoped>
.view {
  @apply min-h-8 flex-1 whitespace-nowrap rounded-md px-3 text-sm font-medium text-gray-500 hover:text-primary-700 dark:text-gray-400;
}
.view[aria-pressed="true"] {
  @apply bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300;
}
.group-heading {
  @apply flex w-full items-center gap-2 bg-gray-50 px-4 py-3 text-sm hover:bg-gray-100 dark:bg-dark-800 dark:hover:bg-dark-700;
}
.row-layout {
  @apply grid-cols-[minmax(0,1fr)_auto] gap-x-4 gap-y-3 px-4 py-3;
}
.row-wrap {
  @apply border-t border-gray-100 dark:border-dark-700;
}
@media (min-width: 768px) {
  .line { grid-template-columns: minmax(0, 1fr) minmax(6rem, .65fr) minmax(0, 3.3fr); }
  .account, .model { grid-template-columns: minmax(0, 1.1fr) minmax(0, 1.1fr) minmax(0, .75fr) minmax(0, .8fr); }
}
@media (max-width: 767px) {
  .account > span:first-of-type, .model > span:first-of-type { grid-column: 1 / -1; grid-row: 1; font-size: .75rem; }
  .account > button:last-of-type, .model > button:last-of-type { grid-column: 1 / -1; }
}
</style>
