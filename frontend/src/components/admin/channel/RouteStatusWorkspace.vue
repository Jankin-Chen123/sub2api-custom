<template>
  <nav class="flex gap-1 border-b border-gray-100 px-3 pt-2 dark:border-dark-700 sm:px-6" :aria-label="label('title')">
    <RouterLink v-for="tab in tabs" :key="tab.key" :to="{ name: 'AdminChannelRoutes', query: tab.query }"
      :aria-current="view === tab.key ? 'page' : undefined" class="route-tab" :class="{ selected: view === tab.key }">
      {{ label(tab.label) }}
    </RouterLink>
  </nav>
  <RouteStatusPanel v-if="view !== 'health'" :performance-only="view === 'performance'" />
  <RouteHealthView v-else :monitor-mode="monitorMode" />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import RouteStatusPanel from './RouteStatusPanel.vue'
import RouteHealthView from './RouteHealthView.vue'

const route = useRoute()
defineProps<{ monitorMode?: 'v1' | 'v2' | 'off' }>()
const { t } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const view = computed(() => ['performance', 'health'].includes(String(route.query.view)) ? route.query.view : 'overview')
const tabs = computed(() => [
  { key: 'overview', label: 'overview', query: {} },
  { key: 'performance', label: 'performance', query: { view: 'performance' } },
  { key: 'health', label: 'probes', query: { view: 'health', monitor: route.query.monitor } }
])
</script>

<style scoped>
.route-tab { @apply border-b-2 border-transparent px-2 py-3 text-center text-sm font-medium text-gray-500 hover:text-primary-700 dark:text-gray-400 sm:px-4; }
.selected { @apply border-primary-600 text-primary-700 dark:text-primary-300; }
</style>
