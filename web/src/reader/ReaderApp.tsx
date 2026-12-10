import { Spinner } from '@/components/ui/spinner'
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { toast } from '@/components/ui/toast'
import {
  CloudDownload, Smartphone,
  LogOut, RefreshCw, Settings, UserRound, WifiOff,
} from 'lucide-react'
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { APIError, NetworkUnavailable, appRoot, errorText, isAbortError, request } from '@/api'
import { clearOffline, clearOtherOfflineAccounts, getOfflineGrant, getOfflineOwner, offlineCatalog, rememberOfflineUser } from './offline/offlineStore'
import { announceReaderExpiry, announceReaderLogin, beginReaderLogout, clearReaderLogout, pendingReaderLogout, pendingReaderLogoutKey, readerSessionKey, readerSessionRevision, syncReaderSessionFromStorage } from './session/readerSession'
import { syncReaderProgress } from './progressSync'
import { isRetryableReaderError, retryReaderRequest } from './retryReaderRequest'
import { useBookDownloads } from './offline/bookDownloads'
import { applyUpdate, promptInstall, usePwa } from '@/pwa'
import type { Account } from '@/account'
import { compareReadTime, sameBookVersion } from './models'
import type { ReaderIdentity, ShelfBook } from './models'
import Discover from './browse/Discover'
import { ReaderTabs, followLocally } from './shell/ReaderTabs'
import { getBrowseOrigin, getReaderOrigin, getReaderStartChapter, readerBackLabels, readerPaths, resolveReaderRoute } from './shell/readerRoutes'
import { isReaderAuthDenied } from './session/readerApiAuth'
import ReaderSignIn from './session/ReaderSignIn'
import { LightBookMark } from '@/LightBookMark'
import Shelf from './browse/Shelf'
import ReaderHome from './browse/ReaderHome'
import { useDocumentCanvas } from '@/documentCanvas'
import './shell/readerBase.css'
import './offline/downloads.css'
import './shell/readerShell.css'
import './shell/readerShellDark.css'

const loadReaderView = () => import('./reading/ReaderView')
const ReaderView = lazy(loadReaderView)
const loadBookDetailView = () => import('./browse/BookDetailView')
const BookDetailView = lazy(loadBookDetailView)
const ImportBookDialog = lazy(() => import('./browse/ImportBookDialog'))
const DownloadsModal = lazy(() => import('./offline/DownloadsModal'))
let readerViewPreloaded = false
function preloadReaderView() {
  if (readerViewPreloaded) return
  readerViewPreloaded = true
  void loadReaderView().catch(() => { readerViewPreloaded = false })
}
let detailViewPreloaded = false
function preloadDetailView() {
  if (detailViewPreloaded) return
  detailViewPreloaded = true
  void loadBookDetailView().catch(() => { detailViewPreloaded = false })
}

const paths = readerPaths(appRoot)
const { home: homePath, shelf: shelfPath, search: searchPath, book: bookPath, read: readPath } = paths
const getRoute = () => resolveReaderRoute(location, paths)
const darkScheme = matchMedia('(prefers-color-scheme: dark)')
const subscribeScheme = (notify: () => void) => {
  darkScheme.addEventListener('change', notify)
  return () => darkScheme.removeEventListener('change', notify)
}
const darkSchemeSnapshot = () => darkScheme.matches
type ReaderSession = { user: ReaderIdentity; revision: string }

function Mark() {
  return <span className="inline-flex items-center gap-2.5" aria-label="LightBook 轻阅">
    <LightBookMark />
    <span className="reader-brand">LightBook</span>
  </span>
}

