import assert from 'node:assert/strict'
import { test } from 'node:test'
import 'fake-indexeddb/auto'
import { saveLocalReaderProgress, syncReaderProgress } from '../src/reader/progressSync.ts'
import { openReaderBook } from '../src/reader/reading/openReaderBook.ts'
import {
  getPendingCheckpoint,
  recordOfflineProgress, rememberOfflineUser, saveOfflineChapter, saveRecentChapter,
} from '../src/reader/offline/offlineStore.ts'

const storage = new Map()
Object.defineProperty(globalThis, 'localStorage', { value: {
  getItem: key => storage.get(key) ?? null,
  setItem: (key, value) => storage.set(key, value),
  removeItem: key => storage.delete(key),
} })
const user = { id: 'reader', displayName: 'Reader' }
rememberOfflineUser(user, '')

const book = {
  id: 'novel', title: 'Novel', format: '在线', sourceId: 'source', sourceRevision: 2,
  chapters: 1, titles: ['One'], progress: { chapter: 0, position: 0 }, addedAt: '2026-01-01T00:00:00Z',
}
const content = { title: 'One', text: 'Example text' }
const progress = { chapter: 0, position: 0.6, sourceRevision: 2 }

test('opening a new edition ignores an older edition’s unsent progress', async t => {
  const serverBook = { ...book, id: 'new-edition', sourceRevision: 3 }
  await recordOfflineProgress(user.id, serverBook.id, progress)
  t.mock.method(globalThis, 'fetch', async () => Response.json(serverBook))
  const result = await openReaderBook(user.id, serverBook.id, false, new AbortController().signal)
  assert.deepEqual(result.book.progress, serverBook.progress)
})

test('online open orders server and pending positions by actual reading time', async t => {
  const server = { ...book, id: 'remote-position', readAt: '2026-03-01T09:00:00.100000001Z' }
  const open = () => openReaderBook(user.id, server.id, false, new AbortController().signal)
  t.mock.method(globalThis, 'fetch', async () => Response.json(server))
  await recordOfflineProgress(user.id, server.id, progress, '2026-03-01T09:00:00.100Z')
  assert.deepEqual((await open()).book.progress, server.progress)
  await recordOfflineProgress(user.id, server.id, progress, '2026-03-01T09:00:00.101Z')
  assert.deepEqual((await open()).book.progress, progress)
})

test('a regular online save requests time ordering and retains the winning server position offline', async t => {
  const cached = { ...book, id: 'online-save', readAt: '2026-03-01T09:00:00Z' }
  const saved = { ...cached, progress: { ...progress, position: 0.9 }, readAt: '2026-03-01T09:00:00.9Z' }
  await saveOfflineChapter(user, cached, 0, content)
  t.mock.timers.enable({ apis: ['Date'], now: Date.parse('2026-03-01T09:00:00.1Z') })
  const localWrite = saveLocalReaderProgress(user.id, cached.id, '', progress)
  assert.equal(await localWrite.stored, true)
  t.mock.method(globalThis, 'fetch', async (_url, options) => {
    assert.deepEqual(JSON.parse(options.body), { ...progress, readAt: localWrite.checkpoint.readAt, onlyIfNewer: true })
    return Response.json(saved)
  })
  await syncReaderProgress({ uid: user.id, id: cached.id, revision: '', progress,
    localWrite })
  assert.equal(await getPendingCheckpoint(user.id, cached.id), undefined)
  const reopened = await openReaderBook(user.id, cached.id, true, new AbortController().signal)
  assert.deepEqual(reopened.book.progress, saved.progress)
  assert.equal(reopened.book.readAt, saved.readAt)
})

test('recent and downloaded copies keep their newest timestamp when saving and merging chapters', async () => {
  const recent = { ...book, id: 'cache-merge', readAt: '2026-03-01T09:00:00.9Z', progress }
  const older = { ...recent, readAt: '2026-03-01T09:00:00Z', progress: book.progress }
  const chapter = { ...content, sourceId: book.sourceId, sourceRevision: book.sourceRevision }
  const open = () => openReaderBook(user.id, recent.id, true, new AbortController().signal)
  await saveOfflineChapter(user, older, 0, chapter)
  await saveRecentChapter(user, recent, 0, chapter)
  await saveRecentChapter(user, older, 0, chapter)
  assert.equal((await open()).book.readAt, recent.readAt)
  const newest = { ...recent, readAt: '2026-03-01T09:00:00.95Z' }
  await saveOfflineChapter(user, newest, 0, chapter)
  await saveOfflineChapter(user, older, 0, chapter)
  assert.equal((await open()).book.readAt, newest.readAt)
})

test('only a newer device anchor supersedes unsent progress', async t => {
  const serverBook = { ...book, id: 'anchor' }
  await recordOfflineProgress(user.id, serverBook.id, progress)
  t.mock.method(globalThis, 'fetch', async () => Response.json(serverBook))
  const anchor = { key: 'reader:anchor:2', chapter: 0, position: 0.8, paragraph: 2, offset: 3 }
  const open = () => openReaderBook(user.id, serverBook.id, false, new AbortController().signal)
  storage.set('lightbook.reading-anchors', JSON.stringify([{ ...anchor, savedAt: 1 }]))
  assert.deepEqual((await open()).book.progress, progress)
  storage.set('lightbook.reading-anchors', JSON.stringify([{ ...anchor, savedAt: Date.now() + 1 }]))
  assert.deepEqual((await open()).book.progress, { ...progress, position: anchor.position })
})

test('a successful online fallback retires the exact checkpoint its failed write would have replaced', async t => {
  const options = { uid: user.id, id: 'quota', revision: '' }
  const next = { ...progress, position: 0.8 }
  await recordOfflineProgress(user.id, options.id, progress)
  const put = t.mock.method(IDBObjectStore.prototype, 'put', function () {
    throw new DOMException('quota', 'QuotaExceededError')
  })
  const localWrite = saveLocalReaderProgress(user.id, options.id, '', next)
  assert.equal(await localWrite.stored, false)
  put.mock.restore()
  const sent = []
  t.mock.method(globalThis, 'fetch', async (_url, options) => {
    sent.push(JSON.parse(options.body))
    return Response.json(book)
  })
  await syncReaderProgress({ ...options, progress: next, localWrite })
  await syncReaderProgress(options)
  assert.deepEqual(sent.map(p => p.position), [0.8])
  assert.equal(await getPendingCheckpoint(user.id, options.id), undefined)
})

test('pagehide starts the timestamped upload before waiting for the local write', async t => {
  let sent
  t.mock.method(globalThis, 'fetch', (_url, options) => {
    assert.equal(options.keepalive, true)
    sent = JSON.parse(options.body)
    return Promise.resolve(Response.json(book))
  })
  const localWrite = saveLocalReaderProgress(user.id, 'pagehide', '', progress)
  const done = syncReaderProgress({ uid: user.id, id: 'pagehide', revision: '', progress, localWrite, keepalive: true })
  assert.deepEqual(sent, { ...progress, onlyIfNewer: true, readAt: localWrite.checkpoint.readAt })
  await done
  assert.equal(await getPendingCheckpoint(user.id, 'pagehide'), undefined)
})
