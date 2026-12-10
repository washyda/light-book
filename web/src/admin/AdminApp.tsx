import { useCallback, useEffect, useRef, useState } from 'react'
import { APIError, errorText, request } from '@/api'
import { AdminAccess, adminSignoutKey } from './AdminAccess'
import type { AdminSession } from './AdminAccess'
import AdminDashboard from './AdminDashboard'
import './admin.css'
import './sources/source-health.css'

export default function AdminApp() {
  const [session, setSession] = useState<AdminSession>({ kind: 'checking' })
  const [check, setCheck] = useState(0)
  const authEpoch = useRef(0)
  const sessionEnded = useCallback((expired: boolean) => {
    authEpoch.current++
    setSession({ kind: 'signedOut', expired })
  }, [])

  useEffect(() => {
    try { sessionStorage.removeItem('lightbook.adminToken') } catch { /* Browser storage may be unavailable. */ }
  }, [])

  useEffect(() => {
    function otherTab(event: StorageEvent) {
      if (event.key === adminSignoutKey) sessionEnded(false)
    }
    function pageHidden(event: PageTransitionEvent) {
      if (!event.persisted) return
      authEpoch.current++
      setSession({ kind: 'checking' })
    }
    function restored(event: PageTransitionEvent) {
      if (event.persisted) setCheck(v => v + 1)
    }
    window.addEventListener('storage', otherTab)
    window.addEventListener('pagehide', pageHidden)
    window.addEventListener('pageshow', restored)
    return () => {
      window.removeEventListener('storage', otherTab)
      window.removeEventListener('pagehide', pageHidden)
      window.removeEventListener('pageshow', restored)
    }
  }, [sessionEnded])

  useEffect(() => {
    const abort = new AbortController()
    const epoch = authEpoch.current
    const current = () => !abort.signal.aborted && authEpoch.current === epoch
    request('/admin/session', { signal: abort.signal })
      .then(() => { if (current()) setSession({ kind: 'ready' }) })
      .catch(err => {
        if (!current()) return
        if (err instanceof APIError && err.status === 401) sessionEnded(false)
        else if (err instanceof APIError && err.code === 'admin_not_configured') setSession({ kind: 'unconfigured' })
        else setSession({ kind: 'unavailable', error: errorText(err) })
      })
    return () => abort.abort()
  }, [check, sessionEnded])

  useEffect(() => {
    if (session.kind !== 'ready') return
    const abort = new AbortController()
    function revalidate() {
      request('/admin/session', { signal: abort.signal }).catch(err => {
        if (abort.signal.aborted || !(err instanceof APIError)) return
        if (err.status === 401) sessionEnded(true)
        if (err.code === 'admin_not_configured') setSession({ kind: 'unconfigured' })
      })
    }
    window.addEventListener('focus', revalidate)
    window.addEventListener('pageshow', revalidate)
    return () => {
      window.removeEventListener('focus', revalidate)
      window.removeEventListener('pageshow', revalidate)
      abort.abort()
    }
  }, [session.kind, sessionEnded])

  return session.kind === 'ready'
    ? <AdminDashboard sessionEnded={sessionEnded} />
    : <AdminAccess session={session} onLogin={() => { authEpoch.current++; setSession({ kind: 'ready' }) }}
      retry={() => { setSession({ kind: 'checking' }); setCheck(v => v + 1) }} />
}
