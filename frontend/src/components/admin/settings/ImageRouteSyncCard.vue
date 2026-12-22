<template>
  <section class="card space-y-4 p-5 sm:p-6" data-testid="image-route-sync">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0 flex-1 basis-72">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ label('title') }}</h2>
        <p class="mt-1 text-sm leading-6 text-gray-500 dark:text-gray-400">{{ label('hint') }}</p>
      </div>
      <button v-if="current?.bound" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="sync(false)">
        {{ label('sync') }}
      </button>
    </div>
    <div v-if="!accounts.length" class="flex items-center gap-3 text-sm text-gray-500">
      <span v-if="!error">{{ busy ? t('common.loading') : label('empty') }}</span>
      <button v-else type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="load">{{ label('retry') }}</button>
    </div>
    <template v-if="current">
      <div class="flex flex-wrap items-center gap-3">
        <Select v-model="accountId" class="w-full sm:max-w-xs" :aria-label="label('account')" :options="options" :disabled="busy" />
        <span class="text-xs font-medium" :class="current.failure ? 'text-red-600' : current.bound ? 'text-emerald-600' : 'text-gray-500'">
          {{ label(current.failure ? 'paused' : current.bound ? 'bound' : 'legacy') }}
        </span>
        <span v-if="current.updated" class="text-xs text-gray-500">{{ label('last') }} {{ new Date(current.updated * 1000).toLocaleString() }}</span>
        <span v-if="current.next" class="text-xs text-gray-500">{{ label('next') }} {{ new Date(current.next * 1000).toLocaleString() }}</span>
      </div>
      <ul v-if="current.changes?.length" class="rounded-xl bg-primary-50 p-3 text-xs leading-6 dark:bg-primary-950">
        <li class="font-semibold">{{ label('changes') }}</li>
        <li v-for="line in current.changes" :key="line" class="break-words">{{ line }}</li>
      </ul>
      <p v-if="current.price_stale" role="status" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">{{ label('stale') }}</p>
      <p v-if="current.failure" role="alert" class="text-sm text-red-600">{{ reason(current.failure) }}</p>
      <div v-else-if="current.bound" class="divide-y divide-gray-100 overflow-hidden rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
        <div v-for="model in current.models" :key="model.model" class="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
          <span class="break-all text-sm font-medium">{{ model.model }}</span>
          <div class="flex flex-wrap gap-1.5">
            <span v-for="item in model.channels" :key="item.channel" class="rounded-md bg-primary-50 px-2 py-1 text-xs text-primary-700 dark:bg-primary-950 dark:text-primary-200">
              {{ t('imageWorkbench.form.channels.' + item.channel) }}
            </span>
          </div>
        </div>
        <p v-if="!current.models.length" class="p-4 text-sm text-amber-700">{{ label('noRoutes') }}</p>
      </div>
      <p v-if="current.skipped" class="text-sm text-amber-700 dark:text-amber-300">{{ t('admin.settings.imageRoutes.skipped', { count: current.skipped }) }}</p>
      <details v-if="current.sources?.length && !current.failure" :key="current.account_id" class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
        <summary class="cursor-pointer text-sm font-medium">{{ label('manage') }}</summary>
        <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ label('explain') }}</p>
        <ul class="mt-2 divide-y divide-gray-100 dark:divide-dark-700">
          <li v-for="item in current.sources" :key="item.model + '/' + item.code" class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
            <span class="break-all">{{ item.model }}</span>
            <span class="flex flex-wrap items-center gap-2">
              <span v-if="item.channel">{{ t('imageWorkbench.form.channels.' + item.channel) }}</span>
              <code class="text-xs text-gray-500">{{ item.code }}</code>
              <span v-if="!item.supported" class="text-xs text-amber-600">{{ label('unknown') }}</span>
            </span>
          </li>
        </ul>
      </details>
      <button v-if="current.bound" type="button" class="text-sm font-medium text-primary-600" :disabled="busy" @click="toggleEdit">
        {{ editing ? t('common.cancel') : label('rotate') }}
      </button>
      <fieldset v-if="editing || !current.bound" :disabled="busy" class="grid min-w-0 gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-800 sm:grid-cols-[1fr_2fr_auto] sm:items-end">
        <label class="min-w-0 text-sm">{{ label('uid') }}
          <input v-model="uid" class="input mt-1 w-full" inputmode="numeric" autocomplete="off" @keydown.enter.prevent />
        </label>
        <label class="min-w-0 text-sm">{{ label('token') }}
          <input v-model="token" class="input mt-1 w-full" type="password" autocomplete="new-password" @keydown.enter.prevent />
        </label>
        <button type="button" class="btn btn-primary" :disabled="!valid" @click="sync(true)">{{ label('bind') }}</button>
        <p class="text-xs leading-5 text-gray-500 sm:col-span-3">{{ label('privacy') }}</p>
      </fieldset>
    </template>
    <p v-if="busy" class="text-sm text-gray-500" role="status">{{ t('common.loading') }}</p>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { ImageRouteStatus } from '@/api/admin/settings'
