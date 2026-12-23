import type { AdaptiveModel, RouteAccount } from '@/api/admin/adaptiveScheduler'
import type { AccountHealthItem } from '@/api/admin/channelMonitor'

export interface AccountMetrics {
  key: string
  id: number
  name: string
  domain: string
  model: string
  aliases: string[]
  traffic?: AdaptiveModel
  probes: AccountHealthItem[]
}

// Real requests are already aggregated across groups. Attach each group probe
// to its upstream model without multiplying request counts for aliases or groups.
export function accountMetrics(accounts: RouteAccount[], traffic: AdaptiveModel[], probes: AccountHealthItem[]) {
  const byId = new Map(accounts.map(a => [a.id, a]))
  const rows = new Map<string, AccountMetrics>()
  function rowFor(id: number, model: string, fallback?: string) {
    const key = id + ':' + model.toLowerCase()
    let row = rows.get(key)
    if (!row) {
      const account = byId.get(id)
      const aliases = account?.models.filter(m => (m.upstream || m.name).toLowerCase() === model.toLowerCase()).map(m => m.name) ?? []
      row = { key, id, name: account?.name || fallback || '#' + id, domain: account?.domain ?? '', model, aliases, probes: [] }
      rows.set(key, row)
    }
    return row
  }
  for (const sample of traffic) rowFor(sample.account_id, sample.model).traffic = sample
  for (const probe of probes) {
    const mapping = byId.get(probe.account_id)?.models.find(m => m.name === probe.model)
    rowFor(probe.account_id, mapping?.upstream || probe.model, probe.account_name).probes.push(probe)
  }
  return [...rows.values()]
}
