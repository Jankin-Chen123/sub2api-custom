<template>
  <details ref="panel" data-test="performance-tuning" class="border-t border-gray-100 dark:border-dark-700">
    <summary class="flex cursor-pointer list-none items-center gap-3 py-4 text-sm">
      <Icon name="cog" size="sm" aria-hidden="true" />
      <span class="flex-1 font-medium">{{ label('tuningTitle') }}</span>
      <span class="text-xs text-gray-500 dark:text-gray-400">{{ label('tuningSummary', { gain: tuning.min_gain_percent, window: tuning.window_minutes }) }}</span>
      <Icon name="chevronDown" size="sm" class="arrow" aria-hidden="true" />
    </summary>
    <fieldset class="min-w-0 space-y-4 pb-2 text-sm" :disabled="disabled">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="min-w-0 flex-1 basis-64 leading-6">{{ label('tuningDescription') }}</p>
        <button type="button" data-test="reset-tuning" class="btn btn-secondary btn-sm" @click="tuning = defaultTuning()">
          {{ label('resetTuning') }}
        </button>
      </div>
      <fieldset class="min-w-0 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
        <legend class="px-1 font-medium">{{ label('slowThresholds') }}</legend>
        <p id="slow-help" class="hint">{{ label('slowHelp') }}</p>
        <div class="mt-3 grid grid-cols-2 gap-3 lg:grid-cols-4">
          <label v-for="(band, i) in bands" :key="band" class="min-w-0">
            <span class="block text-xs font-medium">{{ label('band' + band) }}</span>
            <span class="relative mt-1 block">
              <input v-model.number="tuning.slow_seconds[i]" class="input w-full pr-14" type="number" min="1" max="300"
                :aria-invalid="!!thresholdError(i)" :aria-describedby="thresholdError(i) ? 'slow-error' : 'slow-help'" @keydown.enter.prevent />
              <span class="unit">{{ label('seconds') }}</span>
            </span>
          </label>
        </div>
        <p v-if="slowError" id="slow-error" role="alert" class="mt-2 text-xs text-red-600 dark:text-red-400">{{ slowError }}</p>
      </fieldset>
      <div class="grid gap-x-8 gap-y-4 lg:grid-cols-2">
        <div v-for="field in tuningFields" :key="field.key" class="min-w-0 border-t border-gray-100 pt-3 dark:border-dark-700">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <label :for="'tune-' + field.key" class="font-medium">{{ label(field.label) }}</label>
            <div class="relative w-28">
              <input :id="'tune-' + field.key" v-model.number="tuning[field.key]" type="number" :data-test="field.key"
                class="input w-full pr-12" :min="field.min" :max="field.max" :aria-invalid="invalid(field)"
                :aria-describedby="'hint-' + field.key" @keydown.enter.prevent />
              <span class="unit">{{ label(field.unit) }}</span>
            </div>
          </div>
          <div :id="'hint-' + field.key" class="mt-1">
            <p :class="invalid(field) ? 'text-xs text-red-600 dark:text-red-400' : 'hint'">
              {{ label('tuningRange', { min: field.min, max: field.max, unit: label(field.unit), value: defaults[field.key] }) }}
            </p>
            <p class="hint">{{ label(field.label + 'Hint') }}</p>
            <p v-if="field.key === 'min_gain_percent' && !invalid(field)" class="mt-1 text-xs leading-5 text-primary-700 dark:text-primary-300">
              {{ label('gainExample', { limit: (100 - tuning.min_gain_percent) / 10 }) }}
            </p>
          </div>
        </div>
      </div>
    </fieldset>
  </details>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdaptiveTuning } from '@/api/admin/adaptiveScheduler'
import Icon from '@/components/icons/Icon.vue'
import { defaultTuning, tuningFields } from './adaptiveTuning'

defineProps<{ disabled: boolean }>()
const tuning = defineModel<AdaptiveTuning>({ required: true })
const { t } = useI18n()
const label = (key: string, params: Record<string, string | number> = {}) => t('admin.adaptiveScheduler.' + key, params)
const panel = ref<HTMLDetailsElement>()
const bands = [1, 2, 3, 4] as const
const defaults = defaultTuning()
const outOfRange = (value: number, min: number, max: number) => !Number.isInteger(value) || value < min || value > max
const invalid = (field: typeof tuningFields[number]) => outOfRange(tuning.value[field.key], field.min, field.max)
function thresholdError(i: number) {
  const seconds = tuning.value.slow_seconds
  if (outOfRange(seconds[i], 1, 300)) return label('slowRange')
  return i > 0 && seconds[i] < seconds[i - 1] ? label('slowOrder') : ''
}
const slowError = computed(() => bands.map((_, i) => thresholdError(i)).find(Boolean))
function validate() {
  if (!slowError.value && !tuningFields.some(invalid)) return true
  if (panel.value) panel.value.open = true
  void nextTick(() => panel.value?.querySelector<HTMLInputElement>('[aria-invalid="true"]')?.focus())
  return false
}
defineExpose({ validate })
</script>

<style scoped>
details[open] .arrow { transform: rotate(180deg); }
summary::-webkit-details-marker { display: none; }
.hint { @apply text-xs leading-5 text-gray-500 dark:text-gray-400; }
.unit { @apply pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-gray-500 dark:text-gray-400; }
input[aria-invalid="true"] { @apply border-red-500; }
</style>
