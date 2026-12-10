import assert from 'node:assert/strict'
import test from 'node:test'
import { queueProgressWrite } from '../src/reader/progressQueue.ts'

test('fast turns and reconnect share one in-flight upload and retain just the latest unsent position', async () => {
  const key = 'reader/book'
  const sent = []
  let release
  const oldest = queueProgressWrite(key, () => {
    sent.push(1)
    return new Promise(resolve => { release = resolve })
  })
  const updates = Array.from({ length: 99 }, (_, i) => queueProgressWrite(key, async () => { sent.push(i + 2) }))
  await queueProgressWrite(key, async () => { sent.push('stale replay') }, true)
  assert.deepEqual(sent, [1])
  release()
  await Promise.all([oldest, ...updates])
  assert.deepEqual(sent, [1, 100])
})

test('a failed upload frees its book while another book can sync independently', async () => {
  const sent = []
  let fail
  const stalled = queueProgressWrite('reader/one', () => new Promise((_, reject) => { fail = reject }))
  const newer = queueProgressWrite('reader/one', async () => { sent.push('one') })
  await queueProgressWrite('reader/two', async () => { sent.push('two') })
  const checked = assert.rejects(stalled, /timeout/)
  fail(new Error('timeout'))
  await Promise.all([newer, checked])
  assert.deepEqual(sent, ['two', 'one'])
})

test('a replay still queues behind an in-flight upload when no newer write is waiting', async () => {
  const key = 'reader/replay'
  const sent = []
  let release
  const active = queueProgressWrite(key, () => {
    sent.push('active')
    return new Promise(resolve => { release = resolve })
  })
  const replay = queueProgressWrite(key, async () => { sent.push('replay') }, true)
  const duplicateReplay = queueProgressWrite(key, async () => { sent.push('duplicate') }, true)
  release()
  await Promise.all([active, replay, duplicateReplay])
  assert.deepEqual(sent, ['active', 'replay'])
})
