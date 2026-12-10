// Admin-side catalog DTOs and labels for the source-management API.

export type Source = {
  id: string
  name: string
  url: string
  groups: string[]
  enabled: boolean
  origin: 'upstream' | 'local'
}
type Group = { name: string; count: number }
export type Stats = { total: number; enabled: number; disabled: number; groups: Group[] }
export type SourceHealthState = 'unchecked' | 'healthy' | 'temporary' | 'needs_repair' | 'suspected' | 'unsupported'
export type SourceHealth = {
  state: SourceHealthState
  reason?: string
  checkedAt?: string
  nextCheckAt?: string
  lastSuccessAt?: string
  failureCount: number
}
export type SourceWithHealth = Source & { health: SourceHealth }
export type SourceHealthPage = { items: SourceWithHealth[]; total: number; page: number; pageSize: number }
export type SourceHealthSummary = {
  counts: Record<SourceHealthState, number>
  intervalSeconds: number
  running: boolean
  lastRunAt?: string
  nextRunAt?: string
}
export const healthLabels: Record<SourceHealthState, string> = {
  unchecked: '未验证',
  healthy: '正常',
  temporary: '暂时异常',
  needs_repair: '规则待修',
  suspected: '疑似废弃',
  unsupported: '暂不支持',
}
export const healthOptions = (Object.keys(healthLabels) as SourceHealthState[]).map(value => ({ value, label: healthLabels[value] }))
export type SyncRun = {
  at: string
  status: 'success' | 'unchanged' | 'failed'
  added: number
  updated: number
  removed: number
  count: number
  error?: string
}
export type SyncState = {
  repository: string
  url: string
  running: boolean
  lastSuccess: string | null
  history: SyncRun[]
}
export type ImportResult = { added: number; updated: number; skipped: number }
export type RawSource = Record<string, unknown>
export type SourceDetail = Source & { raw: RawSource }

export const repository = 'https://github.com/luanmuc/legado-book-sources'
export const emptyStats: Stats = { total: 0, enabled: 0, disabled: 0, groups: [] }
export const countText = (n: number) => n.toLocaleString('zh-CN')
const dateFormat = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false,
})
export const dateText = (value: string) => {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? dateFormat.format(date).replaceAll('/', '-') : '—'
}
