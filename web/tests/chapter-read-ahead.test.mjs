import assert from 'node:assert/strict'
import test from 'node:test'
import { ChapterReadAhead } from '../src/reader/reading/chapterReadAhead.ts'

const settle = () => new Promise(resolve => setImmediate(resolve))

test('warms both adjacent chapters first, then the remaining forward chapters', async () => {
  const started = []
  const finish = new Map()
  const ahead = new ChapterReadAhead(25, index => {
    started.push(index)
    return new Promise(resolve => finish.set(index, resolve))
  })
  ahead.warm(2, 'two')
  assert.deepEqual(started, [1, 3])
  const third = ahead.get(3)
  ahead.prepare(3)
  assert.strictEqual(ahead.get(3), third)
  finish.get(1)('one')
  finish.get(3)('three')
  assert.equal(await third, 'three')
  await settle()
  assert.deepEqual(started, [1, 3])
  ahead.warm(3)
  assert.equal(ahead.peek(2), 'two')
  for (let i = 4; i <= 13; i++) {
    assert.ok(finish.has(i))
    finish.get(i)(String(i))
    await settle()
  }
  assert.deepEqual(started, [1, ...Array.from({ length: 11 }, (_, i) => i + 3)])
  assert.equal(ahead.peek(13), '13')
})

test('backtracking makes room for the preceding chapter while distant reads are pending', async () => {
  const signals = new Map()
  const ahead = new ChapterReadAhead(10, (index, signal) => {
    signals.set(index, signal)
    if (index <= 5) return Promise.resolve(index)
    return new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }))
  })
  ahead.warm(4, 4)
  await settle()
  assert.deepEqual([...signals.keys()], [3, 5, 6, 7])
  ahead.warm(3)
  await settle()
  assert.equal(ahead.peek(2), 2)
  assert.equal(ahead.peek(4), 4)
  assert.equal(signals.get(6).aborted, false)
  ahead.clear()
})

test('jumps cancel stale requests and chapter errors do not stop the remaining queue', async () => {
  const signals = new Map()
  const ahead = new ChapterReadAhead(24, async (index, signal) => {
    signals.set(index, signal)
    if (index === 22) throw new Error('temporary error')
    if (index === 23) return 'last'
    return new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }))
  })
  ahead.warm(0)
  ahead.warm(21)
  assert.ok(signals.get(1).aborted && signals.get(2).aborted)
  await settle()
  assert.deepEqual([...signals.keys()], [1, 2, 20, 22, 23])
  assert.equal(ahead.get(22), undefined)
  assert.equal(ahead.peek(23), 'last')
  ahead.clear()
  assert.equal(ahead.get(23), undefined)
})

test('notifies when a prefetched chapter can be prepared for display', async () => {
  const ahead = new ChapterReadAhead(3, async index => `chapter ${index}`)
  const seen = []
  const unsubscribe = ahead.subscribe(() => { seen.push(ahead.peek(1)) })
  ahead.warm(0)
  await settle()
  unsubscribe()
  assert.deepEqual(seen, ['chapter 1', 'chapter 1'])
})

test('continues prefetching in the direction of travel and reuses recent chapters on reversal', async () => {
  const started = []
  const ahead = new ChapterReadAhead(40, async index => { started.push(index); return index })
  ahead.warm(15, 15)
  await settle()
  ahead.warm(14)
  await settle()
  assert.equal(ahead.peek(4), 4)
  assert.equal(ahead.peek(15), 15)
  ahead.warm(15)
  await settle()
  for (const index of [13, 14, 16, 17]) assert.equal(started.filter(i => i === index).length, 1)
  assert.equal(ahead.peek(4), undefined)
})
