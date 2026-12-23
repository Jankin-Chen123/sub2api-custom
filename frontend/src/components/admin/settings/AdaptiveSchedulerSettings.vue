<template>
  <section class="card" data-testid="adaptive-scheduler-settings" :aria-label="t('admin.adaptiveScheduler.title')">
    <header class="border-b border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.adaptiveScheduler.title') }}</h2>
      <p class="mt-1 text-sm leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.description') }}</p>
    </header>

    <p v-if="!state && busy" class="p-5 text-sm" role="status">{{ t('common.loading') }}</p>
    <p v-if="state?.config_error" role="alert" class="mx-5 mt-4 text-sm text-amber-700 dark:text-amber-400">
      {{ t('admin.adaptiveScheduler.' + (state.config_error === 'invalid_policy' ? 'invalidPolicy' : 'unavailable')) }}
    </p>
    <div data-test="policy-editor">
      <template v-if="state">
        <div class="space-y-5 p-5 sm:p-6">
          <p v-if="state.legacy_health_mode" class="text-sm text-amber-700 dark:text-amber-400" role="status">
            {{ t(state.legacy_health_mode === 'enabled' ? 'admin.adaptiveScheduler.legacyEnabled' : 'admin.adaptiveScheduler.legacyShadow') }}
          </p>
          <AdaptivePolicyFields v-model="draft" prefix="adaptive-global" :disabled="busy" />
          <details data-test="performance-tuning" class="extra">
            <summary>
              <Icon name="cog" size="sm" aria-hidden="true" />
              <span class="flex-1 font-medium">{{ t('admin.adaptiveScheduler.tuningTitle') }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.tuningSummary', { gain: tuning.min_gain_percent, window: tuning.window_minutes }) }}</span>
              <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
            </summary>
            <fieldset class="space-y-3 pb-5" :disabled="busy">
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.tuningDescription') }}</p>
              <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                <label class="text-sm">{{ t('admin.adaptiveScheduler.slowThresholds') }}
                  <div class="mt-1 grid grid-cols-4 gap-2">
                    <input v-for="(_, index) in tuning.slow_seconds" :key="index" v-model.number="tuning.slow_seconds[index]" class="input min-w-0" type="number" min="1" max="300" :aria-label="t('admin.adaptiveScheduler.slowThreshold', { index: index + 1 })" />
                  </div>
                </label>
                <label class="text-sm">{{ t('admin.adaptiveScheduler.minGain') }}
                  <input v-model.number="tuning.min_gain_percent" class="input mt-1 w-full" type="number" min="5" max="90" />
                </label>
                <label class="text-sm">{{ t('admin.adaptiveScheduler.holdMinutes') }}
                  <input v-model.number="tuning.hold_minutes" class="input mt-1 w-full" type="number" min="1" max="60" />
                </label>
                <label class="text-sm">{{ t('admin.adaptiveScheduler.windowMinutes') }}
                  <input v-model.number="tuning.window_minutes" class="input mt-1 w-full" type="number" min="5" max="120" />
                </label>
                <label class="text-sm">{{ t('admin.adaptiveScheduler.explorationPercent') }}
                  <input v-model.number="tuning.exploration_percent" class="input mt-1 w-full" type="number" min="0" max="20" />
                </label>
              </div>
            </fieldset>
          </details>
          <details v-if="state.telemetry.recent_decisions.length" data-test="decision-history" class="extra">
            <summary>
              <Icon name="chartBar" size="sm" aria-hidden="true" />
              <span class="flex-1 font-medium">{{ t('admin.adaptiveScheduler.decisionHistory') }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ state.telemetry.decisions }}</span>
              <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
            </summary>
            <div class="space-y-2 pb-5 text-xs">
              <div v-for="decision in state.telemetry.recent_decisions.slice(0, 8)" :key="decision.at + decision.request_id" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-900">
                <div class="flex flex-wrap gap-x-3 gap-y-1 font-medium">
                  <span>{{ decision.reason }}</span><span>{{ decision.model }}</span><span>{{ decision.group_id }}</span>
                  <span v-if="decision.usage_id" class="font-mono text-gray-500">{{ decision.usage_id }}</span>
                </div>
                <div v-if="decision.candidates?.length" class="mt-2 space-y-1 text-gray-500 dark:text-gray-400">
                  <div v-for="candidate in decision.candidates" :key="candidate.account_id + candidate.reason">
                    #{{ candidate.account_id }} · {{ candidate.reason }}
                    <template v-if="candidate.ttft_ms"> · {{ Math.round(candidate.ttft_ms) }}ms TTFT</template>
                    <template v-if="candidate.tps"> · {{ candidate.tps.toFixed(1) }} TPS</template>
                  </div>
                </div>
              </div>
            </div>
          </details>
          <details v-if="state.telemetry.recent_models.length" data-test="performance-history" class="extra">
            <summary>
              <Icon name="chart" size="sm" aria-hidden="true" />
              <span class="flex-1 font-medium">{{ t('admin.adaptiveScheduler.performanceHistory') }}</span>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ state.telemetry.recent_models.length }}</span>
              <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
            </summary>
            <div class="overflow-x-auto pb-5">
              <table class="w-full min-w-[40rem] text-left text-xs">
                <thead><tr class="text-gray-500"><th class="px-2 py-1">{{ t('admin.adaptiveScheduler.model') }}</th><th class="px-2 py-1">{{ t('admin.adaptiveScheduler.account') }}</th><th class="px-2 py-1">{{ t('admin.adaptiveScheduler.ttft') }}</th><th class="px-2 py-1">{{ t('admin.adaptiveScheduler.tps') }}</th><th class="px-2 py-1">{{ t('admin.adaptiveScheduler.successRate') }}</th></tr></thead>
                <tbody>
                  <tr v-for="row in state.telemetry.recent_models.slice(0, 12)" :key="row.account_id + row.platform + row.model" class="border-t border-gray-100 dark:border-dark-700">
                    <td class="px-2 py-1 font-mono">{{ row.model }}</td><td class="px-2 py-1">{{ row.account_id }}</td>
                    <td class="px-2 py-1">{{ row.semantic_ttft_ms ? Math.round(row.semantic_ttft_ms) + 'ms' : '-' }}</td>
                    <td class="px-2 py-1">{{ row.tps ? row.tps.toFixed(1) : '-' }}</td>
                    <td class="px-2 py-1">{{ row.attempts ? Math.round(row.completed / row.attempts * 100) + '%' : '-' }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </details>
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
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adaptiveSchedulerAPI, type AdaptivePolicyRule, type AdaptiveSchedulerState, type AdaptiveTuning, type SupplierCircuitPolicy } from '@/api/admin/adaptiveScheduler'
import { getAll } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import AdaptivePolicyFields from './AdaptivePolicyFields.vue'

