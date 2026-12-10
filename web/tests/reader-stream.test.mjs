import assert from 'node:assert/strict'
import test from 'node:test'
import { APIError, NetworkUnavailable } from '../src/api.ts'
import { readNdjson } from '../src/reader/readNdjson.ts'

test('stream reads split Chinese characters, ignores blank lines and flushes a final record without a newline', async () => {
  const bytes = new TextEncoder().encode('\n{"text":"甲"}\r\n{"text":"乙","done":true}')
  const stream = new ReadableStream({ start(controller) {
    for (const byte of bytes) controller.enqueue(Uint8Array.of(byte))
    controller.close()
  } })
  const seen = []
  await readNdjson(stream, value => { seen.push(value.text); return value.done }, '中断')
  assert.deepEqual(seen, ['甲', '乙'])
  assert.equal(stream.locked, false)
})

test('an incomplete stream reports interruption and a completed stream cancels the remaining reader', async () => {
  const partial = new ReadableStream({ start(controller) { controller.close() } })
  await assert.rejects(readNdjson(partial, () => false, '中断'), { status: 502, message: '中断' })
  let cancelled = false
  const stream = new ReadableStream({
    start(controller) { controller.enqueue(new TextEncoder().encode('{}\ninvalid\n')) },
    cancel() { cancelled = true },
  })
  await readNdjson(stream, () => true, '中断')
  assert.equal(cancelled, true)
})

test('stream maps network TypeError and malformed JSON without swallowing aborts or callback errors', async () => {
  const brokenNet = new ReadableStream({
    pull() { throw new TypeError('network error') },
  })
  await assert.rejects(readNdjson(brokenNet, () => false, '中断'), NetworkUnavailable)

  const controller = new AbortController()
  controller.abort()
  const abortedNet = new ReadableStream({
    pull() { throw new TypeError('aborted read') },
  })
  await assert.rejects(readNdjson(abortedNet, () => false, '中断', controller.signal), TypeError)

  const badJson = new ReadableStream({
    start(c) { c.enqueue(new TextEncoder().encode('{broken\n')); c.close() },
  })
  await assert.rejects(
    readNdjson(badJson, () => false, '中断'),
    err => err instanceof APIError && err.status === 502 && err.message === '中断',
  )

  const callbackBug = new ReadableStream({
    start(c) { c.enqueue(new TextEncoder().encode('{"ok":true}\n')); c.close() },
  })
  await assert.rejects(
    readNdjson(callbackBug, () => { throw new TypeError('bug') }, '中断'),
    err => err instanceof TypeError && err.message === 'bug',
  )
})
