<template>
  <form class="card image-workbench-compact flex min-h-0 flex-col overflow-hidden p-3 sm:p-4" @submit.prevent="$emit('submit')">
    <div class="journal-card-band -mx-3 -mt-3 flex shrink-0 items-center justify-between px-3 py-2.5 sm:-mx-4 sm:-mt-4 sm:px-4">
      <div class="flex items-center gap-2">
        <span class="journal-icon-well journal-icon-well--sm">
          <CraftIcon name="palette" size="xs" />
        </span>
        <h2 class="journal-section-title text-base font-extrabold text-[#221d17] dark:text-white">{{ t('imageWorkbench.form.settingsTitle') }}</h2>
      </div>
      <button class="btn btn-secondary btn-sm" type="button" @click="$emit('reset')">{{ t('imageWorkbench.form.reset') }}</button>
    </div>

    <div class="settings-fields">
      <div class="model-fields grid gap-3">
        <div>
          <label for="studio-model" class="input-label">{{ t('imageWorkbench.form.model') }}</label>
          <Select
            id="studio-model"
            v-model="modelValue"
            dropdown-class="studio-select-menu"
            data-testid="image-model-select"
            :aria-label="t('imageWorkbench.form.model')"
            :options="modelOptions"
            :disabled="!modelOptions.length"
          />
        </div>
        <div>
          <label for="studio-channel" class="input-label">{{ t('imageWorkbench.form.channel') }}</label>
          <Select
            id="studio-channel"
            v-model="selectedRoute"
            dropdown-class="studio-select-menu"
            data-testid="image-channel-select"
            :aria-label="t('imageWorkbench.form.channel')"
            :options="channelOptions"
            :disabled="!channelOptions.length"
            :placeholder="t('imageWorkbench.form.chooseChannel')"
          />
        </div>
      </div>
      <p v-if="loadingModels" class="input-hint">{{ t('common.loading') }}</p>
      <div v-else-if="!models.length" class="flex items-center justify-between gap-2 text-sm text-amber-700 dark:text-amber-300" role="status">
        <span>{{ t(modelsError ? 'imageWorkbench.errors.loadModels' : 'imageWorkbench.form.noModels') }}</span>
        <button type="button" class="btn btn-secondary btn-sm shrink-0" data-testid="retry-workbench" @click="$emit('retry-models')">{{ t('imageWorkbench.form.retry') }}</button>
      </div>
      <p v-else-if="!channelOptions.some(option => option.value === channel)" class="text-sm text-amber-700 dark:text-amber-300" role="status">
        {{ t('imageWorkbench.form.routeChanged') }}
      </p>
      <details class="rounded-xl border border-[#e3d2b6] p-3 dark:border-dark-700" data-testid="image-extra">
        <summary class="cursor-pointer text-sm font-bold">
          {{ t('imageWorkbench.form.extra') }}
          <span class="float-right text-xs font-medium leading-5 text-[#776954] dark:text-gray-300">
            {{ channel === 'web' ? t('imageWorkbench.form.auto') : parameterSummary }}
          </span>
        </summary>
        <p v-if="channel === 'web'" class="input-hint">{{ t('imageWorkbench.form.webHint') }}</p>
        <fieldset v-else class="mt-3 min-w-0 space-y-3">
          <div>
            <label for="studio-quality" class="input-label">{{ t('imageWorkbench.form.quality') }}</label>
            <Select
              id="studio-quality"
              v-model="qualityModel"
              dropdown-class="studio-select-menu"
              data-testid="image-quality-select"
              :aria-label="t('imageWorkbench.form.quality')"
              :options="qualityOptions"
              :disabled="!qualityOptions.length"
            />
          </div>
          <div>
            <label class="input-label">{{ t('imageWorkbench.form.resolution') }}</label>
            <div class="mb-2 grid grid-cols-3 gap-1.5">
              <button
                v-for="preset in sizePresets.filter(item => resolutions.includes(item.label))"
                :key="preset.size"
                type="button"
                :data-testid="'image-size-' + preset.label"
                :aria-pressed="currentTier === preset.label"
                class="motion-choice rounded-lg border px-1 py-1.5 text-xs font-bold transition aria-pressed:border-[#e39c64] aria-pressed:bg-[#fff1de] aria-pressed:text-[#8a4515] dark:aria-pressed:bg-primary-950"
                @click="$emit('select-size', preset.size)"
              >
                <span class="inline-block">{{ preset.label }}</span>
                <span v-if="!aspectRatio" class="block text-[11px] font-normal">{{ preset.size.replace('x', '×') }}</span>
              </button>
            </div>
            <label class="input-label">{{ t('imageWorkbench.form.dimensions') }}</label>
            <div class="grid grid-cols-4 gap-1.5">
              <button
                v-for="ratio in availableAspectRatios"
                :key="ratio || 'auto'"
                :data-testid="ratio ? `image-ratio-${ratio.replace(':', '-')}` : 'image-ratio-unspecified'"
                :aria-pressed="aspectRatio === ratio"
                class="motion-choice rounded-lg border px-2 py-1.5 text-xs font-bold transition"
                :class="aspectRatio === ratio ? 'border-[#e39c64] bg-[#fff1de] text-[#8a4515] shadow-[0_2px_0_rgba(227,156,100,0.35)] dark:border-primary-500 dark:bg-primary-950/40 dark:text-primary-200' : 'border-[#e3d2b6] bg-[#fffdf8] text-[#6f6252] hover:border-[#d8b482] hover:bg-[#fff8ec] dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300'"
                type="button"
                @click="$emit('select-aspect-ratio', ratio)"
              >
                <span class="inline-block">{{ ratio || t('imageWorkbench.form.unspecified') }}</span>
              </button>
            </div>

            <div class="mt-3 grid grid-cols-2 gap-2">
              <div>
                <div class="flex items-center justify-between text-xs font-semibold text-[#5a4e3e] dark:text-gray-300">
                  <label>{{ t('imageWorkbench.form.width') }}</label>
                  <span class="font-bold text-[#c26328] dark:text-primary-400">{{ width }}px</span>
                </div>
                <input v-model.number="widthModel" class="mt-1.5 w-full accent-[#e5894b]" type="range" min="16" :max="selectedModelMaxEdge" step="16" @change="$emit('normalize-dimensions')" />
                <input v-model.number="widthModel" class="input mt-1.5" type="number" min="16" :max="selectedModelMaxEdge" step="16" @change="$emit('normalize-dimensions')" />
              </div>
              <div>
                <div class="flex items-center justify-between text-xs font-semibold text-[#5a4e3e] dark:text-gray-300">
                  <label>{{ t('imageWorkbench.form.height') }}</label>
                  <span class="font-bold text-[#c26328] dark:text-primary-400">{{ height }}px</span>
                </div>
                <input v-model.number="heightModel" class="mt-1.5 w-full accent-[#e5894b]" type="range" min="16" :max="selectedModelMaxEdge" step="16" @change="$emit('normalize-dimensions')" />
                <input v-model.number="heightModel" class="input mt-1.5" type="number" min="16" :max="selectedModelMaxEdge" step="16" @change="$emit('normalize-dimensions')" />
              </div>
            </div>

            <p v-if="dimensionErrorMessage" class="mt-2 text-xs leading-5 text-red-600 dark:text-red-400">{{ dimensionErrorMessage }}</p>
            <p v-else class="input-hint">{{ t('imageWorkbench.form.dimensionLimitsHint', { maxEdge: selectedModelMaxEdge, maxPixels: formatInteger(selectedModelMaxPixels) }) }}</p>
            <p v-if="experimentalDimensions" class="mt-1 text-xs leading-5 text-amber-600 dark:text-amber-400">{{ t('imageWorkbench.form.experimentalHint') }}</p>
          </div>

          <div v-if="selected?.formats?.length">
            <label class="input-label">{{ t('imageWorkbench.form.outputFormat') }}</label>
            <div class="flex flex-wrap gap-1.5">
              <button v-for="format in ['', ...selected.formats]" :key="format" type="button"
                class="motion-choice rounded-lg border px-2 py-1.5 text-xs font-bold aria-pressed:border-[#e39c64] aria-pressed:bg-[#fff1de] aria-pressed:text-[#8a4515] dark:aria-pressed:bg-primary-950 dark:aria-pressed:text-primary-200"
                :aria-pressed="format === outputFormat" @click="outputFormat = format">
                {{ format ? format.toUpperCase() : t('imageWorkbench.form.auto') }}
              </button>
            </div>
            <label v-if="selected.transparent && outputFormat !== 'jpeg'" class="mt-3 flex items-center gap-2 text-sm">
              <input v-model="transparent" type="checkbox" />{{ t('imageWorkbench.form.transparent') }}
            </label>
          </div>
        </fieldset>
      </details>

      <div class="prompt-field">
        <label for="studio-prompt" class="input-label">{{ t('imageWorkbench.form.prompt') }}
          <span v-if="prompt.length > 10000" class="float-right text-xs font-normal">{{ prompt.length }}/12000</span>
        </label>
        <textarea
          v-model="promptModel"
          id="studio-prompt" class="input min-h-20"
          maxlength="12000"
          required
          :placeholder="t('imageWorkbench.form.promptPlaceholder')"
          @keydown.ctrl.enter.prevent="$emit('submit')"
          @keydown.meta.enter.prevent="$emit('submit')"
        />
      </div>

      <p v-if="referenceCount > maxReferences" class="text-sm text-amber-700" role="alert">
        {{ t('imageWorkbench.errors.tooManyReferences', { count: maxReferences }) }}
      </p>
      <div v-if="maxReferences || referenceCount" @drop.prevent="handleReferenceDrop" @dragover.prevent="isReferenceDragOver = true" @dragleave="isReferenceDragOver = false">
        <button type="button" data-testid="reference-toggle" class="flex w-full items-center justify-center gap-2 rounded-xl border border-dashed border-sky-400 bg-sky-50 py-2.5 text-sm font-bold text-sky-700 hover:bg-sky-100 dark:bg-sky-950/40 dark:text-sky-200"
          :class="{ 'ring-2 ring-sky-400': isReferenceDragOver }" :aria-expanded="referencesOpen" @click="referencesOpen = !referencesOpen">
          <span aria-hidden="true" class="text-xl leading-none">{{ referencesOpen ? '−' : '+' }}</span>
          {{ t('imageWorkbench.form.addReference') }}<span v-if="referenceCount">({{ referenceCount }}/{{ maxReferences }})</span>
        </button>
        <div v-show="referencesOpen" class="motion-appear mt-2">
          <div
            class="cursor-pointer rounded-xl border-2 border-dashed px-3 py-2.5 transition"
            :class="isReferenceDragOver ? 'border-[#e39c64] bg-[#fff1de] dark:border-primary-400 dark:bg-primary-950/40' : 'border-[#7dbde8] bg-[#eef8ff]/80 hover:bg-[#e3f3ff] dark:border-sky-700 dark:bg-sky-950/20'"
            @click="referenceInputRef?.click()"
            @dragenter.prevent="isReferenceDragOver = true"
            @dragover.prevent="isReferenceDragOver = true"
            @dragleave.prevent="isReferenceDragOver = false"
            @drop.stop.prevent="handleReferenceDrop"
          >
            <input ref="referenceInputRef" class="hidden" type="file" accept="image/*" multiple @change="$emit('reference-files', $event)" />
            <p class="text-xs font-bold text-[#256b9c] dark:text-blue-300">{{ t('imageWorkbench.form.dropReference') }}</p>
            <p class="mt-1 text-[11px] font-medium text-[#6f6252] dark:text-gray-400">{{ t('imageWorkbench.form.dropReferenceHint') }}</p>
          </div>
          <div class="mt-2 flex gap-2">
            <input v-model.trim="referenceUrlInputModel" class="input min-w-0 flex-1" :placeholder="t('imageWorkbench.form.pasteReferenceUrl')" @keydown.enter.prevent="$emit('import-reference-url')" />
            <button class="btn btn-secondary shrink-0" type="button" @click="$emit('import-reference-url')">{{ t('imageWorkbench.form.importReference') }}</button>
          </div>
          <button v-if="referenceCount" class="btn btn-secondary mt-2 w-full" type="button" @click="$emit('clear-references')">{{ t('imageWorkbench.form.clearReferences') }}</button>
          <div v-if="referenceCount > 0" class="mt-2 flex flex-wrap gap-2">
            <span v-for="file in referenceFiles" :key="file.name + file.lastModified" class="max-w-full truncate rounded-full border border-[#e3d2b6] bg-[#fffaf0] px-2.5 py-1 text-xs font-medium text-[#5a4e3e] dark:border-dark-600 dark:bg-dark-700 dark:text-gray-300">{{ file.name }}</span>
            <span v-for="url in referenceUrlList" :key="url" class="max-w-full truncate rounded-full border border-[#e3d2b6] bg-[#fffaf0] px-2.5 py-1 text-xs font-medium text-[#5a4e3e] dark:border-dark-600 dark:bg-dark-700 dark:text-gray-300">{{ url }}</span>
            <span v-if="referenceDataURLsCount > referenceFiles.length" class="rounded-full border border-[#7dbde8] bg-[#eef8ff] px-2.5 py-1 text-xs font-semibold text-[#256b9c] dark:border-sky-800 dark:bg-blue-950/40 dark:text-blue-300">
              {{ t('imageWorkbench.editor.currentImageReference') }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <div class="mt-3 flex shrink-0 items-center justify-between gap-2 rounded-xl border border-[#f0dfc6] bg-[#fff6e7] px-3 py-2 text-sm font-semibold text-[#493926] dark:border-dark-700 dark:bg-dark-900 dark:text-gray-200" aria-live="polite">
      <span v-if="loadingEstimate">{{ t('imageWorkbench.form.loadingEstimate') }}</span>
      <template v-else-if="costEstimate">
        <span>{{ t('imageWorkbench.form.costLabel') }}</span>
        <strong class="text-lg font-extrabold tabular-nums text-[#ca5107] dark:text-orange-300">${{ formatCost(costEstimate.estimated_cost) }}</strong>
      </template>
      <span v-else class="text-xs">{{ t('imageWorkbench.form.estimateUnavailable') }}</span>
    </div>
    <button class="btn btn-primary mt-2.5 w-full shrink-0 py-2.5 text-sm font-bold" type="submit" :disabled="submitting || !canSubmit">
      {{ submitting ? t('imageWorkbench.actions.submitting') : t('imageWorkbench.actions.generate') }}
    </button>
  </form>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import CraftIcon from '@/components/craft/CraftIcon.vue'
import type { ImageWorkbenchCostEstimate, ImageWorkbenchModel, ImageWorkbenchQuality } from '@/api'
import type { ImageChannel, ImageChannelOptions, ImageModelOptions } from '@/api'
import { workbenchPresets, workbenchTier } from '@/utils/imageWorkbenchModelCapabilities'
import { formatCost } from '../imageWorkbenchFormatters'

const outputFormat = defineModel<string>('outputFormat', { default: '' })
const transparent = defineModel<boolean>('transparent', { default: false })
const props = defineProps<{
  maxReferences: number
  modelsError: boolean
  model: ImageWorkbenchModel
  quality: ImageWorkbenchQuality
  models: ReadonlyArray<ImageModelOptions>
  loadingModels: boolean
  channel: ImageChannel
  channels: ImageChannelOptions[]
  resolutions: string[]
  availableQualities: ReadonlyArray<ImageWorkbenchQuality>
  availableAspectRatios: ReadonlyArray<string>
  aspectRatio: string
  width: number
  height: number
  selectedModelMaxEdge: number
  selectedModelMaxPixels: number
  dimensionErrorMessage: string
  experimentalDimensions: boolean
  prompt: string
  referenceUrlInput: string
  referenceCount: number
  referenceFiles: File[]
  referenceUrlList: string[]
  referenceDataURLsCount: number
  loadingEstimate: boolean
  costEstimate: ImageWorkbenchCostEstimate | null
  submitting: boolean
  canSubmit: boolean
  formatInteger: (value: number) => string
}>()

const emit = defineEmits<{
  (e: 'submit'): void
  (e: 'reset'): void
  (e: 'select-size', size: string): void
  (e: 'select-aspect-ratio', ratio: string): void
  (e: 'normalize-dimensions'): void
  (e: 'reference-files', event: Event): void
  (e: 'drop-reference', event: DragEvent): void
  (e: 'import-reference-url'): void
  (e: 'clear-references'): void
  (e: 'retry-models'): void
  (e: 'update:model', value: ImageWorkbenchModel): void
  (e: 'update:channel', value: ImageChannel): void
  (e: 'update:quality', value: ImageWorkbenchQuality): void
  (e: 'update:width', value: number): void
  (e: 'update:height', value: number): void
  (e: 'update:prompt', value: string): void
  (e: 'update:referenceUrlInput', value: string): void
}>()

const selected = computed(() => props.channels.find(item => item.channel === props.channel))
const currentTier = computed(() => workbenchTier(selected.value, props.quality, props.width * props.height))
const sizePresets = computed(() => workbenchPresets(selected.value))
const { t } = useI18n()
const referencesOpen = ref(false)
watch(() => props.referenceCount, count => { referencesOpen.value = count > 0 }, { immediate: true })
const parameterSummary = computed(() => {
  const gcd = (a: number, b: number): number => b ? gcd(b, a % b) : a
  const divisor = gcd(props.width, props.height) || 1
  const ratio = props.aspectRatio || (props.width / divisor + ':' + props.height / divisor)
  return [currentTier.value, ratio, t('imageWorkbench.form.qualityOptions.' + props.quality)].join(' · ')
})
const isReferenceDragOver = ref(false)
const referenceInputRef = ref<HTMLInputElement | null>(null)

const modelOptions = computed(() => props.models.map(({ model }) => ({ value: model, label: model })))
const channelOptions = computed(() => props.channels.map(({ channel }) => ({
  value: channel,
  label: t('imageWorkbench.form.channels.' + channel)
})))
const qualityOptions = computed(() => props.availableQualities.map(quality => ({
  value: quality,
  label: t('imageWorkbench.form.qualityOptions.' + quality)
})))

const modelValue = computed({
  get: () => props.model,
  set: (value: ImageWorkbenchModel) => emit('update:model', value),
})
const selectedRoute = computed({
  get: () => props.channel,
  set: (value: ImageChannel) => emit('update:channel', value),
})
const qualityModel = computed({
  get: () => props.quality,
  set: (value: ImageWorkbenchQuality) => emit('update:quality', value),
})
const widthModel = computed({
  get: () => props.width,
  set: (value: number) => emit('update:width', value),
})
const heightModel = computed({
  get: () => props.height,
  set: (value: number) => emit('update:height', value),
})
const promptModel = computed({
  get: () => props.prompt,
  set: (value: string) => emit('update:prompt', value),
})
const referenceUrlInputModel = computed({
  get: () => props.referenceUrlInput,
  set: (value: string) => emit('update:referenceUrlInput', value),
})

function handleReferenceDrop(event: DragEvent) {
  isReferenceDragOver.value = false
  emit('drop-reference', event)
}

function clearFileInput() {
  if (referenceInputRef.value) referenceInputRef.value.value = ''
}

defineExpose({ clearFileInput })
</script>

<style scoped>
.image-workbench-compact { container: settings / inline-size; }
.settings-fields {
  display: flex;
  flex-direction: column;
  gap: clamp(10px, 1.6vh, 18px);
  min-height: 0;
  padding-top: 14px;
}
.settings-fields > * { flex-shrink: 0; }
.prompt-field { display: flex; flex-direction: column; flex: 1 0 114px; }
.prompt-field textarea { flex: 1; resize: none; }
@container studio (min-width: 700px) {
  .settings-fields { flex: 1; overflow-y: auto; overscroll-behavior: contain; padding-inline: 2px; }
}
@media (max-height: 800px), (max-width: 760px) {
  .model-fields { gap: 8px; }
  .settings-fields { gap: 10px; padding-top: 10px; }
}

@container settings (min-width: 316px) {
  @media (max-height: 740px), (max-width: 699px) {
    .model-fields { grid-template-columns: minmax(0, 1fr) 124px; }
    .model-fields :deep(.select-trigger) { gap: 4px; padding-inline: 9px; }
  }
}
@container studio (min-width: 1200px) {
  .settings-fields { gap: clamp(12px, 2vh, 22px); }
  .model-fields { gap: 1rem; }
  .settings-fields :is(summary, label, button[data-testid="reference-toggle"]) { font-size: 1rem; }
}
@container studio (700px <= width < 880px) {
  .settings-fields fieldset .grid-cols-4 { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
.model-fields > div { min-width: 0; }
.image-workbench-compact :deep(.select-trigger) {
  padding: 0.5rem 0.75rem;
}

.image-workbench-compact :deep(.input) {
  border-radius: 0.5rem;
  font-size: clamp(0.875rem, 4.6cqw, 1rem);
  line-height: 1.35rem;
  padding: 0.5rem 0.75rem;
}

.image-workbench-compact :deep(.input-label) {
  font-size: 0.875rem;
  line-height: 1rem;
  margin-bottom: 0.25rem;
}

.image-workbench-compact :deep(.input-hint) {
  font-size: 0.6875rem;
  line-height: 1rem;
  margin-top: 0.25rem;
}
@media (max-height: 750px) {
  @container studio (min-width: 700px) {
    .settings-fields, .model-fields { gap: 6px; }
    .settings-fields { padding-top: 6px; }
    .settings-fields details { padding-block: 8px; }
    .settings-fields .prompt-field { flex-basis: 84px; }
    .prompt-field textarea { min-height: 64px; }
    .settings-fields button[data-testid="reference-toggle"] { padding-block: 6px; }
  }
}
</style>

<style>
/* The shared select teleports its listbox outside the workbench. */
.studio-select-menu .select-option.select-option-selected {
  background-color: var(--craft-sky-soft);
  color: var(--craft-sky-deep);
}
.studio-select-menu .select-option-selected svg { color: inherit; }
</style>