withDefaults(defineProps<{ activeProbes?: boolean }>(), { activeProbes: true })

const { t } = useI18n()
const groupSettings = ref<HTMLDetailsElement>()
const routeSettings = ref<HTMLDetailsElement>()
const state = ref<AdaptiveSchedulerState | null>(null)
const draft = ref<AdaptivePolicyRule>({ mode: 'off', profile: 'balanced', rollout_percent: 0, max_cost_premium_percent: 0 })
const defaultTuning = (): AdaptiveTuning => ({ slow_seconds: [5, 10, 15, 30], min_gain_percent: 30, hold_minutes: 5, window_minutes: 30, exploration_percent: 5 })
const tuning = ref<AdaptiveTuning>(defaultTuning())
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
  const { group_overrides, supplier_circuit, tuning: policyTuning, ...rule } = state.value.policy
  const route = supplier_circuit ?? { mode: 'off', rollout_percent: 0 }
  return JSON.stringify([draft.value, tuning.value, circuit.value, overrides.value]) !==
    JSON.stringify([rule, policyTuning ?? defaultTuning(), route, group_overrides ?? {}])
})
const overrideCount = computed(() => Object.keys(overrides.value).length)
watch([draft, tuning, circuit, overrides], () => {
  saved.value = false
}, { deep: true, flush: 'sync' })
const availableGroups = computed(() => groups.value.filter(group => !overrides.value[String(group.id)]))

function applyPolicy(result: AdaptiveSchedulerState) {
  const { group_overrides, supplier_circuit, tuning: policyTuning, ...rule } = result.policy
  draft.value = { ...rule }
  tuning.value = policyTuning ? { ...defaultTuning(), ...policyTuning, slow_seconds: [...policyTuning.slow_seconds] as AdaptiveTuning['slow_seconds'] } : defaultTuning()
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
  const invalidTuning = tuning.value.slow_seconds.some((value, index) =>
    !Number.isInteger(value) || value < 1 || value > 300 || (index > 0 && tuning.value.slow_seconds[index - 1] > value)
  ) || !Number.isInteger(tuning.value.min_gain_percent) || tuning.value.min_gain_percent < 5 || tuning.value.min_gain_percent > 90 ||
    !Number.isInteger(tuning.value.hold_minutes) || tuning.value.hold_minutes < 1 || tuning.value.hold_minutes > 60 ||
    !Number.isInteger(tuning.value.window_minutes) || tuning.value.window_minutes < 5 || tuning.value.window_minutes > 120 ||
    !Number.isInteger(tuning.value.exploration_percent) || tuning.value.exploration_percent < 0 || tuning.value.exploration_percent > 20
  if (!valid(draft.value) || invalidGroups || invalidRoute || invalidTuning) {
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
      tuning: { ...tuning.value, slow_seconds: [...tuning.value.slow_seconds] },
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
