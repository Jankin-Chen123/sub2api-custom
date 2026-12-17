<template>
  <div class="space-y-3">
    <button type="button" class="btn btn-secondary" :disabled="busy || (!accountId && !apiKey.trim())" @click="sync">
      {{ busy ? t('common.loading') : t('admin.accounts.accountPurpose.sync') }}
    </button>
    <p v-if="!available.length" class="input-hint">{{ t('admin.accounts.accountPurpose.required') }}</p>
    <div v-else class="grid gap-2 sm:grid-cols-2">
      <label v-for="name in available" :key="name" class="flex items-center gap-2 text-sm">
        <input v-model="selected" type="checkbox" :value="name" />
        {{ name }}
      </label>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { accountsAPI } from '@/api/admin/accounts'
import { syncedImageModels } from './accountPurpose'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ accountId?: number; apiKey: string; baseUrl: string }>()
const selected = defineModel<string[]>({ required: true })
const { t } = useI18n()
const app = useAppStore()
const available = ref([...selected.value])
const busy = ref(false)
let version = 0
watch(() => [props.apiKey, props.baseUrl, props.accountId], () => {
  version++
  busy.value = false
  available.value = []
  selected.value = []
})
onBeforeUnmount(() => { version++ })
async function sync() {
  const current = ++version
  busy.value = true
  try {
    const result = props.apiKey.trim()
      ? await accountsAPI.syncUpstreamModelsPreview({ platform: 'openai', type: 'apikey', image_only: true, base_url: props.baseUrl.trim(), api_key: props.apiKey.trim() })
      : await accountsAPI.syncUpstreamModels(props.accountId!)
    if (current !== version) return
    available.value = syncedImageModels(Object.fromEntries(result.models.map(name => [name, name])))
    selected.value = [...available.value]
    if (!available.value.length) app.showInfo(t('admin.accounts.syncUpstreamModelsEmpty'))
  } catch {
    if (current === version) app.showError(t('admin.accounts.accountPurpose.syncFailed'))
  } finally {
    if (current === version) busy.value = false
  }
}
</script>
