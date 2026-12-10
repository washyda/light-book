import { chapterMatches, compareReadTime, sameBookVersion } from '../models.ts'
import type { BookDetail, BookVersion, Chapter, Progress, ReaderIdentity } from '../models.ts'
import { clearBookReadingAnchors, clearReadingAnchors, clearReadingAnchorsExcept } from '../reading/continuousPosition.ts'
import { pendingReaderLogout, readerSessionRevision, sessionStorageValue, setSessionStorageValue } from '../session/readerSession.ts'
import { after, allTables, books, byReadTime, byUser, chapters, chapterSize, keyPrefix, recentBooks,
  recentChapters, recentProgress, tables, transaction, usage } from './offlineDatabase.ts'
import type { BookRecord, ChapterRecord, ProgressRecord, RecentBook, UsageRecord } from './offlineDatabase.ts'

type OfflineIdentity = { user: ReaderIdentity; expires: number; revision?: string }

type OfflineCatalog = {
  books: Record<string, Pick<BookRecord, 'book' | 'chapters' | 'bytes'>>
  pending: Record<string, Progress>
  bytes: number
}

const lastKey = 'lightbook.offlineAccount'
const recentBookLimit = 8
const recentChapterLimit = 24
const recentBookByteLimit = 4 * 1024 * 1024
const userLifetime = 24 * 60 * 60 * 1000
export const offlineByteLimit = 128 * 1024 * 1024

const generations = new Map<string, number>()

function getIdentity(): OfflineIdentity | null {
  try {
    const value = JSON.parse(sessionStorageValue(lastKey) ?? 'null') as OfflineIdentity | null
    if (value && Number.isFinite(value.expires) && typeof value.user?.id === 'string' && typeof value.user?.displayName === 'string') return value
  } catch { /* No usable local identity. */ }
  return null
}

export function getOfflineGrant() {
  const identity = getIdentity()
  return identity && !pendingReaderLogout() && (identity.revision ?? '') === readerSessionRevision() &&
    Date.now() < identity.expires ? identity : null
}

// For an already authenticated caller that needs to clean up an expired identity on account switch.
export function getOfflineOwner(): string | undefined {
  return getIdentity()?.user.id
}

export function rememberOfflineUser(user: ReaderIdentity, revision: string) {
  if (pendingReaderLogout() || readerSessionRevision() !== revision) return
  // Only a verified server response renews offline access, not an offline read
  // or finishing an old queued download.
  setSessionStorageValue(lastKey, JSON.stringify({
    user: { id: user.id, displayName: user.displayName },
    expires: Date.now() + userLifetime, revision,
  } satisfies OfflineIdentity))
}

export async function clearOffline(id?: string) {
  const identity = getIdentity()
  const uid = id ?? identity?.user.id
  if (!uid) return
  generations.set(uid, (generations.get(uid) ?? 0) + 1)
  await transaction<void>(allTables, 'readwrite', (tx, finish) => {
    for (const store of [books, chapters, recentBooks, recentChapters, recentProgress]) {
      tx.objectStore(store).delete(keyPrefix(uid))
    }
    tx.objectStore(usage).delete(uid)
    finish(undefined)
  })
  if (getIdentity()?.user.id === uid) setSessionStorageValue(lastKey, null)
  clearReadingAnchors(uid)
}

