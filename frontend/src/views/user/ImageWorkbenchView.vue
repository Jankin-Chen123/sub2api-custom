<template>
  <AppLayout>
    <div class="studio-frame -mx-4 -mb-4 -mt-2 px-4 md:-mx-6 md:-mb-6 md:-mt-4 lg:-mx-8 lg:-mb-8 lg:-mt-6">
      <div class="studio-shell flex flex-col gap-3 pb-4">
        <ImageWorkbenchHeader
          :header-canvas-size="headerCanvasSize"
          :pending-count="pendingJobs.length"
          :interface-connected="interfaceConnected"
          :interface-status="interfaceStatus"
          :completed-count="completedJobs.length"
          :downloading-all="downloadingAll"
          :announcements="workbenchAnnouncements"
          :announcement-track-style="announcementTrackStyle"
          @download-all="downloadAll"
        />

        <div class="studio-grid grid min-h-0 gap-3">
          <ImageWorkbenchFormPanel
            ref="formPanelRef"
            v-model:model="form.model"
            v-model:quality="form.quality"
            v-model:output-format="form.outputFormat"
            v-model:transparent="form.transparent"
            :max-references="maxReferences"
            v-model:width="form.width"
            v-model:height="form.height"
            v-model:prompt="form.prompt"
            v-model:reference-url-input="referenceUrlInput"
            :models="models"
            :loading-models="loadingModels"
            :models-error="modelsError"
            @retry-models="loadModels()"
            v-model:channel="form.channel"
            :channels="channels"
            :resolutions="selectedChannel?.resolutions || []"
            :available-qualities="availableQualities"
            :available-aspect-ratios="availableAspectRatios"
            :aspect-ratio="form.aspectRatio"
            :selected-model-max-edge="selectedModelMaxEdge"
            :selected-model-max-pixels="selectedModelMaxPixels"
            @select-size="selectSize"
            :dimension-error-message="dimensionErrorMessage"
            :experimental-dimensions="experimentalDimensions"
            :reference-count="referenceCount"
            :reference-files="referenceFiles"
            :reference-url-list="referenceUrlList"
            :referenceDataURLsCount="referenceDataURLs.length"
            :loading-estimate="loadingEstimate"
            :cost-estimate="costEstimate"
            :submitting="submitting"
            :can-submit="canSubmit"
            :format-integer="formatInteger"
            @submit="submitJob"
            @reset="resetForm"
            @select-aspect-ratio="selectAspectRatio"
            @normalize-dimensions="normalizeDimensions"
            @reference-files="onReferenceFiles"
            @drop-reference="onReferenceDrop"
            @import-reference-url="importReferenceUrl"
            @clear-references="clearReferences"
          />

          <section ref="previewPanel" class="studio-preview card flex min-h-0 min-w-0 flex-col overflow-hidden">
            <header class="journal-card-band flex shrink-0 flex-wrap items-center justify-between gap-2 px-3 py-2.5">
              <div class="flex items-center gap-2">
                <span class="journal-icon-well journal-icon-well--sm"><CraftIcon name="sparkles" size="xs" /></span>
                <h2 class="journal-section-title text-base font-extrabold dark:text-white">{{ t('imageWorkbench.preview.title') }}</h2>
                <CraftSparks variant="right" size="sm" />
              </div>
              <div class="flex flex-wrap gap-2">
                <button class="btn btn-secondary btn-sm" type="button" :disabled="!automatic && dimensionValidation.code !== null" @click="createBlankCanvas">{{ t('imageWorkbench.actions.newCanvas') }}</button>
                <button class="btn btn-secondary btn-sm" type="button" :disabled="currentJob?.status !== 'completed'" @click="currentJob && openEditor(currentJob)">{{ t('imageWorkbench.editor.expand') }}</button>
                <button class="btn btn-secondary btn-sm" type="button" :disabled="currentJob?.status !== 'completed'" @click="downloadCurrent">
                  <svg class="mr-1 h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M12 2v13m-5-5 5 5 5-5M3 14v6h18v-6"/></svg>
                  {{ t('imageWorkbench.actions.downloadCurrent') }}
                </button>
              </div>
            </header>
            <div class="studio-stage flex min-h-0 flex-1 items-center justify-center p-4">
              <button v-if="currentPreviewURL && currentJob && !blankCanvasOpen" ref="artworkButton" type="button" class="studio-art relative cursor-zoom-in overflow-hidden rounded-2xl shadow-sm"
                :style="activeCanvasStyle" data-testid="open-artwork" :aria-label="t('imageWorkbench.actions.previewArtwork', { name: jobDisplayName(currentJob) })" @click="previewArtwork(currentJob, $event)">
                <img :key="currentJob.id" :src="currentPreviewURL" :alt="jobDisplayName(currentJob)" class="motion-appear h-full w-full object-contain" />
                <span class="absolute inset-x-3 bottom-3 flex items-center justify-between gap-2 rounded-lg bg-[#332b24]/80 px-3 py-2 text-xs font-semibold text-white">
                  <span class="flex items-center gap-2"><span class="h-2 w-2 rounded-full bg-emerald-400" />{{ t('imageWorkbench.preview.ready') }}</span>
                  {{ activeCanvasSize.replace('x', ' × ') }}
                </span>
              </button>
              <div v-else class="studio-art relative flex flex-col items-center justify-center overflow-hidden rounded-2xl border border-[#e8dac0] bg-[#fffdf8] px-3 pb-9 text-center shadow-sm dark:border-dark-700 dark:bg-dark-800" :style="activeCanvasStyle" data-testid="preview-canvas">
                <CraftIcon name="palette" size="lg" />
                <p class="mt-2 line-clamp-2 break-all text-base font-bold">{{ activeCanvasTitle }}</p>
                <p class="mt-1 line-clamp-3 text-xs text-[#776954] dark:text-gray-400">{{ activeCanvasHint }}</p>
                <button v-if="currentJob?.status === 'completed'" type="button" class="btn btn-secondary btn-sm mt-2" @click="loadPreview(currentJob)">{{ t('imageWorkbench.actions.loadPreview') }}</button>
                <div class="absolute inset-x-2 bottom-2 flex justify-between gap-1 rounded-lg bg-[#332b24]/80 px-2 py-1.5 text-xs font-semibold text-white">
                  <span>{{ activeCanvasStatus }}</span><span>{{ activeCanvasSize }}</span>
                </div>
              </div>
            </div>
          </section>

          <ImageWorkbenchLibrary
            v-model:rename-draft="renameDraft"
            :jobs="jobs"
            :loading-jobs="loadingJobs"
            :selected-job-id="selectedJobId"
            :previewURLs="previewURLs"
            :load-thumbnail="loadThumbnail"
            :renaming-job-id="renamingJobId"
            :saving-job-name-id="savingJobNameId"
            :deleting-job-id="deletingJobId"
            :format-date="formatDate"
            :format-job-wait-time="formatJobWaitTime"
            :job-display-name="jobDisplayName"
            :status-class="statusClass"
            :status-text="statusText"
            :job-resolution="jobResolution"
            :job-quality="jobQuality"
            :can-delete-job="canDeleteJob"
            @select-job="selectArtwork"
            @download="downloadResult"
            @use-reference="useArtworkAsReference"
            @start-rename="startRename"
            @cancel-rename="cancelRename"
            @save-job-name="saveJobName"
            @delete-job="deleteJob"
          />
        </div>
      </div>
    </div>

    <ImageWorkbenchArtworkPreviewModal
      :job="previewingJob"
      :origin="previewOrigin"
      @closed="artworkButton?.focus({ preventScroll: true })"
      :preview-url="previewingJob ? previewURLs[previewingJob.id] || '' : ''"
      :display-name="previewingJob ? jobDisplayName(previewingJob) : ''"
      @close="closeArtworkPreview"
      @download="downloadResult"
    />

    <div v-if="editor.open" class="fixed inset-0 z-50 flex items-center justify-center bg-[#231d17]/75 p-4" @keydown.esc="closeEditor">
      <section class="motion-appear flex max-h-[94vh] w-full max-w-[1500px] flex-col overflow-hidden rounded-2xl border border-[#e3d2b6] bg-[#fffdf8] shadow-2xl dark:border-dark-700 dark:bg-dark-800">
        <header class="journal-card-band flex items-center justify-between px-5 py-4">
          <div>
            <h2 class="text-xl font-extrabold text-[#221d17] dark:text-white">{{ t('imageWorkbench.editor.title') }}</h2>
            <p class="mt-1 text-xs font-medium text-[#6f6252] dark:text-gray-400">{{ t('imageWorkbench.editor.subtitle') }}</p>
          </div>
          <button class="btn btn-secondary btn-sm" aria-label="Close" @click="closeEditor">×</button>
        </header>

        <div class="grid min-h-0 flex-1 gap-4 overflow-auto p-4 lg:grid-cols-[minmax(0,1fr)_380px]">
          <div class="flex min-h-[420px] items-center justify-center rounded-xl border border-[#e3d2b6] bg-[#f8efe0] p-4 dark:border-dark-700 dark:bg-dark-900">
            <div class="relative w-full max-w-[900px] overflow-hidden rounded-lg bg-[#fffdf8] shadow-sm dark:bg-dark-800" :style="editorStageStyle">
              <img ref="editorImageRef" :src="editor.originalDataURL" alt="editing image" class="absolute inset-0 h-full w-full object-contain" @load="setupEditorCanvas" />
              <canvas
                ref="editorCanvasRef"
                class="absolute inset-0 h-full w-full touch-none"
                @pointerdown.prevent="startDrawing"
                @pointermove.prevent="draw"
                @pointerup.prevent="stopDrawing"
                @pointerleave="stopDrawing"
                @pointercancel="stopDrawing"
              />
            </div>
          </div>

          <aside class="flex flex-col rounded-xl border border-[#e3d2b6] bg-[#fffaf0]/90 p-4 dark:border-dark-700 dark:bg-dark-900/60">
            <div class="grid grid-cols-2 gap-2">
              <button class="btn btn-primary" :class="{ 'ring-2 ring-amber-300': editor.mode === 'brush' }" @click="editor.mode = 'brush'">{{ t('imageWorkbench.editor.brush') }}</button>
              <button class="btn btn-secondary" @click="clearEditorMarks">{{ t('imageWorkbench.editor.clear') }}</button>
            </div>
            <label class="mt-4 text-sm font-medium text-[#4e4336] dark:text-gray-300">{{ t('imageWorkbench.editor.brushSize') }} · {{ editor.brushSize }}px</label>
            <input v-model.number="editor.brushSize" class="mt-2 w-full accent-[#e5894b]" type="range" min="8" max="160" step="4" />
            <label class="mt-4 text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('imageWorkbench.editor.prompt') }}</label>
            <textarea v-model="editor.prompt" class="input mt-2 min-h-44 resize-y bg-white dark:bg-dark-800" :placeholder="t('imageWorkbench.editor.promptPlaceholder')" maxlength="12000" />
            <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('imageWorkbench.editor.hint') }}</p>
            <div class="mt-auto space-y-2 pt-5">
              <button class="btn btn-secondary w-full" :disabled="!editor.originalDataURL" @click="setCurrentAsReference">{{ t('imageWorkbench.editor.setReference') }}</button>
              <button class="btn btn-primary w-full" :disabled="editingSubmitting || !editor.prompt.trim() || !editor.hasMarks" @click="submitEditFromEditor">
                {{ editingSubmitting ? t('imageWorkbench.actions.submitting') : t('imageWorkbench.editor.submit') }}
              </button>
            </div>
          </aside>
        </div>
      </section>
    </div>
    <canvas ref="editorMaskCanvasRef" class="hidden" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import CraftIcon from '@/components/craft/CraftIcon.vue'
