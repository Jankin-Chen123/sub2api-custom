<template>
  <div class="space-y-3 rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-900" data-test="route-details">
    <div class="flex flex-wrap items-center gap-3">
      <strong class="break-all">{{ model.name }}</strong>
      <RouteBadge :value="health(model)" />
      <button type="button" class="ml-auto text-xs text-primary-700 dark:text-primary-300" @click="$emit('close')">{{ label('close') }}</button>
    </div>
    <dl class="flex flex-wrap gap-x-8 gap-y-2">
      <div><dt>{{ label('name') }}</dt><dd>{{ account.name }}</dd></div>
      <div v-if="model.upstream"><dt>{{ label('upstream') }}</dt><dd>{{ model.upstream }}</dd></div>
      <div><dt>{{ label('schedule') }}</dt><dd><RouteBadge :value="eligibility(model, model)" /></dd></div>
      <div v-if="until"><dt>{{ label('until') }}</dt><dd>{{ until }}</dd></div>
    </dl>
    <div v-if="performance" class="flex flex-wrap items-center gap-x-5 gap-y-1 border-t border-gray-200 pt-3 text-xs dark:border-dark-700">
      <strong>{{ label('actual') }}</strong>
      <span v-for="metric in performanceMetrics(performance, locale)" :key="metric.key">
        {{ label(metric.key) }} <b class="tabular-nums">{{ metric.value }}</b>
      </span>
    </div>
    <ul v-if="model.scopes.length" class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-700">
      <li v-for="(scope, index) in model.scopes" :key="index" class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs leading-5">
        <span v-if="scope.group || scope.group_id" class="break-all font-medium">{{ scope.group || t('admin.channelRoutes.groupsFallback', { id: scope.group_id }) }}</span>
        <span v-if="scope.endpoint" class="break-all font-mono">{{ scope.endpoint }}</span>
        <template v-if="scope.health">
          <RouteBadge :value="scope.health" />
          <span>{{ label(scope.probe ? probeReasons[scope.health] : scope.health + 'Reason') }}</span>
        </template>
        <template v-if="scope.protection">
          <RouteBadge :value="scope.protection" />
          <span>{{ label('protectHint') }}</span>
        </template>
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdaptiveModel, RouteAccount, RouteModel } from '@/api/admin/adaptiveScheduler'
import RouteBadge from './RouteBadge.vue'
import { eligibility, health, performanceMetrics } from './routeStatus'
const props = defineProps<{ account: RouteAccount; model: RouteModel; performance?: AdaptiveModel }>()
defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const probeReasons = { healthy: 'probeHealthy', unstable: 'probeUnstable', failed: 'probeFailed' }
const until = computed(() => {
  const date = new Date(props.model.until || props.account.until || '')
  return date.getTime() > Date.now() ? date.toLocaleString(locale.value, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : ''
})
</script>

<style scoped>
dt { @apply mb-1 text-xs text-gray-500 dark:text-gray-400; }
dd { @apply break-all; }
</style>
