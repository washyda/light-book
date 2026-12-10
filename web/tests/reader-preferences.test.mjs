import assert from 'node:assert/strict'
import test from 'node:test'
import { defaultReaderPreferences, loadReaderPreferences, resolveReadingPalette, saveReaderPreferences } from '../src/reader/reading/readerPreferences.ts'

test('turn effects persist and older or invalid preferences use the slide default', () => {
  let stored = '{"theme":"dark","size":22}'
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: () => stored, setItem: (_, value) => { stored = value },
  } })
  try {
    const prefs = loadReaderPreferences()
    assert.equal(prefs.turnMotion, 'slide')
    assert.equal(prefs.theme, 'dark')
    assert.equal(prefs.size, 22)
    for (const turnMotion of ['fade', 'fold', 'slide']) {
      saveReaderPreferences({ ...prefs, turnMotion })
      assert.equal(loadReaderPreferences().turnMotion, turnMotion)
    }
    stored = '{"turnMotion":"unknown-effect"}'
    assert.equal(loadReaderPreferences().turnMotion, 'slide')
  } finally {
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  }
})

test('the reader follows the system by default without overriding new explicit choices', t => {
  let stored = null
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: () => stored, setItem: (_, value) => { stored = value },
  } })
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  })
  assert.equal(defaultReaderPreferences.theme, 'system')
  assert.equal(loadReaderPreferences().theme, 'system')
  assert.equal(loadReaderPreferences('scroll').mode, 'scroll')
  assert.equal(loadReaderPreferences().mode, 'paged')
  stored = '{"mode":"paged"}'
  assert.equal(loadReaderPreferences('scroll').mode, 'paged')
  stored = '{"theme":"light","size":26}'
  assert.equal(loadReaderPreferences().theme, 'system')
  assert.equal(loadReaderPreferences().size, 26)
  for (const theme of ['dark', 'paper', 'soft']) {
    stored = JSON.stringify({ theme })
    assert.equal(loadReaderPreferences().theme, theme)
    assert.equal(resolveReadingPalette(theme, 'light'), theme)
    assert.equal(resolveReadingPalette(theme, 'dark'), theme)
  }
  saveReaderPreferences({ ...defaultReaderPreferences, theme: 'light' })
  assert.equal(loadReaderPreferences().theme, 'light')
  assert.equal(resolveReadingPalette(loadReaderPreferences().theme, 'dark'), 'light')
  saveReaderPreferences(defaultReaderPreferences)
  assert.equal(resolveReadingPalette(loadReaderPreferences().theme, 'dark'), 'dark')
  assert.equal(resolveReadingPalette(loadReaderPreferences().theme, 'light'), 'light')
})