import CraftSparks from '@/components/craft/CraftSparks.vue'
import { dialogOrigin } from '@/features/motion'
import ImageWorkbenchArtworkPreviewModal from '@/features/image-workbench/components/ImageWorkbenchArtworkPreviewModal.vue'
import ImageWorkbenchFormPanel from '@/features/image-workbench/components/ImageWorkbenchFormPanel.vue'
import ImageWorkbenchHeader from '@/features/image-workbench/components/ImageWorkbenchHeader.vue'
import ImageWorkbenchLibrary from '@/features/image-workbench/components/ImageWorkbenchLibrary.vue'
import { imageWorkbenchAPI } from '@/api'
import type { ImageWorkbenchCostEstimate, ImageWorkbenchJob, ImageWorkbenchModel, ImageWorkbenchQuality, ImageWorkbenchStatus } from '@/api'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import {
  IMAGE_DIMENSION_MAX_PIXELS,
  IMAGE_DIMENSION_MAX_EDGE,
  IMAGE_DIMENSION_MIN_EDGE,
  IMAGE_DIMENSION_MIN_PIXELS,
  IMAGE_DIMENSION_STEP,
  isExperimentalImageDimensions,
  maxImageDimensionForPixelBudget,
  validateImageDimensions
} from '@/utils/imageWorkbenchDimensions'
import { resolveImageChannel, workbenchPresets, workbenchTier } from '@/utils/imageWorkbenchModelCapabilities'
import type { ImageChannel, ImageModelOptions } from '@/api'
import {
  clampDimension as clampImageDimension,
  computeAspectRatioSize,
  dataURLByteLength,
  dimensionErrorKey,
  extractErrorMessage,
  formatJobWaitTime as formatWorkbenchJobWaitTime,
  jobQualityOption,
  jobResolution,
  parseSize,
  sanitizeDownloadFileName,
  statusClass
} from '@/features/image-workbench/imageWorkbenchFormatters'
import { useImageMaskEditor } from '@/features/image-workbench/useImageMaskEditor'
import { draftReferenceToFile, useImageWorkbenchDraft } from '@/features/image-workbench/useImageWorkbenchDraft'
import { useImageWorkbenchPreviews } from '@/features/image-workbench/useImageWorkbenchPreviews'
import { IMAGE_WORKBENCH_MAX_FILE_BYTES, IMAGE_WORKBENCH_MAX_REFERENCE_FILES } from './imageWorkbenchValidation'
import { useImageWorkbenchReferences } from '@/features/image-workbench/useImageWorkbenchReferences'

