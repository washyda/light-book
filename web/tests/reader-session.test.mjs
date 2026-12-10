import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  announceReaderExpiry,
  announceReaderLogin,
  beginReaderLogout,
  clearReaderLogout,
  pendingReaderLogout,
  pendingReaderLogoutKey,
  readerSessionKey,
  readerSessionRevision,
  setSessionStorageValue,
  syncReaderSessionFromStorage,
} from '../src/reader/session/readerSession.ts'

function mockBrowserStorage() {
  const storage = new Map()
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: key => storage.get(key) ?? null,
      setItem: (key, value) => storage.set(key, value),
      removeItem: key => storage.delete(key),
    },
  })
  return storage
}

test('only the current logout may acknowledge its queued server revocation', () => {
  const storage = mockBrowserStorage()
  const first = beginReaderLogout()
  const next = beginReaderLogout()
  assert.notEqual(first, next)
  assert.equal(storage.get(readerSessionKey), next)
  clearReaderLogout(first)
  assert.equal(pendingReaderLogout(), next)
  clearReaderLogout(next)
  assert.equal(storage.get(pendingReaderLogoutKey), undefined)
  assert.equal(readerSessionRevision(), next)
})

test('a stale tab cannot invalidate a newer login revision', () => {
  mockBrowserStorage()
  const oldLogin = announceReaderLogin()
  const loggedOut = beginReaderLogout()
  const currentLogin = announceReaderLogin()
  assert.equal(pendingReaderLogout(), '')
  for (const stale of [oldLogin, loggedOut]) announceReaderExpiry(stale)
  assert.equal(readerSessionRevision(), currentLogin)
  announceReaderExpiry(currentLogin)
  assert.match(readerSessionRevision(), /^expired:/)
})

test('in-memory revision and logout state stay authoritative when storage reads succeed but writes fail', t => {
  const storage = mockBrowserStorage()
  t.after(() => {
    mockBrowserStorage()
    syncReaderSessionFromStorage(null)
  })
  const initialLogin = announceReaderLogin()
  assert.equal(storage.get(readerSessionKey), initialLogin)

  const quotaError = () => { throw new DOMException('Quota exceeded', 'QuotaExceededError') }
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: key => storage.get(key) ?? null,
      setItem: quotaError,
      removeItem: quotaError,
    },
  })

  assert.equal(setSessionStorageValue(readerSessionKey, 'blocked'), false)
  const logoutRev = beginReaderLogout()
  assert.equal(storage.get(readerSessionKey), initialLogin)
  assert.equal(readerSessionRevision(), logoutRev)
  assert.equal(pendingReaderLogout(), logoutRev)

  clearReaderLogout(logoutRev)
  assert.equal(pendingReaderLogout(), '')

  const nextLogin = announceReaderLogin()
  assert.equal(readerSessionRevision(), nextLogin)
  assert.equal(storage.get(readerSessionKey), initialLogin)

  const remoteLogin = 'login:999:1-2'
  storage.set(readerSessionKey, remoteLogin)
  storage.set(pendingReaderLogoutKey, 'logout:999:3-4')
  assert.equal(readerSessionRevision(), nextLogin)
  assert.equal(pendingReaderLogout(), '')

  syncReaderSessionFromStorage(readerSessionKey)
  assert.equal(readerSessionRevision(), remoteLogin)
  assert.equal(pendingReaderLogout(), '')

  syncReaderSessionFromStorage(pendingReaderLogoutKey)
  assert.equal(pendingReaderLogout(), 'logout:999:3-4')

  storage.delete(readerSessionKey)
  storage.delete(pendingReaderLogoutKey)
  syncReaderSessionFromStorage(null)
  assert.equal(readerSessionRevision(), '')
  assert.equal(pendingReaderLogout(), '')
})
