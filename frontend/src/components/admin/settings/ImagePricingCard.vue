<template>
  <section id="image-pricing" class="card scroll-mt-20 p-5 sm:p-6" data-testid="image-pricing-card">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ label('title') }}</h2>
      <span v-if="dirty" class="text-xs font-medium text-amber-700 dark:text-amber-300">{{ label('unsaved') }}</span>
    </div>
    <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ label('description') }}</p>
    <p v-if="loading" class="mt-4 text-sm text-gray-500" role="status">{{ t('common.loading') }}</p>
    <div v-else-if="failed" class="mt-4 flex flex-wrap items-center gap-3">
      <span class="text-sm text-red-600 dark:text-red-400">{{ label('error') }}</span>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ label('retry') }}</button>
    </div>
    <fieldset v-else-if="draft" :disabled="saving || busy" class="mt-5 min-w-0 space-y-5">
      <fieldset>
        <legend class="mb-2 text-sm font-medium text-gray-700 dark:text-gray-200">{{ label('default') }}</legend>
        <div class="grid gap-3 sm:grid-cols-2">
          <label v-for="mode in modes" :key="mode" class="flex cursor-pointer items-start gap-3 rounded-xl border p-3.5"
            :class="draft.default_mode === mode ? 'border-primary-500 bg-primary-50/60 dark:bg-primary-950/30' : 'border-gray-200 dark:border-dark-600'">
            <input v-model="draft.default_mode" type="radio" name="image-pricing-mode" :value="mode" class="mt-1" />
            <span>
              <span class="block text-sm font-semibold text-gray-900 dark:text-gray-100">{{ label(mode) }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label(mode + 'Hint') }}</span>
            </span>
          </label>
        </div>
      </fieldset>

      <details class="rounded-xl border border-gray-200 px-4 py-3 dark:border-dark-600">
        <summary class="cursor-pointer text-sm font-medium text-gray-700 dark:text-gray-200">
          {{ label('groups') }} · {{ Object.keys(draft.group_modes).length }}
        </summary>
        <p v-if="groupError || !groups.length" class="mt-3 text-xs text-gray-500">{{ label(groupError ? 'groupsError' : 'noGroups') }}</p>
        <div v-else class="mt-3 grid gap-3 sm:grid-cols-2">
          <label v-for="group in groups" :key="group.id" class="min-w-0 text-sm">
            <span class="mb-1 block truncate">{{ group.name }} · #{{ group.id }}</span>
            <select class="input w-full" :data-testid="'pricing-group-' + group.id"
              :value="draft.group_modes[group.id] || ''" @change="changeGroup(group.id, $event)">
              <option value="">{{ label('follow') }} · {{ label(draft.default_mode) }}</option>
              <option v-for="mode in modes" :key="mode" :value="mode">{{ label(mode) }}</option>
            </select>
          </label>
        </div>
      </details>

      <div class="space-y-3">
        <p v-if="draft.default_mode === 'group'" class="rounded-lg bg-amber-50 p-3 text-xs leading-5 text-amber-800 dark:bg-amber-950/30 dark:text-amber-200">{{ label('groupActive') }}</p>
        <p v-if="!modelNames.length" class="text-sm text-amber-700 dark:text-amber-300">{{ label('empty') }}</p>
        <div v-else class="flex flex-wrap items-end justify-between gap-3">
          <label class="block w-full min-w-0 sm:max-w-xs">
            <span class="mb-1 block text-sm font-medium">{{ label('model') }}</span>
            <select v-model="model" class="input w-full" data-testid="price-model">
              <option v-for="id in modelNames" :key="id" :value="id">{{ id }}</option>
            </select>
          </label>
          <button type="button" data-testid="reset-price-model" class="btn btn-secondary btn-sm" :disabled="!hasOverrides" @click="resetModel">{{ label('reset') }}</button>
        </div>
        <p v-if="modelNames.length" class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('catalog') }} {{ label('auto') }}</p>
        <div v-if="visibleRows.length" class="overflow-hidden rounded-xl border border-gray-200 dark:border-dark-600">
          <div class="hidden grid-cols-[2fr_1fr_1.3fr_1fr] gap-4 bg-gray-50 px-4 py-2.5 text-xs font-medium text-gray-500 dark:bg-dark-800 sm:grid">
            <span>{{ label('channel') }}</span><span>{{ label('cost') }}</span><span>{{ label('sale') }}</span><span>{{ label('profit') }}</span>
          </div>
          <div v-for="row in visibleRows" :key="row.key" class="grid grid-cols-2 items-center gap-x-4 gap-y-2 border-t border-gray-100 px-4 py-3 text-sm first:border-0 dark:border-dark-700 sm:grid-cols-[2fr_1fr_1.3fr_1fr]">
            <div class="min-w-0">
              <span class="font-medium">{{ t('imageWorkbench.form.channels.' + row.channel) }} {{ row.tier }}</span>
              <span v-if="row.tier" class="block text-xs text-gray-500 dark:text-gray-400">{{ label(row.premium ? 'premium' : 'regular') }}</span>
            </div>
            <div class="tabular-nums text-gray-600 dark:text-gray-300">
              <span class="block text-xs text-gray-500 sm:hidden">{{ label('cost') }}</span>{{ range(row, item => item.cost) }}
            </div>
            <label class="min-w-0">
              <span class="block text-xs text-gray-500 sm:sr-only">{{ label('sale') }}</span>
              <input type="number" @keydown.enter.prevent step="0.000001" :min="row.cost" max="1000000" class="input w-full tabular-nums"
                :aria-label="row.key" :data-testid="'price-' + row.key" :aria-invalid="invalid(row)"
                :placeholder="row.variants?.length ? range(row, item => item.automatic) : String(row.automatic)" :value="draft.prices[row.key] ?? ''" @input="setPrice(row.key, $event)" />
            </label>
            <div class="tabular-nums" :class="invalid(row) ? 'text-red-600' : 'text-emerald-700 dark:text-emerald-400'">
              <span class="block text-xs text-gray-500 sm:hidden">{{ label('profit') }}</span>
              {{ range(row, item => (draft?.prices[row.key] ?? item.automatic) - item.cost) }}
            </div>
          </div>
        </div>
      </div>
      <div v-if="unavailableEdits.length" role="alert" class="space-y-2 rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
        <p>{{ label('unavailableEdits') }}</p>
        <p class="break-all text-xs">{{ unavailableEdits.join(', ') }}</p>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="discard-unavailable" @click="discardUnavailable">{{ label('discardUnavailable') }}</button>
      </div>
      <p v-if="invalidRow" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('admin.settings.imagePricing.below', { model: invalidRow.model }) }}</p>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <p class="max-w-2xl flex-1 basis-80 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('floor') }}</p>
        <button type="button" class="btn btn-primary btn-sm" data-testid="save-image-pricing"
          :disabled="saving || !dirty || !!invalidRow || !!unavailableEdits.length" @click="save()">{{ saving ? t('common.loading') : label('save') }}</button>
      </div>
    </fieldset>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { CangyuanPricing, ImagePriceRow, ImagePricingView, ImagePricingMode } from '@/api/admin/settings'