const { t, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const workbenchAnnouncements = computed(() => appStore.cachedPublicSettings?.image_workbench_announcements ?? [])
const announcementIntervalSeconds = computed(() => {
  const configured = Number(appStore.cachedPublicSettings?.image_workbench_announcement_interval_seconds)
  return Math.min(3600, Math.max(1, Number.isFinite(configured) && configured > 0 ? Math.floor(configured) : 5))
})
const announcementIndex = ref(0)
const announcementTrackStyle = computed(() => ({
  transform: `translateY(-${announcementIndex.value * 1.25}rem)`
}))

const models = ref<ImageModelOptions[]>([])
const loadingModels = ref(true)

const form = reactive({
  model: '' as ImageWorkbenchModel,
  channel: 'web' as ImageChannel,
  quality: 'medium' as ImageWorkbenchQuality,
  outputFormat: '',
  transparent: false,
  size: '1024x1024',
  aspectRatio: '',
  width: 1024,
  height: 1024,
  prompt: '',
  referenceUrls: ''
})

const editor = reactive({
  open: false,
  job: null as ImageWorkbenchJob | null,
  originalDataURL: '',
  width: 1,
  height: 1,
  prompt: '',
  brushSize: 64,
  mode: 'brush' as const,
  drawing: false,
  hasMarks: false
})

const jobs = ref<ImageWorkbenchJob[]>([])
const previewPanel = ref<HTMLElement>()
const selectedJobId = ref('')
const blankCanvasOpen = ref(true)
const renamingJobId = ref('')
const renameDraft = ref('')
const savingJobNameId = ref('')
const deletingJobId = ref('')
const previewingJobId = ref('')
const previewOrigin = ref<string>()
const artworkButton = ref<HTMLButtonElement>()
const loadingJobs = ref(false)
const submitting = ref(false)
const downloadingAll = ref(false)
const editingSubmitting = ref(false)
const loadingEstimate = ref(false)
const costEstimate = ref<ImageWorkbenchCostEstimate | null>(null)
const referenceFiles = ref<File[]>([])
const referenceDataURLs = ref<string[]>([])
const referenceUrlInput = ref('')
const formPanelRef = ref<InstanceType<typeof ImageWorkbenchFormPanel> | null>(null)
const editorCanvasRef = ref<HTMLCanvasElement | null>(null)
const editorMaskCanvasRef = ref<HTMLCanvasElement | null>(null)
const editorImageRef = ref<HTMLImageElement | null>(null)
let catalogTimer: ReturnType<typeof setInterval> | null = null
let isRefreshingCatalog = false
let disposed = false
let pollTimer: ReturnType<typeof setInterval> | null = null
let elapsedTimer: ReturnType<typeof setInterval> | null = null
let announcementTimer: ReturnType<typeof setInterval> | null = null
const elapsedClock = ref(Date.now())
const {
  setupEditorCanvas,
  redrawBrushStrokes,
  startDrawing,
  draw,
  stopDrawing,
  clearEditorMarks,
  createEditableReferenceDataURL
} = useImageMaskEditor({
  editor,
  editorCanvasRef,
  editorMaskCanvasRef,
  editorImageRef,
  maxReferenceBytes: IMAGE_WORKBENCH_MAX_FILE_BYTES,
  fileTooLargeMessage: () => t('imageWorkbench.errors.fileTooLarge')
})
watch(() => editor.open, (isOpen) => {
  if (isOpen && editor.hasMarks) redrawBrushStrokes()
})

const channels = computed(() => models.value.find(entry => entry.model === form.model)?.channels || [])
const selectedChannel = computed(() => resolveImageChannel(models.value, form.model, form.channel))
const maxReferences = computed(() => selectedChannel.value?.references ? selectedChannel.value.max_references ?? IMAGE_WORKBENCH_MAX_REFERENCE_FILES : 0)
const availableQualities = computed(() => selectedChannel.value?.qualities || [])
const availableAspectRatios = computed(() => ['', ...(selectedChannel.value?.ratios || [])])
const automatic = computed(() => form.channel === 'web')
const imageCacheUserId = computed(() => Number(authStore.user?.id || 0))
const currentJob = computed(() => jobs.value.find(job => job.id === selectedJobId.value) || null)
const previewingJob = computed(() => jobs.value.find(job => job.id === previewingJobId.value) || null)
const headerCanvasSize = computed(() => automatic.value ? t('imageWorkbench.form.auto') : `${form.width} × ${form.height}`)
const pendingJobs = computed(() => jobs.value.filter(job => job.status === 'queued' || job.status === 'in_progress'))
const modelsError = ref(false)
const interfaceConnected = computed(() => models.value.length > 0)
const interfaceStatus = computed(() => interfaceConnected.value ? t('imageWorkbench.header.connected') : t('imageWorkbench.header.disconnected'))
const blankCanvasSize = computed(() => `${form.width}x${form.height}`)
const activeCanvasSize = computed(() => {
  if (!blankCanvasOpen.value && currentJob.value) return currentJob.value.actual_size || currentJob.value.requested_size || blankCanvasSize.value
  return blankCanvasSize.value
})
const activeCanvasStyle = computed(() => {
  const [width, height] = parseSize(activeCanvasSize.value)
  return {
    aspectRatio: `${width} / ${height}`,
    width: `min(100cqw, ${100 * width / height}cqh)`
  }
})
const activeCanvasTitle = computed(() => !blankCanvasOpen.value && currentJob.value ? jobDisplayName(currentJob.value) : t('imageWorkbench.preview.blankCanvasTitle'))
const activeCanvasHint = computed(() => {
  if (blankCanvasOpen.value || !currentJob.value) return t('imageWorkbench.preview.blankCanvasHint')
  const job = currentJob.value
  if (job.status === 'completed') return ''
  if (job.status === 'failed' || job.status === 'submission_unknown') return job.error?.message || statusText(job.status)
  return t('imageWorkbench.preview.taskCanvasHint')
})
const activeCanvasStatus = computed(() => !blankCanvasOpen.value && currentJob.value ? statusText(currentJob.value.status) : t('imageWorkbench.preview.blankCanvasStatus'))
const completedJobs = computed(() => jobs.value.filter(job => job.status === 'completed'))
const referenceUrlList = computed(() => form.referenceUrls.split(/\r?\n/).map(value => value.trim()).filter(Boolean))
const referenceCount = computed(() => referenceUrlList.value.length + referenceDataURLs.value.length)
const selectedModelMaxPixels = computed(() => IMAGE_DIMENSION_MAX_PIXELS)
const selectedModelMaxEdge = computed(() => maxImageDimensionForPixelBudget(selectedModelMaxPixels.value))
const {
  restoreDraft,
  persistDraftNow,
  clearDraft,
  disposeDraftAutoSave
} = useImageWorkbenchDraft({
  form,
  referenceFiles,
  referenceDataURLs,
  referenceUrlInput,
  userId: imageCacheUserId,
  selectedModelMaxEdge,
  selectedModelMaxPixels
})
const {
  onReferenceFiles,
  onReferenceDrop,
  importReferenceUrl,
  clearReferences
} = useImageWorkbenchReferences({
  form,
  referenceFiles,
  referenceDataURLs,
  referenceUrlInput,
  referenceUrlList,
  referenceCount,
  maxReferences,
  onError: (message) => appStore.showError(message),
  onChanged: persistDraftNow,
  onClearFileInput: () => formPanelRef.value?.clearFileInput(),
  translateError: (key) => key.includes('tooMany') ? t(key, { count: maxReferences.value }) : t(key)
})
const {
  previewURLs,
  prunePreviews,
  restoreCachedLibrary: restoreCachedPreviewLibrary,
  hydrateCachedPreviews,
  loadPreview,
  downloadResult,
  ensureEditableDataURL,
  refreshCachedJobMetadata,
  removeCachedJob,
  disposePreviews
} = useImageWorkbenchPreviews({
  userId: imageCacheUserId,
  createEditableReferenceDataURL,
  getDownloadFileName: downloadFileName,
  onError: (message) => appStore.showError(message),
  previewErrorMessage: () => t('imageWorkbench.errors.preview'),
  downloadErrorMessage: () => t('imageWorkbench.errors.download')
})
const currentPreviewURL = computed(() => selectedJobId.value ? previewURLs[selectedJobId.value] : '')
const dimensionValidation = computed(() => validateImageDimensions(Number(form.width), Number(form.height), selectedModelMaxPixels.value))
const dimensionErrorMessage = computed(() => {
  const code = dimensionValidation.value.code
  if (!code) return ''
  return t(dimensionErrorKey(code), {
    step: IMAGE_DIMENSION_STEP,
    minEdge: IMAGE_DIMENSION_MIN_EDGE,
    maxEdge: IMAGE_DIMENSION_MAX_EDGE,
    minPixels: formatInteger(IMAGE_DIMENSION_MIN_PIXELS),
    maxPixels: formatInteger(selectedModelMaxPixels.value)
  })
})
const experimentalDimensions = computed(() => dimensionValidation.value.code === null && isExperimentalImageDimensions(form.width, form.height))
const canSubmit = computed(() => !!costEstimate.value && !!selectedChannel.value && interfaceConnected.value &&
  !!form.prompt.trim() && referenceCount.value <= maxReferences.value &&
  (automatic.value || dimensionValidation.value.code === null))
const editorStageStyle = computed(() => ({ aspectRatio: editor.width + ' / ' + editor.height }))

watch([() => form.width, () => form.height], () => {
  form.size = clampDimension(Number(form.width)) + 'x' + clampDimension(Number(form.height))
})
async function loadModels(background = false) {
  if (isRefreshingCatalog || disposed) return
  isRefreshingCatalog = true
  if (!background) loadingModels.value = true
  try {
    const options = await imageWorkbenchAPI.listModels()
    if (disposed) return
    const previous = selectedChannel.value
    modelsError.value = false
    models.value = options
    if (!form.model) form.model = options[0]?.model || ''
    if (previous && !selectedChannel.value) {
      appStore.showError(t('imageWorkbench.form.routeChanged'))
    }
  } catch {
    modelsError.value = true
    models.value = []
  } finally {
    isRefreshingCatalog = false
    loadingModels.value = false
  }
}

function onCatalogChange(event: StorageEvent) {
  if (event.key === 'sub2api:image-routes-updated') refreshVisibleCatalog()
}

function refreshVisibleCatalog() {
  if (document.visibilityState === 'visible') void loadModels(true)
}

// Only choose a default for a newly selected model. A background update
// must never silently switch an existing request to a different channel.
watch(() => form.model, () => {
  if (channels.value.length && !selectedChannel.value) form.channel = channels.value[0].channel
})
watch([selectedChannel, () => form.outputFormat], ([channel]) => {
  if (!channel) return
  if (!channel.formats?.includes(form.outputFormat)) form.outputFormat = ''
  if (!channel.transparent || form.outputFormat === 'jpeg') form.transparent = false
  if (channel.channel === 'web') return
  if (!channel.qualities?.some(q => q === form.quality)) form.quality = channel.qualities?.[0] || 'medium'
  if (!channel.ratios?.includes(form.aspectRatio)) form.aspectRatio = ''
})

const quoteRefresh = ref(0)
const quoteRequest = computed(() => ({
  model: form.model, channel: form.channel,
  ...(form.outputFormat && selectedChannel.value?.formats?.includes(form.outputFormat) ? { output_format: form.outputFormat } : {}),
  ...(form.transparent && selectedChannel.value?.transparent && form.outputFormat !== 'jpeg' ? { background: 'transparent' } : {}),
  ...(automatic.value ? {} : { size: form.size, quality: form.quality })
}))
watch([quoteRequest, selectedChannel, interfaceConnected, quoteRefresh], async ([params, channel, connected], _, onCleanup) => {
  let active = true
  onCleanup(() => { active = false })
  costEstimate.value = null
  loadingEstimate.value = false
  if (!connected || !channel || (!automatic.value && dimensionValidation.value.code)) return
  loadingEstimate.value = true
  try {
    const estimate = await imageWorkbenchAPI.estimateCost(params)
    if (active) costEstimate.value = estimate
  } catch {
    if (active) costEstimate.value = null
  } finally {
    if (active) loadingEstimate.value = false
  }
}, { immediate: true })

async function restoreCachedLibrary() {
  const restored = await restoreCachedPreviewLibrary()
  if (!restored.jobs.length) return
  jobs.value = restored.jobs
  if (restored.preferredJobId) selectedJobId.value = restored.preferredJobId
}

async function loadJobs() {
  loadingJobs.value = true
  try {
    const response = await imageWorkbenchAPI.listJobs(30, 0)
    const previousSelectedJobId = selectedJobId.value
    jobs.value = response.data || []
    const currentJobIds = new Set(jobs.value.map(job => job.id))
    prunePreviews(currentJobIds)
    await hydrateCachedPreviews(jobs.value.filter(job => job.status === 'completed'))
    const preferred = jobs.value.find(job => job.id === previousSelectedJobId)
      || jobs.value.find(job => job.status === 'completed')
      || jobs.value[0]
    if (preferred) await selectJob(preferred)
    else {
      selectedJobId.value = ''
      blankCanvasOpen.value = true
    }
  } catch (error: unknown) {
    appStore.showError(extractErrorMessage(error, t('imageWorkbench.errors.loadJobs')))
  } finally {
    loadingJobs.value = false
  }
}

async function submitJob() {
  normalizeDimensionValues(false)
  if (!automatic.value && dimensionValidation.value.code) {
    appStore.showError(dimensionErrorMessage.value)
    return
  }
  if (!canSubmit.value || submitting.value) return
  submitting.value = true
  blankCanvasOpen.value = false
  try {
    const urls = form.referenceUrls.split(/\r?\n/).map(value => value.trim()).filter(Boolean)
    const images = [...urls, ...referenceDataURLs.value]
    const operation = images.length > 0 ? 'edit' : 'generation'
    const job = await imageWorkbenchAPI.createJob({
      ...quoteRequest.value,
      expected_cost: costEstimate.value?.estimated_cost,
      operation,
      prompt: form.prompt.trim(),
      images: images.length ? images : undefined
    })
    jobs.value = [job, ...jobs.value.filter(item => item.id !== job.id)]
    selectedJobId.value = job.id
    form.prompt = ''
    form.referenceUrls = ''
    referenceUrlInput.value = ''
    referenceFiles.value = []
    referenceDataURLs.value = []
    formPanelRef.value?.clearFileInput()
    clearDraft()
    appStore.showSuccess(t('imageWorkbench.messages.submitted'))
  } catch (error: unknown) {
    quoteRefresh.value++
    appStore.showError(extractErrorMessage(error, t('imageWorkbench.errors.submit')))
  } finally {
    submitting.value = false
  }
}

function createBlankCanvas() {
  if (!automatic.value && dimensionValidation.value.code !== null) return
  blankCanvasOpen.value = true
  selectedJobId.value = ''
}

function clampDimension(value: number) {
  return clampImageDimension(value, selectedModelMaxEdge.value)
}

function updateFormSize() {
  form.size = form.width + 'x' + form.height
}

function normalizeDimensionValues(clearAspectRatio: boolean) {
  form.width = clampDimension(Number(form.width))
  form.height = clampDimension(Number(form.height))
  if (clearAspectRatio) form.aspectRatio = ''
  updateFormSize()
}

function normalizeDimensions() {
  normalizeDimensionValues(true)
}

function resetForm() {
  form.model = models.value[0]?.model || ''
  form.outputFormat = ''
  form.transparent = false
  form.channel = channels.value.find(option => option.channel === 'web')?.channel ?? channels.value[0]?.channel ?? 'web'
  form.quality = 'medium'
  form.size = '1024x1024'
  form.aspectRatio = ''
  const [defaultWidth, defaultHeight] = parseSize(form.size)
  form.width = defaultWidth
  form.height = defaultHeight
  form.prompt = ''
  clearReferences()
  blankCanvasOpen.value = false
  selectedJobId.value = ''
  clearDraft()
}

function selectSize(size: string) {
  const [width, height] = parseSize(size)
  form.width = width
  form.height = height
  if (form.aspectRatio) selectAspectRatio(form.aspectRatio)
  else updateFormSize()
}

function selectAspectRatio(value: string) {
  form.aspectRatio = value
  if (!value) return
  // Preserve the selected pixel tier when switching from landscape to portrait.
  const pixels = form.width * form.height
  const tier = workbenchTier(selectedChannel.value, form.quality, pixels)
  const preset = workbenchPresets(selectedChannel.value).find(item => item.label === tier)
  const budget = preset ? parseSize(preset.size).reduce((a, b) => a * b) : pixels
  const [w, h] = value.split(':').map(Number)
  const targetWidth = Math.min(Math.sqrt(budget * w / h), selectedModelMaxEdge.value * Math.min(1, w / h))
  const resolved = computeAspectRatioSize(targetWidth, value, selectedModelMaxEdge.value, selectedModelMaxPixels.value)
  if (!resolved) return
  form.width = resolved[0]
  form.height = resolved[1]
  updateFormSize()
}

async function refreshPendingJobs() {
  const pending = jobs.value.filter(job => job.status === 'queued' || job.status === 'in_progress')
  if (!pending.length) return
  await Promise.all(pending.map(async job => {
    try {
      const updated = await imageWorkbenchAPI.getJob(job.id)
      const index = jobs.value.findIndex(item => item.id === job.id)
      if (index >= 0) jobs.value[index] = updated
      if (updated.status === 'completed' && updated.id === selectedJobId.value && !previewURLs[updated.id]) await loadPreview(updated)
    } catch {
      // Transient polling errors are retried on the next interval.
    }
  }))
}

async function selectJob(job: ImageWorkbenchJob) {
  blankCanvasOpen.value = false
  selectedJobId.value = job.id
  if (job.status === 'completed' && !previewURLs[job.id]) await loadPreview(job)
}

async function loadThumbnail(job: ImageWorkbenchJob) {
  await loadPreview(job, true)
}

function selectArtwork(job: ImageWorkbenchJob) {
  void selectJob(job)
  if (previewPanel.value && previewPanel.value.getBoundingClientRect().bottom < window.innerHeight / 2) {
    previewPanel.value.scrollIntoView?.({ block: 'center' })
  }
}

async function previewArtwork(job: ImageWorkbenchJob, event: MouseEvent) {
  if (job.status !== 'completed') return
  previewOrigin.value = dialogOrigin(event)
  await selectJob(job)
  previewingJobId.value = job.id
}

function closeArtworkPreview() {
  previewingJobId.value = ''
}

async function downloadCurrent() {
  if (currentJob.value) await downloadResult(currentJob.value)
}

async function downloadAll() {
  if (downloadingAll.value || completedJobs.value.length === 0) return
  downloadingAll.value = true
  const jobsToDownload = [...completedJobs.value]
  try {
    for (const job of jobsToDownload) await downloadResult(job)
    appStore.showSuccess(t('imageWorkbench.messages.downloadAllSuccess', { count: jobsToDownload.length }))
  } finally {
    downloadingAll.value = false
  }
}

async function openEditor(job: ImageWorkbenchJob) {
  if (job.status !== 'completed') return
  const dataURL = await ensureEditableDataURL(job)
  if (!dataURL) return
  editor.open = true
  editor.job = job
  editor.originalDataURL = dataURL
  editor.prompt = ''
  editor.hasMarks = false
  await nextTick()
  if (editorImageRef.value?.complete) setupEditorCanvas()
}

function startRename(job: ImageWorkbenchJob) {
  renamingJobId.value = job.id
  renameDraft.value = jobDisplayName(job)
}

function cancelRename() {
  renamingJobId.value = ''
  renameDraft.value = ''
}

async function saveJobName(job: ImageWorkbenchJob) {
  const name = renameDraft.value.trim()
  if (!name || savingJobNameId.value) return
  savingJobNameId.value = job.id
  try {
    const updated = await imageWorkbenchAPI.renameJob(job.id, name)
    const index = jobs.value.findIndex(item => item.id === job.id)
    if (index >= 0) jobs.value[index] = updated
    await refreshCachedJobMetadata(updated)
    cancelRename()
    appStore.showSuccess(t('imageWorkbench.messages.renamed'))
  } catch (error: unknown) {
    appStore.showError(extractErrorMessage(error, t('imageWorkbench.errors.rename')))
  } finally {
    savingJobNameId.value = ''
  }
}

function canDeleteJob(job: ImageWorkbenchJob) {
  return job.status === 'completed' || job.status === 'failed'
}

async function deleteJob(job: ImageWorkbenchJob) {
  if (!canDeleteJob(job) || deletingJobId.value) return
  if (!window.confirm(t('imageWorkbench.actions.deleteConfirm', { name: jobDisplayName(job) }))) return
  deletingJobId.value = job.id
  try {
    await imageWorkbenchAPI.deleteJob(job.id)
    jobs.value = jobs.value.filter(item => item.id !== job.id)
    if (renamingJobId.value === job.id) cancelRename()
    if (previewingJobId.value === job.id) closeArtworkPreview()
    await removeCachedJob(job.id)
    if (selectedJobId.value === job.id) {
      const preferred = jobs.value.find(item => item.status === 'completed') || jobs.value[0]
      if (preferred) await selectJob(preferred)
      else {
        selectedJobId.value = ''
        blankCanvasOpen.value = true
      }
    }
    appStore.showSuccess(t('imageWorkbench.messages.deleted'))
  } catch (error: unknown) {
    appStore.showError(extractErrorMessage(error, t('imageWorkbench.errors.delete')))
  } finally {
    deletingJobId.value = ''
  }
}

function closeEditor() {
  editor.open = false
  editor.job = null
  clearEditorMarks()
}

async function useArtworkAsReference(job: ImageWorkbenchJob) {
  if (job.status !== 'completed') return
  const dataURL = await ensureEditableDataURL(job)
  if (!dataURL) return
  if (referenceCount.value >= maxReferences.value) {
    appStore.showError(t('imageWorkbench.errors.tooManyReferences', { count: maxReferences.value }))
    return
  }
  const file = draftReferenceToFile({
    name: downloadFileName(job), type: 'image/png', lastModified: Date.now(), dataURL, isFile: true
  })
  if (!file) {
    appStore.showError(t('imageWorkbench.errors.preview'))
    return
  }
  referenceFiles.value.push(file)
  referenceDataURLs.value.push(dataURL)
  persistDraftNow()
  appStore.showSuccess(t('imageWorkbench.editor.referenceAdded'))
}

function setCurrentAsReference() {
  if (!editor.originalDataURL) return
  referenceFiles.value = []
  referenceDataURLs.value = [editor.originalDataURL]
  form.referenceUrls = ''
  persistDraftNow()
  closeEditor()
  appStore.showSuccess(t('imageWorkbench.editor.referenceAdded'))
}

async function submitEditFromEditor() {
  if (!editor.job || !editor.originalDataURL || !editor.prompt.trim() || !editor.hasMarks || editingSubmitting.value) return
  if (!selectedChannel.value?.mask || !selectedChannel.value.references || !costEstimate.value) {
    appStore.showError(t('imageWorkbench.form.maskUnavailable'))
    return
  }
  const maskCanvas = editorMaskCanvasRef.value
  if (!maskCanvas) return
  editingSubmitting.value = true
  try {
    const mask = maskCanvas.toDataURL('image/png')
    if (dataURLByteLength(mask) > IMAGE_WORKBENCH_MAX_FILE_BYTES) {
      appStore.showError(t('imageWorkbench.errors.fileTooLarge'))
      return
    }
    const job = await imageWorkbenchAPI.createJob({
      ...quoteRequest.value,
      expected_cost: costEstimate.value.estimated_cost,
      operation: 'edit',
      prompt: editor.prompt.trim(),
      images: [editor.originalDataURL],
      mask
    })
    jobs.value = [job, ...jobs.value.filter(item => item.id !== job.id)]
    blankCanvasOpen.value = false
    selectedJobId.value = job.id
    closeEditor()
    appStore.showSuccess(t('imageWorkbench.editor.submitted'))
  } catch (error: unknown) {
    quoteRefresh.value++
    appStore.showError(extractErrorMessage(error, t('imageWorkbench.errors.submit')))
  } finally {
    editingSubmitting.value = false
  }
}

function statusText(status: ImageWorkbenchStatus) { return t('imageWorkbench.status.' + status) }
function jobDisplayName(job: ImageWorkbenchJob) { return job.name?.trim() || t('imageWorkbench.library.untitled') }
function jobQuality(job: ImageWorkbenchJob) { return t('imageWorkbench.form.qualityOptions.' + jobQualityOption(job)) }
function downloadFileName(job: ImageWorkbenchJob) { return sanitizeDownloadFileName(jobDisplayName(job), job.id) }
function formatInteger(value: number) { return new Intl.NumberFormat(locale.value).format(value) }
function formatDate(value: string) { return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value)) }
function formatJobWaitTime(job: ImageWorkbenchJob) { return formatWorkbenchJobWaitTime(job, elapsedClock.value) }

