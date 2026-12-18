<template>
  <aside class="library-card card flex min-h-0 min-w-0 flex-col overflow-clip">
    <header class="journal-card-band flex shrink-0 items-center gap-2 px-4 py-2.5">
      <span class="journal-icon-well journal-icon-well--sm"><CraftIcon name="layers" size="xs" /></span>
      <h2 class="journal-section-title text-base font-extrabold dark:text-white">{{ t('imageWorkbench.library.title') }}</h2>
      <span class="ml-auto rounded-full bg-sky-100 px-2.5 py-0.5 text-xs font-bold text-sky-700 dark:bg-sky-950 dark:text-sky-200">{{ jobs.length }}</span>
    </header>
    <div ref="list" class="library-scroll min-h-0 flex-1 p-3">
      <div v-if="!jobs.length" class="rounded-xl border border-dashed border-[#dcc6a4] p-6 text-center text-sm text-[#776954] dark:border-dark-600 dark:text-gray-400">
        {{ t(loadingJobs ? 'common.loading' : 'imageWorkbench.jobs.empty') }}
      </div>
      <div v-else class="artworks grid grid-cols-2 gap-x-3 gap-y-2">
        <article v-for="job in jobs" :key="job.id" class="min-w-0" data-testid="library-item">
          <button
            v-thumbnail="job" type="button" class="thumb motion-zoom relative block aspect-square w-full overflow-hidden rounded-xl bg-[#f5ecdc] dark:bg-dark-700"
            :data-testid="'select-' + job.id" :aria-pressed="selectedJobId === job.id"
            :aria-label="jobDisplayName(job) + ' · ' + statusText(job.status)"
            :title="jobDisplayName(job) + ' · ' + (job.actual_size || job.requested_size) + ' · ' + formatDate(job.created_at)"
            @click="selectJob(job)"
          >
            <img v-if="previewURLs[job.id]" :src="previewURLs[job.id]" alt="" class="absolute inset-0 h-full w-full object-cover" />
            <span v-else class="absolute inset-0 flex flex-col items-center justify-center gap-2 text-xs font-semibold">
              <span v-if="job.status === 'queued' || job.status === 'in_progress'" class="h-5 w-5 animate-spin rounded-full border-2 border-sky-200 border-t-sky-600 motion-reduce:animate-none" />
              <span :class="statusClass(job.status)" class="rounded-full px-2 py-1">{{ job.status === 'completed' ? t('imageWorkbench.actions.loadPreview') : statusText(job.status) }}</span>
              <span v-if="job.status !== 'completed'" class="tabular-nums">{{ t('imageWorkbench.preview.syncWait', { time: formatJobWaitTime(job) }) }}</span>
            </span>
            <span v-if="selectedJobId === job.id" class="motion-pop absolute right-1.5 top-1.5 grid h-5 w-5 place-items-center rounded-full border-2 border-white bg-sky-500 text-white" aria-hidden="true">
              <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" class="h-3.5 w-3.5"><path d="m3 8 3 3 7-7"/></svg>
            </span>
          </button>
          <div class="caption flex items-center text-xs font-bold text-[#493926] dark:text-gray-200">
            <button type="button" class="min-w-0 flex-1 truncate text-left hover:text-sky-700"
              :title="jobDisplayName(job)" @click="selectJob(job)">{{ jobDisplayName(job) }}</button>
            <button type="button" class="caption-action -mr-1" aria-haspopup="dialog"
              :aria-expanded="detailId === job.id" :data-testid="'details-' + job.id"
              :aria-label="t('imageWorkbench.library.details') + ' · ' + jobDisplayName(job)"
              @click="toggleDetails(job.id, $event)">
              <Icon name="more" size="md" :stroke-width="2" />
            </button>
          </div>
        </article>
      </div>
    </div>
    <Teleport to="body">
      <Transition name="motion-menu">
        <section v-if="detail" ref="panel" role="dialog" tabindex="-1" data-testid="artwork-menu"
          class="artwork-menu fixed z-50 overflow-y-auto rounded-2xl border p-1.5 text-sm outline-none"
          :style="menuStyle" :aria-label="t('imageWorkbench.library.details') + ' · ' + jobDisplayName(detail)"
          @keydown.esc.stop.prevent="closeMenu(true)">
          <div class="space-y-1 px-2.5 py-2.5">
            <div class="flex items-center gap-2">
              <strong class="min-w-0 flex-1 truncate" :title="jobDisplayName(detail)">{{ jobDisplayName(detail) }}</strong>
              <span class="shrink-0 rounded-full px-2 py-0.5 text-xs font-medium" :class="statusClass(detail.status)">{{ statusText(detail.status) }}</span>
            </div>
            <div class="menu-meta space-y-0.5 text-xs leading-5" :data-testid="'library-metadata-' + detail.id">
              <p>{{ formatDate(detail.created_at) }}</p>
              <p class="flex flex-wrap gap-x-1.5 tabular-nums">
                <span>{{ detail.actual_size || detail.requested_size || '—' }}</span>
                <span>· {{ jobResolution(detail) }}</span>
                <span>· {{ jobQuality(detail) }}</span>
                <span>· {{ t('imageWorkbench.preview.syncWait', { time: formatJobWaitTime(detail) }) }}</span>
              </p>
            </div>
            <p v-if="detail.error?.message" class="break-words text-xs text-red-600">{{ detail.error.message }}</p>
          </div>
          <template v-if="detail.status === 'completed'">
            <hr />
            <button type="button" :data-testid="'rename-work-' + detail.id" :disabled="!!savingJobNameId" @click="act('start-rename', detail)">
              <Icon name="edit" size="sm" />{{ t('imageWorkbench.actions.rename') }}
            </button>
            <button type="button" :data-testid="'download-work-' + detail.id" @click="act('download', detail)">
              <Icon name="download" size="sm" />{{ t('imageWorkbench.actions.downloadCurrent') }}
            </button>
            <button type="button" :data-testid="'reference-work-' + detail.id" @click="act('use-reference', detail)">
              <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="3" width="18" height="18" rx="3" /><circle cx="9" cy="9" r="2"/><path d="m3 18 5-5 3 3 5-6 5 6"/>
              </svg>
              {{ t('imageWorkbench.editor.setReference') }}
            </button>
          </template>
          <hr />
          <button type="button" class="danger" :disabled="!canDeleteJob(detail) || !!deletingJobId"
            :title="canDeleteJob(detail) ? undefined : t('imageWorkbench.actions.deleteUnavailable')"
            :data-testid="'delete-library-' + detail.id" @click="act('delete-job', detail)">
            <Icon name="trash" size="sm" />{{ t(deletingJobId === detail.id ? 'imageWorkbench.actions.deleting' : 'imageWorkbench.actions.delete') }}
          </button>
        </section>
      </Transition>
    </Teleport>

    <BaseDialog
      :show="!!renameTarget"
      :title="t('imageWorkbench.library.renameTitle')"
      :show-close-button="!savingJobNameId"
      :close-on-escape="!savingJobNameId"
      @close="cancelEdit"
    >
      <form v-if="renameTarget" id="work-name-form" class="space-y-4" @submit.prevent="saveName">
        <div v-if="previewURLs[renameTarget.id]" class="flex items-center gap-3">
          <img :src="previewURLs[renameTarget.id]" alt="" class="h-16 w-16 shrink-0 rounded-xl object-cover" />
          <div class="min-w-0">
            <p class="truncate text-sm font-bold" :title="jobDisplayName(renameTarget)">{{ jobDisplayName(renameTarget) }}</p>
            <p class="mt-1 text-xs text-[var(--craft-muted)]">{{ renameTarget.actual_size || renameTarget.requested_size }} · {{ formatDate(renameTarget.created_at) }}</p>
          </div>
        </div>
        <div>
          <div class="mb-2 flex items-center justify-between gap-3">
            <label for="work-name-input" class="text-sm font-bold">{{ t('imageWorkbench.library.nameLabel') }}</label>
            <span class="text-xs tabular-nums text-[var(--craft-muted)]">{{ renameDraft.length }} / 80</span>
          </div>
          <textarea
            id="work-name-input" v-focus-name v-model="renameDraftModel" data-testid="work-name-input"
            class="input block min-h-28 w-full resize-y !text-base leading-relaxed" rows="3" maxlength="80"
            :placeholder="t('imageWorkbench.library.namePlaceholder')" :readonly="!!savingJobNameId"
            @keydown.enter="handleNameEnter"
          />
        </div>
      </form>
      <template #footer>
        <button type="button" class="btn btn-secondary" :disabled="!!savingJobNameId" @click="cancelEdit">
          {{ t('imageWorkbench.actions.cancel') }}
        </button>
        <button type="submit" form="work-name-form" class="btn btn-primary" :disabled="!!savingJobNameId || !renameDraft.trim()">
          <Icon name="check" size="sm" />
          {{ t(savingJobNameId ? 'common.saving' : 'imageWorkbench.actions.saveName') }}
        </button>
      </template>
    </BaseDialog>
  </aside>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch, onBeforeUnmount } from 'vue'
