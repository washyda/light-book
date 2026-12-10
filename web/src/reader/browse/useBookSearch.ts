import { useEffect, useEffectEvent, useState } from 'react'
import { APIError, errorText } from '@/api'
import { appendSearchResults } from './searchResults'
import { streamSearch } from './streamSearch'
import type { SearchResult, SearchUpdate } from './streamSearch'

export type SearchState = { response?: SearchUpdate; error?: string }
type SearchRequest = { query: string }

export function useBookSearch(initialQuery: string, offline: boolean, expired: () => void, beforeResultsChange: () => void) {
  const [search, setSearch] = useState<SearchRequest | null>(() => initialQuery.trim() ? { query: initialQuery.trim() } : null)
  const [settled, setSettled] = useState<(SearchState & { search: SearchRequest }) | null>(null)
  const onExpired = useEffectEvent(expired)
  const onResultsChange = useEffectEvent(beforeResultsChange)

  useEffect(() => {
    if (offline || !search) return
    const current = search
    const controller = new AbortController()
    let frame = 0
    let latest: SearchUpdate | undefined
    let results: SearchResult[] = []
    let changes: SearchResult[] = []
    function publish(error?: string) {
      cancelAnimationFrame(frame)
      frame = 0
      if (changes.length) {
        onResultsChange()
        results = appendSearchResults(results, changes)
        changes = []
      }
      setSettled({ search: current, response: latest && { ...latest, results }, error })
    }
    void streamSearch(search.query, update => {
      if (controller.signal.aborted) return
      latest = update
      changes.push(...update.results)
      if (update.complete) publish()
      else if (!frame) frame = requestAnimationFrame(() => publish())
    }, controller.signal).catch((error: unknown) => {
      if (controller.signal.aborted) return
      if (error instanceof APIError && error.status === 401) onExpired()
      else publish(errorText(error))
    })
    return () => {
      cancelAnimationFrame(frame)
      controller.abort()
    }
  }, [offline, search])

  const state = search && search === settled?.search ? settled : null
  function run(query: string) {
    const value = query.trim()
    setSearch(value ? { query: value } : null)
    setSettled(null)
  }
  return { search, state, run }
}
