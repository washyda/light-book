import { APIError, isAbortError, request } from '@/api'
import type { Progress } from './models'
import { acknowledgeProgress, discardOfflineProgress, getOfflineGrant, getPendingProgress, recordOfflineProgress, removeOfflineBook } from './offline/offlineStore'
import { queueProgressWrite } from './progressQueue'
import { withReaderRequestTimeout } from './retryReaderRequest'
import { readerSessionRevision } from './session/readerSession'

type WriteOptions = {
  uid: string
  id: string
  revision: string
  progress?: Progress
  localWrite?: Promise<boolean>
  offline?: boolean
  keepalive?: boolean
  signal?: AbortSignal
}

async function withProgressLock(name: string, send: () => Promise<void>, signal?: AbortSignal) {
  const locks = navigator.locks
  if (!locks) { await send(); return }
  if (signal?.aborted) return
  let entered = false
  const run = () => {
    entered = true
    return send()
  }
  try {
    await locks.request(name, signal ? { signal } : {}, run)
  } catch (error) {
    if (signal?.aborted || isAbortError(error)) return
    if (!entered && error instanceof TypeError) {
      await locks.request(name, run)
      return
    }
    throw error
  }
}

export function saveLocalReaderProgress(uid: string, id: string, revision: string, progress: Progress) {
  if (readerSessionRevision() !== revision || getOfflineGrant()?.user.id !== uid) return Promise.resolve(false)
  return recordOfflineProgress(uid, id, progress).then(() => true, () => false)
}

export function syncReaderProgress({ uid, id, revision, progress, localWrite, offline, keepalive, signal }: WriteOptions) {
  const valid = () => !signal?.aborted && readerSessionRevision() === revision
  if (!valid()) return Promise.resolve()
  const recorded = localWrite ?? (progress && saveLocalReaderProgress(uid, id, revision, progress))
  if (offline) return Promise.resolve(recorded).then(() => {})
  const key = JSON.stringify([uid, id])
  const putProgress = (latest: Progress) => withReaderRequestTimeout(attempt => request('/reader/books/' + encodeURIComponent(id) + '/progress', {
    method: 'PUT', json: JSON.stringify(latest), signal: attempt, keepalive,
  }), signal)
  if (keepalive && progress) {
    // Initiate keepalive PUT synchronously so pagehide/unload cannot drop it behind IDB or Web Locks.
    const upload = putProgress(progress)
    const settle = (async () => {
      try {
        await upload
      } catch (error) {
        await Promise.resolve(recorded).catch(() => false)
        if (!valid()) return
        if (error instanceof APIError && error.status === 409) await discardOfflineProgress(uid, id, progress)
        else throw error
        return
      }
      await Promise.resolve(recorded).catch(() => false)
      if (valid()) await acknowledgeProgress(uid, id, progress)
    })()
    void queueProgressWrite(key, () => settle.catch(() => {}))
    return settle
  }
  return queueProgressWrite(key, async () => {
    const stored = await recorded
    if (!valid()) return
    const send = async () => {
      // Another screen or tab may have saved a newer position while we waited.
      // Reconnect uses the current pending row, never its old catalog snapshot.
      const latest = stored || !progress ? await getPendingProgress(uid, id) : progress
      if (!latest || !valid()) return
      if (progress && (latest.chapter !== progress.chapter || latest.position !== progress.position ||
          (latest.sourceRevision ?? 0) !== (progress.sourceRevision ?? 0))) return

      try {
        await putProgress(latest)
      } catch (error) {
        if (!valid()) return
        if (error instanceof APIError && error.status === 409) await discardOfflineProgress(uid, id, latest)
        else if (!progress && error instanceof APIError && error.status === 404) await removeOfflineBook(uid, id)
        else throw error
        return
      }
      if (valid()) await acknowledgeProgress(uid, id, latest)
    }
    // The in-memory queue spans screens. Web Locks also order cooperating
    // tabs, with the durable pending position checked inside the lock.
    await withProgressLock('lightbook:progress:' + key, send, signal)
  }, !progress)
}