export async function clearOtherOfflineAccounts(keepUid: string): Promise<void> {
  const bumped = new Set<string>()
  const bump = (uid: string) => {
    if (bumped.has(uid)) return
    bumped.add(uid)
    generations.set(uid, (generations.get(uid) ?? 0) + 1)
  }
  const initial = getIdentity()
  if (initial && initial.user.id !== keepUid) bump(initial.user.id)
  const compoundStores = [books, chapters, recentBooks, recentChapters, recentProgress]
  await transaction<void>(allTables, 'readwrite', (tx, finish) => {
    let remaining = compoundStores.length + 1
    const done = () => { if (--remaining === 0) finish(undefined) }
    for (const name of compoundStores) {
      const store = tx.objectStore(name)
      const cursorReq = store.openKeyCursor()
      cursorReq.onsuccess = () => {
        const cursor = cursorReq.result
        if (!cursor) { done(); return }
        const key = cursor.primaryKey
        const owner = Array.isArray(key) ? key[0] : undefined
        if (owner !== keepUid) {
          if (typeof owner === 'string') bump(owner)
          store.delete(key)
        }
        cursor.continue()
      }
    }
    const usageStore = tx.objectStore(usage)
    const usageReq = usageStore.openKeyCursor()
    usageReq.onsuccess = () => {
      const cursor = usageReq.result
      if (!cursor) { done(); return }
      const owner = cursor.primaryKey
      if (owner !== keepUid) {
        if (typeof owner === 'string') bump(owner)
        usageStore.delete(owner)
      }
      cursor.continue()
    }
  })
  const current = getIdentity()
  if (current && current.user.id !== keepUid) setSessionStorageValue(lastKey, null)
  clearReadingAnchorsExcept(keepUid)
}

function mergeCopies(manual?: BookRecord, recent?: BookRecord) {
  if (!manual || !recent) return manual ?? recent
  if (!sameBookVersion(manual.book, recent.book)) {
    return (manual.book.sourceRevision ?? 0) > (recent.book.sourceRevision ?? 0) ? manual : recent
  }
  const newer = compareReadTime(manual.book.readAt, recent.book.readAt) > 0 ? manual : recent
  return { ...newer, chapters: [...new Set([...manual.chapters, ...recent.chapters])] }
}

function applyLocalProgress(book: BookDetail, latest?: ProgressRecord) {
  if (!latest || (latest.progress.sourceRevision ?? 0) !== (book.sourceRevision ?? 0)) return
  if (latest.pending || compareReadTime(latest.readAt, book.readAt) >= 0) {
    book.progress = latest.progress
    book.readAt = latest.readAt
  }
}

export function offlineCatalog(uid: string, includeRecent = false): Promise<OfflineCatalog> {
  const stores = [books, usage, recentProgress]
  if (includeRecent) stores.push(recentBooks)
  return transaction<OfflineCatalog>(stores, 'readonly', (tx, finish) => {
    const entries = tx.objectStore(books).index(byUser).getAll(uid)
    const total = tx.objectStore(usage).get(uid)
    const pending = tx.objectStore(recentProgress).index(byUser).getAll(uid)
    const recent = includeRecent ? tx.objectStore(recentBooks).index(byUser).getAll(uid) : undefined
    after(recent ? [entries, total, pending, recent] : [entries, total, pending], () => {
      const info: OfflineCatalog = { books: {}, pending: {}, bytes: (total.result as UsageRecord | undefined)?.bytes ?? 0 }
      const copies = new Map<string, BookRecord>()
      for (const row of entries.result as BookRecord[]) {
        copies.set(row.id, row)
        if (row.pending) info.pending[row.id] = row.pending
      }
      for (const row of (recent?.result ?? []) as RecentBook[]) copies.set(row.id, mergeCopies(copies.get(row.id), row)!)
      for (const row of copies.values()) info.books[row.id] = { book: row.book, chapters: row.chapters.slice().sort((a, b) => a - b), bytes: row.bytes }
      for (const row of pending.result as ProgressRecord[]) {
        if (row.pending) info.pending[row.id] = row.pending
        else delete info.pending[row.id]
        const copy = info.books[row.id]
        if (copy) applyLocalProgress(copy.book, row)
      }
      finish(info)
    })
  })
}

export function getReaderBookState(uid: string, id: string) {
  return transaction<{ cached?: BookRecord; pending?: Progress; readAt?: string }>([books, recentBooks, recentProgress], 'readonly', (tx, finish) => {
    const manual = tx.objectStore(books).get([uid, id])
    const recent = tx.objectStore(recentBooks).get([uid, id])
    const progress = tx.objectStore(recentProgress).get([uid, id])
    after([manual, recent, progress], () => {
      const record = mergeCopies(manual.result, recent.result)
      const latest = progress.result as ProgressRecord | undefined
      if (record) {
        record.chapters = record.chapters.slice().sort((a, b) => a - b)
        applyLocalProgress(record.book, latest)
      }
      finish({ cached: record, pending: latest ? latest.pending : record?.pending, readAt: latest?.readAt ?? record?.book.readAt })
    })
  })
}

