<template>
  <section class="journal-banner-sky shrink-0 rounded-[20px] p-1.5">
    <div class="journal-banner-stitch rounded-[15px] px-3 py-2 sm:px-5">
      <div class="studio-toolbar grid items-center gap-2 text-[#27221d] dark:text-white">
        <div class="flex min-w-0 items-center gap-2.5">
          <JournalBannerSticker name="palette" size="sm" class="!h-10 !w-10" />
          <h1 class="truncate text-lg font-black tracking-tight sm:text-xl">{{ t('imageWorkbench.title') }}</h1>
          <CraftSparks variant="right" size="sm" class="hidden sm:block" />
        </div>
        <div class="studio-status flex items-center justify-center gap-3 text-xs font-bold tabular-nums sm:gap-5 sm:text-sm">
          <span class="flex items-center gap-2" :title="t('imageWorkbench.header.canvas')">
            <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="2" y="3" width="20" height="18" rx="3"/><circle cx="8" cy="9" r="2"/><path d="m3 18 5-5 3 3 5-6 6 7"/></svg>
            {{ headerCanvasSize }}
          </span>
          <span class="flex items-center gap-2 border-x border-current/30 px-3 sm:px-5">
            <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" aria-hidden="true"><path d="m12 2 10 5-10 5L2 7zM2 12l10 5 10-5M2 17l10 5 10-5"/></svg>
            {{ t('imageWorkbench.header.queue') }} {{ pendingCount }}
          </span>
          <span class="flex items-center gap-2" :class="interfaceConnected ? 'text-emerald-700 dark:text-emerald-300' : ''">
            <span class="h-2.5 w-2.5 rounded-full" :class="interfaceConnected ? 'bg-emerald-500' : 'bg-gray-400'" />
            {{ interfaceStatus }}
          </span>
        </div>
        <button class="btn btn-secondary btn-sm justify-self-end" type="button" :disabled="completedCount === 0 || downloadingAll" @click="$emit('download-all')">
          <svg class="mr-1 h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M12 2v13m-5-5 5 5 5-5M3 14v6h18v-6"/></svg>
          {{ downloadingAll ? t('imageWorkbench.actions.downloading') : t('imageWorkbench.actions.downloadAll') }}
        </button>
      </div>

      <div v-if="announcements.length" class="mt-1.5 flex items-center gap-2 rounded-lg border border-amber-200 bg-amber-50 px-2.5 py-1 text-xs text-amber-700 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300" role="status" aria-live="polite">
        <svg class="h-3.5 w-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
          <path stroke-linecap="round" stroke-linejoin="round" d="M12 8.25v3.75m0 3.75h.008M10.34 3.94 2.52 17.5a1.5 1.5 0 0 0 1.3 2.25h16.36a1.5 1.5 0 0 0 1.3-2.25L13.66 3.94a1.91 1.91 0 0 0-3.32 0Z" />
        </svg>
        <div class="h-5 min-w-0 flex-1 overflow-hidden">
          <div class="transition-transform duration-500 ease-out" :style="announcementTrackStyle">
            <div v-for="announcement in announcements" :key="announcement.id" :title="announcement.content" class="h-5 truncate leading-5">
              {{ announcement.content }}
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import CraftSparks from '@/components/craft/CraftSparks.vue'
import JournalBannerSticker from '@/components/craft/JournalBannerSticker.vue'
import type { ImageWorkbenchAnnouncement } from '@/types'

defineProps<{
  headerCanvasSize: string
  pendingCount: number
  interfaceConnected: boolean
  interfaceStatus: string
  completedCount: number
  downloadingAll: boolean
  announcements: ImageWorkbenchAnnouncement[]
  announcementTrackStyle: { transform: string }
}>()

defineEmits<{
  (e: 'download-all'): void
}>()

const { t } = useI18n()
</script>

<style scoped>
.studio-toolbar { grid-template-columns: 1fr auto 1fr; }
@container studio (min-width: 1200px) {
  h1 { font-size: 1.5rem; }
  .studio-status { font-size: 1rem; }
  [role="status"] { font-size: 0.875rem; }
}
@container studio (700px <= width < 850px) {
  .studio-toolbar { grid-template-columns: auto 1fr auto; }
  .studio-status { gap: 0.75rem; font-size: 0.8125rem; }
  .studio-status > span { padding-inline: 0.375rem; }
}
@container studio (width < 700px) {
  .studio-toolbar { grid-template-columns: 1fr auto; }
  .studio-status { grid-area: 2 / 1 / 3 / -1; flex-wrap: wrap; }
}
</style>
