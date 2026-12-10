import assert from 'node:assert/strict'
import test from 'node:test'
import { APIError, NetworkUnavailable, request } from '../src/api.ts'
import { isRetryableReaderError, retryReaderRequest } from '../src/reader/retryReaderRequest.ts'

const flush = () => new Promise(resolve => setImmediate(resolve))

test('a transient request can succeed on the third retry', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const errors = [new NetworkUnavailable(), new APIError(429, '忙'), new APIError(502, '书源暂时不可用')]
  let attempts = 0
  const result = retryReaderRequest(async () => {
    const err = errors[attempts++]
    if (err) throw err
    return '正文'
  }, new AbortController().signal)
  for (const delay of [300, 600, 1200]) {
    await flush()
    t.mock.timers.tick(delay)
  }
  assert.equal(await result, '正文')
  assert.equal(attempts, 4)
})

test('an unavailable source stops after four attempts, and permanent errors stop immediately', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const signal = new AbortController().signal
  let attempts = 0
  const error = new APIError(502, '书源暂时不可用')
  const failed = assert.rejects(retryReaderRequest(async () => { attempts++; throw error }, signal), err => err === error)
  for (const delay of [300, 600, 1200]) {
    await flush()
    t.mock.timers.tick(delay)
  }
  await failed
  assert.equal(attempts, 4)
  for (const err of [new APIError(401, ''), new APIError(403, ''), new APIError(404, ''), new APIError(409, ''),
    new APIError(422, ''), new APIError(502, '', 'unexpected_redirect'), new SyntaxError('JSON')]) {
    assert.equal(isRetryableReaderError(err), false)
    await assert.rejects(retryReaderRequest(async () => { throw err }, signal), actual => actual === err)
  }
})

test('cancellation interrupts both an active request and a pending retry', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  for (const betweenAttempts of [true, false]) {
    const stop = new AbortController()
    let attempts = 0
    const reading = retryReaderRequest(async signal => {
      attempts++
      if (betweenAttempts) throw new NetworkUnavailable()
      await new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }))
    }, stop.signal)
    await flush()
    stop.abort()
    await assert.rejects(reading, err => err === stop.signal.reason)
    t.mock.timers.tick(60_000)
    await flush()
    assert.equal(attempts, 1)
  }
})

test('a stalled attempt cancels its transport before the next attempt starts', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const attempts = []
  const reading = retryReaderRequest(async signal => {
    attempts.push(signal)
    if (attempts.length === 1) await new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason)))
    return '恢复'
  }, new AbortController().signal)
  t.mock.timers.tick(30_000)
  await flush()
  assert.equal(attempts[0].reason.name, 'TimeoutError')
  t.mock.timers.tick(300)
  assert.equal(await reading, '恢复')
  assert.equal(attempts.length, 2)
})

test('a broken response body is retryable, malformed JSON is not', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    new Response(new ReadableStream({ start(controller) { controller.error(new TypeError('connection lost')) } })))
  await assert.rejects(request('/chapter'), err => err instanceof NetworkUnavailable && isRetryableReaderError(err))
  fetch.mock.mockImplementation(async () => new Response('invalid'))
  await assert.rejects(request('/chapter'), err => err instanceof SyntaxError && !isRetryableReaderError(err))
})