export function getOfflineBook(uid: string, id: string) {
  return transaction<BookRecord | undefined>([books, recentProgress], 'readonly', (tx, finish) => {
    const key = [uid, id]
    const entry = tx.objectStore(books).get(key)
    const queued = tx.objectStore(recentProgress).get(key)
    after([entry, queued], () => {
      const record = entry.result as BookRecord | undefined
      const latest = queued.result as ProgressRecord | undefined
      if (record && latest && (record.book.sourceRevision ?? 0) === (latest.progress.sourceRevision ?? 0)) {
        applyLocalProgress(record.book, latest)
        record.pending = latest.pending
      }
      finish(record)
    })
  })
}

function checkpoint(uid: string, book: BookDetail, legacy?: BookRecord): ProgressRecord {
  const pending = legacy && sameBookVersion(book, legacy.book) ? legacy.pending : undefined
  const progress = pending ?? { ...book.progress, sourceRevision: book.sourceRevision }
  return { uid, id: book.id, progress, readAt: (pending ? legacy?.book.readAt : book.readAt) ?? '', pending }
}

function versionOf({ format, sourceId, sourceRevision }: BookDetail): BookVersion {
  return { format, sourceId, sourceRevision }
}

export function getOfflineChapter(uid: string, id: string, index: number, expected: BookDetail): Promise<Chapter | undefined> {
  return transaction<Chapter | undefined>([books, chapters, recentChapters], 'readonly', (tx, finish) => {
    const key = [uid, id, index]
    const manual = tx.objectStore(chapters).get(key)
    const history = tx.objectStore(recentChapters).get(key)
    after([manual, history], () => {
      const download = manual.result as ChapterRecord | undefined
      const recent = history.result as ChapterRecord | undefined
      if (sameBookVersion(expected, download?.version)) return finish(download?.content)
      if (sameBookVersion(expected, recent?.version)) return finish(recent?.content)
      if (!download || download.version) return finish(undefined)
      // Existing downloads predate per-chapter edition metadata. Only this
      // migration path needs to clone a full book directory on a page turn.
      const req = tx.objectStore(books).get([uid, id])
      req.onsuccess = () => finish(sameBookVersion(expected, req.result?.book) ? download.content : undefined)
    })
  })
}

