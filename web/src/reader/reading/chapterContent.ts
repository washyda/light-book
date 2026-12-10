import { APIError, request } from '@/api'
import { getOfflineChapter, getOfflineGrant } from '../offline/offlineStore'
import { chapterMatches, chapterPath } from '../models'
import type { BookDetail, Chapter } from '../models'
import { retryReaderRequest } from '../retryReaderRequest'
import type { ChapterReadAhead } from './chapterReadAhead'
import { cleanChapter } from './purification/cleanChapter'

export type LoadedChapter = { data: Chapter; cached: boolean }

export { openReaderBook } from './openReaderBook'

export function fetchReaderChapter(book: BookDetail, chapter: number, signal: AbortSignal, prefetch = false) {
  return retryReaderRequest(async attempt => {
    const result = await request<Chapter>(chapterPath(book, chapter, prefetch), { signal: attempt })
    if (!chapterMatches(book, result)) throw new APIError(409, '书源已切换，请重新加载。')
    return result
  }, signal).then(chapter => cleanChapter(book, chapter, signal))
}

export async function loadChapterContent(book: BookDetail, index: number, userId: string, offline: boolean,
  readAhead: ChapterReadAhead<LoadedChapter> | null, signal: AbortSignal, prefetch = false): Promise<LoadedChapter> {
  const pending = readAhead?.get(index)
  if (pending) {
    const result = await pending
    signal.throwIfAborted()
    return result
  }
  const stored = getOfflineGrant()?.user.id === userId
    ? await getOfflineChapter(userId, book.id, index, book).catch(() => undefined) : undefined
  signal.throwIfAborted()
  if (stored) return { data: await cleanChapter(book, stored, signal), cached: true }
  if (offline) throw new Error('这一章尚未缓存。可以从目录打开已缓存的章节。')
  return { data: await fetchReaderChapter(book, index, signal, prefetch), cached: false }
}
