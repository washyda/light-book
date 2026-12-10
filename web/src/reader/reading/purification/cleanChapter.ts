import type { BookDetail, Chapter } from '../../models'
import CleanWorker from './clean.worker?worker'

// Keep the source text for the recent-book cache so an update can clean it again.
const originals = new WeakMap<Chapter, Chapter>()
export const originalChapter = (chapter: Chapter) => originals.get(chapter) ?? chapter

type PendingJob = {
  text: string
  finish: (value: string) => void
}

const workerIdleMs = 30_000
const cleanTimeoutMs = 1500
let sharedWorker: Worker | null = null
let idleTimer = 0
let nextJobId = 1
const pendingJobs = new Map<number, PendingJob>()

function scheduleIdleDispose() {
  clearTimeout(idleTimer)
  if (!sharedWorker || pendingJobs.size > 0) return
  idleTimer = window.setTimeout(() => {
    if (pendingJobs.size === 0 && sharedWorker) {
      sharedWorker.terminate()
      sharedWorker = null
    }
  }, workerIdleMs)
}

function resetWorker() {
  clearTimeout(idleTimer)
  if (sharedWorker) {
    sharedWorker.terminate()
    sharedWorker = null
  }
  const stale = [...pendingJobs.values()]
  pendingJobs.clear()
  for (const job of stale) job.finish(job.text)
}

function restartWorkerForQueued() {
  clearTimeout(idleTimer)
  if (sharedWorker) {
    sharedWorker.terminate()
    sharedWorker = null
  }
  if (pendingJobs.size === 0) return
  const worker = getWorker()
  if (!worker) {
    resetWorker()
    return
  }
  for (const [id, job] of [...pendingJobs]) {
    try {
      worker.postMessage({ id, text: job.text })
    } catch {
      pendingJobs.delete(id)
      job.finish(job.text)
    }
  }
  scheduleIdleDispose()
}

function getWorker(): Worker | null {
  clearTimeout(idleTimer)
  if (sharedWorker) return sharedWorker
  try {
    const worker = new CleanWorker()
    worker.onmessage = ({ data }: MessageEvent<{ id: number; text: string }>) => {
      const job = pendingJobs.get(data.id)
      if (!job) return
      pendingJobs.delete(data.id)
      job.finish(data.text)
      scheduleIdleDispose()
    }
    worker.onerror = () => {
      if (sharedWorker === worker) resetWorker()
    }
    worker.onmessageerror = () => {
      if (sharedWorker === worker) resetWorker()
    }
    sharedWorker = worker
    return worker
  } catch {
    return null
  }
}

export async function cleanChapter(book: BookDetail, chapter: Chapter, signal: AbortSignal): Promise<Chapter> {
  signal.throwIfAborted()
  if (book.format !== '在线' || !chapter.text) return chapter
  const worker = getWorker()
  if (!worker) return chapter
  const jobId = nextJobId++
  const text = await new Promise<string>((resolve, reject) => {
    let settled = false
    function cleanup() {
      clearTimeout(timer)
      signal.removeEventListener('abort', cancel)
    }
    function cancel() {
      if (settled) return
      const isHead = pendingJobs.keys().next().value === jobId
      settled = true
      cleanup()
      pendingJobs.delete(jobId)
      if (isHead) restartWorkerForQueued()
      else scheduleIdleDispose()
      reject(signal.reason)
    }
    function finish(value: string) {
      if (settled) return
      settled = true
      cleanup()
      resolve(value)
    }
    // Keep pathological matches off the reading thread and bound the wait.
    const timer = window.setTimeout(() => {
      if (settled) return
      // Terminate and reset the worker so a runaway regex never blocks future chapters.
      if (pendingJobs.has(jobId)) resetWorker()
      else finish(chapter.text)
    }, cleanTimeoutMs)
    pendingJobs.set(jobId, { text: chapter.text, finish })
    signal.addEventListener('abort', cancel, { once: true })
    try {
      worker.postMessage({ id: jobId, text: chapter.text })
    } catch (err) {
      settled = true
      cleanup()
      pendingJobs.delete(jobId)
      scheduleIdleDispose()
      reject(err)
    }
  })
  if (text === chapter.text) return chapter
  const cleaned = { ...chapter, text }
  originals.set(cleaned, chapter)
  return cleaned
}
