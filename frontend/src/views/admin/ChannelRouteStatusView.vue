<template>
  <AppLayout>
    <section class="card min-w-0" :aria-label="t('admin.channelRoutes.title')">
      <header class="border-b border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6 lg:hidden">
        <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.channelRoutes.title') }}</h1>
        <p class="mt-1 text-sm leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.channelRoutes.description') }}</p>
      </header>
      <RouteStatusWorkspace :monitor-mode="monitorMode" />
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useAppStore } from '@/stores/app'
import { getChannelMonitorMode, isChannelMonitorRouteEnabled } from '@/utils/featureFlags'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import RouteStatusWorkspace from '@/components/admin/channel/RouteStatusWorkspace.vue'

const { t } = useI18n()
const app = useAppStore()
const monitorMode = computed(() => {
  if (!app.cachedPublicSettings) return undefined
  return isChannelMonitorRouteEnabled() ? getChannelMonitorMode() : 'off'
})
</script>
