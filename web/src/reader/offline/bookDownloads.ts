import { useEffect, useMemo, useSyncExternalStore } from 'react'
import { APIError, errorText, request } from '@/api'
import { getOfflineBook, offlineCatalog, removeOfflineBook, saveOfflineChapter } from './offlineStore'
import { retryReaderRequest } from '../retryReaderRequest'
import { chapterMatches, chapterPath, sameBookVersion } from '../models'
import type { BookDetail, Chapter, ReaderIdentity, ShelfBook } from '../models'

type DownloadRange = { start: number; count: number }
export type DownloadJob = {
  book: ShelfBook
  state: 'queued' | 'running' | 'paused' | 'error'
  done: number
  total: number
  range?: DownloadRange
  message?: string
}
type OfflineItems = Awaited<ReturnType<typeof offlineCatalog>>['books']
type DownloadsState = {
  items: OfflineItems
  jobs: Record<string, DownloadJob>
  bytes: number
  busy: boolean
  loading: boolean
  storageError: string
}
type Task = { book: ShelfBook | BookDetail; range?: DownloadRange }
type Active = { task: Task; controller: AbortController; promise: Promise<void> }
type Batch = { chapters: (Chapter & { index: number })[] }

const empty: DownloadsState = { items: {}, jobs: {}, bytes: 0, busy: false, loading: true, storageError: '' }

class BookDownloadCoordinator {
  private account: ReaderIdentity | null = null
  private expired: () => void = () => {}
  private online = false
  private live = false
  private catalogVersion = 0
  private snapshot = empty
  private queue: Task[] = []
  private active: Active | null = null
  private removing = new Map<string, { promise: Promise<void>; beforeRevision?: number }>()
  private listeners = new Set<() => void>()

  private readonly uid?: string

  constructor(uid?: string) { this.uid = uid }

  getSnapshot = () => this.snapshot

  subscribe = (fn: () => void) => {
    this.listeners.add(fn)
    return () => { this.listeners.delete(fn) }
  }

  private update(patch: Partial<DownloadsState>) {
    if (!this.live) return
    const next = { ...this.snapshot, ...patch }
    next.busy = Object.values(next.jobs).some(job => job.state === 'running' || job.state === 'queued')
    this.snapshot = next
    this.listeners.forEach(fn => fn())
  }

  private setJob(id: string, job: DownloadJob | null) {
    const jobs = { ...this.snapshot.jobs }
    if (job) jobs[id] = job
    else delete jobs[id]
    this.update({ jobs })
  }

  private networkLost = () => { this.pauseAll('已断开网络，联网后可继续。') }

  mount = () => {
    this.live = true
    addEventListener('focus', this.refresh)
    addEventListener('offline', this.networkLost)
    void this.refresh()
    return () => {
      this.live = false
      this.catalogVersion++
      this.cancelAll()
      removeEventListener('focus', this.refresh)
      removeEventListener('offline', this.networkLost)
    }
  }

  configure(account: ReaderIdentity | null, online: boolean, expired: () => void) {
    this.account = account
    this.expired = expired
    this.online = online
    if (!online || !account) this.pauseAll('已断开网络，联网后可继续。')
  }

  refresh = async () => {
    if (!this.uid || !this.live) return
    const requestVersion = ++this.catalogVersion
    try {
      const data = await offlineCatalog(this.uid)
      if (requestVersion === this.catalogVersion) this.update({ items: data.books, bytes: data.bytes, loading: false, storageError: '' })
    } catch (err) {
      if (requestVersion === this.catalogVersion) this.update({ loading: false, storageError: errorText(err) })
    }
  }

