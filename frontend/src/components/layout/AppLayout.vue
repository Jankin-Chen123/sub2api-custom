<template>
  <div
    class="journal-app min-h-screen"
    :class="{ 'journal-user': !route.meta.requiresAdmin }"
    @click.capture="playButtonFeedback"
  >
    <!-- Sidebar -->
    <AppSidebar />

    <!-- Main Content Area -->
    <div
      class="journal-content relative min-h-screen transition-all duration-300"
      :class="[sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-64']"
    >
      <!-- Header -->
      <AppHeader />

      <!-- Main Content -->
      <main
        class="journal-page-sheet relative p-4 md:p-6 lg:p-8"
        :class="{ 'journal-page-sheet--with-rings': !sidebarCollapsed }"
      >
        <div v-if="!sidebarCollapsed" class="journal-binder-rings" aria-hidden="true">
          <span v-for="ring in 5" :key="ring" class="journal-ring-unit">
            <span class="journal-hole-l" />
            <span class="journal-ring-arc" />
            <span class="journal-hole-r" />
          </span>
        </div>
        <slot />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import { playButtonFeedback } from '@/features/motion'
import { computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'

const route = useRoute()
const appStore = useAppStore()
const authStore = useAuthStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isAdmin = computed(() => authStore.user?.role === 'admin')

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
})

defineExpose({ replayTour })
</script>
