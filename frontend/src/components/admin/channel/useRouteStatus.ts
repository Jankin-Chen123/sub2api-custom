import { onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { adaptiveSchedulerAPI, type AdaptiveModel, type RouteAccount } from '@/api/admin/adaptiveScheduler'

export function useRouteStatus(onRefresh?: () => void) {
  const accounts = shallowRef<RouteAccount[] | null>(null)
  const performance = shallowRef<AdaptiveModel[]>([])
  const busy = ref(false)
  const error = ref(false)
  let controller: AbortController | undefined
  let timer: ReturnType<typeof setInterval> | undefined
  async function refresh() {
    if (busy.value || document.hidden) return
    onRefresh?.()
    const request = new AbortController()
    controller = request
    busy.value = true
    try {
      const data = await adaptiveSchedulerAPI.status(request.signal)
      if (request.signal.aborted) return
      if (!Array.isArray(data.accounts)) throw new Error('Invalid status')
      accounts.value = data.accounts
      performance.value = data.recent_models ?? []
      error.value = false
    } catch {
      if (!request.signal.aborted) error.value = true
    } finally {
      if (controller === request) busy.value = false
    }
  }
  function stop() {
    clearInterval(timer)
    controller?.abort()
    controller = undefined
    busy.value = false
    document.removeEventListener('visibilitychange', onVisibility)
  }
  function onVisibility() {
    if (!document.hidden) void refresh()
  }
  onMounted(() => {
    void refresh()
    timer = setInterval(refresh, 30000)
    document.addEventListener('visibilitychange', onVisibility)
  })
  onBeforeUnmount(stop)
  return { accounts, performance, busy, error, refresh }
}
