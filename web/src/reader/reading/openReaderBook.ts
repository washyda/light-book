import { request } from '../../api.ts'
import { getOfflineGrant, getReaderBookState } from '../offline/offlineStore.ts'
import type { BookDetail } from '../models'
import { compareReadTime } from '../models.ts'
import { isRetryableReaderError, retryReaderRequest } from '../retryReaderRequest.ts'
import { newerTextPosition } from './continuousPosition.ts'

function resumeFromDevice(userId: string, book: BookDetail, chapters?: number[]) {
  // pagehide saves the exact text position synchronously. A tab can close
  // before the matching IndexedDB transaction or progress PUT completes.
  const latest = newerTextPosition(`${userId}:${book.id}:${book.sourceRevision ?? 0}`, book.readAt)
  return latest && latest.chapter < book.chapters && (!chapters || chapters.includes(latest.chapter))
    ? { ...book, progress: { ...latest, sourceRevision: book.sourceRevision } } : book
}

export async function openReaderBook(userId: string, id: string, offline: boolean, signal: AbortSignal) {
  // Snapshot before the GET. Background replay can acknowledge and remove
  // an unsent position while the server's earlier response is in flight.
  const local = getOfflineGrant()?.user.id === userId
    ? getReaderBookState(userId, id).catch(() => undefined) : undefined
  if (offline) {
    const cached = (await local)?.cached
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
      const cached = (await local)?.cached
      if (cached) return { book: resumeFromDevice(userId, cached.book, cached.chapters), indices: cached.chapters }
      throw error
    }
    const state = await local
    signal.throwIfAborted()
    const pending = state?.pending
    if (pending && (pending.sourceRevision ?? 0) === (book.sourceRevision ?? 0) && pending.chapter < book.chapters &&
        (!book.readAt || compareReadTime(state.readAt, book.readAt) > 0)) {
      book = { ...book, progress: pending, readAt: state.readAt }
    }
    return { book: state ? resumeFromDevice(userId, book) : book, indices: null }
  }, signal)
}
