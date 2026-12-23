<template>
  <div class="min-w-0 space-y-4 p-5 sm:p-6">
    <p class="text-sm leading-6 text-gray-500 dark:text-gray-400">{{ label(monitorMode ? 'probeHint_' + monitorMode : 'probeHint') }}</p>
    <div class="flex flex-wrap items-center gap-3">
      <label class="flex min-w-0 flex-1 items-center gap-3 text-sm">
        <span class="shrink-0">{{ label('monitor') }}</span>
        <select class="input min-w-0 flex-1 sm:max-w-sm" :value="selected?.id ?? ''" :disabled="busy || !monitors.length" @change="choose">
          <option v-if="!selected" value="" disabled>—</option>
          <option v-for="m in monitors" :key="m.id" :value="m.id">{{ m.name }} (#{{ m.id }})</option>
        </select>
      </label>
      <button type="button" class="btn btn-secondary btn-sm gap-2" :disabled="busy" @click="refresh">
        <Icon name="refresh" size="sm" :class="{ 'animate-spin': busy }" />{{ label('refresh') }}
      </button>
    </div>
    <p v-if="busy && !selected" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="failed" role="alert">{{ t('admin.channelMonitor.accountHealth.loadError') }}</p>
    <p v-else-if="!selected" class="py-6 text-center text-sm text-gray-500">{{ label(monitors.length ? 'missingMonitor' : 'noProbes') }}</p>
    <RouteProbeHealth v-else :monitor="selected" :revision="revision" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { channelMonitorAPI, type ChannelMonitor } from '@/api/admin/channelMonitor'
import Icon from '@/components/icons/Icon.vue'
import RouteProbeHealth from './RouteProbeHealth.vue'

defineProps<{ monitorMode?: 'v1' | 'v2' | 'off' }>()
const { t } = useI18n()
const label = (key: string) => t('admin.channelRoutes.' + key)
const route = useRoute()
const router = useRouter()
type MonitorOption = Pick<ChannelMonitor, 'id' | 'name' | 'primary_model' | 'extra_models'>
const monitors = shallowRef<MonitorOption[]>([])
const revision = ref(0)
const selected = computed(() => route.query.monitor == null ? monitors.value[0]
  : monitors.value.find(m => String(m.id) === route.query.monitor))
const busy = ref(false)
const failed = ref(false)
const controller = new AbortController()
function choose(event: Event) {
  const monitor = (event.target as HTMLSelectElement).value
  void router.replace({ query: { view: 'health', monitor } })
}
async function refresh() {
  if (busy.value) return
  busy.value = true
  failed.value = false
  try {
    const results: MonitorOption[] = []
    for (let page = 1; !controller.signal.aborted; page++) {
      const data = await channelMonitorAPI.list({ page, page_size: 100 }, { signal: controller.signal })
      for (const { id, name, primary_model, extra_models, check_mode } of data.items) {
        if (check_mode !== 'quota') results.push({ id, name, primary_model, extra_models })
      }
      if (!data.items.length || !(page < data.pages)) break
    }
    monitors.value = results
    revision.value++
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
onMounted(refresh)
onBeforeUnmount(() => controller.abort())
</script>
