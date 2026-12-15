<template>
  <section class="card space-y-5 p-6" data-testid="adaptive-scheduler-settings" :aria-label="t('admin.adaptiveScheduler.title')">
    <div>
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.adaptiveScheduler.title') }}</h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.description') }}</p>
    </div>
    <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <p v-if="state?.config_error" role="alert" class="text-sm text-amber-700 dark:text-amber-400">
      {{ t('admin.adaptiveScheduler.' + (state.config_error === 'invalid_policy' ? 'invalidPolicy' : 'unavailable')) }}
    </p>
    <p v-if="!state && busy" role="status">{{ t('common.loading') }}</p>
    <template v-if="state">
      <div class="rounded-lg border border-gray-200 bg-gray-50 p-4 text-sm dark:border-dark-600 dark:bg-dark-800">
        <p class="font-medium">{{ t('admin.adaptiveScheduler.signals') }}</p>
        <p class="mt-1 text-gray-600 dark:text-gray-300">
          {{ t(activeProbes ? 'admin.adaptiveScheduler.withProbes' : 'admin.adaptiveScheduler.trafficOnly') }}
        </p>
        <p v-if="state.legacy_health_mode" class="mt-2 text-amber-700 dark:text-amber-400" role="status">
          {{ t(state.legacy_health_mode === 'enabled' ? 'admin.adaptiveScheduler.legacyEnabled' : 'admin.adaptiveScheduler.legacyShadow') }}
        </p>
      </div>
      <AdaptivePolicyFields v-model="draft" prefix="adaptive-global" :disabled="busy" />
      <fieldset class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700" :disabled="busy">
        <legend class="pt-4 font-medium">{{ t('admin.adaptiveScheduler.supplierCircuit.title') }}</legend>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.description') }}</p>
        <div class="grid gap-4 sm:grid-cols-2">
          <label for="supplier-circuit-mode" class="text-sm">
            {{ t('admin.adaptiveScheduler.mode') }}
            <select id="supplier-circuit-mode" v-model="circuit.mode" class="input mt-1 w-full" data-test="supplier-circuit-mode">
              <option v-for="mode in ['off', 'shadow', 'enforce']" :key="mode" :value="mode">{{ t('admin.adaptiveScheduler.' + mode) }}</option>
            </select>
          </label>
          <label for="supplier-circuit-rollout" class="text-sm">
            {{ t('admin.adaptiveScheduler.rollout') }}
            <input id="supplier-circuit-rollout" v-model.number="circuit.rollout_percent" class="input mt-1 w-full" data-test="supplier-circuit-rollout" type="number" min="0" max="100" step="1" :disabled="circuit.mode !== 'enforce'" />
          </label>
        </div>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.' + circuit.mode + 'Hint') }}</p>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.scopeHint') }}</p>
      </fieldset>
      <div class="space-y-3">
        <h3 class="font-medium">{{ t('admin.adaptiveScheduler.groups') }}</h3>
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
    </template>
    <div class="flex flex-wrap items-center gap-3">
      <button type="button" data-test="save" class="btn btn-primary" :disabled="busy || !state || state.config_error === 'unavailable'" @click="save">{{ t('admin.adaptiveScheduler.save') }}</button>
      <button type="button" data-test="refresh" class="btn btn-secondary" :disabled="busy" @click="refresh">{{ t('admin.adaptiveScheduler.refresh') }}</button>
      <span v-if="saved" role="status" class="text-sm text-green-700 dark:text-green-400">{{ t('admin.adaptiveScheduler.saved') }}</span>
    </div>
    <template v-if="state">
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.memoryHint') }}</p>
      <div v-if="state.telemetry.supplier_circuit" class="space-y-3" data-test="supplier-circuit-telemetry">
        <h3 class="font-medium">{{ t('admin.adaptiveScheduler.supplierCircuit.observations') }}</h3>
        <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div v-for="metric in circuitMetrics" :key="metric">
            <dt class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.supplierCircuit.' + metric) }}</dt>
            <dd class="mt-1 font-mono text-lg">{{ state.telemetry.supplier_circuit[metric] }}</dd>
          </div>
        </dl>
      </div>
      <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div v-for="metric in metrics" :key="metric">
          <dt class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.' + metric) }}</dt>
          <dd class="mt-1 font-mono text-lg">{{ state.telemetry[metric] ?? 0 }}</dd>
        </div>
      </dl>
      <div>
        <h3 class="font-medium">{{ t('admin.adaptiveScheduler.models') }}</h3>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.timingHint') }}</p>
        <p v-if="!state.telemetry.recent_models?.length" class="mt-3 text-sm">{{ t('admin.adaptiveScheduler.noData') }}</p>
        <ul v-else class="mt-3 divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="row in state.telemetry.recent_models" :key="row.account_id + ':' + row.platform + ':' + row.model" class="grid gap-2 py-3 text-sm sm:grid-cols-3">
            <div class="min-w-0 break-words"><span class="font-medium">{{ row.model }}</span><p class="text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.account') }} #{{ row.account_id }} · {{ row.platform }}</p></div>
            <div><p>{{ t('admin.adaptiveScheduler.semantic') }} {{ milliseconds(row.semantic_ttft_ms) }}</p><p>{{ t('admin.adaptiveScheduler.firstEvent') }} {{ milliseconds(row.first_event_ms) }}</p></div>
            <div><p>{{ t('admin.adaptiveScheduler.sample', { count: row.attempts }) }}</p><p>{{ t('admin.adaptiveScheduler.completed') }} {{ row.completed }} · {{ t('admin.adaptiveScheduler.failed') }} {{ row.failed }} · {{ t('admin.adaptiveScheduler.incomplete') }} {{ row.incomplete }}</p></div>
          </li>
        </ul>
      </div>
      <details>
        <summary class="cursor-pointer font-medium">{{ t('admin.adaptiveScheduler.decisionList') }}</summary>
        <p v-if="!state.telemetry.recent_decisions?.length" class="mt-3 text-sm">{{ t('admin.adaptiveScheduler.noData') }}</p>
        <ol v-else class="mt-3 divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="(row, index) in state.telemetry.recent_decisions" :key="index" class="space-y-1 py-3 text-sm">
            <p class="flex flex-wrap gap-x-3"><span class="break-all font-medium">{{ row.model }}</span><span>{{ t('admin.adaptiveScheduler.groupId', { id: row.group_id }) }}</span><time>{{ dateTime(row.at) }}</time></p>
            <p class="flex flex-wrap gap-x-3"><span>{{ t('admin.adaptiveScheduler.baseline') }} {{ account(row.baseline_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.proposed') }} {{ account(row.proposed_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.selected') }} {{ account(row.selected_account_id) }}</span><span>{{ t('admin.adaptiveScheduler.' + (row.applied ? 'enforced' : 'observed')) }}</span></p>
            <p class="break-words text-gray-500 dark:text-gray-400">{{ reasonLabel(row.reason) }}</p>
            <p v-if="row.probe_health_used" class="text-primary-700 dark:text-primary-300">{{ t('admin.adaptiveScheduler.probeUsed') }}</p>
            <p v-if="row.request_id" class="break-all font-mono text-xs text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.requestId') }} {{ row.request_id }}</p>
          </li>
        </ol>
      </details>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adaptiveSchedulerAPI, type AdaptivePolicyRule, type AdaptiveSchedulerState, type SupplierCircuitPolicy } from '@/api/admin/adaptiveScheduler'
