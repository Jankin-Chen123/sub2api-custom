import type { AdaptiveModel, RouteAccount, RouteModel, RouteSchedule } from '@/api/admin/adaptiveScheduler'

export type RouteView = 'line' | 'account' | 'model'
export type RouteRow = { account: RouteAccount; models: RouteModel[] }
export type RouteGroup = { key: string; title: string; rows: RouteRow[]; summary: string }

export const isIssue = (value: string) => !['healthy', 'unknown', 'eligible', 'incomplete'].includes(value)

export function tone(value: string) {
  if (value === 'healthy' || value === 'eligible') return 'good'
  if (value === 'failed' || value === 'error') return 'bad'
  if (value === 'disabled') return 'off'
  if (value === 'unknown' || value === 'incomplete') return 'muted'
  return 'warn'
}

function summary(states: string[]): string {
  if (!states.length) return 'unknown'
  const values = new Set(states)
  if (values.size === 1) return states[0]
  if (states.some(isIssue)) {
    if (states.every(v => ['failed', 'error'].includes(v))) return 'failed'
    if (states.every(v => tone(v) === 'warn' && v !== 'partial' && v !== 'unstable')) return 'restricted'
    return 'partial'
  }
  return 'incomplete'
}

export function health(model: RouteModel) {
  return summary(model.scopes.flatMap(s => s.health ? [s.health] : []))
}
export function eligibility(item: RouteSchedule, model?: RouteModel) {
  if (item.schedule !== 'eligible') return item.schedule
  return model?.scopes.some(scope => scope.protection) ? 'limitedScope' : 'eligible'
}
export function modelStatus(model: RouteModel) {
  const schedule = eligibility(model, model)
  return schedule === 'eligible' ? health(model) : schedule
}
export function accountHealth(row: RouteRow) {
  const result = summary(row.account.models.map(health))
  return result === 'partial' ? 'modelIssue' : result
}

export function routeGroups(accounts: RouteAccount[], view: RouteView, query: string, issues: boolean): RouteGroup[] {
  const groups = new Map<string, RouteGroup>()
  const statuses = new Map<string, string[]>()
  function collect(key: string, status: string) {
    if (!statuses.has(key)) statuses.set(key, [])
    statuses.get(key)!.push(status)
  }
  const term = query.trim().toLowerCase()
  const matches = (s?: string) => !!s?.toLowerCase().includes(term)
  function append(key: string, title: string, account: RouteAccount, models: RouteModel[]) {
    const group = groups.get(key) ?? { key, title, summary: 'unknown', rows: [] as RouteRow[] }
    group.rows.push({ account, models })
    groups.set(key, group)
  }
  for (const a of accounts) {
    if (view === 'line') {
      if (!a.models.length) collect(a.domain, a.schedule === 'eligible' ? 'unknown' : a.schedule)
      for (const m of a.models) collect(a.domain, modelStatus(m))
    } else if (view === 'model') {
      for (const m of a.models) collect(m.name, modelStatus(m))
    }
    const match = !term || matches(a.domain) || matches(a.name)
    const models = a.models.filter(m => (match || matches(m.name) || matches(m.upstream)) && (!issues || isIssue(modelStatus(m))))
    if (!models.length && (!match || a.models.length || (issues && !isIssue(a.schedule)))) continue
    models.sort((x, y) => Number(isIssue(modelStatus(y))) - Number(isIssue(modelStatus(x))))
    if (view === 'model') {
      for (const model of models) append(model.name, model.name, a, [model])
    } else if (view === 'account') append('accounts', '', a, models)
    else append(a.domain, a.domain, a, models)
  }
  const result = [...groups.values()]
  for (const group of result) {
    // Group labels reflect the whole group even when only problem rows are visible.
    group.summary = summary(statuses.get(group.key) ?? [])
    group.rows.sort((a, b) =>
      Number(a.account.schedule !== 'eligible') - Number(b.account.schedule !== 'eligible') ||
      a.account.id - b.account.id
    )
  }
  return result.sort((a, b) => Number(isIssue(b.summary)) - Number(isIssue(a.summary)) || a.title.localeCompare(b.title))
}

export function performanceMetrics(row: AdaptiveModel, locale: string) {
  const format = (n: number) => n.toLocaleString(locale, { maximumFractionDigits: 1 })
  return [
    { key: 'ttft', value: row.semantic_ttft_ms ? format(Math.round(row.semantic_ttft_ms)) + ' ms' : '—' },
    { key: 'tps', value: row.tps ? format(row.tps) + ' TPS' : '—' },
    { key: 'success', value: row.attempts ? format(100 * row.completed / row.attempts) + '%' : '—' },
    { key: 'attempts', value: format(row.completed) + ' / ' + format(row.attempts) }
  ]
}
