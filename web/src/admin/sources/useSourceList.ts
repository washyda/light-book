import { useCallback, useEffect, useRef, useState } from 'react'
import { APIError, errorText } from '@/api'
import { toast } from '@/components/ui/toast'
import type { SourceHealthPage, SourceHealthSummary } from '../sourceCatalog'
import { filterParams, noFilters, pageSize } from './sourceFilters'
import type { Filters } from './sourceFilters'

function refreshWhileVisible(update: () => void) {
  const refresh = () => { if (document.visibilityState === 'visible') update() }
  const timer = window.setInterval(refresh, 60_000)
  document.addEventListener('visibilitychange', refresh)
  return () => {
    window.clearInterval(timer)
    document.removeEventListener('visibilitychange', refresh)
  }
}

export function useSourceList(admin: <T>(path: string, method: string, json?: string, signal?: AbortSignal) => Promise<T>, active: boolean, version: number) {
  const [filters, setFilters] = useState<Filters>(noFilters)
  const [page, setPage] = useState(1)
  const [data, setData] = useState<SourceHealthPage | null>(null)
  const [healthSummary, setHealthSummary] = useState<SourceHealthSummary | null>(null)
  const [listError, setListError] = useState('')
  const [loading, setLoading] = useState(true)
  const lastResult = useRef('')
  const [searchRevision, setSearchRevision] = useState(0)

  function changeFilters(value: Filters) {
    if (value === noFilters || value.q !== filters.q) setSearchRevision(v => v + 1)
    setFilters(value)
    setPage(1)
  }
  const changeQuery = useCallback((q: string) => {
    setFilters(previous => previous.q === q ? previous : { ...previous, q })
    setPage(1)
  }, [])

  useEffect(() => {
    if (!active) return
    const abort = new AbortController()
    const params = filterParams(filters)
    params.set('page', String(page))
    params.set('pageSize', String(pageSize))
    let pending = false
    async function load(foreground = false) {
      if (pending) return
      pending = true
      if (foreground) {
        setLoading(true)
        setListError('')
      }
      try {
        const value = await admin<SourceHealthPage>('/sources?' + params.toString(), 'GET', undefined, abort.signal)
        if (abort.signal.aborted) return
        setListError('')
        const last = Math.max(1, Math.ceil(value.total / pageSize))
        if (page > last) setPage(last)
        else { setData(value); lastResult.current = params.toString() }
      } catch (err) {
        if (foreground && !abort.signal.aborted && !(err instanceof APIError && err.status === 401)) {
          if (lastResult.current === params.toString()) toast.warning('已保留上次书源结果', { description: errorText(err) })
          else { lastResult.current = ''; setData(null); setListError(errorText(err)) }
        }
      } finally {
        pending = false
        if (foreground && !abort.signal.aborted) setLoading(false)
      }
    }
    void load(true)
    const stop = refreshWhileVisible(() => { void load() })
    return () => { stop(); abort.abort() }
  }, [admin, active, filters, page, version])

  useEffect(() => {
    if (!active) return
    const abort = new AbortController()
    let pending = false
    async function load() {
      if (pending) return
      pending = true
      try {
        const summary = await admin<SourceHealthSummary>('/source-health', 'GET', undefined, abort.signal)
        if (!abort.signal.aborted) setHealthSummary(summary)
      } catch { /* The source list remains usable with no summary. */ }
      finally { pending = false }
    }
    void load()
    const stop = refreshWhileVisible(() => { void load() })
    return () => { stop(); abort.abort() }
  }, [admin, active, version])

  return { filters, changeFilters, changeQuery, searchRevision, page, setPage, data, healthSummary, listError, loading }
}