export async function saveRecentChapter(user: ReaderIdentity, book: BookDetail, index: number, content: Chapter, signal?: AbortSignal) {
  if (!Number.isSafeInteger(index) || index < 0 || index >= book.chapters || !chapterMatches(book, content)) return
  const uid = user.id, id = book.id
  const grant = getOfflineGrant()
  if (grant?.user.id !== uid) return
  const bytes = chapterSize(content)
  if (bytes > recentBookByteLimit) return
  await transaction<void>([books, recentBooks, recentChapters, recentProgress], 'readwrite', (tx, finish) => {
    const history = tx.objectStore(recentBooks)
    const texts = tx.objectStore(recentChapters)
    const lookup = history.get([uid, id])
    const manual = tx.objectStore(books).get([uid, id])
    const progress = tx.objectStore(recentProgress).get([uid, id])
    after([lookup, manual, progress], () => {
      const identity = getOfflineGrant()
      if (identity?.user.id !== uid || identity.revision !== grant.revision) return finish(undefined)
      const prev = lookup.result as RecentBook | undefined
      const revision = book.sourceRevision ?? 0
      const latest = progress.result as ProgressRecord | undefined
      if (Math.max(manual.result?.book.sourceRevision ?? 0, prev?.book.sourceRevision ?? 0, latest?.progress.sourceRevision ?? 0) > revision) return finish(undefined)
      const prior = prev && sameBookVersion(book, prev.book) ? prev : undefined
      if (prev && !prior) texts.delete(keyPrefix(uid, id))
      const indexes = prior?.chapters ?? [], sizes = prior?.sizes ?? []
      let total = prior?.bytes ?? 0
      const existing = indexes.indexOf(index)
      if (existing !== -1) {
        indexes.splice(existing, 1)
        total -= sizes.splice(existing, 1)[0]
      }
      indexes.push(index)
      sizes.push(bytes)
      total += bytes
      while (indexes.length > recentChapterLimit || total > recentBookByteLimit) {
        texts.delete([uid, id, indexes.shift()!])
        total -= sizes.shift()!
      }
      const nextBook = { ...book }
      if (prior && compareReadTime(prior.book.readAt, book.readAt) > 0) {
        nextBook.progress = prior.book.progress
        nextBook.readAt = prior.book.readAt
      }
      applyLocalProgress(nextBook, latest)
      if (!latest || (latest.progress.sourceRevision ?? 0) !== revision) {
        tx.objectStore(recentProgress).put(checkpoint(uid, nextBook, manual.result))
      }
      texts.put({ uid, id, index, content, bytes, version: versionOf(book) } satisfies ChapterRecord)
      history.put({ uid, id, book: nextBook, chapters: indexes, sizes, bytes: total, touched: Date.now() } satisfies RecentBook)
      const order = history.index(byReadTime).getAllKeys(keyPrefix(uid))
      order.onsuccess = () => {
        let excess = order.result.length - recentBookLimit
        for (const key of order.result as [string, string][]) {
          if (excess <= 0) break
          if (key[1] === id) continue
          history.delete(key)
          const progressStore = tx.objectStore(recentProgress)
          const queued = progressStore.get(key)
          const manualKey = tx.objectStore(books).getKey(key)
          after([queued, manualKey], () => { if (!manualKey.result && !queued.result?.pending) progressStore.delete(key) })
          texts.delete(keyPrefix(uid, key[1]))
          excess--
        }
        finish(undefined)
      }
    })
  }, signal)
}

export async function saveOfflineChapter(user: ReaderIdentity, book: BookDetail, index: number, content: Chapter, signal?: AbortSignal) {
  if (!Number.isSafeInteger(index) || index < 0 || index >= book.chapters) throw new Error('章节编号不正确。')
  const uid = user.id
  const id = book.id
  const bytes = chapterSize(content)
  const generation = generations.get(uid) ?? 0
  const grant = getOfflineGrant()
  if (grant?.user.id !== uid) throw new Error('离线授权不可用。请联网刷新后重试，并确认浏览器允许保存本地数据。')
  const revision = grant.revision ?? ''
  const changed = () => (generations.get(uid) ?? 0) !== generation ||
    readerSessionRevision() !== revision || getOfflineGrant()?.user.id !== uid
  await transaction<void>([...tables, recentProgress], 'readwrite', (tx, finish, abort) => {
    const bookStore = tx.objectStore(books)
    const chapterStore = tx.objectStore(chapters)
    const usageStore = tx.objectStore(usage)
    const oldBook = bookStore.get([uid, id])
    const oldChapter = chapterStore.get([uid, id, index])
    const oldUsage = usageStore.get(uid)
    const progressStore = tx.objectStore(recentProgress)
    const position = progressStore.get([uid, id])
    after([oldBook, oldChapter, oldUsage, position], () => {
      if (changed()) return abort(new DOMException('离线下载已取消。', 'AbortError'))
      const previous = oldBook.result as BookRecord | undefined
      const same = !previous || sameBookVersion(book, previous.book)
      const latest = position.result as ProgressRecord | undefined
      const revision = book.sourceRevision ?? 0
      if ((!same && (previous!.book.sourceRevision ?? 0) >= revision) || (latest?.progress.sourceRevision ?? 0) > revision) {
        return abort(new Error('此设备已缓存较新的书源，请重新打开书籍。'))
      }
      const cached = same ? previous : undefined
      const before = same ? (oldChapter.result as ChapterRecord | undefined)?.bytes ?? 0 : previous!.bytes
      const nextTotal = (oldUsage.result as UsageRecord | undefined)?.bytes ?? 0
      if (nextTotal + bytes - before > offlineByteLimit) {
        return abort(new Error('此账号的离线缓存已达到 128 MiB，请先移除一些离线书籍。'))
      }
      const nextBook = { ...book }
      if (!same) chapterStore.delete(keyPrefix(uid, id))
      if (cached && (cached.pending || compareReadTime(cached.book.readAt, book.readAt) >= 0)) {
        nextBook.progress = cached.book.progress
        nextBook.readAt = cached.book.readAt
      }
      if (!latest || (latest.progress.sourceRevision ?? 0) !== revision) progressStore.put(checkpoint(uid, nextBook, cached))
      else applyLocalProgress(nextBook, latest)
      const indexes = cached?.chapters ?? []
      if (!indexes.includes(index)) indexes.push(index)
      bookStore.put({
        uid, id, book: nextBook, chapters: indexes.sort((a, b) => a - b),
        bytes: (cached?.bytes ?? 0) + bytes - (same ? before : 0),
      } satisfies BookRecord)
      chapterStore.put({ uid, id, index, content, bytes, version: versionOf(book) } satisfies ChapterRecord)
      usageStore.put({ uid, bytes: nextTotal + bytes - before } satisfies UsageRecord)
      finish(undefined)
    })
  }, signal)
}

