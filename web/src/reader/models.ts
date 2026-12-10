import type { Account } from '@/account'

export type ReaderIdentity = Pick<Account, 'id' | 'displayName'>
export type Progress = { chapter: number; position: number; sourceRevision?: number }
export type ShelfBook = {
  id: string; title: string; author: string; format: 'TXT' | 'EPUB' | '在线'; chapters: number; addedAt: string; readAt?: string; progress: Progress
  sourceId?: string; sourceRevision?: number
}
export type BookDetail = ShelfBook & { titles: string[] }
export type Chapter = { title: string; text: string; sourceId?: string; sourceRevision?: number }
export type BookSource = { sourceId: string; sourceName: string; available?: boolean; chapters?: number }
export type BookSources = { sourceId?: string; sources: BookSource[] }
export type BookSourceCounts = { sourceId?: string; counts: Record<string, number> }

export type BookVersion = Pick<ShelfBook, 'format' | 'sourceId' | 'sourceRevision'>

export function compareReadTime(a = '', b = '') {
  if (a === b) return 0
  const first = Date.parse(a), second = Date.parse(b)
  if (!Number.isFinite(first)) return Number.isFinite(second) ? -1 : 0
  if (!Number.isFinite(second)) return 1
  if (first !== second) return first - second
  // Go timestamps can distinguish reads within the same JavaScript millisecond.
  const submillis = (value: string) => Number((/\.(\d+)/.exec(value)?.[1] ?? '').slice(3, 9).padEnd(6, '0'))
  return submillis(a) - submillis(b)
}

export function sameBookVersion(book: BookVersion, cached: BookVersion | undefined) {
  if (!cached || book.format !== cached.format) return false
  if (book.format !== '在线') return true
  // Old PWA caches have no source metadata and belong to the initial revision.
  return (book.sourceRevision ?? 0) === (cached.sourceRevision ?? 0) &&
    (!book.sourceId || !cached.sourceId || book.sourceId === cached.sourceId)
}

export function chapterPath(book: ShelfBook, index: number, prefetch = false) {
  const version = book.format === '在线' ? '?sourceRevision=' + (book.sourceRevision ?? 0) : ''
  return '/reader/books/' + encodeURIComponent(book.id) + '/chapters/' + index + version +
    (prefetch ? (version ? '&' : '?') + 'prefetch=1' : '')
}

export function chapterMatches(book: ShelfBook, chapter: Chapter) {
  return book.format !== '在线' || ((book.sourceRevision ?? 0) === (chapter.sourceRevision ?? 0) &&
    (!book.sourceId || book.sourceId === chapter.sourceId))
}