  start = async (book: ShelfBook | BookDetail, range?: DownloadRange) => {
    if (!this.account || !this.live) return
    if (!this.online || !navigator.onLine) throw new Error('联网后才能下载新的章节。')
    if (this.removing.has(book.id)) throw new Error('正在清理这本书的缓存，请稍后重试。')
    const current = this.snapshot.jobs[book.id]
    if (current?.state === 'running' || current?.state === 'queued') return
    if (book.chapters < 1) throw new Error('这本书暂时没有可下载的章节。')

    // Request durable storage as part of the user's download gesture, without
    // requiring the browser to grant it before downloading.
    try { void navigator.storage?.persist?.().catch(() => {}) } catch { /* best effort */ }
    const task: Task = { book, range: normalizeRange(book.chapters, range) }
    const count = task.range?.count ?? book.chapters
    const existing = this.snapshot.items[book.id]
    const cached = existing && sameBookVersion(book, existing.book) ? existing.chapters : []
    const done = cached.filter(index => inRange(index, task.range, book.chapters)).length
    if (done >= count) { this.setJob(book.id, null); return }
    this.queue.push(task)
    this.setJob(book.id, { book, state: 'queued', done, total: count, range: task.range })
    this.pump()
  }

  resume = (id: string) => {
    const job = this.snapshot.jobs[id]
    const book = job?.book ?? this.snapshot.items[id]?.book
    if (book) return this.start(book, job?.range)
    return Promise.resolve()
  }

  cancel = (id: string) => {
    const job = this.snapshot.jobs[id]
    if (!job || (job.state !== 'queued' && job.state !== 'running')) return
    this.queue = this.queue.filter(task => task.book.id !== id)
    if (this.active?.task.book.id === id) this.active.controller.abort()
    this.setJob(id, { ...job, state: 'paused', message: '已暂停，已下载的章节可以继续阅读。' })
  }

  private pauseAll(message: string) {
    this.queue = []
    this.active?.controller.abort()
    const jobs = { ...this.snapshot.jobs }
    let changed = false
    for (const [id, job] of Object.entries(jobs)) {
      if (job.state !== 'queued' && job.state !== 'running') continue
      jobs[id] = { ...job, state: 'paused', message }
      changed = true
    }
    if (changed) this.update({ jobs })
  }

  cancelAll = () => { this.pauseAll('下载已停止。') }

  remove = async (id: string, beforeRevision?: number) => {
    if (!this.uid) return
    while (true) {
      const existing = this.removing.get(id)
      if (!existing) break
      if (coversRemoval(existing.beforeRevision, beforeRevision)) {
        await existing.promise
        return
      }
      await existing.promise.catch(() => {})
    }
    const uid = this.uid
    const promise = (async () => {
      const job = this.snapshot.jobs[id]
      const discardJob = beforeRevision === undefined || (job && (job.book.sourceRevision ?? 0) < beforeRevision)
      if (discardJob) {
        this.cancel(id)
        if (this.active?.task.book.id === id) await this.active.promise
        this.setJob(id, null)
      }
      await removeOfflineBook(uid, id, beforeRevision)
      await this.refresh()
    })()
    const entry = { promise, beforeRevision }
    this.removing.set(id, entry)
    try {
      await promise
    } finally {
      if (this.removing.get(id) === entry) this.removing.delete(id)
    }
  }

  private pump() {
    const user = this.account
    if (!this.live || !this.online || !navigator.onLine || !user || this.active || !this.queue.length) return
    const task = this.queue.shift()!
    const controller = new AbortController()
    const job = this.snapshot.jobs[task.book.id]
    this.setJob(task.book.id, { ...job, state: 'running' })
    const promise = this.download(user, task, controller.signal).finally(() => {
      if (this.active?.task === task) this.active = null
      this.pump()
    })
    this.active = { task, controller, promise }
  }