import { getAll } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import AdaptivePolicyFields from './AdaptivePolicyFields.vue'

withDefaults(defineProps<{ activeProbes?: boolean }>(), { activeProbes: true })

const { t } = useI18n()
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
const metrics = ['decisions', 'differences', 'applied', 'attempts', 'completed', 'failed', 'incomplete', 'canceled'] as const
const circuitMetrics = ['tracked_routes', 'open_routes', 'half_open_routes', 'opened', 'would_avoid', 'avoided', 'half_open_attempts', 'recovered'] as const
const availableGroups = computed(() => groups.value.filter(group => !overrides.value[String(group.id)]))
const reasons = ['probe_health', 'ranked', 'exploration', 'insufficient_evidence', 'cost_guard', 'existing_affinity', 'no_comparable_candidates', 'outside_rollout', 'supplier_open', 'supplier_half_open']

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
    if (!state.value) applyPolicy(result)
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
  if (!valid(draft.value) || !Object.values(overrides.value).every(valid) ||
    !['off', 'shadow', 'enforce'].includes(circuit.value.mode) || !Number.isInteger(circuit.value.rollout_percent) ||
    circuit.value.rollout_percent < 0 || circuit.value.rollout_percent > 100) {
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
function milliseconds(value?: number) { return value == null || !Number.isFinite(value) ? '—' : (value / 1000).toFixed(2) + ' s' }
function account(id: number) { return id > 0 ? '#' + id : '—' }
function dateTime(value: string) { const date = new Date(value); return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString() }
function reasonLabel(value: string) {
  return reasons.includes(value) ? t('admin.adaptiveScheduler.reasons.' + value) : t('admin.adaptiveScheduler.reasonFallback')
}
onMounted(() => {
  void refresh()
  void getAll().then(result => { groups.value = result }).catch(() => { groupError.value = true })
})
</script>