import { useAppStore } from '@/stores'

const props = defineProps<{ active: boolean; busy?: boolean }>()
const { t } = useI18n()
const label = (key: string) => t('admin.settings.imagePricing.' + key)
const app = useAppStore()
const modes: ImagePricingMode[] = ['system', 'group']
const loading = ref(false)
const saving = ref(false)
const failed = ref(false)
const groupError = ref(false)
const rows = ref<ImagePriceRow[]>([])
const groups = ref<{ id: number; name: string }[]>([])
const model = ref('')
const draft = ref<CangyuanPricing>()
const saved = ref<CangyuanPricing>()
const modelNames = computed(() => [...new Set(rows.value.map(row => row.model))])
const visibleRows = computed(() => rows.value.filter(row => row.model === model.value))
const hasOverrides = computed(() => visibleRows.value.some(row => draft.value?.prices[row.key] != null))
const dirty = computed(() => !!draft.value && JSON.stringify(saved.value) !== JSON.stringify(draft.value))
const invalidRow = computed(() => rows.value.find(invalid))
const unavailableEdits = computed(() => {
  const before = saved.value?.prices ?? {}
  const after = draft.value?.prices ?? {}
  const available = new Set(rows.value.map(row => row.key))
  return [...new Set([...Object.keys(before), ...Object.keys(after)])]
    .filter(key => !available.has(key) && before[key] !== after[key])
})