  private async download(user: ReaderIdentity, task: Task, signal: AbortSignal) {
    const id = task.book.id
    const path = '/reader/books/' + encodeURIComponent(id)
    const read = <T>(url: string) => retryReaderRequest(attempt => request<T>(url, { signal: attempt }), signal)
    let lastRefresh = 0
    let done = this.snapshot.jobs[id].done
    let total = this.snapshot.jobs[id].total
    try {
      const book = 'titles' in task.book && task.book.format !== '在线' ? task.book : await read<BookDetail>(path)
      signal.throwIfAborted()
      if (task.range && !sameBookVersion(book, task.book)) throw new Error('书源已切换，请回到阅读页重新选择下载章节。')
      if (book.chapters < 1) {
        await this.refresh()
        signal.throwIfAborted()
        this.setJob(id, null)
        return
      }
      const range = normalizeRange(book.chapters, task.range) ?? { start: 0, count: book.chapters }
      const cached = await getOfflineBook(user.id, id)
      signal.throwIfAborted()
      const saved = new Set(cached && sameBookVersion(book, cached.book) ? cached.chapters : [])
      const missing = Array.from({ length: range.count }, (_, i) => range.start + i).filter(index => !saved.has(index))
      total = range.count
      done = total - missing.length
      const progressing = () => this.setJob(id, { book, state: 'running', done, total, range: task.range })
      progressing()
      for (let i = 0; i < missing.length;) {
        signal.throwIfAborted()
        const from = missing[i]
        let count = 1
        let chapters: Batch['chapters']
        if (book.format === '在线') {
          const chapter = await read<Chapter>(chapterPath(book, from, true))
          if (!chapterMatches(book, chapter)) throw new Error('书源已切换，请重新下载。')
          chapters = [{ ...chapter, index: from }]
        } else {
          while (count < 8 && missing[i + count] === from + count) count++
          const batch = await read<Batch>(path + '/offline?' + new URLSearchParams({ from: String(from), count: String(count) }))
          chapters = batch.chapters
        }
        signal.throwIfAborted()
        if (!Array.isArray(chapters) || chapters.length !== count || chapters.some((chapter, offset) => chapter.index !== from + offset || typeof chapter.title !== 'string' || typeof chapter.text !== 'string')) {
          throw new Error('服务器返回了不完整的章节数据，已保存的章节不会丢失。')
        }
        for (const { index, title, text } of chapters) {
          signal.throwIfAborted()
          await saveOfflineChapter(user, book, index, { title, text }, signal)
          signal.throwIfAborted()
          done++
          progressing()
        }
        i += count
        if (Date.now() - lastRefresh > 350) {
          lastRefresh = Date.now()
          await this.refresh()
        }
      }
      await this.refresh()
      signal.throwIfAborted()
      this.setJob(id, null)
    } catch (err) {
      if (signal.aborted) {
        void this.refresh()
      } else if (err instanceof APIError && err.status === 401) {
        this.cancelAll()
        this.expired()
      } else {
        const message = !navigator.onLine ? '已断开网络，联网后可继续。' : errorText(err)
        this.setJob(id, { book: task.book, state: navigator.onLine ? 'error' : 'paused', done, total, range: task.range, message })
        void this.refresh()
      }
    }
  }
}

function coversRemoval(covered: number | undefined, requested: number | undefined) {
  return covered === undefined || (requested !== undefined && covered >= requested)
}
function normalizeRange(chapters: number, range?: DownloadRange): DownloadRange | undefined {
  if (!range) return undefined
  if (chapters < 1) return { start: 0, count: 0 }
  const start = Math.max(0, Math.min(chapters - 1, Math.trunc(range.start)))
  return { start, count: Math.max(1, Math.min(chapters - start, Math.trunc(range.count))) }
}
function inRange(index: number, range: DownloadRange | undefined, chapters: number) {
  return range ? index >= range.start && index < range.start + range.count : index >= 0 && index < chapters
}

export function formatCacheBytes(bytes: number) {
  const kb = 1024
  if (bytes < kb) return bytes === 0 ? '0 KB' : bytes + ' B'
  if (bytes < kb * kb) return Math.round(bytes / kb) + ' KB'
  return new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 }).format(bytes / (kb * kb)) + ' MB'
}

export function useBookDownloads(user: ReaderIdentity | null, offline: boolean, expired: () => void) {
  const uid = user?.id
  const coordinator = useMemo(() => new BookDownloadCoordinator(uid), [uid])
  useEffect(() => coordinator.mount(), [coordinator])
  useEffect(() => { coordinator.configure(user, !offline, expired) }, [coordinator, user, offline, expired])
  const state = useSyncExternalStore(coordinator.subscribe, coordinator.getSnapshot)
  return { ...state, start: coordinator.start, resume: coordinator.resume, cancel: coordinator.cancel, cancelAll: coordinator.cancelAll, remove: coordinator.remove, refresh: coordinator.refresh }
}

export type BookDownloads = ReturnType<typeof useBookDownloads>
