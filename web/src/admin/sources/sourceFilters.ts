import type { SourceHealthState } from '../sourceCatalog'

export const pageSize = 25

export type Filters = { q: string; group: string | null; enabled: string | null; origin: string | null; health: SourceHealthState | null }
export const noFilters: Filters = { q: '', group: null, enabled: null, origin: null, health: null }
export function filterParams(filters: Filters) {
  const params = new URLSearchParams()
  if (filters.q.trim()) params.set('q', filters.q.trim())
  if (filters.group) params.set('group', filters.group)
  if (filters.enabled) params.set('enabled', filters.enabled)
  if (filters.origin) params.set('origin', filters.origin)
  if (filters.health) params.set('health', filters.health)
  return params
}
