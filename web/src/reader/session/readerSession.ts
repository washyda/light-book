export const readerSessionKey = 'lightbook.readerSessionChange'
export const pendingReaderLogoutKey = 'lightbook.pendingLogout'

let revisionInMemory = ''
let logoutInMemory = ''
let revisionStorageStale = false
let logoutStorageStale = false

export function sessionStorageValue(key: string): string | null {
  try { return localStorage.getItem(key) } catch { return null }
}

export function setSessionStorageValue(key: string, value: string | null): boolean {
  try {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
    return true
  } catch {
    /* Server sign-in/out still works if local storage is unavailable. */
    return false
  }
}

export function syncReaderSessionFromStorage(key: string | null) {
  if (key === null || key === readerSessionKey) {
    revisionStorageStale = false
    try { revisionInMemory = localStorage.getItem(readerSessionKey) ?? '' } catch { /* keep memory fallback */ }
  }
  if (key === null || key === pendingReaderLogoutKey) {
    logoutStorageStale = false
    try { logoutInMemory = localStorage.getItem(pendingReaderLogoutKey) ?? '' } catch { /* keep memory fallback */ }
  }
}

export function readerSessionRevision(): string {
  if (revisionStorageStale) return revisionInMemory
  try {
    const value = localStorage.getItem(readerSessionKey) ?? ''
    revisionInMemory = value
    return value
  } catch { return revisionInMemory }
}

export function pendingReaderLogout(): string {
  if (logoutStorageStale) return logoutInMemory
  try {
    const value = localStorage.getItem(pendingReaderLogoutKey) ?? ''
    logoutInMemory = value
    return value
  } catch { return logoutInMemory }
}

function transitionID(kind: 'login' | 'logout' | 'expired') {
  const random = crypto.getRandomValues(new Uint32Array(2)).join('-')
  return `${kind}:${Date.now()}:${random}`
}

function publish(revision: string) {
  revisionInMemory = revision
  revisionStorageStale = !setSessionStorageValue(readerSessionKey, revision)
}

export function announceReaderLogin() {
  clearReaderLogout()
  const revision = transitionID('login')
  publish(revision)
  return revision
}

export function beginReaderLogout() {
  const revision = transitionID('logout')
  logoutInMemory = revision
  logoutStorageStale = !setSessionStorageValue(pendingReaderLogoutKey, revision)
  publish(revision)
  return revision
}

export function clearReaderLogout(expected?: string) {
  if (expected !== undefined && pendingReaderLogout() !== expected) return
  logoutInMemory = ''
  logoutStorageStale = !setSessionStorageValue(pendingReaderLogoutKey, null)
}

export function announceReaderExpiry(expected: string) {
  if (readerSessionRevision() === expected) publish(transitionID('expired'))
}