function restartAnnouncementRotation() {
  if (announcementTimer) clearInterval(announcementTimer)
  announcementTimer = null
  announcementIndex.value = 0
  if (workbenchAnnouncements.value.length <= 1) return
  announcementTimer = setInterval(() => {
    announcementIndex.value = (announcementIndex.value + 1) % workbenchAnnouncements.value.length
  }, announcementIntervalSeconds.value * 1000)
}

watch([workbenchAnnouncements, announcementIntervalSeconds], restartAnnouncementRotation, { deep: true })

onMounted(async () => {
  await restoreDraft()
  if (disposed) return
  const modelsPromise = loadModels()
  await restoreCachedLibrary()
  await Promise.all([modelsPromise, loadJobs()])
  if (disposed) return
  catalogTimer = setInterval(refreshVisibleCatalog, 24 * 60 * 60 * 1000)
  window.addEventListener('storage', onCatalogChange)
  document.addEventListener('visibilitychange', refreshVisibleCatalog)
  pollTimer = setInterval(refreshPendingJobs, 2000)
  elapsedTimer = setInterval(() => { elapsedClock.value = Date.now() }, 1000)
  restartAnnouncementRotation()
})

onBeforeUnmount(() => {
  disposed = true
  if (catalogTimer) clearInterval(catalogTimer)
  window.removeEventListener('storage', onCatalogChange)
  document.removeEventListener('visibilitychange', refreshVisibleCatalog)
  disposeDraftAutoSave()
  if (pollTimer) clearInterval(pollTimer)
  if (elapsedTimer) clearInterval(elapsedTimer)
  if (announcementTimer) clearInterval(announcementTimer)
  disposePreviews()
})
</script>

