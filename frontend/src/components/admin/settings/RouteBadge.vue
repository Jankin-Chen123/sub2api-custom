<template>
  <span class="route-badge" :class="[tone(value), { chip: name, selected }]">
    <i aria-hidden="true"></i>
    <span v-if="name" class="break-all font-medium">{{ name }}</span>
    <span :class="{ 'text-xs': name }">{{ t('admin.adaptiveScheduler.routes.' + value) }}</span>
  </span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { tone } from './routeStatus'
defineProps<{ value: string; name?: string; selected?: boolean }>()
const { t } = useI18n()
</script>

<style scoped>
.route-badge {
  @apply inline-flex max-w-full items-center gap-1.5 text-xs font-medium leading-5;
}
i { @apply h-1.5 w-1.5 shrink-0 rounded-full bg-current; }
.chip { @apply rounded-lg border px-2.5 py-1 text-left text-sm transition-colors; }
.good { @apply text-emerald-700 dark:text-emerald-400; }
.good.chip { @apply border-emerald-200/80 bg-emerald-50/60 dark:border-emerald-800 dark:bg-emerald-900/25; }
.bad { @apply text-rose-700 dark:text-rose-400; }
.bad.chip { @apply border-rose-200 bg-rose-50 dark:border-rose-800 dark:bg-rose-900/25; }
.warn { @apply text-amber-700 dark:text-amber-400; }
.warn.chip { @apply border-amber-200 bg-amber-50 dark:border-amber-800 dark:bg-amber-900/25; }
.off { @apply text-gray-700 dark:text-gray-300; }
.muted { @apply text-gray-500 dark:text-gray-400; }
.off.chip, .muted.chip { @apply border-gray-200 bg-gray-100/60 dark:border-dark-600 dark:bg-dark-800; }
.chip.selected, .chip:hover { border-color: currentColor; }
</style>