import type { CSSProperties, ObjectDirective } from 'vue'
import { useI18n } from 'vue-i18n'
import { getFloatingPanelPosition } from '@/utils/floatingPanel'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import CraftIcon from '@/components/craft/CraftIcon.vue'
import type { ImageWorkbenchJob, ImageWorkbenchStatus } from '@/api'

const props = defineProps<{
  jobs: ImageWorkbenchJob[]
  loadingJobs: boolean
  selectedJobId: string
  loadThumbnail: (job: ImageWorkbenchJob) => Promise<void>
  previewURLs: Record<string, string>
  renamingJobId: string
  renameDraft: string
  savingJobNameId: string
  deletingJobId: string
  formatDate: (value: string) => string
  formatJobWaitTime: (job: ImageWorkbenchJob) => string
  jobDisplayName: (job: ImageWorkbenchJob) => string
  statusClass: (status: ImageWorkbenchStatus) => string
  statusText: (status: ImageWorkbenchStatus) => string
  jobResolution: (job: ImageWorkbenchJob) => string
  jobQuality: (job: ImageWorkbenchJob) => string
  canDeleteJob: (job: ImageWorkbenchJob) => boolean
}>()
type ArtworkAction = 'start-rename' | 'download' | 'use-reference' | 'delete-job'
const emit = defineEmits<{
  (e: 'select-job', job: ImageWorkbenchJob): void
  (e: ArtworkAction, job: ImageWorkbenchJob): void
  (e: 'cancel-rename'): void
  (e: 'save-job-name', job: ImageWorkbenchJob): void
  (e: 'update:renameDraft', value: string): void
}>()