export type PendingCheckpoint = { progress: Progress; readAt: string; writeId?: string }

function pendingCheckpoint(latest?: ProgressRecord, legacy?: BookRecord): PendingCheckpoint | undefined {
  if (latest) return latest.pending && { progress: latest.pending, readAt: latest.readAt, writeId: latest.writeId }
  return legacy?.pending && { progress: legacy.pending, readAt: legacy.book.readAt ?? '' }
}

export function sameCheckpoint(a: PendingCheckpoint | undefined, b: PendingCheckpoint | undefined) {
  if (!a || !b) return a === b
  return a.writeId === b.writeId && a.readAt === b.readAt && a.progress.chapter === b.progress.chapter &&
    a.progress.position === b.progress.position && (a.progress.sourceRevision ?? 0) === (b.progress.sourceRevision ?? 0)
}

export function getPendingCheckpoint(uid: string, id: string) {
  return transaction<PendingCheckpoint | undefined>([recentProgress, books], 'readonly', (tx, finish) => {
    const key = [uid, id]
    const latest = tx.objectStore(recentProgress).get(key)
    latest.onsuccess = () => {
      if (latest.result) { finish(pendingCheckpoint(latest.result)); return }
      // Older downloads stored their pending position on the book record.
      const legacy = tx.objectStore(books).get(key)
      legacy.onsuccess = () => finish(pendingCheckpoint(undefined, legacy.result))
    }
  })
}

type ProgressChange = {
  action: 'record'
  writeId: string
  observe?: (prior?: PendingCheckpoint) => void
} | {
  action: 'acknowledge' | 'discard'
  expected: PendingCheckpoint
}

