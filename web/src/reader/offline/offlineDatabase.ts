import type { BookDetail, BookVersion, Chapter, Progress } from '../models'

type SavedBook = { book: BookDetail; chapters: Record<number, Chapter> }
type LegacyData = { books: Record<string, SavedBook>; pending: Record<string, Progress> }
export type BookRecord = { uid: string; id: string; book: BookDetail; chapters: number[]; bytes: number; pending?: Progress }
export type ChapterRecord = { uid: string; id: string; index: number; content: Chapter; bytes: number; version?: BookVersion }
export type RecentBook = BookRecord & { touched: number; sizes: number[] }
export type ProgressRecord = { uid: string; id: string; progress: Progress; readAt: string; pending?: Progress; writeId?: string }
export type UsageRecord = { uid: string; bytes: number }

const dbName = 'lightbook-reader'
const dbVersion = 3
export const books = 'offline-books'
export const chapters = 'offline-chapters'
export const usage = 'offline-usage'
export const byUser = 'by-user'
const byBook = 'by-book'
export const recentBooks = 'recent-books'
export const recentChapters = 'recent-chapters'
export const recentProgress = 'recent-progress'
export const byReadTime = 'by-read-time'
export const tables = [books, chapters, usage]
export const allTables = [...tables, recentBooks, recentChapters, recentProgress]
const text = new TextEncoder()
const abortMessage = '离线下载已取消。'

let database: Promise<IDBDatabase> | undefined

function db() {
  if (database) return database

  const opening = new Promise<IDBDatabase>((resolve, reject) => {
    const req = indexedDB.open(dbName, dbVersion)
    let wasBlocked = false
    req.onupgradeneeded = () => upgrade(req.result, req.transaction!)
    req.onblocked = () => {
      wasBlocked = true
      reject(new Error('另一个轻阅窗口还在使用旧版缓存，请刷新或关闭它后重试。'))
    }
    req.onsuccess = () => {
      const instance = req.result
      if (wasBlocked) {
        instance.close()
        return
      }
      instance.onversionchange = () => {
        instance.close()
        if (database === opening) database = undefined
      }
      instance.onclose = () => { if (database === opening) database = undefined }
      resolve(instance)
    }
    req.onerror = () => reject(req.error)
  })
  database = opening
  void opening.catch(() => { if (database === opening) database = undefined })
  return opening
}

function upgrade(database: IDBDatabase, tx: IDBTransaction) {
  if (!database.objectStoreNames.contains(recentBooks)) {
    const history = database.createObjectStore(recentBooks, { keyPath: ['uid', 'id'] })
    history.createIndex(byUser, 'uid')
    history.createIndex(byReadTime, ['uid', 'touched'])
  }
  if (!database.objectStoreNames.contains(recentChapters)) {
    database.createObjectStore(recentChapters, { keyPath: ['uid', 'id', 'index'] })
  }
  if (!database.objectStoreNames.contains(recentProgress)) {
    const pending = database.createObjectStore(recentProgress, { keyPath: ['uid', 'id'] })
    pending.createIndex(byUser, 'uid')
  }
  if (!database.objectStoreNames.contains(books)) {
    const bookStore = database.createObjectStore(books, { keyPath: ['uid', 'id'] })
    bookStore.createIndex(byUser, 'uid')
  }
  if (!database.objectStoreNames.contains(chapters)) {
    const chapterStore = database.createObjectStore(chapters, { keyPath: ['uid', 'id', 'index'] })
    chapterStore.createIndex(byUser, 'uid')
    chapterStore.createIndex(byBook, ['uid', 'id'])
  }
  if (!database.objectStoreNames.contains(usage)) {
    database.createObjectStore(usage, { keyPath: 'uid' })
  }

  if (!database.objectStoreNames.contains('accounts')) return
  const bookStore = tx.objectStore(books)
  const chapterStore = tx.objectStore(chapters)
  const usageStore = tx.objectStore(usage)
  const legacy = tx.objectStore('accounts').openCursor()
  legacy.onsuccess = () => {
    const cursor = legacy.result
    if (!cursor) {
      database.deleteObjectStore('accounts')
      return
    }
    if (typeof cursor.primaryKey === 'string') {
      const uid = cursor.primaryKey
      const old = cursor.value as LegacyData | undefined
      let total = 0
      for (const cached of Object.values(old?.books ?? {})) {
        if (!cached?.book || typeof cached.book.id !== 'string') continue
        const id = cached.book.id
        const indexes: number[] = []
        let bytes = 0
        for (const [key, content] of Object.entries(cached.chapters ?? {})) {
          const index = Number(key)
          if (!Number.isSafeInteger(index) || index < 0 || !content || typeof content.text !== 'string') continue
          const size = chapterSize(content)
          indexes.push(index)
          bytes += size
          chapterStore.put({ uid, id, index, content, bytes: size } satisfies ChapterRecord)
        }
        if (indexes.length) {
          bookStore.put({ uid, id, book: cached.book, chapters: indexes.sort((a, b) => a - b), bytes, pending: old?.pending?.[id] } satisfies BookRecord)
          total += bytes
        }
      }
      if (total) usageStore.put({ uid, bytes: total } satisfies UsageRecord)
    }
    cursor.continue()
  }
}

export function chapterSize(content: Chapter) {
  return text.encode(JSON.stringify(content)).byteLength
}

function localError(error: unknown) {
  if (error instanceof DOMException && error.name === 'QuotaExceededError') {
    return new Error('浏览器的离线存储空间不足，请先移除一些离线书籍。')
  }
  return error
}

export async function transaction<T>(
  stores: string | string[],
  mode: IDBTransactionMode,
  start: (tx: IDBTransaction, finish: (value: T) => void, abort: (error: unknown) => void) => void,
  signal?: AbortSignal,
) {
  const instance = await db()
  if (signal?.aborted) throw new DOMException(abortMessage, 'AbortError')
  return new Promise<T>((resolve, reject) => {
    const tx = instance.transaction(stores, mode)
    let result: T
    let failure: unknown
    const abort = (error: unknown) => {
      failure = error
      try { tx.abort() } catch { /* already completed */ }
    }
    const cancel = () => abort(new DOMException(abortMessage, 'AbortError'))
    signal?.addEventListener('abort', cancel, { once: true })
    tx.oncomplete = () => {
      signal?.removeEventListener('abort', cancel)
      resolve(result)
    }
    tx.onerror = event => {
      const request = event.target
      if (request instanceof IDBRequest && request.error) failure ??= request.error
    }
    tx.onabort = () => {
      signal?.removeEventListener('abort', cancel)
      reject(localError(failure ?? tx.error ?? new Error(abortMessage)))
    }
    try { start(tx, value => { result = value }, abort) }
    catch (error) { abort(error) }
  })
}

export function after(requests: IDBRequest[], run: () => void) {
  let remaining = requests.length
  for (const request of requests) request.onsuccess = () => {
    if (--remaining === 0) run()
  }
}

// All book and chapter stores use compound keys beginning with account and book.
export function keyPrefix(...keys: string[]) {
  return IDBKeyRange.bound(keys, [...keys, []])
}