<style scoped>
.studio-frame { container: studio / inline-size; }
.studio-grid { grid-template-columns: minmax(0, 1fr); }
.studio-preview { height: clamp(360px, min(125cqw, 68svh), 740px); }
.studio-stage {
  container-type: size;
  background: repeating-linear-gradient(135deg, #fdf8ef 0 10px, #f7eedf 10px 20px);
}
.dark .studio-stage { background: #171c25; }
.studio-art { max-height: 100%; max-width: 100%; }
@container studio (min-width: 700px) {
  .studio-shell { height: max(560px, var(--studio-height, calc(100dvh - 4.5rem - 1px))); }
  .studio-grid {
    flex: 1;
    grid-template-columns: clamp(248px, 25.5%, 380px) minmax(0, 1fr) clamp(218px, 24%, 360px);
    grid-template-rows: minmax(0, 1fr);
  }
  .studio-preview { height: auto; }
}
@container studio (700px <= width < 880px) {
  .studio-grid { grid-template-columns: 232px minmax(0, 1fr) 156px; }
}
@container studio (min-width: 1200px) {
  .studio-shell :deep(.journal-section-title) { font-size: 1.125rem; }
  .studio-shell :deep(.btn-sm) { font-size: 0.875rem; }
  .studio-stage { padding: clamp(20px, 3vh, 32px); }
  .studio-art > span { font-size: 0.875rem; padding-block: 0.625rem; }
}
</style>