export default function ReaderApp() {
  const [session, setSession] = useState<ReaderSession | null>(null)
  const user = session?.user ?? null
  const [checking, setChecking] = useState(true)
  const [offline, setOffline] = useState(false)
  const [route, setRoute] = useState(getRoute)
  const dark = useSyncExternalStore(subscribeScheme, darkSchemeSnapshot)
  const shellCanvas = useDocumentCanvas<HTMLDivElement>(!checking && user && route.section !== 'read' ? String(dark) : 'inactive')
  const [searchSeed, setSearchSeed] = useState(() => route.section === 'search' ? route.query : undefined)
  const [searchSubmission, setSearchSubmission] = useState(0)
  const [books, setBooks] = useState<ShelfBook[]>([])
  const [loading, setLoading] = useState(false)
  const [shelfError, setShelfError] = useState('')
  const hasShelfBooks = books.length > 0
  useEffect(() => { if (shelfError && hasShelfBooks) toast.warning('书架未能刷新', { description: shelfError }) }, [shelfError, hasShelfBooks])
  const [upload, setUpload] = useState(false)
  const [deleteBook, setDeleteBook] = useState<ShelfBook | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [installHelp, setInstallHelp] = useState(false)
  const [downloadsOpen, setDownloadsOpen] = useState(() => location.hash === '#downloads')
  const [downloadsMounted, setDownloadsMounted] = useState(() => location.hash === '#downloads')
  const { installed, updateReady } = usePwa()
  const stopDownloads = useRef<() => void>(() => {})
  const shelfRequest = useRef<AbortController | null>(null)
  const sessionRequest = useRef<AbortController | null>(null)
  const progressReplay = useRef<AbortController | null>(null)
  const deleteRequest = useRef<AbortController | null>(null)
  const pendingLogoutPromise = useRef<Promise<void> | null>(null)
  const cleanedForUser = useRef<string | null>(null)
  const currentSession = useRef<ReaderSession | null>(null)
  const booksRef = useRef<ShelfBook[]>(books)
  const routeRef = useRef(route)
  const signingOut = useRef(false)
  const signingIn = useRef(false)
  const deletingRef = useRef(false)
  const [logoutBusy, setLogoutBusy] = useState(false)

  useLayoutEffect(() => {
    booksRef.current = books
    routeRef.current = route
  }, [books, route])

  const syncRoute = useCallback(() => {
    const next = getRoute()
    if (next.section === 'search' && next.query) setSearchSeed(next.query)
    setRoute(next)
  }, [])

  const go = useCallback((path: string) => {
    if (location.pathname + location.search + location.hash !== path) history.pushState(null, '', path)
    syncRoute()
  }, [syncRoute])

  const routeBookId = route.section === 'book' || route.section === 'read' ? route.id : ''
  useLayoutEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
  }, [route.section, routeBookId])

  const abortSessionCheck = useCallback(() => {
    sessionRequest.current?.abort()
    sessionRequest.current = null
  }, [])

  const abortProgressReplay = useCallback(() => {
    progressReplay.current?.abort()
    progressReplay.current = null
  }, [])

  const lock = useCallback(() => {
    abortSessionCheck()
    abortProgressReplay()
    stopDownloads.current()
    shelfRequest.current?.abort()
    deleteRequest.current?.abort()
    deleteRequest.current = null
    cleanedForUser.current = null
    currentSession.current = null
    setSearchSeed(undefined)
    setSession(null); setChecking(false); setBooks([]); setOffline(false); setUpload(false); setDeleteBook(null); setDownloadsOpen(false)
  }, [abortProgressReplay, abortSessionCheck])

  const publishUser = useCallback((confirmed: ReaderIdentity, revision: string, local: boolean) => {
    const current = currentSession.current
    if (current && (current.revision !== revision || current.user.id !== confirmed.id)) lock()
    if (!current || current.revision !== revision || current.user.id !== confirmed.id || current.user.displayName !== confirmed.displayName) {
      const next = { user: { id: confirmed.id, displayName: confirmed.displayName }, revision }
      currentSession.current = next
      setSession(next)
    }
    setOffline(local)
  }, [lock])

  const revoke = useCallback((revision: string, uid?: string) => {
    if (revision !== readerSessionRevision()) return
    if (uid) announceReaderExpiry(revision)
    lock()
    if (uid) void clearOffline(uid).catch(() => {})
  }, [lock])
  const activeID = session?.user.id
  const activeRevision = session?.revision
  const expire = useCallback(() => {
    if (activeRevision !== undefined && currentSession.current?.user.id === activeID) revoke(activeRevision, activeID)
  }, [activeID, activeRevision, revoke])
  const downloads = useBookDownloads(user, offline, expire)
  useEffect(() => { stopDownloads.current = downloads.cancelAll }, [downloads.cancelAll])

  const applyOffline = useCallback(() => {
    const grant = getOfflineGrant()
    if (!grant) { lock(); return }
    publishUser(grant.user, grant.revision ?? '', true)
    setChecking(false)
  }, [lock, publishUser])

  const latestLoadShelf = useRef<() => Promise<void>>(async () => {})
  const replayPendingProgress = useCallback((uid: string, revision: string) => {
    abortProgressReplay()
    const controller = new AbortController()
    progressReplay.current = controller
    const { signal } = controller
    const active = () => !signal.aborted && readerSessionRevision() === revision
    void (async () => {
      let synced = false
      try {
        const cached = await offlineCatalog(uid).catch(() => null)
        if (!cached) return
        for (const id of Object.keys(cached.pending)) {
          if (!active()) return
          try {
            await syncReaderProgress({ uid, id, revision, signal })
            if (active()) synced = true
          } catch (err) {
            if (!active()) return
            if (isReaderAuthDenied(err)) { revoke(revision, uid); return }
          }
        }
        if (synced && active() && routeRef.current.section !== 'read') {
          void latestLoadShelf.current()
        }
      } finally {
        if (progressReplay.current === controller) progressReplay.current = null
      }
    })()
  }, [abortProgressReplay, revoke])

  const identify = useCallback(async () => {
    if (sessionRequest.current || signingOut.current || signingIn.current) return
    const controller = new AbortController()
    sessionRequest.current = controller
    const { signal } = controller
    const revision = readerSessionRevision()
    const valid = () => !signal.aborted && readerSessionRevision() === revision
    try {
      const queuedLogout = pendingReaderLogout()
      if (queuedLogout) {
        setLogoutBusy(true)
        const replay = (async () => {
          try { await request('/auth/logout', { method: 'POST', signal }) }
          catch (error) { if (!isReaderAuthDenied(error)) throw error }
          if (valid()) { clearReaderLogout(queuedLogout); lock() }
        })()
        pendingLogoutPromise.current = replay
        try {
          await replay
        } finally {
          if (pendingLogoutPromise.current === replay) pendingLogoutPromise.current = null
          if (!signingOut.current) setLogoutBusy(false)
        }
        return
      }
      const signed = await request<Account>('/auth/session', { signal })
      if (!valid()) return
      if (typeof signed?.id !== 'string' || typeof signed.displayName !== 'string' || signed.enabled !== true) throw new Error('无法验证当前会话。')
      const remembered = getOfflineOwner()
      if (cleanedForUser.current !== signed.id || (remembered && remembered !== signed.id)) {
        await clearOtherOfflineAccounts(signed.id)
          .then(() => { cleanedForUser.current = signed.id })
          .catch(() => {})
      }
      if (!valid()) return
      rememberOfflineUser(signed, revision)
      publishUser(signed, revision, false)
      if (remembered === signed.id) replayPendingProgress(signed.id, revision)
    } catch (err) {
      if (!valid()) return
      if (isReaderAuthDenied(err)) revoke(revision, currentSession.current?.user.id ?? getOfflineOwner())
      else if (err instanceof NetworkUnavailable && !navigator.onLine) applyOffline()
      else if (err instanceof NetworkUnavailable || err instanceof APIError && err.status >= 500) {
        if (!currentSession.current) applyOffline()
      } else if (!currentSession.current) lock()
    } finally {
      if (sessionRequest.current === controller) sessionRequest.current = null
      if (valid()) setChecking(false)
    }
  }, [applyOffline, lock, publishUser, replayPendingProgress, revoke])

  useEffect(() => {
    void identify()
    const reconnect = () => { void identify() }
    const disconnect = () => { abortSessionCheck(); abortProgressReplay(); applyOffline() }
    const checkVisible = () => { if (document.visibilityState === 'visible') void identify() }
    const freezePage = (event: PageTransitionEvent) => { if (event.persisted) lock() }
    const restorePage = (event: PageTransitionEvent) => {
      if (!event.persisted) return
      lock()
      void identify()
    }
    const otherTab = (event: StorageEvent) => {
      if (event.key !== readerSessionKey && event.key !== pendingReaderLogoutKey && event.key !== null) return
      syncReaderSessionFromStorage(event.key)
      if (event.key === pendingReaderLogoutKey) return
      const revision = readerSessionRevision()
      if (currentSession.current?.revision === revision) return
      lock()
      if (revision.startsWith('login:')) {
        setChecking(true)
        void identify()
      }
    }
    const pop = () => {
      syncRoute()
      const showDownloads = location.hash === '#downloads'
      setDownloadsOpen(showDownloads)
      if (showDownloads) setDownloadsMounted(true)
    }
    addEventListener('online', reconnect); addEventListener('offline', disconnect)
    addEventListener('pagehide', freezePage); addEventListener('pageshow', restorePage); addEventListener('storage', otherTab)
    document.addEventListener('visibilitychange', checkVisible)
    addEventListener('popstate', pop); addEventListener('hashchange', pop)
    return () => {
      abortSessionCheck()
      abortProgressReplay()
      deleteRequest.current?.abort()
      deleteRequest.current = null
      removeEventListener('online', reconnect); removeEventListener('offline', disconnect)
      removeEventListener('pagehide', freezePage); removeEventListener('pageshow', restorePage); removeEventListener('storage', otherTab)
      document.removeEventListener('visibilitychange', checkVisible)
      removeEventListener('popstate', pop); removeEventListener('hashchange', pop)
      shelfRequest.current?.abort()
    }
  }, [abortProgressReplay, abortSessionCheck, applyOffline, identify, lock, syncRoute])

  useEffect(() => {
    if (!offline || !user) return
    const grant = getOfflineGrant()
    if (!grant || grant.user.id !== user.id) { lock(); return }
    const timer = window.setTimeout(lock, Math.max(0, grant.expires - Date.now()))
    return () => window.clearTimeout(timer)
  }, [lock, offline, user])

  const loadShelf = useCallback(async () => {
    if (!user) return
    shelfRequest.current?.abort()
    const controller = new AbortController()
    shelfRequest.current = controller
    setLoading(true); setShelfError('')
    const loadCachedShelf = async () => {
      const result = await offlineCatalog(user.id, true)
      if (controller.signal.aborted || getOfflineGrant()?.user.id !== user.id) return
      const cached = Object.values(result.books).map(v => v.book)
        .sort((a, b) => compareReadTime(b.readAt ?? b.addedAt, a.readAt ?? a.addedAt))
      setBooks(current => offline || !current.length ? cached : current)
    }
    try {
      if (offline) {
        await loadCachedShelf()
      } else {
        let triedCache = false
        const result = await retryReaderRequest(async signal => {
          try {
            return await request<ShelfBook[]>('/reader/books', { signal })
          } catch (err) {
            if (!triedCache && !controller.signal.aborted && (signal.aborted || isRetryableReaderError(err))) {
              triedCache = true
              await loadCachedShelf().catch(() => {})
            }
            throw err
          }
        }, controller.signal)
        if (!controller.signal.aborted) {
          let merged = result
          if (getOfflineGrant()?.user.id === user.id) {
            const local = await offlineCatalog(user.id, true).catch(() => null)
            if (controller.signal.aborted) return
            if (local && Object.keys(local.pending).length > 0) {
              merged = result.map(book => {
                const pending = local.pending[book.id]
                if (!pending) return book
                const cachedBook = local.books[book.id]?.book
                if (cachedBook ? !sameBookVersion(book, cachedBook) : (book.format === '在线' && (book.sourceRevision ?? 0) !== (pending.sourceRevision ?? 0))) {
                  return book
                }
                const localReadAt = cachedBook?.readAt
                const readAt = localReadAt && (!book.readAt || localReadAt > book.readAt) ? localReadAt : book.readAt
                return { ...book, progress: pending, ...(readAt ? { readAt } : {}) }
              }).sort((a, b) => compareReadTime(b.readAt ?? b.addedAt, a.readAt ?? a.addedAt))
            }
          }
          setBooks(merged)
        }
      }
    } catch (err) {
      if (controller.signal.aborted) return
      if (isReaderAuthDenied(err)) expire()
      else setShelfError(errorText(err))
    } finally { if (!controller.signal.aborted) setLoading(false) }
  }, [user, offline, expire])

  useLayoutEffect(() => { latestLoadShelf.current = loadShelf }, [loadShelf])
  const offlineCount = offline ? Object.keys(downloads.items).length : 0
  const browsing = route.section !== 'read'
  useEffect(() => {
    if (browsing) void loadShelf()
    return () => shelfRequest.current?.abort()
  }, [browsing, loadShelf, offlineCount])

  async function login(signed: Account) {
    const revision = announceReaderLogin()
    abortSessionCheck()
    const prior = getOfflineOwner()
    if (cleanedForUser.current !== signed.id || (prior && prior !== signed.id)) {
      await clearOtherOfflineAccounts(signed.id)
        .then(() => { cleanedForUser.current = signed.id })
        .catch(() => {})
    }
    if (readerSessionRevision() !== revision) return
    rememberOfflineUser(signed, revision)
    publishUser(signed, revision, false)
    if (prior === signed.id) replayPendingProgress(signed.id, revision)
    if (location.hash === '#downloads') openDownloads()
  }
  async function signIn(username: string, password: string) {
    signingIn.current = true
    try {
      while (pendingLogoutPromise.current) {
        await pendingLogoutPromise.current.catch(() => {})
      }
      abortSessionCheck()
      const signed = await request<Account>('/auth/login', {
        method: 'POST',
        json: JSON.stringify({ username, password }),
      })
      await login(signed)
    } finally {
      signingIn.current = false
    }
  }
  async function logout() {
    if (signingOut.current) return
    signingOut.current = true
    setLogoutBusy(!offline)
    const queuedLogout = beginReaderLogout()
    lock()
    go(homePath)
    const cleared = clearOffline(user?.id).catch(() => {})
    const serverLogout = !offline ? (async () => {
      try { await request('/auth/logout', { method: 'POST' }) }
      catch (error) { if (!isReaderAuthDenied(error)) throw error }
      clearReaderLogout(queuedLogout)
    })() : null
    if (serverLogout) pendingLogoutPromise.current = serverLogout
    try {
      if (serverLogout) await serverLogout
    } catch {
      toast.warning('已退出当前设备', { description: '恢复连接后会结束服务器会话。' })
    } finally {
      if (serverLogout && pendingLogoutPromise.current === serverLogout) pendingLogoutPromise.current = null
      await cleared
      signingOut.current = false
      setLogoutBusy(false)
    }
  }
  const open = useCallback((b: ShelfBook, chapter?: number) => {
    const path = readPath + b.id
    const targetChapter = chapter !== undefined && Number.isInteger(chapter) && chapter >= 0 ? chapter : undefined
    if (location.pathname === path && !location.hash && targetChapter === undefined) return
    const origin = routeRef.current.section === 'read' ? getReaderOrigin(history.state) : routeRef.current.section
    const state = {
      ...(origin ? { lightBookOrigin: origin } : {}),
      ...(targetChapter !== undefined ? { lightBookChapter: targetChapter } : {}),
    }
    if (routeRef.current.section === 'read') history.replaceState(state, '', path)
    else history.pushState(state, '', path)
    syncRoute()
  }, [syncRoute])
  const openDetail = useCallback((b: ShelfBook) => {
    const path = bookPath + b.id
    if (location.pathname === path && !location.hash) return
    const current = routeRef.current.section
    const origin = current === 'book' || current === 'read' ? getBrowseOrigin(history.state) ?? 'shelf' : current
    if (current === 'book') history.replaceState({ lightBookOrigin: origin }, '', path)
    else history.pushState({ lightBookOrigin: origin }, '', path)
    syncRoute()
  }, [syncRoute])
  const backFromDetail = useCallback(() => {
    if (getBrowseOrigin(history.state)) history.back()
    else {
      history.replaceState(null, '', shelfPath)
      syncRoute()
    }
  }, [syncRoute])
  const backFromReader = useCallback(() => {
    if (getReaderOrigin(history.state)) history.back()
    else {
      history.replaceState(null, '', shelfPath)
      syncRoute()
    }
  }, [syncRoute])
  const openDownloads = useCallback(() => {
    setDownloadsMounted(true)
    setDownloadsOpen(true)
  }, [])
  const closeDownloads = useCallback(() => {
    setDownloadsOpen(false)
    if (location.hash === '#downloads') history.replaceState(null, '', shelfPath)
  }, [])
  const discover = useCallback((keyword?: string) => {
    if (keyword) setSearchSubmission(sequence => sequence + 1)
    go(searchPath + (keyword ? '?' + new URLSearchParams({ q: keyword }) : ''))
  }, [go])
  const openUpload = useCallback(() => setUpload(true), [])
  const retryShelf = useCallback(() => { void loadShelf() }, [loadShelf])
  const added = useCallback((book: ShelfBook) => {
    setUpload(false)
    toast.success('已加入书架', { description: book.title })
    go(shelfPath)
    void loadShelf()
  }, [go, loadShelf])
  const syncShelfBook = useCallback((book: ShelfBook) => {
    setBooks(previous => [book, ...previous.filter(item => item.id !== book.id)]
      .sort((a, b) => compareReadTime(b.readAt ?? b.addedAt, a.readAt ?? a.addedAt)))
    void loadShelf()
  }, [loadShelf])
  const addedOnline = useCallback((book: ShelfBook) => {
    const existed = booksRef.current.some(item => item.id === book.id)
    setBooks(previous => [book, ...previous.filter(item => item.id !== book.id)]
      .sort((a, b) => compareReadTime(b.readAt ?? b.addedAt, a.readAt ?? a.addedAt)))
    toast.success(existed ? '已同步书源' : '已加入书架', { description: book.title })
    void loadShelf()
  }, [loadShelf])
  const openOfflineBook = useCallback((book: ShelfBook) => {
    closeDownloads()
    open(book)
  }, [closeDownloads, open])
  async function remove() {
    const target = deleteBook
    const sessionSnapshot = currentSession.current
    if (!target || !sessionSnapshot || deletingRef.current) return
    const targetRevision = sessionSnapshot.revision
    const targetUserId = sessionSnapshot.user.id
    const controller = new AbortController()
    deleteRequest.current?.abort()
    deleteRequest.current = controller
    deletingRef.current = true
    setDeleting(true)
    const isCurrent = () => !controller.signal.aborted &&
      currentSession.current?.revision === targetRevision &&
      currentSession.current?.user.id === targetUserId
    try {
      if (!offline) {
        await request('/reader/books/' + encodeURIComponent(target.id), { method: 'DELETE', signal: controller.signal })
        if (!isCurrent()) return
        await downloads.remove(target.id).catch(err => {
          if (isCurrent()) toast.warning('已移出书架，离线副本未删除', { description: errorText(err) })
        })
      } else {
        await downloads.remove(target.id)
      }
      if (!isCurrent()) return
      setDeleteBook(null)
      if (routeRef.current.section === 'book' && routeRef.current.id === target.id) {
        history.replaceState(null, '', shelfPath)
        syncRoute()
      }
      void loadShelf()
    } catch (err) {
      if (!isCurrent() || isAbortError(err)) return
      if (isReaderAuthDenied(err)) expire()
      else toast.error('无法移除书籍', { description: errorText(err) })
    } finally {
      if (deleteRequest.current === controller) deleteRequest.current = null
      deletingRef.current = false
      setDeleting(false)
    }
  }
  async function install() {
    if (await promptInstall() === 'unavailable') setInstallHelp(true)
  }

  const helperModal = <Dialog open={installHelp} onOpenChange={setInstallHelp}>
    <DialogContent>
      <DialogHeader>
        <DialogTitle className="flex items-center gap-2"><Smartphone className="size-5 text-primary" />安装 LightBook</DialogTitle>
        <DialogDescription>将书架添加到桌面或主屏幕。</DialogDescription>
      </DialogHeader>
      <div className="space-y-3 text-sm text-muted-foreground">
        <p>iPhone 或 iPad 上，在 Safari 点「分享」→「添加到主屏幕」。Android 或电脑上，在支持的浏览器菜单中选择「安装应用」。</p>
        <p>安装选项需要 HTTPS 或 localhost。离线前，可以从书架下载整本，也可以在阅读器里只存想看的章节。</p>
      </div>
      <DialogFooter><Button variant="secondary" onClick={() => setInstallHelp(false)}>知道了</Button></DialogFooter>
    </DialogContent>
  </Dialog>

  if (checking) return <div className="reader-splash grid place-items-center"><div className="flex flex-col items-center gap-4"><Mark /><Spinner className="size-5 text-primary" role="status" aria-label="正在加载轻阅" /></div></div>
  if (!user) return <><ReaderSignIn mark={<Mark />} signIn={signIn} disabled={logoutBusy} dark={dark} install={installed ? undefined : () => { void install() }} />{helperModal}</>
  const accountKey = JSON.stringify([user.id, session?.revision ?? ''])
  const offlineModal = downloadsMounted && <Suspense fallback={null}>
    <DownloadsModal key={accountKey} opened={downloadsOpen} onClose={closeDownloads} downloads={downloads} openBook={openOfflineBook} offline={offline} />
  </Suspense>
  if (route.section === 'read') return <>
    <Suspense fallback={<div className="reader-splash grid place-items-center"><Spinner className="size-5 text-primary" role="status" aria-label="正在打开阅读器" /></div>}>
      <ReaderView key={JSON.stringify([route.id, user.id, session?.revision])} id={route.id} initialChapter={getReaderStartChapter(history.state)} user={user} offline={offline} systemPalette={dark ? 'dark' : 'light'} back={backFromReader} backLabel={readerBackLabels[getReaderOrigin(history.state) ?? 'shelf']} expired={expire} downloads={downloads} downloadsOpen={downloadsOpen} openDownloads={openDownloads} />
    </Suspense>
    {offlineModal}
  </>
  const activeTab = route.section === 'book' ? getBrowseOrigin(history.state) ?? 'shelf' : route.section
  const detailSummary = route.section === 'book' ? books.find(item => item.id === route.id) : undefined
  const discoverQuery = searchSeed ?? (route.section === 'search' ? route.query : undefined)

  return <div ref={shellCanvas} className="reader-shell" data-shell-theme={dark ? 'dark' : 'light'}>
    <header className="reader-header">
      <div className="reader-header-inner">
        <a className="reader-brand-link" href={homePath} onClick={event => followLocally(event, () => go(homePath))}><Mark /></a>
        <ReaderTabs section={activeTab} inSubpage={route.section === 'book'} go={go} paths={paths} />
        <div className="reader-header-actions flex items-center gap-2">
          {offline && <Badge className="hidden sm:inline-flex" variant="secondary"><WifiOff />离线</Badge>}
          <Tooltip>
            <TooltipTrigger asChild><Button size="icon" variant="ghost" className="reader-offline-button" aria-label="离线下载" onClick={openDownloads}>
              <CloudDownload className="size-5" />{downloads.busy && <span className="reader-download-dot" aria-hidden="true" />}
            </Button></TooltipTrigger>
            <TooltipContent>离线下载</TooltipContent>
          </Tooltip>
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button size="icon" variant="ghost" className="reader-profile-button" aria-label="账号菜单"><UserRound className="size-5" aria-hidden="true" /></Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-44">
              <DropdownMenuLabel>{user.displayName}</DropdownMenuLabel>
              {!installed && <DropdownMenuItem onSelect={() => { void install() }}><Smartphone />安装应用</DropdownMenuItem>}
              <DropdownMenuItem asChild><a href={homePath + 'admin'}><Settings />管理控制台</a></DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onSelect={() => { void logout() }}><LogOut />退出登录</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
    </header>
    <main className="reader-main">
      {updateReady && <div className="reader-update flex items-center justify-center gap-2.5">
        <p className="text-sm">{downloads.busy ? '下载结束后可以更新应用' : '轻阅有新版本可用'}</p><Button variant="secondary" size="sm" disabled={downloads.busy} onClick={() => { void applyUpdate() }}><RefreshCw />刷新应用</Button>
      </div>}
      <div className="reader-tab-stage">
        <div className="reader-tab-content" hidden={route.section !== 'home'} inert={route.section !== 'home'}>
          <ReaderHome key={accountKey} books={books} offline={offline} open={open} openDetail={openDetail} discover={discover} onReadIntent={preloadReaderView} onDetailIntent={preloadDetailView} />
        </div>
        <div className="reader-tab-content" hidden={route.section !== 'shelf'} inert={route.section !== 'shelf'}>
          <Shelf key={accountKey} books={books} loading={loading} offline={offline} error={shelfError} retry={retryShelf}
            open={open} openDetail={openDetail} upload={openUpload} discover={discover} selectDelete={setDeleteBook} downloads={downloads} openDownloads={openDownloads} onReadIntent={preloadReaderView} onDetailIntent={preloadDetailView} />
        </div>
        <div className="reader-tab-content" hidden={route.section !== 'search'} inert={route.section !== 'search'}>
          <Discover books={books} key={JSON.stringify([user.id, session?.revision ?? '', discoverQuery, searchSubmission])} initialQuery={discoverQuery} offline={offline}
            add={addedOnline} openDetail={openDetail} expired={expire} />
        </div>
        {route.section === 'book' && <div className="reader-tab-content">
          <Suspense fallback={<div className="reader-workspace grid place-items-center py-20"><Spinner className="size-5 text-primary" role="status" aria-label="正在加载书籍详情" /></div>}>
            <BookDetailView key={JSON.stringify([route.id, user.id, session?.revision ?? ''])} id={route.id} summary={detailSummary}
              user={user} offline={offline} dark={dark} back={backFromDetail} backLabel={readerBackLabels[getBrowseOrigin(history.state) ?? 'shelf']}
              read={open} onBookUpdated={syncShelfBook} selectDelete={setDeleteBook} downloads={downloads} openDownloads={openDownloads}
              expired={expire} onReadIntent={preloadReaderView} />
          </Suspense>
        </div>}
      </div>
    </main>
    {upload && <Suspense fallback={null}><ImportBookDialog close={() => setUpload(false)} complete={added} expired={expire} /></Suspense>}
    {deleteBook && <AlertDialog open onOpenChange={value => { if (!value && !deleting) setDeleteBook(null) }}>
      <AlertDialogContent onEscapeKeyDown={e => { if (deleting) e.preventDefault() }}>
        <AlertDialogHeader>
          <AlertDialogTitle>{offline ? '移除离线副本' : '从书架移除'}</AlertDialogTitle>
          <AlertDialogDescription>{offline ? '移除后仍可在联网时阅读' : '这会删除该书的书架记录和阅读进度'}，确定移除「{deleteBook.title}」？</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter><AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel><AlertDialogAction variant="destructive" disabled={deleting} aria-busy={deleting} onClick={e => { e.preventDefault(); void remove() }}>{deleting && <Spinner aria-hidden="true" />}确认移除</AlertDialogAction></AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>}
    {helperModal}
    {offlineModal}
  </div>
}
