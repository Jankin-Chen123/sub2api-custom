<template>
  <div class="grid gap-4 sm:grid-cols-2">
    <label class="block text-sm" :for="prefix + '-mode'">
      {{ t('admin.adaptiveScheduler.mode') }}
      <select :id="prefix + '-mode'" :data-test="prefix + '-mode'" class="input mt-1 w-full" :value="modelValue.mode" :disabled="disabled" @change="change('mode', $event)">
        <option v-for="mode in modes" :key="mode" :value="mode">{{ t('admin.adaptiveScheduler.' + mode) }}</option>
      </select>
      <span class="mt-1 block text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.' + modelValue.mode + 'Hint') }}</span>
    </label>
    <label class="block text-sm" :for="prefix + '-profile'">
      {{ t('admin.adaptiveScheduler.profile') }}
      <select :id="prefix + '-profile'" :data-test="prefix + '-profile'" class="input mt-1 w-full" :value="modelValue.profile" :disabled="disabled" @change="change('profile', $event)">
        <option v-for="profile in profiles" :key="profile" :value="profile">{{ t('admin.adaptiveScheduler.' + profile) }}</option>
      </select>
    </label>
    <label class="block text-sm" :for="prefix + '-rollout_percent'">
      {{ t('admin.adaptiveScheduler.rollout') }}
      <input :id="prefix + '-rollout_percent'" :data-test="prefix + '-rollout_percent'" class="input mt-1 w-full" type="number" min="0" max="100" step="1" :value="modelValue.rollout_percent" :disabled="disabled" @input="change('rollout_percent', $event)" @keydown.enter.prevent />
    </label>
    <label class="block text-sm" :for="prefix + '-max_cost_premium_percent'">
      {{ t('admin.adaptiveScheduler.premium') }}
      <input :id="prefix + '-max_cost_premium_percent'" :data-test="prefix + '-max_cost_premium_percent'" class="input mt-1 w-full" type="number" min="0" max="100" step="1" :value="modelValue.max_cost_premium_percent" :disabled="disabled" @input="change('max_cost_premium_percent', $event)" @keydown.enter.prevent />
      <span class="mt-1 block text-gray-500 dark:text-gray-400">{{ t('admin.adaptiveScheduler.premiumHint') }}</span>
    </label>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { AdaptivePolicyRule } from '@/api/admin/adaptiveScheduler'

const props = defineProps<{ modelValue: AdaptivePolicyRule; prefix: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: AdaptivePolicyRule] }>()
const { t } = useI18n()
const modes = ['off', 'shadow', 'enforce'] as const
const profiles = ['economy', 'balanced', 'speed'] as const
function change(key: keyof AdaptivePolicyRule, event: Event) {
  const value = (event.target as HTMLInputElement).value
  const numeric = key === 'rollout_percent' || key === 'max_cost_premium_percent'
  emit('update:modelValue', { ...props.modelValue, [key]: numeric ? (value === '' ? NaN : Number(value)) : value })
}
</script>
