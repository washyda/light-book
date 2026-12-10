import assert from 'node:assert/strict'
import test from 'node:test'
import {
  clearBookReadingAnchors,
  clearReadingAnchors,
  clearReadingAnchorsExcept,
  newerTextPosition,
  readTextAnchor,
  readingParagraphs,
  rememberTextAnchor,
} from '../src/reader/reading/continuousPosition.ts'

test('reader text anchors are scoped to edition, chapter and nearby progress', t => {
  const values = new Map()
  const before = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: key => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: key => values.delete(key),
    },
  })
  t.after(() => { if (before) Object.defineProperty(globalThis, 'localStorage', before); else delete globalThis.localStorage })
  const anchor = { chapter: 1, paragraph: 3, offset: 7 }
  rememberTextAnchor('reader1:book1:0', .48, anchor)
  assert.deepEqual(newerTextPosition('reader1:book1:0', '2000-01-01'), { chapter: 1, position: .48 })
  assert.equal(newerTextPosition('reader1:book1:0', '2100-01-01'), undefined)
  assert.equal(newerTextPosition('reader1:book1:1'), undefined)
  assert.deepEqual(readTextAnchor('reader1:book1:0', 1, .49), anchor)
  assert.equal(readTextAnchor('reader1:book1:0', 1, .58), undefined)
  assert.equal(readTextAnchor('reader1:book1:0', 2, .49), undefined)
  assert.equal(readTextAnchor('reader1:book1:1', 1, .49), undefined)
  assert.equal(readTextAnchor('reader2:book1:0', 1, .49), undefined)
  for (let i = 0; i < 36; i++) rememberTextAnchor(`reader2:book${i}:0`, .48, anchor)
  assert.equal(readTextAnchor('reader1:book1:0', 1, .49), undefined)
  assert.deepEqual(readTextAnchor('reader2:book35:0', 1, .49), anchor)
  assert.deepEqual(readingParagraphs('甲\n\n乙\n 　 丙\n'), ['甲', '乙', ' 　 丙'])

  clearBookReadingAnchors('reader2', 'book35')
  assert.equal(readTextAnchor('reader2:book35:0', 1, .49), undefined)
  assert.deepEqual(readTextAnchor('reader2:book34:0', 1, .49), anchor)

  rememberTextAnchor('reader1:bookA:0', .48, anchor)
  clearReadingAnchorsExcept('reader1')
  assert.deepEqual(readTextAnchor('reader1:bookA:0', 1, .49), anchor)
  assert.equal(readTextAnchor('reader2:book34:0', 1, .49), undefined)

  clearReadingAnchors('reader1')
  assert.equal(readTextAnchor('reader1:bookA:0', 1, .49), undefined)
  assert.equal(values.size, 0)
})
