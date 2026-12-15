<template>
  <AppLayout>
    <section class="card min-w-0" :aria-label="t('admin.channelRoutes.title')">
      <header class="border-b border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6 lg:hidden">
        <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.channelRoutes.title') }}</h1>
        <p class="mt-1 text-sm leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.channelRoutes.description') }}</p>
      </header>
      <RouteStatusPanel />
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import RouteStatusPanel from '@/components/admin/channel/RouteStatusPanel.vue'

const { t } = useI18n()
</script>
