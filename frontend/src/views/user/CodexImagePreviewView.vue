<template>
  <main class="journal-standalone flex h-dvh min-h-80 flex-col">
    <header class="journal-topbar">
      <div class="mx-auto flex max-w-screen-2xl flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-8">
        <RouterLink
          class="inline-flex items-center gap-1.5 rounded-lg py-2 text-sm font-medium text-[var(--craft-ink-soft)] hover:underline"
          to="/image-workbench"
        >
          <Icon name="arrowLeft" size="sm" aria-hidden="true" />
          {{ t('imageWorkbench.title') }}
        </RouterLink>
        <h1 class="order-last w-full text-center text-lg font-semibold sm:order-none sm:w-auto">
          {{ t('imageWorkbench.codex.title') }}
        </h1>
        <a v-if="url" class="btn btn-primary" :href="url" :download="filename">
          <Icon name="download" size="sm" aria-hidden="true" />
          {{ t('imageWorkbench.codex.download') }}
        </a>
      </div>
    </header>

    <section class="relative m-3 flex min-h-0 flex-1 flex-col overflow-hidden rounded-2xl border border-[var(--craft-border)] bg-[var(--craft-surface)] shadow-[var(--craft-shadow-card)] sm:m-6">
      <div v-if="url" class="flex min-h-0 flex-1 overflow-auto p-2 sm:p-4" @keydown.esc="zoomed = false">
        <button
          type="button"
          class="m-auto shrink-0 overflow-hidden rounded-lg focus-visible:outline-offset-2"
          :class="zoomed ? 'cursor-zoom-out' : 'max-h-full max-w-full cursor-zoom-in'"
          :aria-pressed="zoomed"
          :aria-label="t(zoomed ? 'imageWorkbench.codex.fit' : 'imageWorkbench.codex.zoom')"
          @click="zoomed = !zoomed"
        >
          <img
            :key="url"
            :src="url"
            :alt="t('imageWorkbench.codex.title')"
            class="block object-contain"
            :class="zoomed ? 'max-w-none' : 'max-h-[calc(100dvh-13rem)] max-w-full sm:max-h-[calc(100dvh-12rem)]'"
            @load="onImageLoad"
            @error="onImageError"
          />
        </button>
      </div>
      <div v-else class="m-auto flex max-w-md flex-col items-center gap-4 p-6 text-center text-sm" role="status">
        <Icon v-if="status === 'loading'" class="motion-safe:animate-spin" name="refresh" size="lg" aria-hidden="true" />
        <Icon v-else name="exclamationCircle" size="xl" class="text-[var(--craft-muted)]" aria-hidden="true" />
        <p>{{ t('imageWorkbench.codex.' + status) }}</p>
        <button v-if="status === 'failed'" type="button" class="btn btn-secondary" @click="retry++">
          {{ t('imageWorkbench.form.retry') }}
        </button>
      </div>
      <footer v-if="url" class="flex flex-wrap items-center justify-center gap-x-5 gap-y-1 border-t border-[var(--craft-border)] px-3 py-3 text-xs text-[var(--craft-muted)] sm:justify-between sm:px-5 sm:text-sm">
        <span class="tabular-nums">{{ dimensions }} · {{ format }}</span>
        <span class="inline-flex items-center gap-1.5">
          <Icon name="clock" size="sm" aria-hidden="true" />
          {{ t('imageWorkbench.codex.notice') }}
        </span>
      </footer>
    </section>
  </main>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import { getCodexPreview } from '@/api/imageWorkbench'

const { t } = useI18n()
const route = useRoute()
const url = ref('')
const filename = ref('')
const retry = ref(0)
const dimensions = ref('')
const format = ref('')
const zoomed = ref(false)
const status = ref<'loading' | 'unavailable' | 'failed'>('loading')

function onImageLoad(event: Event) {
  const img = event.target as HTMLImageElement
  dimensions.value = img.naturalWidth + ' × ' + img.naturalHeight
}

function onImageError() {
  url.value = ''
  status.value = 'failed'
}

watch(
  [() => route.params.id, retry],
  async ([id], _, onCleanup) => {
    url.value = ''
    zoomed.value = false
    dimensions.value = ''
    if (typeof id !== 'string' || !/^imgjob_[0-9a-f]{32}$/.test(id)) {
      status.value = 'unavailable'
      return
    }
    status.value = 'loading'
    const controller = new AbortController()
    let objectURL = ''
    onCleanup(() => {
      controller.abort()
      if (objectURL) URL.revokeObjectURL(objectURL)
    })
    try {
      const image = await getCodexPreview(id, controller.signal)
      if (controller.signal.aborted) return
      if (!/^image\/(png|jpeg|webp)$/.test(image.type)) {
        status.value = 'failed'
        return
      }
      const extension = image.type.slice('image/'.length)
      format.value = extension.toUpperCase()
      filename.value = id + '.' + extension
      objectURL = URL.createObjectURL(image)
      url.value = objectURL
    } catch (error) {
      if (controller.signal.aborted) return
      const code = (error as { status?: number }).status
      status.value = code === 404 || code === 410 ? 'unavailable' : 'failed'
    }
  },
  { immediate: true }
)
</script>
