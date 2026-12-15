<template>
  <section class="card" data-testid="adaptive-scheduler-settings" :aria-label="t('admin.adaptiveScheduler.title')">
    <header class="flex flex-wrap items-center justify-between gap-4 border-b border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6">
      <div class="min-w-0 flex-auto">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.adaptiveScheduler.title') }}</h2>
        <p class="mt-1 text-sm leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.description') }}</p>
      </div>
      <div v-if="state" class="flex w-full rounded-lg bg-gray-100 p-1 dark:bg-dark-900 sm:w-auto">
        <button type="button" class="view-button" data-test="show-policy" :aria-pressed="view === 'policy'" @click="view = 'policy'">
          {{ t('admin.adaptiveScheduler.policyView') }}
          <span v-if="edited" class="h-1.5 w-1.5 rounded-full bg-amber-500" :aria-label="t('admin.adaptiveScheduler.unsaved')" />
        </button>
        <button type="button" class="view-button" data-test="show-stats" :aria-pressed="view === 'stats'" @click="view = 'stats'">
          <Icon name="chartBar" size="sm" aria-hidden="true" />
          {{ t('admin.adaptiveScheduler.statsView') }}
        </button>
      </div>
    </header>

    <p v-if="!state && busy" class="p-5 text-sm" role="status">{{ t('common.loading') }}</p>
    <p v-if="state?.config_error" role="alert" class="mx-5 mt-4 text-sm text-amber-700 dark:text-amber-400">
      {{ t('admin.adaptiveScheduler.' + (state.config_error === 'invalid_policy' ? 'invalidPolicy' : 'unavailable')) }}
    </p>
    <div v-show="view === 'policy'" data-test="policy-editor">
      <template v-if="state">
        <div class="space-y-5 p-5 sm:p-6">
          <p v-if="state.legacy_health_mode" class="text-sm text-amber-700 dark:text-amber-400" role="status">
            {{ t(state.legacy_health_mode === 'enabled' ? 'admin.adaptiveScheduler.legacyEnabled' : 'admin.adaptiveScheduler.legacyShadow') }}
          </p>
          <AdaptivePolicyFields v-model="draft" prefix="adaptive-global" :disabled="busy" />
          <p v-if="draft.mode !== 'off' || overrideCount" class="flex items-start gap-2 text-xs leading-5 text-gray-500 dark:text-gray-400 sm:ml-[9.25rem]">
            <Icon name="chart" size="sm" class="mt-0.5 shrink-0" aria-hidden="true" />
            {{ t(activeProbes ? 'admin.adaptiveScheduler.withProbes' : 'admin.adaptiveScheduler.trafficOnly') }}
          </p>
        </div>
        <div class="px-5 sm:px-6">
          <details ref="groupSettings" data-test="group-settings" class="extra">
            <summary>
              <Icon name="users" size="sm" aria-hidden="true" />
              <span class="flex-1 font-medium">{{ t('admin.adaptiveScheduler.groups') }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ overrideCount ? t('admin.adaptiveScheduler.groupCount', { count: overrideCount }) : t('admin.adaptiveScheduler.allDefault') }}</span>
              <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
            </summary>
            <div class="space-y-4 pb-5">
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.groupHint') }}</p>
              <p v-if="groupError" class="text-sm text-amber-700 dark:text-amber-400">{{ t('admin.adaptiveScheduler.groupLoadFailed') }}</p>
              <div v-for="(rule, id) in overrides" :key="id" class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h4 class="font-medium">{{ groupName(id) }}</h4>
                  <button type="button" class="btn btn-secondary btn-sm" :data-test="'remove-group-' + id" :disabled="busy" @click="removeOverride(id)">{{ t('admin.adaptiveScheduler.removeGroup') }}</button>
                </div>
                <AdaptivePolicyFields :model-value="rule" :prefix="'adaptive-group-' + id" :disabled="busy" @update:model-value="overrides[id] = $event" />
              </div>
              <div class="flex flex-wrap items-end gap-2">
                <label class="min-w-0 flex-1 text-sm" for="adaptive-group-select">
                  {{ t('admin.adaptiveScheduler.group') }}
                  <select id="adaptive-group-select" v-model="selectedGroup" data-test="group-select" class="input mt-1 w-full" :disabled="busy || groupError || availableGroups.length === 0">
                    <option value="">{{ t('admin.adaptiveScheduler.chooseGroup') }}</option>
                    <option v-for="group in availableGroups" :key="group.id" :value="String(group.id)">{{ group.name }} (#{{ group.id }})</option>
                  </select>
                </label>
                <button type="button" data-test="add-group" class="btn btn-secondary" :disabled="busy || !selectedGroup || Object.keys(overrides).length >= 128" @click="addOverride">{{ t('admin.adaptiveScheduler.addGroup') }}</button>
              </div>
            </div>
          </details>
          <details ref="routeSettings" data-test="route-settings" class="extra">
            <summary>
              <Icon name="shield" size="sm" aria-hidden="true" />
              <span class="flex-1 font-medium">{{ t('admin.adaptiveScheduler.supplierCircuit.title') }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                {{ t(circuit.mode === 'enforce' ? 'admin.adaptiveScheduler.supplierCircuit.avoid' : 'admin.adaptiveScheduler.' + circuit.mode) }}
                <template v-if="circuit.mode === 'enforce'"> · {{ circuit.rollout_percent }}%</template>
              </span>
              <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
            </summary>
            <fieldset class="space-y-3 pb-5" :disabled="busy">
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.description') }}</p>
              <div class="grid gap-4 sm:grid-cols-2">
                <label for="supplier-circuit-mode" class="text-sm">
                  {{ t('admin.adaptiveScheduler.mode') }}
                  <select id="supplier-circuit-mode" v-model="circuit.mode" @change="resetInvalidRouteRollout" class="input mt-1 w-full" data-test="supplier-circuit-mode">
                    <option v-for="mode in ['off', 'shadow', 'enforce']" :key="mode" :value="mode">{{ t(mode === 'enforce' ? 'admin.adaptiveScheduler.supplierCircuit.avoid' : 'admin.adaptiveScheduler.' + mode) }}</option>
                  </select>
                </label>
                <label v-if="circuit.mode === 'enforce'" for="supplier-circuit-rollout" class="text-sm">
                  {{ t('admin.adaptiveScheduler.rollout') }}
                  <input id="supplier-circuit-rollout" v-model.number="circuit.rollout_percent" class="input mt-1 w-full" data-test="supplier-circuit-rollout" type="number" min="0" max="100" step="1" @keydown.enter.prevent />
                </label>
              </div>
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.' + circuit.mode + 'Hint') }}</p>
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.scopeHint') }}</p>
            </fieldset>
          </details>
        </div>
      </template>
      <footer class="flex flex-wrap items-center gap-3 border-t border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6">
        <div class="flex flex-wrap gap-2">
          <button v-if="!state || state.config_error" type="button" class="btn btn-secondary" data-test="retry" :disabled="busy" @click="refresh">
            {{ t('admin.adaptiveScheduler.retry') }}
          </button>
          <button type="button" data-test="save" class="btn btn-primary" :disabled="busy || !state || state.config_error === 'unavailable'" @click="save">
            {{ t('admin.adaptiveScheduler.save') }}
          </button>
        </div>
        <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
        <p v-else-if="saved" role="status" class="text-sm text-primary-700 dark:text-primary-300">{{ t('admin.adaptiveScheduler.saved') }}</p>
        <p v-else class="text-xs text-gray-500 dark:text-gray-400">{{ t(edited ? 'admin.adaptiveScheduler.unsaved' : 'admin.adaptiveScheduler.saveHint') }}</p>
      </footer>
    </div>
    <template v-if="state">
      <p v-if="error && view === 'stats'" role="alert" class="mx-5 mt-4 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <AdaptiveSchedulerStats v-show="view === 'stats'" :telemetry="state.telemetry" :busy="busy" @refresh="refresh" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adaptiveSchedulerAPI, type AdaptivePolicyRule, type AdaptiveSchedulerState, type SupplierCircuitPolicy } from '@/api/admin/adaptiveScheduler'
import { getAll } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import AdaptiveSchedulerStats from './AdaptiveSchedulerStats.vue'
import AdaptivePolicyFields from './AdaptivePolicyFields.vue'

withDefaults(defineProps<{ activeProbes?: boolean }>(), { activeProbes: true })

const { t } = useI18n()
const view = ref<'policy' | 'stats'>('policy')
const groupSettings = ref<HTMLDetailsElement>()
const routeSettings = ref<HTMLDetailsElement>()
const state = ref<AdaptiveSchedulerState | null>(null)
const draft = ref<AdaptivePolicyRule>({ mode: 'off', profile: 'balanced', rollout_percent: 0, max_cost_premium_percent: 0 })
const circuit = ref<SupplierCircuitPolicy>({ mode: 'off', rollout_percent: 0 })
const overrides = ref<Record<string, AdaptivePolicyRule>>({})
const groups = ref<AdminGroup[]>([])
const selectedGroup = ref('')
const groupError = ref(false)
const busy = ref(false)
const error = ref('')
const saved = ref(false)
const edited = computed(() => {
  if (!state.value) return false
  const { group_overrides, supplier_circuit, ...rule } = state.value.policy
  const route = supplier_circuit ?? { mode: 'off', rollout_percent: 0 }
  return JSON.stringify([draft.value, circuit.value, overrides.value]) !==
    JSON.stringify([rule, route, group_overrides ?? {}])
})
const overrideCount = computed(() => Object.keys(overrides.value).length)
watch([draft, circuit, overrides], () => {
  saved.value = false
}, { deep: true, flush: 'sync' })
const availableGroups = computed(() => groups.value.filter(group => !overrides.value[String(group.id)]))

function applyPolicy(result: AdaptiveSchedulerState) {
  const { group_overrides, supplier_circuit, ...rule } = result.policy
  draft.value = { ...rule }
  circuit.value = supplier_circuit ? { ...supplier_circuit } : { mode: 'off', rollout_percent: 0 }
  overrides.value = Object.fromEntries(Object.entries(group_overrides ?? {}).map(([id, value]) => [id, { ...value }]))
}
async function refresh() {
  busy.value = true
  error.value = ''
  try {
    const result = await adaptiveSchedulerAPI.get()
    if (!state.value || !edited.value) applyPolicy(result)
    state.value = result
  } catch {
    error.value = t('admin.adaptiveScheduler.loadFailed')
  } finally {
    busy.value = false
  }
}
function valid(rule: AdaptivePolicyRule) {
  return ['off', 'shadow', 'enforce'].includes(rule.mode) && ['economy', 'balanced', 'speed'].includes(rule.profile) &&
    [rule.rollout_percent, rule.max_cost_premium_percent].every(value => Number.isInteger(value) && value >= 0 && value <= 100)
}
async function save() {
  if (!state.value || busy.value || state.value.config_error === 'unavailable') return
  saved.value = false
  const invalidGroups = !Object.values(overrides.value).every(valid)
  const invalidRoute =
    !['off', 'shadow', 'enforce'].includes(circuit.value.mode) || !Number.isInteger(circuit.value.rollout_percent) ||
    circuit.value.rollout_percent < 0 || circuit.value.rollout_percent > 100
  if (!valid(draft.value) || invalidGroups || invalidRoute) {
    if (invalidGroups && groupSettings.value) groupSettings.value.open = true
    if (invalidRoute && routeSettings.value) routeSettings.value.open = true
    error.value = t('admin.adaptiveScheduler.invalid')
    return
  }
  busy.value = true
  error.value = ''
  try {
    state.value = await adaptiveSchedulerAPI.update({
      ...draft.value,
      supplier_circuit: { ...circuit.value },
      group_overrides: Object.fromEntries(Object.entries(overrides.value).map(([id, rule]) => [id, { ...rule }]))
    })
    applyPolicy(state.value)
    saved.value = true
  } catch {
    error.value = t('admin.adaptiveScheduler.saveFailed')
  } finally {
    busy.value = false
  }
}
function resetInvalidRouteRollout() {
  const value = circuit.value.rollout_percent
  if (!Number.isInteger(value) || value < 0 || value > 100) circuit.value.rollout_percent = 0
}
function addOverride() {
  if (!availableGroups.value.some(group => String(group.id) === selectedGroup.value)) return
  overrides.value[selectedGroup.value] = { ...draft.value }
  selectedGroup.value = ''
  saved.value = false
}
function removeOverride(id: string) {
  delete overrides.value[id]
  saved.value = false
}
function groupName(id: string) {
  return groups.value.find(group => String(group.id) === id)?.name ?? t('admin.adaptiveScheduler.missingGroup', { id })
}
onMounted(() => {
  void refresh()
  void getAll().then(result => { groups.value = result }).catch(() => { groupError.value = true })
})
</script>

<style scoped>
.view-button {
  @apply flex min-h-8 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-3 text-sm font-medium text-gray-500 hover:text-primary-700 focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400;
}
.view-button[aria-pressed="true"] {
  @apply bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300;
}
.extra {
  @apply border-t border-gray-100 dark:border-dark-700;
}
.extra > summary {
  @apply flex cursor-pointer list-none items-center gap-3 py-4 text-sm text-gray-700 hover:text-primary-700 dark:text-gray-200;
}
.extra > summary::-webkit-details-marker {
  display: none;
}
.extra[open] > summary .arrow {
  transform: rotate(180deg);
}
</style>