import Select from '@/components/common/Select.vue'
import { useAppStore } from '@/stores'

const props = defineProps<{ active: boolean }>()
const emit = defineEmits<{ synced: [] }>()
const { t } = useI18n()
const app = useAppStore()
const label = (key: string) => t('admin.settings.imageRoutes.' + key)
const accounts = ref<ImageRouteStatus[]>([])
const accountId = ref<number>()
const current = computed(() => accounts.value.find(item => item.account_id === accountId.value))
const options = computed(() => accounts.value.map(item => ({ value: item.account_id, label: item.name + ' · #' + item.account_id })))
const editing = ref(false)
const uid = ref('')
const token = ref('')
const valid = computed(() => /^[1-9]\d*$/.test(uid.value) && Number.isSafeInteger(Number(uid.value)) && !!token.value.trim())
const busy = ref(false)
const error = ref('')

function reason(code: string) {
  return label(['cangyuan_key_mismatch', 'cangyuan_policy_missing', 'cangyuan_auth_failed', 'cangyuan_encryption_required', 'cangyuan_price_failed'].includes(code) ? code : 'failed')
}

function notifyWorkbench() {
  try {
    localStorage.setItem('sub2api:image-routes-updated', String(Date.now()))
  } catch {
    // Private browsing may disable storage. Tabs also reload when visible.
  }
  emit('synced')
}

function reset() {
  editing.value = false
  uid.value = String(current.value?.user_id || '')
  token.value = ''
  error.value = ''
}

function toggleEdit() {
  const next = !editing.value
  reset()
  editing.value = next
}

async function reload() {
  accounts.value = await adminAPI.settings.getImageRoutes()
  if (!current.value) accountId.value = accounts.value[0]?.account_id
}

async function load() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await reload()
  } catch {
    error.value = label('failed')
  } finally {
    busy.value = false
  }
}

async function sync(bind: boolean) {
  if (!current.value || busy.value || (bind && !valid.value)) return
  busy.value = true
  error.value = ''
  try {
    await adminAPI.settings.syncImageRoutes(current.value.account_id, bind ? Number(uid.value) : undefined, bind ? token.value.trim() : undefined)
    reset()
    await reload()
    notifyWorkbench()
    if (!current.value?.failure && !current.value?.price_stale) app.showSuccess(label('done'))
  } catch (e) {
    const failure = e as { message?: string }
    const message = reason(failure.message || '')
    if (!bind || failure.message === 'cangyuan_price_failed') {
      await reload().catch(() => {})
      notifyWorkbench()
    }
    error.value = message
  } finally {
    token.value = ''
    busy.value = false
  }
}

watch(accountId, reset)
watch(() => props.active, active => {
  reset()
  if (active) void load()
}, { immediate: true })
</script>
