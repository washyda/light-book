import { APIError, isAbortError, request } from '../api.ts'
import type { Progress, ShelfBook } from './models'
import { acknowledgeProgress, discardOfflineProgress, getOfflineGrant, getPendingCheckpoint, sameCheckpoint, recordOfflineProgress, removeOfflineBook } from './offline/offlineStore.ts'
import type { PendingCheckpoint } from './offline/offlineStore'
import { queueProgressWrite } from './progressQueue.ts'
import { withReaderRequestTimeout } from './retryReaderRequest.ts'
import { readerSessionRevision } from './session/readerSession.ts'

type LocalWrite = { checkpoint: PendingCheckpoint; stored: Promise<boolean>; previous?: PendingCheckpoint }

type WriteOptions = {
  uid: string
  id: string
  revision: string
  progress?: Progress
  localWrite?: LocalWrite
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
  const checkpoint = { progress, readAt: new Date().toISOString(), writeId: crypto.getRandomValues(new Uint32Array(2)).join('-') }
  const write: LocalWrite = { checkpoint, stored: Promise.resolve(false) }
  if (readerSessionRevision() === revision && getOfflineGrant()?.user.id === uid) {
    write.stored = recordOfflineProgress(uid, id, progress, checkpoint.readAt, previous => { write.previous = previous }, checkpoint.writeId)
      .then(() => true, () => false)
  }
  return write
}

export function syncReaderProgress({ uid, id, revision, progress, localWrite, offline, keepalive, signal }: WriteOptions) {
  const valid = () => !signal?.aborted && readerSessionRevision() === revision
  if (!valid()) return Promise.resolve()
  const local = localWrite ?? (progress && saveLocalReaderProgress(uid, id, revision, progress))
  if (offline) return Promise.resolve(local?.stored).then(() => {})
  const key = JSON.stringify([uid, id])

  async function upload(outgoing: PendingCheckpoint, expected: () => Promise<PendingCheckpoint | undefined>) {
    let saved: ShelfBook
    try {
      saved = await withReaderRequestTimeout(attempt => request<ShelfBook>('/reader/books/' + encodeURIComponent(id) + '/progress', {
        method: 'PUT', json: JSON.stringify({ ...outgoing.progress, readAt: outgoing.readAt || undefined, onlyIfNewer: true }),
        signal: attempt, keepalive,
      }), signal)
    } catch (error) {
      if (!valid()) return
      if (error instanceof APIError && error.status === 409) {
        const pending = await expected()
        if (pending && valid() && (pending.progress.sourceRevision ?? 0) === (outgoing.progress.sourceRevision ?? 0)) {
          await discardOfflineProgress(uid, id, pending)
        }
      } else if (!local && error instanceof APIError && error.status === 404) await removeOfflineBook(uid, id)
      else throw error
      return
    }
    const pending = await expected()
    if (valid() && pending) await acknowledgeProgress(uid, id, pending, {
      progress: { ...saved.progress, sourceRevision: saved.sourceRevision }, readAt: saved.readAt ?? outgoing.readAt,
    })
  }

  if (keepalive && local) {
    // Start the request during pagehide. Wait for IndexedDB only when acknowledging it.
    const settle = upload(local.checkpoint, async () => await local.stored ? local.checkpoint : local.previous)
    void queueProgressWrite(key, () => settle.catch(() => {}))
    return settle
  }
  return queueProgressWrite(key, async () => {
    const stored = await local?.stored
    const send = async () => {
      if (!valid()) return
      if (local && !stored) {
        // A quota failure still permits a timestamped online write. Retire only the checkpoint we observed.
        await upload(local.checkpoint, async () => local.previous)
        return
      }
      const pending = await getPendingCheckpoint(uid, id)
      if (!pending || !valid() || (local && !sameCheckpoint(local.checkpoint, pending))) return
      await upload(pending, async () => pending)
    }
    await withProgressLock('lightbook:progress:' + key, send, signal)
  }, !local)
}
