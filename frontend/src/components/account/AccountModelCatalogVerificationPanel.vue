<template>
  <section
    :aria-labelledby="headingId"
    class="min-w-0 space-y-3 rounded-xl border border-gray-200 p-3 dark:border-dark-600 sm:p-4"
    data-testid="model-catalog-verification"
  >
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div class="min-w-0 text-sm">
        <h3 :id="headingId" class="font-semibold text-gray-900 dark:text-gray-100">
          {{ t('admin.accounts.modelCatalogVerification.title') }}
        </h3>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.modelCatalogVerification.description') }}
        </p>
      </div>
      <button type="button" class="btn btn-secondary w-full shrink-0 sm:w-auto" :disabled="checking" @click="verify">
        <Icon name="refresh" size="sm" class="mr-1.5" :class="{ 'animate-spin': checking }" aria-hidden="true" />
        {{ t(checking ? 'admin.accounts.modelCatalogVerification.checking' : 'admin.accounts.modelCatalogVerification.verify') }}
      </button>
    </div>

    <div role="status" class="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-xs">
      <span class="font-medium text-gray-700 dark:text-gray-200">
        {{ t(`admin.accounts.modelCatalogVerification.states.${summary.state}`) }}
      </span>
      <span v-if="summary.checked_at" class="text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.modelCatalogVerification.checkedAt') }}
        <time :datetime="summary.checked_at">{{ formatDateTime(summary.checked_at) }}</time>
      </span>
    </div>

    <p v-if="requestFailed" role="alert" class="text-sm text-red-700 dark:text-red-400">
      {{ t('admin.accounts.modelCatalogVerification.requestFailed') }}
    </p>

    <div v-if="summary.state === 'verified'" class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-600">
      <h4 class="text-sm font-medium text-gray-900 dark:text-gray-100">
        {{ t('admin.accounts.modelCatalogVerification.mappings') }}
      </h4>
      <p v-if="summary.mappings.length === 0" class="text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.modelCatalogVerification.noMappings') }}
      </p>
      <template v-else>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.modelCatalogVerification.listingHint') }}
        </p>
        <ul class="max-h-64 space-y-2 overflow-y-auto">
          <li
            v-for="mapping in summary.mappings"
            :key="mapping.requested_model"
            class="rounded-lg bg-gray-50 px-3 py-2 text-xs dark:bg-dark-700"
          >
            <div class="grid min-w-0 gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
              <dl class="min-w-0">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.modelCatalogVerification.requestedModel') }}</dt>
                <dd class="break-all font-mono text-gray-800 dark:text-gray-100">{{ mapping.requested_model }}</dd>
              </dl>
              <dl v-if="mapping.upstream_model" class="min-w-0">
                <dt class="text-gray-500 dark:text-gray-400">{{ t('admin.accounts.modelCatalogVerification.upstreamModel') }}</dt>
                <dd class="break-all font-mono text-gray-800 dark:text-gray-100">{{ mapping.upstream_model }}</dd>
              </dl>
              <span class="font-medium text-gray-700 dark:text-gray-200 sm:col-start-3 sm:pt-4">
                {{ t(`admin.accounts.modelCatalogVerification.mappingStatus.${mapping.status}`) }}
              </span>
            </div>
          </li>
        </ul>
      </template>
    </div>

    <div class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-600">
      <h4 class="text-sm font-medium text-gray-900 dark:text-gray-100">
        {{ t('admin.accounts.modelCatalogVerification.cooldowns') }}
      </h4>
      <p v-if="activeCooldowns.length === 0" class="text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.modelCatalogVerification.noCooldowns') }}
      </p>
      <ul v-else class="max-h-44 space-y-2 overflow-y-auto text-xs">
        <li
          v-for="cooldown in activeCooldowns"
          :key="cooldown.upstream_model"
          class="min-w-0 rounded-lg bg-amber-50 px-3 py-2 text-amber-900 dark:bg-amber-900/20 dark:text-amber-200"
        >
          <div class="break-all font-mono">{{ cooldown.upstream_model }}</div>
          <div class="mt-0.5">
            {{ t('admin.accounts.modelCatalogVerification.cooldownExpiresAt') }}
            <time :datetime="cooldown.expires_at">{{ formatDateTime(cooldown.expires_at) }}</time>
          </div>
        </li>
      </ul>
    </div>

    <div v-if="summary.recovered_models.length" class="space-y-2 text-emerald-800 dark:text-emerald-300">
      <h4 class="text-sm font-medium">{{ t('admin.accounts.modelCatalogVerification.recoveredModels') }}</h4>
      <ul class="max-h-36 space-y-1 overflow-y-auto text-xs">
        <li v-for="model in summary.recovered_models" :key="model" class="break-all font-mono">
          {{ model }}
        </li>
      </ul>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import Icon from '@/components/icons/Icon.vue'
import type { AccountModelCatalogVerification } from '@/types'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{
  accountId: number
  verification: AccountModelCatalogVerification
}>()

const { t } = useI18n()
const headingId = useId()
const summary = shallowRef(props.verification)
const checking = ref(false)
const requestFailed = ref(false)
const now = ref(Date.now())
let activeRequest: AbortController | undefined

const activeCooldowns = computed(() =>
  summary.value.model_cooldowns.filter(cooldown => Date.parse(cooldown.expires_at) > now.value)
)

watch(activeCooldowns, (cooldowns, _, onCleanup) => {
  if (!cooldowns.length) return
  const nextExpiry = Math.min(...cooldowns.map(cooldown => Date.parse(cooldown.expires_at)))
  const timer = setTimeout(() => { now.value = Date.now() }, Math.max(1, nextExpiry - Date.now()))
  onCleanup(() => clearTimeout(timer))
}, { immediate: true })

watch([() => props.accountId, () => props.verification], ([, verification]) => {
  activeRequest?.abort()
  activeRequest = undefined
  checking.value = false
  requestFailed.value = false
  now.value = Date.now()
  summary.value = verification
})

onBeforeUnmount(() => activeRequest?.abort())

async function verify() {
  if (checking.value) return
  const request = new AbortController()
  activeRequest = request
  checking.value = true
  requestFailed.value = false

  try {
    const verification = await adminAPI.accounts.verifyUpstreamModelCatalog(props.accountId, request.signal)
    if (!request.signal.aborted) {
      now.value = Date.now()
      summary.value = verification
    }
  } catch {
    if (!request.signal.aborted) requestFailed.value = true
  } finally {
    if (activeRequest === request) {
      activeRequest = undefined
      checking.value = false
    }
  }
}
</script>