const { t } = useI18n()

const renameTarget = computed(() => props.jobs.find(job => job.id === props.renamingJobId))
const renameDraftModel = computed({
  get: () => props.renameDraft,
  set: (value: string) => emit('update:renameDraft', value.replace(/[\r\n]+/g, ' ')),
})

const list = ref<HTMLElement>()
const detailId = ref('')
const detail = computed(() => props.jobs.find(job => job.id === detailId.value))

const panel = ref<HTMLElement>()
const menuStyle = ref<CSSProperties>({})
let trigger: HTMLButtonElement | null = null

function selectJob(job: ImageWorkbenchJob) {
  closeMenu()
  emit('select-job', job)
}

const vFocusName: ObjectDirective<HTMLTextAreaElement> = {
  async mounted(el) {
    // BaseDialog focuses the first control when it opens. Select the name afterwards.
    await nextTick()
    if (!el.isConnected) return
    el.focus({ preventScroll: true })
    el.select()
  }
}

function saveName() {
  if (renameTarget.value && props.renameDraft.trim() && !props.savingJobNameId) {
    emit('save-job-name', renameTarget.value)
  }
}

function handleNameEnter(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  saveName()
}

function cancelEdit() {
  if (!props.savingJobNameId) emit('cancel-rename')
}

function closeMenu(restoreFocus = false) {
  detailId.value = ''
  if (restoreFocus) trigger?.focus({ preventScroll: true })
  trigger = null
}

function act(action: ArtworkAction, job: ImageWorkbenchJob) {
  closeMenu(true)
  emit(action, job)
}

function placeMenu() {
  if (!trigger) return
  const rect = trigger.getBoundingClientRect()
  const bounds = list.value?.getBoundingClientRect()
  if (bounds && (rect.bottom < Math.max(0, bounds.top) || rect.top > Math.min(window.innerHeight, bounds.bottom))) {
    closeMenu()
    return
  }
  const pos = getFloatingPanelPosition(rect, document.documentElement.clientWidth || window.innerWidth, window.innerHeight, {
    maxWidth: 248, mobileBreakpoint: 0, viewportPadding: 10, gap: 6, minComfortableHeight: 270
  })
  const originX = Math.min(pos.width, Math.max(0, rect.left + rect.width / 2 - pos.left))
  menuStyle.value = {
    transformOrigin: `${originX}px ${pos.top === null ? 'bottom' : 'top'}`,
    top: pos.top === null ? undefined : pos.top + 'px',
    bottom: pos.bottom === null ? undefined : pos.bottom + 'px',
    left: pos.left + 'px', width: pos.width + 'px', maxHeight: pos.maxHeight + 'px'
  }
}

