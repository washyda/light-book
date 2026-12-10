import assert from 'node:assert/strict'
import test from 'node:test'
import { hasSeenTapGuide, isPhonePageSwipe, pageDragOffset, readerTapZone, rememberTapGuide, startsPhonePageDrag } from '../src/reader/reading/readerTap.ts'

test('reader taps divide the actual viewport into 30/40/30 zones', () => {
  for (const [pointer, expected] of [[19, undefined], [20, 'previous'], [136, 'previous'], [137, 'menu'],
    [215, 'menu'], [293, 'menu'], [294, 'next'], [410, 'next'], [411, undefined]]) {
    assert.equal(readerTapZone(pointer, 20, 390), expected)
  }
  assert.equal(readerTapZone(20, 0, 0), undefined)
})

test('a short quick flick can turn a page while jitters and vertical drags cannot', () => {
  assert.equal(isPhonePageSwipe(-22, 2, 30, 350), true)
  assert.equal(isPhonePageSwipe(47, -8, 320, 350), true)
  assert.equal(isPhonePageSwipe(9, 0, 8, 350), false)
  assert.equal(isPhonePageSwipe(35, 55, 40, 350), false)
  assert.equal(isPhonePageSwipe(-22, 2, 250, 350), false)
})

test('a finger can reverse a two-page settle or pick up a resisted book edge', () => {
  assert.equal(pageDragOffset(-780, -72, 390, 0, 4), -852)
  assert.equal(pageDragOffset(780, 72, 390, 4, 0), 852)
  assert.equal(pageDragOffset(0, 80, 390, 0, 3), 20)
  assert.equal(pageDragOffset(20, 0, 390, 0, 3), 20)
  assert.equal(pageDragOffset(20, -100, 390, 0, 3), -20)
})

test('allows a thumb arc close to a diagonal while rejecting a vertical finish', () => {
  assert.equal(startsPhonePageDrag(-5, 19), false)
  assert.equal(startsPhonePageDrag(-44, 49), true)
  assert.equal(isPhonePageSwipe(-67, 70, 210, 350, true), true)
  assert.equal(isPhonePageSwipe(60, 60, 210, 350), true)
  assert.equal(isPhonePageSwipe(-34, 80, 210, 350, true), false)
})

test('guide dismissal survives revisiting the reader and tolerates unavailable storage', t => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const values = new Map()
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => values.get(key), setItem: (key, value) => values.set(key, value),
  } })
  t.after(() => { if (descriptor) Object.defineProperty(globalThis, 'localStorage', descriptor); else delete globalThis.localStorage })
  assert.equal(hasSeenTapGuide(), false)
  rememberTapGuide()
  assert.equal(hasSeenTapGuide(), true)
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get() { throw new Error('storage blocked') } })
  assert.doesNotThrow(rememberTapGuide)
  assert.equal(hasSeenTapGuide(), false)
})
