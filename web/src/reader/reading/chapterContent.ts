import { APIError, request } from '@/api'
import { getOfflineChapter, getOfflineGrant, getReadableBook } from '../offline/offlineStore'
import { chapterMatches, chapterPath, sameBookVersion } from '../models'
import type { BookDetail, Chapter } from '../models'
import { isRetryableReaderError, retryReaderRequest } from '../retryReaderRequest'
import type { ChapterReadAhead } from './chapterReadAhead'
import { cleanChapter } from './purification/cleanChapter'
import { newerTextPosition } from './continuousPosition'

export type LoadedChapter = { data: Chapter; cached: boolean }

function resumeFromDevice(userId: string, book: BookDetail, chapters: number[]) {
  // pagehide saves the exact text position synchronously. A tab can close
  // before the matching IndexedDB transaction or progress PUT completes.
  const latest = newerTextPosition(`${userId}:${book.id}:${book.sourceRevision ?? 0}`, book.readAt)
  return latest && chapters.includes(latest.chapter)
    ? { ...book, progress: { ...latest, sourceRevision: book.sourceRevision } } : book
}

export async function openReaderBook(userId: string, id: string, offline: boolean, signal: AbortSignal) {
  const local = getOfflineGrant()?.user.id === userId
    ? getReadableBook(userId, id).catch(() => undefined) : undefined
  if (offline) {
    const cached = await local
    signal.throwIfAborted()
    if (!cached) throw new Error('此设备没有缓存这本书。')
    return { book: resumeFromDevice(userId, cached.book, cached.chapters), indices: cached.chapters }
  }
  return retryReaderRequest(async attempt => {
    let book: BookDetail
    try {
      book = await request<BookDetail>('/reader/books/' + encodeURIComponent(id), { signal: attempt })
    } catch (error) {
      signal.throwIfAborted()
      if (!isRetryableReaderError(error) && !attempt.aborted) throw error
      const cached = await local
      if (cached) return { book: resumeFromDevice(userId, cached.book, cached.chapters), indices: cached.chapters }
      throw error
    }
    const cached = await local
    signal.throwIfAborted()
    // An older PUT can reach the server after a newer position was saved on
    // this device. Its server timestamp does not supersede unsent progress.
    if (cached && sameBookVersion(book, cached.book)) {
      if (cached.pending) book = { ...book, progress: cached.pending, readAt: cached.book.readAt }
      book = resumeFromDevice(userId, book, cached.chapters)
    }
    return { book, indices: null }
  }, signal)
}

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