function discardUnavailable() {
  if (!draft.value || !saved.value) return
  for (const key of unavailableEdits.value) {
    const original = saved.value.prices[key]
    if (original == null) delete draft.value.prices[key]
    else draft.value.prices[key] = original
  }
}

function invalid(row: ImagePriceRow) {
  const value = draft.value?.prices[row.key]
  return value != null && (!Number.isFinite(value) || value < row.cost || value > 1e6 || Math.round(value * 1e6) / 1e6 !== value)
}

function money(value: number) {
  return Number.isFinite(value) ? '$' + String(Math.round(value * 1e6) / 1e6) : '—'
}

function range(row: ImagePriceRow, select: (item: Pick<ImagePriceRow, 'cost' | 'automatic'>) => number) {
  const values = (row.variants?.length ? row.variants : [row]).map(select)
  const min = Math.min(...values)
  const max = Math.max(...values)
  return money(min) + (money(min) === money(max) ? '' : ' – ' + money(max))
}

function applyView(view: ImagePricingView, keepDraft = false) {
  rows.value = view.rows
  if (!modelNames.value.includes(model.value)) model.value = modelNames.value[0] || ''
  if (keepDraft) return
  draft.value = { default_mode: view.settings.default_mode, group_modes: { ...view.settings.group_modes }, prices: { ...view.settings.prices } }
  saved.value = { ...draft.value, group_modes: { ...draft.value.group_modes }, prices: { ...draft.value.prices } }
}

async function load() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  groupError.value = false
  try {
    const [view, allGroups] = await Promise.all([
      adminAPI.settings.getImagePricing(),
      adminAPI.groups.getAllIncludingInactive().catch(() => { groupError.value = true; return [] })
    ])
    groups.value = allGroups.filter(group => group.platform === 'openai')
    applyView(view, dirty.value)
    if (window.location.hash === '#image-pricing') {
      document.getElementById('image-pricing')?.scrollIntoView?.({ block: 'start' })
    }
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

function changeGroup(id: number, event: Event) {
  if (!draft.value) return
  const value = (event.target as HTMLSelectElement).value
  if (value === 'system' || value === 'group') draft.value.group_modes[id] = value
  else delete draft.value.group_modes[id]
}

function setPrice(key: string, event: Event) {
  if (!draft.value) return
  const input = event.target as HTMLInputElement
  if (input.value === '' && !input.validity.badInput) delete draft.value.prices[key]
  else draft.value.prices[key] = input.valueAsNumber
}

function resetModel() {
  if (!draft.value) return
  for (const row of visibleRows.value) delete draft.value.prices[row.key]
}

async function save(combined = false): Promise<boolean> {
  if (!draft.value || !dirty.value || invalidRow.value || unavailableEdits.value.length || saving.value) return false
  saving.value = true
  try {
    applyView(await adminAPI.settings.updateImagePricing(draft.value))
    if (!combined) app.showSuccess(label('saved'))
    return true
  } catch {
    app.showError(label(combined ? 'partialSave' : 'saveError'))
    return false
  } finally {
    saving.value = false
  }
}

function refresh() {
  if (!saving.value) void load()
}
defineExpose({ dirty, saving, invalidRow, unavailableEdits, save, refresh })

watch(() => props.active, active => {
  if (active && !dirty.value && !saving.value) void load()
}, { immediate: true })
</script>
