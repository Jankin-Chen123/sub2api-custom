<template>
  <div class="space-y-5">
    <fieldset class="policy-row" :disabled="disabled">
      <legend class="sr-only">{{ label('mode') }}</legend>
      <span class="pt-2 font-medium" aria-hidden="true">{{ label('mode') }}</span>
      <div class="min-w-0">
        <div class="grid grid-cols-3 gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
          <label v-for="mode in modes" :key="mode" class="min-w-0">
            <input
              type="radio" class="peer sr-only" :name="prefix + '-mode'" :value="mode"
              :data-test="prefix + '-mode-' + mode" :checked="modelValue.mode === mode"
              @change="update({ mode })"
            />
            <span class="mode-choice">{{ label(mode) }}</span>
          </label>
        </div>
        <p class="hint">{{ label(modelValue.mode + 'Hint') }}</p>
      </div>
    </fieldset>

    <div v-if="modelValue.mode === 'enforce'" class="policy-row">
      <label :for="prefix + '-rollout_percent'" class="font-medium sm:pt-2">{{ label('rollout') }}</label>
      <div>
        <div class="flex items-center gap-4">
          <input
            type="range" min="0" max="100" step="1" class="min-w-0 flex-1 accent-primary-600"
            :aria-label="label('rollout')" :value="modelValue.rollout_percent" :disabled="disabled"
            @input="numberChange('rollout_percent', $event)"
          />
          <div class="relative w-24">
            <input
              :id="prefix + '-rollout_percent'" :data-test="prefix + '-rollout_percent'"
              class="input w-full pr-7" type="number" min="0" max="100" step="1"
              :value="modelValue.rollout_percent" :disabled="disabled"
              @input="numberChange('rollout_percent', $event)" @keydown.enter.prevent
            />
            <span class="suffix">%</span>
          </div>
        </div>
        <p v-if="validPercent(modelValue.rollout_percent)" class="hint" :class="{ 'text-amber-700 dark:text-amber-400': modelValue.rollout_percent === 0 }">
          {{ modelValue.rollout_percent ? t('admin.adaptiveScheduler.rolloutExample', { percent: modelValue.rollout_percent }) : label('zeroRollout') }}
        </p>
        <p v-else class="mt-1 text-xs text-red-600">{{ label('invalid') }}</p>
      </div>
    </div>

    <template v-if="modelValue.mode !== 'off'">
      <fieldset class="policy-row" :disabled="disabled">
        <legend class="sr-only">{{ label('profile') }}</legend>
        <span class="font-medium sm:pt-3" aria-hidden="true">{{ label('profile') }}</span>
        <div class="grid gap-2 sm:grid-cols-3">
          <label v-for="profile in profiles" :key="profile.key" class="min-w-0">
            <input
              type="radio" class="peer sr-only" :name="prefix + '-profile'" :value="profile.key"
              :data-test="prefix + '-profile-' + profile.key" :checked="modelValue.profile === profile.key"
              @change="update({ profile: profile.key })"
            />
            <span class="profile-choice">
              <span class="flex items-center gap-2 font-medium">
                <Icon :name="profile.icon" size="sm" aria-hidden="true" />
                {{ label(profile.key) }}
                <Icon v-if="modelValue.profile === profile.key" name="check" size="sm" class="ml-auto hidden sm:block" aria-hidden="true" />
              </span>
              <span class="text-xs leading-5 opacity-85">{{ label(profile.key + 'Hint') }}</span>
            </span>
          </label>
        </div>
      </fieldset>
      <div class="policy-row">
        <label class="font-medium sm:pt-2" :for="prefix + '-max_cost_premium_percent'">{{ label('premium') }}</label>
        <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
          <div class="relative w-24">
            <input
              :id="prefix + '-max_cost_premium_percent'" :data-test="prefix + '-max_cost_premium_percent'"
              class="input w-full pr-7" type="number" min="0" max="100" step="1"
              :value="modelValue.max_cost_premium_percent" :disabled="disabled"
              @input="numberChange('max_cost_premium_percent', $event)" @keydown.enter.prevent
            />
            <span class="suffix">%</span>
          </div>
          <p v-if="validPercent(modelValue.max_cost_premium_percent)" class="min-w-[9rem] flex-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
            {{ modelValue.max_cost_premium_percent === 0 ? label('premiumHint') : t('admin.adaptiveScheduler.premiumExample', { limit: (1 + modelValue.max_cost_premium_percent / 100).toFixed(2) }) }}
          </p>
          <p v-else class="text-xs text-red-600">{{ label('invalid') }}</p>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { AdaptivePolicyRule } from '@/api/admin/adaptiveScheduler'

const props = defineProps<{ modelValue: AdaptivePolicyRule; prefix: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: AdaptivePolicyRule] }>()
const { t } = useI18n()
const label = (key: string) => t('admin.adaptiveScheduler.' + key)
const modes = ['off', 'shadow', 'enforce'] as const
const profiles = [
  { key: 'economy', icon: 'dollar' },
  { key: 'balanced', icon: 'chartBar' },
  { key: 'speed', icon: 'bolt' }
] as const

function validPercent(value: number) {
  return Number.isInteger(value) && value >= 0 && value <= 100
}
function update(patch: Partial<AdaptivePolicyRule>) {
  const rule = { ...props.modelValue, ...patch }
  // Hidden fields must remain valid if a partially edited input is collapsed.
  if (rule.mode !== 'enforce' && !validPercent(rule.rollout_percent)) rule.rollout_percent = 0
  if (rule.mode === 'off' && !validPercent(rule.max_cost_premium_percent)) rule.max_cost_premium_percent = 0
  emit('update:modelValue', rule)
}
function numberChange(key: 'rollout_percent' | 'max_cost_premium_percent', event: Event) {
  update({ [key]: (event.target as HTMLInputElement).valueAsNumber })
}
</script>

<style scoped>
.policy-row {
  @apply grid min-w-0 gap-2 text-sm text-gray-800 dark:text-gray-200 sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-5;
}
.mode-choice {
  @apply flex h-full min-h-9 cursor-pointer items-center justify-center rounded-lg px-1 py-1 text-center text-xs font-medium text-gray-600 transition-colors hover:text-primary-700 peer-checked:bg-white peer-checked:text-primary-700 peer-checked:shadow-sm peer-focus-visible:ring-2 peer-focus-visible:ring-primary-500 peer-disabled:cursor-wait dark:text-gray-300 dark:peer-checked:bg-dark-700 dark:peer-checked:text-primary-300 sm:text-sm;
}
.profile-choice {
  @apply flex h-full cursor-pointer flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-xl border border-gray-200 px-3 py-3 text-gray-700 transition-colors hover:border-primary-400 peer-checked:border-primary-500 peer-checked:bg-primary-50 peer-checked:text-primary-800 peer-focus-visible:ring-2 peer-focus-visible:ring-primary-500 peer-disabled:cursor-wait dark:border-dark-600 dark:text-gray-300 dark:peer-checked:bg-primary-900/20 dark:peer-checked:text-primary-200 sm:block sm:space-y-1;
}
.hint {
  @apply mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400;
}
.suffix {
  @apply pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-gray-500;
}
</style>
