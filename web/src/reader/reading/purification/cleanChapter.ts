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
let headTimer = 0
let headJobId = 0
let nextJobId = 1
const pendingJobs = new Map<number, PendingJob>()

function clearHeadTimer() {
  clearTimeout(headTimer)
  headTimer = 0
  headJobId = 0
}

function armHeadTimer() {
  const next = pendingJobs.entries().next()
  if (next.done) {
    clearHeadTimer()
    return
  }
  const [id] = next.value
  if (headJobId === id && headTimer !== 0) return
  clearTimeout(headTimer)
  headJobId = id
  // Only time the active head task so queued prefetch chapters do not trip a
  // false timeout while waiting behind an earlier chapter on a slow device.
  headTimer = window.setTimeout(() => {
    headTimer = 0
    headJobId = 0
    const timedOut = pendingJobs.get(id)
    if (!timedOut) {
      armHeadTimer()
      return
    }
    pendingJobs.delete(id)
    timedOut.finish(timedOut.text)
    restartWorkerForQueued()
  }, cleanTimeoutMs)
}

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
  clearHeadTimer()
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
  clearHeadTimer()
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
  armHeadTimer()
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
      if (headJobId === data.id) clearHeadTimer()
      job.finish(data.text)
      armHeadTimer()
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
    pendingJobs.set(jobId, { text: chapter.text, finish })
    signal.addEventListener('abort', cancel, { once: true })
    try {
      worker.postMessage({ id: jobId, text: chapter.text })
      armHeadTimer()
    } catch (err) {
      const isHead = pendingJobs.keys().next().value === jobId
      settled = true
      cleanup()
      pendingJobs.delete(jobId)
      if (isHead) clearHeadTimer()
      armHeadTimer()
      scheduleIdleDispose()
      reject(err)
    }
  })
  if (text === chapter.text) return chapter
  const cleaned = { ...chapter, text }
  originals.set(cleaned, chapter)
  return cleaned
}
