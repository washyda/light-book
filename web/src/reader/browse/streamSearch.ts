import { APIError, apiFetch, request } from '@/api'
import { readNdjson } from '../readNdjson'

export type SearchVariant = { sourceId: string; sourceName: string; ticket: string }
export type SearchResult = { id: string; title: string; author: string; intro: string; variants: SearchVariant[]; relevance?: number }
export type SearchResponse = { results: SearchResult[]; available: number; searched: number; failed: number }
export type SearchUpdate = SearchResponse & { complete: boolean }

export async function streamSearch(keyword: string, onUpdate: (result: SearchUpdate) => void, signal?: AbortSignal): Promise<void> {
  const query = new URLSearchParams({ q: keyword })
  async function fallback() {
    const result = { ...await request<SearchResponse>('/reader/search?' + query, { signal }), complete: true }
    onUpdate(result)
  }

  if (typeof ReadableStream === 'undefined' || typeof TextDecoder === 'undefined') return fallback()
  const response = await apiFetch('/reader/search/stream?' + query + '&delta=1', {
    headers: { Accept: 'application/x-ndjson' },
    signal,
  })
  if (response.status === 404) return fallback()
  if (!response.ok) {
    const error = await response.json().catch(() => null)
    throw new APIError(response.status, error?.error ?? `请求失败 (HTTP ${response.status})`)
  }
  if (!response.body || !response.headers.get('content-type')?.includes('application/x-ndjson')) {
    await response.body?.cancel().catch(() => {})
    return fallback()
  }

  await readNdjson<SearchUpdate>(response.body, update => {
    onUpdate(update)
    return update.complete
  }, '搜索连接已中断，请重试。', signal)
}