function updateProgress(uid: string, id: string, progress: Progress, readAt: string, change: ProgressChange) {
  return transaction<void>([books, recentBooks, recentProgress], 'readwrite', (tx, finish) => {
    const progressStore = tx.objectStore(recentProgress)
    const key = [uid, id]
    const queued = progressStore.get(key)
    const bookStore = tx.objectStore(books)
    function apply(latest?: ProgressRecord, legacy?: BookRecord) {
      if (getOfflineGrant()?.user.id !== uid) return finish(undefined)
      const revision = progress.sourceRevision ?? 0
      const prior = pendingCheckpoint(latest, legacy)
      if (change.action === 'record') {
        change.observe?.(prior)
        if (Math.max(legacy?.book.sourceRevision ?? 0, latest?.progress.sourceRevision ?? 0) > revision) return finish(undefined)
      } else if (!sameCheckpoint(prior, change.expected)) return finish(undefined)
      const record: ProgressRecord = { uid, id, readAt, progress }
      // One migration write for downloads carrying an unsynced v1/v2 position.
      if (legacy?.pending) {
        delete legacy.pending
        bookStore.put(legacy)
      }
      if (change.action === 'record') {
        record.pending = progress
        record.writeId = change.writeId
        progressStore.put(record)
        return finish(undefined)
      }
      // Drop an acknowledged orphan after history eviction. Pinned books keep
      // their lightweight checkpoint even when they have no history entry.
      const manualKey = bookStore.getKey(key)
      const historyKey = tx.objectStore(recentBooks).getKey(key)
      after([manualKey, historyKey], () => {
        if (change.action === 'discard' || (!manualKey.result && !historyKey.result)) progressStore.delete(key)
        else progressStore.put(record)
        finish(undefined)
      })
    }
    queued.onsuccess = () => {
      const latest = queued.result as ProgressRecord | undefined
      if (latest && change.action !== 'discard') return apply(latest)
      // Read a directory only for an unmigrated book or to retire old
      // metadata after the server has rejected an edition's position.
      const manual = bookStore.get(key)
      manual.onsuccess = () => apply(latest, manual.result as BookRecord | undefined)
    }
  })
}

export function recordOfflineProgress(uid: string, id: string, progress: Progress, readAt = new Date().toISOString(),
  observe?: (prior?: PendingCheckpoint) => void, writeId = crypto.getRandomValues(new Uint32Array(2)).join('-')) {
  return updateProgress(uid, id, progress, readAt, { action: 'record', observe, writeId })
}

export async function acknowledgeProgress(uid: string, id: string, position: PendingCheckpoint | Progress, result?: PendingCheckpoint) {
  const expected = 'progress' in position ? position : await getPendingCheckpoint(uid, id)
  if (!expected) return
  if (!('progress' in position) && (expected.progress.chapter !== position.chapter || expected.progress.position !== position.position ||
      (expected.progress.sourceRevision ?? 0) !== (position.sourceRevision ?? 0))) return
  const saved = result ?? expected
  return updateProgress(uid, id, saved.progress, saved.readAt, { action: 'acknowledge', expected })
}

export function discardOfflineProgress(uid: string, id: string, expected: PendingCheckpoint) {
  return updateProgress(uid, id, expected.progress, expected.readAt, { action: 'discard', expected })
}

export async function removeOfflineBook(uid: string, id: string, beforeRevision?: number) {
  await transaction<void>(allTables, 'readwrite', (tx, finish) => {
    const historyStore = tx.objectStore(recentBooks)
    const pendingStore = tx.objectStore(recentProgress)
    const history = historyStore.get([uid, id])
    history.onsuccess = () => {
      if (beforeRevision !== undefined && (history.result?.book.sourceRevision ?? 0) >= beforeRevision) return
      historyStore.delete([uid, id])
      tx.objectStore(recentChapters).delete(keyPrefix(uid, id))
    }
    const pending = pendingStore.get([uid, id])
    pending.onsuccess = () => {
      if (beforeRevision === undefined || (pending.result?.progress.sourceRevision ?? 0) < beforeRevision) pendingStore.delete([uid, id])
    }
    const bookStore = tx.objectStore(books)
    const usageStore = tx.objectStore(usage)
    const entry = bookStore.get([uid, id])
    const total = usageStore.get(uid)
    after([entry, total], () => {
      const cached = entry.result as BookRecord | undefined
      if (beforeRevision !== undefined && (!cached || (cached.book.sourceRevision ?? 0) >= beforeRevision)) return finish(undefined)
      bookStore.delete([uid, id])
      tx.objectStore(chapters).delete(keyPrefix(uid, id))
      const bytes = ((total.result as UsageRecord | undefined)?.bytes ?? 0) - (cached?.bytes ?? 0)
      if (bytes > 0) usageStore.put({ uid, bytes } satisfies UsageRecord)
      else usageStore.delete(uid)
      finish(undefined)
    })
  })
  if (beforeRevision === undefined) clearBookReadingAnchors(uid, id)
}