function toggleDetails(id: string, event: MouseEvent) {
  if (detailId.value === id) return closeMenu()
  cancelEdit()
  trigger = event.currentTarget as HTMLButtonElement
  detailId.value = id
  placeMenu()
  nextTick(() => panel.value?.focus({ preventScroll: true }))
}

watch(detailId, (id, _, onCleanup) => {
  if (!id) return
  function dismiss(event: Event) {
    const target = event.target as Node
    if (!trigger?.contains(target) && !panel.value?.contains(target)) closeMenu()
  }
  document.addEventListener('pointerdown', dismiss, true)
  document.addEventListener('focusin', dismiss)
  window.addEventListener('resize', placeMenu)
  window.addEventListener('scroll', placeMenu, true)
  onCleanup(() => {
    document.removeEventListener('pointerdown', dismiss, true)
    document.removeEventListener('focusin', dismiss)
    window.removeEventListener('resize', placeMenu)
    window.removeEventListener('scroll', placeMenu, true)
  })
})

watch(() => props.jobs[0]?.id, id => {
  if (id && id === props.selectedJobId && list.value) {
    list.value.scrollTop = 0
    closeMenu()
  }
})

// Full-resolution content requires authentication. Fetch only visible thumbnails,
// with at most two background requests alongside the selected preview.
const visible = new Set<string>()
const attempted = new Set<string>()
let active = 0
function fillThumbnails() {
  for (const id of visible) {
    if (active >= 2) break
    const job = props.jobs.find(item => item.id === id)
    if (!job || job.status !== 'completed' || props.previewURLs[id] || attempted.has(id) || id === props.selectedJobId) continue
    attempted.add(id)
    active++
    void props.loadThumbnail(job).finally(() => {
      active--
      fillThumbnails()
    })
  }
}
const observer = typeof IntersectionObserver === 'undefined' ? null : new IntersectionObserver(entries => {
  for (const entry of entries) {
    const id = (entry.target as HTMLElement).dataset.jobId!
    if (entry.isIntersecting) visible.add(id)
    else visible.delete(id)
  }
  fillThumbnails()
})
const vThumbnail: ObjectDirective<HTMLElement, ImageWorkbenchJob> = {
  mounted(el, { value }) {
    el.dataset.jobId = value.id
    observer?.observe(el)
  },
  updated(_, { value, oldValue }) {
    if (value.status !== oldValue?.status) fillThumbnails()
  },
  unmounted(el, { value }) {
    observer?.unobserve(el)
    visible.delete(value.id)
    attempted.delete(value.id)
  }
}
onBeforeUnmount(() => {
  observer?.disconnect()
  visible.clear()
})
</script>

<style scoped>
.caption { height: 1.625rem; margin-top: 2px; }
.caption-action {
  display: grid;
  place-items: center;
  width: 1.5rem;
  height: 1.5rem;
  border-radius: 8px;
}
.caption-action:hover, .caption-action[aria-expanded="true"],
.artwork-menu button:is(:hover, :focus-visible):not(:disabled) {
  background: var(--craft-sky-soft);
  color: var(--craft-sky-deep);
}
.artwork-menu {
  background: var(--craft-surface);
  border-color: var(--craft-border-strong);
  box-shadow: 0 10px 28px rgb(72 52 26 / 16%);
  color: var(--craft-ink);
  overscroll-behavior: contain;
}
.menu-meta { color: var(--craft-muted); }
.artwork-menu hr { margin: 4px 6px; border-color: var(--craft-border); }
.artwork-menu button {
  display: flex;
  width: 100%;
  gap: 10px;
  align-items: center;
  padding: 8px 10px;
  border-radius: 10px;
  text-align: left;
  font-weight: 500;
}
.artwork-menu .danger { color: #dc4545; }
.artwork-menu button:disabled, .caption-action:disabled { opacity: 0.45; cursor: not-allowed; }
.thumb { transition: box-shadow 150ms; }
.thumb:hover { box-shadow: 0 0 0 2px #8acdfb; }
.thumb[aria-pressed="true"] { box-shadow: 0 0 0 2px white, 0 0 0 5px #269cf2; }
@container studio (min-width: 700px) {
  .library-scroll { overflow-y: auto; overscroll-behavior: contain; }
}
@container studio (700px <= width < 880px) {
  .artworks { grid-template-columns: minmax(0, 1fr); }
  .library-card header { padding-inline: 0.5rem; gap: 0.25rem; }
}
@container studio (width < 700px) {
  .artworks { grid-template-columns: repeat(auto-fill, minmax(124px, 1fr)); }
}
</style>
