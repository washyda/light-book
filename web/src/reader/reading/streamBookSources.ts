import { readNdjson } from '../readNdjson'
import { APIError, apiFetch, request } from '@/api'
import type { BookDetail, BookSource, BookSourceCounts, BookSources, Chapter, Progress, ShelfBook } from '../models'

type SourceCheck = { sourceId: string; state: 'pending' | 'ready' | 'unavailable'; chapters?: number; partial?: boolean }
export type BookSourceUpdate = {
  sourceId?: string
  sourceRevision: number
  sources?: BookSource[]
  checks?: SourceCheck[]
  notice?: string
  complete: boolean
}

type SourceSwitch = BookDetail & { preview?: Chapter }
export type CatalogRefresh = BookDetail & { changed: boolean; added: number }

export class ApproximateSourceMatchError extends Error {
  candidateTitle: string
  candidateChapter: number
  constructor(candidateTitle: string, candidateChapter: number) {
    super('新书源没有匹配到当前章节，请确认后再切换')
    this.candidateTitle = candidateTitle
    this.candidateChapter = candidateChapter
  }
}

type BookScope = Pick<ShelfBook, 'id' | 'sourceId' | 'sourceRevision'>
const sourcePath = (book: BookScope) => '/reader/books/' + encodeURIComponent(book.id)

export async function switchBookEdition(book: ShelfBook, sourceId: string, resume: Progress, allowApproximate = false, signal?: AbortSignal): Promise<SourceSwitch> {
  const response = await apiFetch(sourcePath(book) + '/source', {
    method: 'PUT',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    body: JSON.stringify({ sourceId, sourceRevision: book.sourceRevision ?? 0, chapter: resume.chapter, position: resume.position, confirmApproximate: allowApproximate }),
    signal,
  })
  if (response.ok) return response.json() as Promise<SourceSwitch>
  const payload = await response.json().catch(() => null)
  if (response.status === 409 && payload?.code === 'source_match_confirmation' && typeof payload.candidateTitle === 'string' && Number.isInteger(payload.candidateChapter)) {
    throw new ApproximateSourceMatchError(payload.candidateTitle, payload.candidateChapter)
  }
  throw new APIError(response.status, payload?.error ?? `请求失败 (HTTP ${response.status})`)
}

export function refreshBookCatalog(book: BookScope, resume?: Progress, signal?: AbortSignal): Promise<CatalogRefresh> {
  return request<CatalogRefresh>(sourcePath(book) + '/refresh', {
    method: 'POST',
    json: JSON.stringify({
      sourceRevision: book.sourceRevision ?? 0,
      ...(resume ? { chapter: resume.chapter, position: resume.position } : {}),
    }),
    signal,
  })
}

export async function streamBookSources(book: BookScope, refresh: boolean, onUpdate: (result: BookSourceUpdate) => void, signal?: AbortSignal) {
  const path = sourcePath(book) + '/sources'
  const query = refresh ? '?refresh=1' : ''
  const fallback = async () => {
    const { sources, sourceId } = await request<BookSources>(path + query, { signal })
    const base = { sourceId, sourceRevision: book.sourceRevision ?? 0 }
    const hasAlternatives = sources.some(source => source.sourceId !== sourceId && source.available !== false)
    onUpdate({ ...base, sources, complete: !hasAlternatives })
    if (!hasAlternatives) return
    try {
      const { counts } = await request<BookSourceCounts>(path + '?counts=1', { signal })
      onUpdate({ ...base, complete: true, checks: Object.entries(counts).map(([sourceId, chapters]) => ({ sourceId, chapters, state: 'ready' })) })
    } catch (error) {
      if (signal?.aborted || error instanceof APIError && error.status === 401) throw error
      onUpdate({ ...base, complete: true, notice: '暂时无法核验章数，仍可手动选择书源。' })
    }
  }

  if (typeof ReadableStream === 'undefined' || typeof TextDecoder === 'undefined') return fallback()
  const response = await apiFetch(path + '/stream' + query, { method: refresh ? 'POST' : 'GET', headers: { Accept: 'application/x-ndjson' }, signal })
  if (response.status === 404) return fallback()
  if (!response.ok) {
    const payload = await response.json().catch(() => null)
    throw new APIError(response.status, payload?.error ?? `请求失败 (HTTP ${response.status})`)
  }
  if (!response.body || !response.headers.get('content-type')?.includes('application/x-ndjson')) {
    await response.body?.cancel().catch(() => {})
    return fallback()
  }

  return readNdjson<BookSourceUpdate>(response.body, update => {
    onUpdate(update)
    return update.complete
  }, '书源核验已中断，可以重试。', signal)
}
