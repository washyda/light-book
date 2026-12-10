import { Spinner } from '@/components/ui/spinner'
import { ResultError } from '@/components/ResultError'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Progress as ProgressBar } from '@/components/ui/progress'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { toast } from '@/components/ui/toast'
import {
  ArrowLeftRight, SlidersHorizontal, Book, Check, ChevronLeft, ChevronRight, CloudDownload,
  Download, Menu,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { lazy, Suspense, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import type { ComponentProps, CSSProperties, TouchEvent } from 'react'
import { APIError, errorText } from '@/api'
import { cleanChapter, originalChapter } from './purification/cleanChapter'
import { fetchReaderChapter, loadChapterContent, openReaderBook } from './chapterContent'
import { saveLocalReaderProgress, syncReaderProgress } from '../progressSync'
import { getReaderOrigin } from '../shell/readerRoutes'
import { readerSessionRevision } from '../session/readerSession'
import { ChapterReadAhead } from './chapterReadAhead'
import { useDocumentCanvas } from '@/documentCanvas'
import { getOfflineGrant, saveOfflineChapter, saveRecentChapter } from '../offline/offlineStore'
import type { BookDownloads } from '../offline/bookDownloads'
import { chapterMatches, sameBookVersion } from '../models'
import type { BookDetail, Chapter, Progress, ReaderIdentity } from '../models'
import { refreshBookCatalog, switchBookEdition } from './streamBookSources'
import PagedChapter from './PagedChapter'
import type { PagedChapterHandle, PagedEntry, PageLayoutCache } from './PagedChapter'
import ContinuousReader from './ContinuousReader'
import type { ContinuousAnchor, ContinuousReaderHandle, ContinuousProgress } from './ContinuousReader'
import ReaderPanelBack from './ReaderPanelBack'
import { ReaderPhoneChrome, ReaderTapGuide } from './ReaderPhoneChrome'
import { hasSeenTapGuide, isReaderControl, readerTapZone, rememberTapGuide } from './readerTap'
import { loadReaderPreferences, readingFontFamilies, resolveReadingPalette, saveReaderPreferences } from './readerPreferences'
import type { ReaderPreferences, SystemReadingPalette } from './readerPreferences'
import './readerLayout.css'
import './readerChrome.css'
import './readerDesktop.css'

const BookSourceDialog = lazy(() => import('./BookSourceDialog'))
const ReaderContents = lazy(() => import('./ReaderContents'))
const ReaderSettings = lazy(() => import('./ReaderSettings'))

let serifFontLoaded = false
function ensureSerifFont() {
  if (serifFontLoaded) return
  serifFontLoaded = true
  void import('@fontsource-variable/noto-serif-sc').catch(() => { serifFontLoaded = false })
}

const phoneSize = matchMedia('(max-width: 42em)')
const mouseInput = matchMedia('(hover: hover) and (pointer: fine)')
function readerLayout() {
  if (mouseInput.matches) return 'desktop'
  return phoneSize.matches ? 'phone' : 'tablet'
}
function subscribeReaderLayout(change: () => void) {
  const queries = [phoneSize, mouseInput]
  for (const query of queries) query.addEventListener('change', change)
  return () => { for (const query of queries) query.removeEventListener('change', change) }
}

const noCachedChapters: number[] = []
const noPages = { count: 0, index: 0 }

function typographyKey(p: ReaderPreferences) {
  return [p.font, p.size, p.spacing, p.letterSpacing, p.paragraphGap, p.width, p.margin, p.indent].join(':')
}

function readingFraction(position: number) {
  return Math.min(1, Math.max(0, position))
}

function PhoneReaderAction({ icon: Icon, children, next, ...props }: ComponentProps<typeof Button> & {
  icon: LucideIcon; next?: boolean
}) {
  return <Button variant="ghost" {...props}>
    <Icon aria-hidden="true" />
    <span className="reading-phone-action-label">{children}</span>
    {next && <ChevronRight className="reading-phone-action-next" aria-hidden="true" />}
  </Button>
}

export default function ReaderView({ id, initialChapter, user, offline, systemPalette, back, backLabel = '返回书架', expired, downloads, downloadsOpen, openDownloads }: {
  id: string; initialChapter?: number; user: ReaderIdentity; offline: boolean; systemPalette: SystemReadingPalette; back: () => void; backLabel?: string; expired: () => void
  downloads: BookDownloads; downloadsOpen: boolean; openDownloads: () => void
}) {
  const [book, setBook] = useState<BookDetail | null>(null)
  const [availableOffline, setAvailableOffline] = useState<number[]>(noCachedChapters)
  const [chapter, setChapter] = useState(0)
  const [content, setContent] = useState<Chapter | null>(null)
  const [bookError, setBookError] = useState('')
  const [chapterError, setChapterError] = useState('')
  const [retry, setRetry] = useState(0)
  const [loadChapter, setLoadChapter] = useState(0)
  const [percent, setPercent] = useState(0)
  const [saving, setSaving] = useState(false)
  const [direction, setDirection] = useState<'next' | 'prev'>()
  const [usingCache, setUsingCache] = useState(false)
  const [prefs, setPrefs] = useState(() => loadReaderPreferences(readerLayout() === 'desktop' ? 'scroll' : 'paged'))
  const palette = resolveReadingPalette(prefs.theme, systemPalette)
  const [page, setPage] = useState(noPages)
  const [pageStart, setPageStart] = useState(0)
  const [boundaryLanding, setBoundaryLanding] = useState(false)
  const [scrollNavigation, setScrollNavigation] = useState(0)
  const [toc, setToc] = useState(false)
  const [tocMounted, setTocMounted] = useState(false)
  const [setting, setSetting] = useState(false)
  const [settingMounted, setSettingMounted] = useState(false)
  const [sourcePicker, setSourcePicker] = useState(false)
  const [phoneMenu, setPhoneMenu] = useState<'actions' | 'downloads' | null>(null)
  const [guideSeen, setGuideSeen] = useState(hasSeenTapGuide)
  const phoneChromeId = useId()
  const sourceTrigger = useRef<HTMLButtonElement>(null)
  const switching = useRef(false)
  const switchRequest = useRef<AbortController | null>(null)
  const bookId = book?.id
  useEffect(() => {
    if (offline) switchRequest.current?.abort()
  }, [offline])
  useEffect(() => () => { switchRequest.current?.abort() }, [id, bookId])
  const tocTrigger = useRef<HTMLButtonElement>(null)
  const restoreTocFocus = useRef(true)
  const settingsTrigger = useRef<HTMLButtonElement>(null)
  const continuousReader = useRef<ContinuousReaderHandle>(null)
  const pager = useRef<PagedChapterHandle>(null)
  const boundaryLoad = useRef<{ controller: AbortController; index: number } | null>(null)
  const [arrivalOffset, setArrivalOffset] = useState<number>()
  const [boundaryPaper, setBoundaryPaper] = useState<PagedEntry>()
  const pendingFlowAnchor = useRef<{ edition: string; anchor: ContinuousAnchor } | undefined>(undefined)
  const [presentedAhead, setPresentedAhead] = useState<{ book: BookDetail; chapter: number }>()
  const headingRef = useRef<HTMLHeadingElement>(null)
  const focusChapter = useRef(false)
  const touch = useRef<{ id: number; x: number; y: number; at: number; moved: boolean } | null>(null)
  const blockTapUntil = useRef(0)
  const singleSave = useRef<AbortController | null>(null)
  const dest = useRef(0)
  const progress = useRef<Progress | null>(null)
  const pagedWrite = useRef<{ position: Progress; saved: ReturnType<typeof saveLocalReaderProgress> } | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const pendingPosition = useRef(false)
  const [revision] = useState(readerSessionRevision)
  const offlineCopy = downloads.items[id]
  const cachedIndices = book && offlineCopy && sameBookVersion(book, offlineCopy.book) ? offlineCopy.chapters : noCachedChapters
  const readableIndices = offline ? availableOffline : cachedIndices
  const hasCache = cachedIndices.includes(chapter)
  const job = downloads.jobs[id]
  const activeDownload = job?.state === 'queued' || job?.state === 'running'
  const editionKey = `${user.id}:${id}:${book?.sourceRevision ?? 0}`
  const pageCache = useMemo<PageLayoutCache>(() => ({ fontRevision: 0, layouts: new WeakMap() }), [editionKey])
  const pageHistory = useMemo(() => new Map<number, PagedEntry>(), [editionKey, offline])
  const captureFlowAnchor = useCallback(() => {
    const anchor = continuousReader.current?.getAnchor() ?? pager.current?.getAnchor()
    pendingFlowAnchor.current = anchor ? { edition: editionKey, anchor } : undefined
  }, [editionKey])
  const subscribeFlowLayout = useCallback((notify: () => void) => subscribeReaderLayout(() => {
    captureFlowAnchor()
    notify()
  }), [captureFlowAnchor])
  const layout = useSyncExternalStore(subscribeFlowLayout, readerLayout)
  const desktop = layout === 'desktop'
  const phone = layout === 'phone'
  const tablet = layout === 'tablet'
  const wheel = useRef({ last: 0, distance: 0, turnedAt: 0 })
  const paged = prefs.mode === 'paged'
  const flowAnchor = pendingFlowAnchor.current?.edition === editionKey && pendingFlowAnchor.current.anchor.chapter === chapter
    ? pendingFlowAnchor.current.anchor : undefined
  useLayoutEffect(() => { pendingFlowAnchor.current = undefined }, [editionKey, chapter, paged, layout])
  const layoutKey = typographyKey(prefs)
  const currentPaper = useMemo<PagedEntry | undefined>(() => content ? { index: chapter, data: content, cached: offline || usingCache } : undefined,
    [chapter, content, offline, usingCache])
  const readAhead = useMemo(() => book?.id === id && !offline ?
    new ChapterReadAhead(book.chapters, (index, signal) => loadChapterContent(book, index, user.id, false, null, signal, true)) : null,
  [book, id, offline, user.id])
  useEffect(() => () => readAhead?.clear(), [readAhead])

  const persist = useCallback((p: Progress, keepalive = false) => {
    const localWrite = pagedWrite.current?.position === p ? pagedWrite.current.saved : undefined
    void syncReaderProgress({ uid: user.id, id, revision, progress: p, localWrite, offline, keepalive }).catch(err => {
      if (err instanceof APIError && err.status === 401 && readerSessionRevision() === revision) expired()
    })
  }, [id, user.id, revision, offline, expired])

  const flush = useCallback(() => {
    clearTimeout(timer.current)
    if (!pendingPosition.current || !progress.current) return
    pendingPosition.current = false
    persist(progress.current, true)
  }, [persist])

  const initialChapterRef = useRef(initialChapter)
  const consumedInitialChapter = useRef(false)
  const activeBookRef = useRef<BookDetail | null>(book)
  const activeChapterRef = useRef(chapter)
  const staleChapterError = useRef(false)
  const latestFlush = useRef(flush)
  const latestPersist = useRef(persist)
  useLayoutEffect(() => {
    activeBookRef.current = book
    activeChapterRef.current = chapter
    latestFlush.current = flush
    latestPersist.current = persist
  }, [book, chapter, flush, persist])

  const canPersistAnchor = useCallback(
    () => readerSessionRevision() === revision && getOfflineGrant()?.user.id === user.id,
    [revision, user.id],
  )

  useEffect(() => {
    let active = true
    const controller = new AbortController()
    setBookError('')
    openReaderBook(user.id, id, offline, controller.signal).then(result => {
      if (!active) return
      setPresentedAhead(undefined)
      setAvailableOffline(result.indices ?? noCachedChapters)
      const requested = !consumedInitialChapter.current ? initialChapterRef.current : undefined
      consumedInitialChapter.current = true
      const validRequested = requested !== undefined && requested >= 0 && requested < result.book.chapters &&
        (!result.indices || result.indices.includes(requested))
      if (requested !== undefined) {
        const origin = getReaderOrigin(history.state)
        history.replaceState(origin ? { lightBookOrigin: origin } : null, '', location.pathname + location.search + location.hash)
      }
      const sameOpenedEdition = activeBookRef.current?.id === result.book.id &&
        (activeBookRef.current.sourceRevision ?? 0) === (result.book.sourceRevision ?? 0)
      const fallbackChapter = sameOpenedEdition && activeChapterRef.current >= 0 && activeChapterRef.current < result.book.chapters
        ? { chapter: activeChapterRef.current, position: dest.current, sourceRevision: result.book.sourceRevision }
        : result.book.progress
      const resume = progress.current && (progress.current.sourceRevision ?? 0) === (result.book.sourceRevision ?? 0)
        ? progress.current : fallbackChapter
      const closest = result.indices?.reduce((best, i) => Math.abs(i - resume.chapter) < Math.abs(best - resume.chapter) ? i : best, result.indices[0])
      const chapterIndex = validRequested ? requested : (closest ?? resume.chapter)
      dest.current = validRequested ? 0 : (chapterIndex === resume.chapter ? resume.position : 0)
      if (validRequested) {
        const chosen: Progress = { chapter: chapterIndex, position: 0, sourceRevision: result.book.sourceRevision }
        progress.current = chosen
        pendingPosition.current = false
        latestPersist.current(chosen)
      }
      setPageStart(dest.current)
      setBoundaryLanding(false)
      setChapter(chapterIndex)
      setPage(noPages)
      setContent(null)
      setBook(result.book)
    }).catch(err => {
      if (!active) return
      if (err instanceof APIError && err.status === 401) expired()
      else setBookError(errorText(err))
    })
    return () => { active = false; controller.abort() }
  }, [id, user.id, offline, retry, expired])

  useEffect(() => {
    if (!book) return
    if (presentedAhead?.book === book && presentedAhead.chapter === chapter) {
      readAhead?.warm(chapter)
      return
    }
    let active = true
    const controller = new AbortController()
    if (pendingPosition.current) latestFlush.current()
    else clearTimeout(timer.current)
    readAhead?.prepare(chapter)
    const warm = readAhead?.peek(chapter)
    staleChapterError.current = false
    setContent(warm?.data ?? null); setChapterError(''); setUsingCache(warm?.cached ?? false)
    loadChapterContent(book, chapter, user.id, offline, readAhead, controller.signal).then(({ data, cached }) => {
      if (!active) return
      staleChapterError.current = false
      setContent(data)
      setUsingCache(cached)
      readAhead?.warm(chapter, { data, cached })
    }).catch(err => {
      if (!active) return
      if (err instanceof APIError && err.status === 401) expired()
      else {
        staleChapterError.current = err instanceof APIError && err.status === 409
        setChapterError(errorText(err))
      }
    })
    return () => { active = false; controller.abort() }
  }, [book, id, chapter, user.id, offline, loadChapter, expired, readAhead, presentedAhead])

  useEffect(() => {
    if (!book || !content || offline) return
    const current = progress.current?.chapter === chapter ? progress.current :
      { chapter, position: dest.current, sourceRevision: book.sourceRevision }
    // Store only chapters the reader has reached. Speculative loads stay in memory.
    void saveRecentChapter(user, { ...book, progress: current, readAt: new Date().toISOString() },
      chapter, originalChapter(content)).catch(() => {})
  }, [book, chapter, content, offline, user])

  const cancelBoundaryLoad = useCallback(() => {
    boundaryLoad.current?.controller.abort()
    boundaryLoad.current = null
    setBoundaryPaper(undefined)
  }, [])

  const notePosition = useCallback((position: number, index = chapter) => {
    if (switching.current) return
    const fraction = readingFraction(position)
    const sourceRevision = book?.format === '在线' ? book.sourceRevision ?? 0 : undefined
    const last = progress.current
    if (last && last.chapter === index && last.position === fraction && last.sourceRevision === sourceRevision) return
    cancelBoundaryLoad()
    const next = { chapter: index, position: fraction, sourceRevision }
    progress.current = next
    // The reader can close the tab before the upload debounce finishes.
    pagedWrite.current = paged ? { position: next, saved: saveLocalReaderProgress(user.id, id, revision, next) } : null
    dest.current = fraction
    setPercent(fraction)
    clearTimeout(timer.current)
    pendingPosition.current = true
    timer.current = window.setTimeout(() => {
      pendingPosition.current = false
      persist(next)
    }, 460)
  }, [book?.format, book?.sourceRevision, chapter, paged, user.id, id, revision, persist, cancelBoundaryLoad])

  const adoptScrollPosition = useCallback((update: ContinuousProgress) => {
    if (switching.current || !book) return
    if (update.chapter !== chapter) {
      setPresentedAhead({ book, chapter: update.chapter })
      setChapter(update.chapter)
      setContent(update.data)
      setUsingCache(update.cached)
      setChapterError('')
    }
    if (focusChapter.current && update.chapter === chapter) {
      focusChapter.current = false
      headingRef.current?.focus({ preventScroll: true })
    }
    notePosition(update.position, update.chapter)
  }, [book, chapter, notePosition])

  const scrollAdjacent = useCallback((index: number, step: -1 | 1) => {
    if (offline) return step < 0 ? readableIndices.findLast(i => i < index) : readableIndices.find(i => i > index)
    const nearby = index + step
    return nearby >= 0 && nearby < (book?.chapters ?? 0) ? nearby : undefined
  }, [offline, book?.chapters, readableIndices])

  const loadScrollChapter = useCallback(async (index: number, signal: AbortSignal) => {
    if (!book) throw new Error('书籍未打开。')
    try {
      return await loadChapterContent(book, index, user.id, offline, readAhead, signal, true)
    } catch (err) {
      if (!signal.aborted && err instanceof APIError && err.status === 401) expired()
      throw err
    }
  }, [book, offline, user.id, readAhead, expired])

  useEffect(() => {
    function visibility() { if (document.visibilityState === 'hidden') flush() }
    addEventListener('pagehide', flush)
    document.addEventListener('visibilitychange', visibility)
    return () => {
      removeEventListener('pagehide', flush)
      document.removeEventListener('visibilitychange', visibility)
    }
  }, [flush])

  const prefsRef = useRef(prefs)
  const prefsMounted = useRef(false)
  const prefsPending = useRef(false)
  useEffect(() => {
    if (prefs.font === 'serif' || settingMounted) ensureSerifFont()
  }, [prefs.font, settingMounted])
  useEffect(() => {
    prefsRef.current = prefs
    if (!prefsMounted.current) {
      prefsMounted.current = true
      return
    }
    prefsPending.current = true
    const id = window.setTimeout(() => {
      prefsPending.current = false
      saveReaderPreferences(prefs)
    }, 250)
    return () => window.clearTimeout(id)
  }, [prefs])
  useEffect(() => {
    const flushPrefs = () => {
      if (!prefsPending.current) return
      prefsPending.current = false
      saveReaderPreferences(prefsRef.current)
    }
    addEventListener('pagehide', flushPrefs)
    return () => {
      removeEventListener('pagehide', flushPrefs)
      flushPrefs()
    }
  }, [])
  const surface = useDocumentCanvas<HTMLElement>(palette + ':' + paged + ':' + layout)
  const menuTrigger = useRef<HTMLButtonElement>(null)
  const chromeClose = useRef<HTMLButtonElement>(null)
  useEffect(() => () => {
    singleSave.current?.abort()
    if (pendingPosition.current) latestFlush.current()
    else clearTimeout(timer.current)
  }, [])

  useEffect(() => cancelBoundaryLoad, [book, offline, paged, cancelBoundaryLoad])

  const next = useCallback((i: number, focus = false, position = 0, ready?: PagedEntry, offset?: number) => {
    if (switching.current || !book || i < 0 || i >= book.chapters || i === chapter) return
    cancelBoundaryLoad()
    if (paged && currentPaper) {
      pageHistory.delete(chapter)
      pageHistory.set(chapter, currentPaper)
      if (pageHistory.size > 3) pageHistory.delete(pageHistory.keys().next().value!)
    }
    flush()
    dest.current = position
    setPageStart(position)
    setBoundaryLanding(!!ready)
    progress.current = null
    focusChapter.current = focus
    restoreTocFocus.current = false
    setArrivalOffset(offset)
    setDirection(offset !== undefined ? undefined : i > chapter ? 'next' : 'prev')
    const warmed = ready ?? readAhead?.peek(i)
    setPresentedAhead(warmed ? { book, chapter: i } : undefined)
    if (warmed) {
      setUsingCache(warmed.cached); setChapterError('')
    }
    setPercent(position); setPage(noPages); setChapter(i); setContent(warmed?.data ?? null)
    setToc(false)
    if (!paged) setScrollNavigation(current => current + 1)
  }, [book, chapter, currentPaper, flush, pageHistory, paged, readAhead, cancelBoundaryLoad])
  const previous = offline ? readableIndices.findLast(i => i < chapter) ?? -1 : chapter - 1
  const following = offline ? readableIndices.find(i => i > chapter) ?? (book?.chapters ?? 0) : chapter + 1
  const subscribeAhead = useCallback((notify: () => void) => readAhead?.subscribe(notify) ?? (() => {}), [readAhead])
  const previousData = useSyncExternalStore(subscribeAhead, useCallback(() => readAhead?.peek(previous), [readAhead, previous]))
  const followingData = useSyncExternalStore(subscribeAhead, useCallback(() => readAhead?.peek(following), [readAhead, following]))
  const [offlineNeighbors, setOfflineNeighbors] = useState<{ edition: string; papers: Map<number, PagedEntry> }>()
  useEffect(() => {
    if (!offline || !paged || !book || !currentPaper) return
    const controller = new AbortController()
    const neighbors = [previous, following].filter(index => index >= 0 && index < book.chapters && !pageHistory.has(index))
    void Promise.allSettled(neighbors.map(async index => ({ index, ...await loadScrollChapter(index, controller.signal) }))).then(items => {
      if (controller.signal.aborted) return
      const papers = new Map<number, PagedEntry>()
      for (const item of items) if (item.status === 'fulfilled') papers.set(item.value.index, item.value)
      setOfflineNeighbors({ edition: editionKey, papers })
    })
    return () => controller.abort()
  }, [book, currentPaper, editionKey, following, loadScrollChapter, offline, pageHistory, paged, previous])
  const offlinePapers = offline && offlineNeighbors?.edition === editionKey ? offlineNeighbors.papers : undefined
  const previousPaper = useMemo(() => pageHistory.get(previous) ?? offlinePapers?.get(previous) ?? (previousData ? { index: previous, ...previousData } : undefined),
    [offlinePapers, pageHistory, previous, previousData]) ?? (boundaryPaper?.index === previous ? boundaryPaper : undefined)
  const followingPaper = useMemo(() => pageHistory.get(following) ?? offlinePapers?.get(following) ?? (followingData ? { index: following, ...followingData } : undefined),
    [following, followingData, offlinePapers, pageHistory]) ?? (boundaryPaper?.index === following ? boundaryPaper : undefined)
  const pageBoundary = useCallback((direction: -1 | 1, ready?: PagedEntry, offset?: number) => {
    const index = direction === 1 ? following : previous
    if ((boundaryLoad.current && boundaryLoad.current.index !== index) || (boundaryPaper && boundaryPaper.index !== index)) cancelBoundaryLoad()
    if (!book || index < 0 || index >= book.chapters || switching.current) return
    if (ready) {
      next(index, !phone, direction === 1 ? 0 : 1, ready, offset)
      return
    }
    if (boundaryPaper?.index === index || boundaryLoad.current?.index === index) return
    const warmed = direction === 1 ? followingPaper : previousPaper
    if (warmed) {
      setBoundaryPaper(warmed)
      return
    }
    // Keep the current page interactive until the new text is laid out.
    const controller = new AbortController()
    boundaryLoad.current = { controller, index }
    void loadScrollChapter(index, controller.signal).then(({ data, cached }) => {
      if (!controller.signal.aborted) setBoundaryPaper({ index, data, cached })
    }).catch(err => {
      if (!controller.signal.aborted && !(err instanceof APIError && err.status === 401)) {
        toast.error('暂时无法打开相邻章节', { description: errorText(err) })
      }
    }).finally(() => {
      if (boundaryLoad.current?.controller === controller) boundaryLoad.current = null
    })
  }, [book, boundaryPaper, following, followingPaper, loadScrollChapter, next, phone, previous, previousPaper, cancelBoundaryLoad])

  const showPage = useCallback((p: { index: number; count: number }) => {
    setArrivalOffset(undefined)
    setPage(last => last.index === p.index && last.count === p.count ? last : p)
    if (focusChapter.current && p.count > 0) {
      focusChapter.current = false
      if (p.index === 0) requestAnimationFrame(() => headingRef.current?.focus({ preventScroll: true }))
    }
  }, [])

  function changePrefs(value: ReaderPreferences) {
    const changingMode = value.mode !== prefs.mode
    if (changingMode) {
      captureFlowAnchor()
      dest.current = paged ? pager.current?.getPosition() ?? progress.current?.position ?? dest.current : progress.current?.position ?? dest.current
      setPageStart(dest.current)
      setPage(noPages)
      if (value.mode === 'paged') window.scrollTo({ top: 0, behavior: 'instant' })
    }
    setPrefs(value)
  }
  const openToc = () => {
    restoreTocFocus.current = true
    setTocMounted(true)
    setToc(true)
  }
  const openSettings = () => {
    setSettingMounted(true)
    setSetting(true)
  }

  useEffect(() => {
    function keys(e: KeyboardEvent) {
      const target = e.target instanceof Element ? e.target : null
      if (!e.defaultPrevented && e.key === 'Escape' && !toc && !setting && !sourcePicker && !downloadsOpen && phoneMenu === 'actions') {
        e.preventDefault()
        setPhoneMenu(null)
        menuTrigger.current?.focus({ preventScroll: true })
        return
      }
      if (e.defaultPrevented || e.isComposing || downloadsOpen || toc || setting || sourcePicker || (phone && phoneMenu === 'downloads') || e.altKey || e.ctrlKey || e.metaKey || e.repeat || target?.closest('input,textarea,select,[role="slider"],[role="menuitem"],[contenteditable]') || getSelection()?.toString()) return
      if (e.key === ' ' && target?.closest('button,a,[role="button"]')) return
      const direction = e.key === 'ArrowLeft' || e.key === 'PageUp' || (e.key === ' ' && e.shiftKey) ? -1
        : e.key === 'ArrowRight' || e.key === 'PageDown' || e.key === ' ' ? 1 : 0
      if (!direction) return
      e.preventDefault()
      if (paged) { pager.current?.step(direction); return }
      if (e.key.startsWith('Arrow')) next(direction === 1 ? following : previous, true)
      else continuousReader.current?.scrollByPage(direction)
    }
    addEventListener('keydown', keys)
    return () => removeEventListener('keydown', keys)
  }, [previous, following, next, toc, setting, sourcePicker, downloadsOpen, paged, phone, phoneMenu])

  function dismissGuide() {
    if (guideSeen) return
    rememberTapGuide()
    setGuideSeen(true)
  }

  function beginTouch(e: TouchEvent<HTMLElement>) {
    const point = e.touches[0]
    if (e.touches.length !== 1) { cancelTouch(); return }
    if (!point || !e.currentTarget.contains(e.target as Node) || isReaderControl(e.target) ||
        (e.target instanceof Element && e.target.closest('.reading-top,.reading-phone-chrome'))) {
      touch.current = null
      return
    }
    blockTapUntil.current = 0
    touch.current = { id: point.identifier, x: point.clientX, y: point.clientY, at: performance.now(), moved: false }
  }

  function moveTouch(e: TouchEvent<HTMLElement>) {
    const start = touch.current
    const current = e.touches[0]
    if (!start || !current || start.moved || current.identifier !== start.id) return
    if (Math.hypot(current.clientX - start.x, current.clientY - start.y) > 12) {
      start.moved = true
      dismissGuide()
      if (phoneMenu === 'actions') setPhoneMenu(null)
    }
  }

  function endTouch(e: TouchEvent<HTMLElement>) {
    const start = touch.current
    const end = e.changedTouches[0]
    touch.current = null
    if (!start || !end || end.identifier !== start.id || e.touches.length) return
    if (start.moved || Math.hypot(end.clientX - start.x, end.clientY - start.y) > 12 || performance.now() - start.at > 500) cancelTouch()
  }

  function cancelTouch() {
    touch.current = null
    blockTapUntil.current = performance.now() + 420
  }

  async function cacheChapter() {
    if (!book || !content || singleSave.current) return
    const controller = new AbortController()
    singleSave.current = controller
    setSaving(true)
    void navigator.storage?.persist?.().catch(() => false)
    try {
      const current = progress.current ?? { chapter, position: percent, sourceRevision: book.sourceRevision }
      await saveOfflineChapter(user, { ...book, progress: current }, chapter, originalChapter(content), controller.signal)
      await downloads.refresh()
      if (!controller.signal.aborted) toast.success('已保存到此设备', { description: '即使网络断开，也可以阅读这一章。' })
    } catch (err) {
      if (!controller.signal.aborted) toast.error('无法保存离线章节', { description: errorText(err) })
    } finally { singleSave.current = null; setSaving(false) }
  }

  async function switchSource(sourceId: string, allowApproximate = false) {
    if (!book || switching.current || sourceId === book.sourceId) return
    const controller = new AbortController()
    switchRequest.current = controller
    switching.current = true
    clearTimeout(timer.current)
    const resume = progress.current ?? { chapter, position: dest.current }
    try {
      const { preview, ...updated } = await switchBookEdition(book, sourceId, resume, allowApproximate, controller.signal)
      const opening = preview && chapterMatches(updated, preview) ? await cleanChapter(updated, preview, controller.signal) :
        await fetchReaderChapter(updated, updated.progress.chapter, controller.signal)
      if (controller.signal.aborted) return
      const position = { ...updated.progress, sourceRevision: updated.sourceRevision ?? 0 }
      singleSave.current?.abort()
      readAhead?.clear()
      void downloads.remove(id, updated.sourceRevision).catch(() => { void downloads.refresh() })
      setPresentedAhead({ book: updated, chapter: position.chapter })
      progress.current = position
      pendingPosition.current = false
      dest.current = position.position
      focusChapter.current = false
      setPageStart(position.position)
      setBoundaryLanding(false)
      setPage(noPages)
      setDirection(undefined)
      setPercent(position.position)
      setBook(updated)
      setChapter(position.chapter)
      setContent(opening)
      setChapterError('')
      setUsingCache(false)
      setSourcePicker(false)
      toast.success('已切换书源')
    } finally {
      if (switchRequest.current === controller) {
        switchRequest.current = null
        switching.current = false
      }
      if (pendingPosition.current && !controller.signal.aborted) flush()
    }
  }

  async function refreshCatalog() {
    if (!book || switching.current) return
    const controller = new AbortController()
    switchRequest.current = controller
    switching.current = true
    clearTimeout(timer.current)
    const resume = progress.current ?? { chapter, position: dest.current }
    try {
      const { changed, added, ...updated } = await refreshBookCatalog(book, resume, controller.signal)
      if (controller.signal.aborted) return
      if (!changed) {
        if (progress.current && progress.current.chapter === updated.progress.chapter && progress.current.position === updated.progress.position) {
          pendingPosition.current = false
        }
        toast.success('目录已是最新', { description: `共 ${updated.chapters} 章` })
        return
      }
      const position = { ...updated.progress, sourceRevision: updated.sourceRevision ?? 0 }
      singleSave.current?.abort()
      readAhead?.clear()
      void downloads.remove(id, updated.sourceRevision).catch(() => { void downloads.refresh() })
      const opening = await fetchReaderChapter(updated, position.chapter, controller.signal).catch(() => null)
      if (controller.signal.aborted) return
      setPresentedAhead(opening ? { book: updated, chapter: position.chapter } : undefined)
      progress.current = position
      pendingPosition.current = false
      dest.current = position.position
      setPageStart(position.position)
      setBoundaryLanding(false)
      setPage(noPages)
      setDirection(undefined)
      setPercent(position.position)
      setBook(updated)
      setChapter(position.chapter)
      setContent(opening)
      setChapterError('')
      setUsingCache(false)
      setSourcePicker(false)
      toast.success('目录已更新', { description: added > 0 ? `新增 ${added} 章，共 ${updated.chapters} 章` : `共 ${updated.chapters} 章` })
    } finally {
      if (switchRequest.current === controller) {
        switchRequest.current = null
        switching.current = false
      }
      if (pendingPosition.current && !controller.signal.aborted) flush()
    }
  }

  const totalProgress = book && book.chapters > 0
    ? Math.min(100, Math.max(0, (chapter + percent) / book.chapters * 100))
    : 0
  const remaining = Math.max(0, Math.min(5, (book?.chapters ?? 0) - chapter - 1))
  const leaveReader = () => { continuousReader.current?.savePosition(); flush(); back() }
  const openPhoneMenu = () => {
    dismissGuide()
    setPhoneMenu('actions')
  }
  const restoreReadingFocus = () => {
    if (!document.querySelector('[data-slot="dialog-content"]:not([data-exiting="true"])')) {
      surface.current?.focus({ preventScroll: true })
    }
  }
  const openPhonePanel = (show: () => void) => {
    setPhoneMenu(null)
    show()
  }
  function tapReadingPage(clientX: number) {
    if (phoneMenu === 'downloads' || toc || setting || sourcePicker || downloadsOpen ||
        performance.now() < blockTapUntil.current || getSelection()?.toString() || (window.visualViewport?.scale ?? 1) > 1.08) return
    const bounds = surface.current?.getBoundingClientRect()
    const zone = bounds && readerTapZone(clientX, bounds.left, bounds.width)
    if (!zone || ((!content || !book) && !(phone && zone === 'menu'))) return
    dismissGuide()
    if (zone === 'menu') {
      setPhoneMenu(value => value === 'actions' ? null : 'actions')
      return
    }
    if (phoneMenu === 'actions') setPhoneMenu(null)
    const direction = zone === 'previous' ? -1 : 1
    if (paged) pager.current?.step(direction, 'instant')
    else continuousReader.current?.scrollByPage(direction, 'instant')
  }
  function downloadFromMenu(upcoming: boolean) {
    if (!book) return
    void downloads.start(book, upcoming ? { start: chapter + 1, count: 5 } : undefined)
      .catch(err => toast.error('无法开始下载', { description: errorText(err) }))
    openPhonePanel(openDownloads)
  }
  const readingStyles = useMemo(() => ({
    '--reading-font': readingFontFamilies[prefs.font],
    '--reading-size': `${prefs.size}px`,
    '--reading-leading': prefs.spacing,
    '--reading-tracking': `${prefs.letterSpacing}em`,
    '--reading-paragraph-gap': `${prefs.paragraphGap}em`,
    '--reading-width': `${prefs.width}px`,
    '--reading-margin': `${prefs.margin}px`,
    '--reading-indent': prefs.indent ? '2em' : '0em',
  }) as CSSProperties, [prefs.font, prefs.size, prefs.spacing, prefs.letterSpacing, prefs.paragraphGap, prefs.width, prefs.margin, prefs.indent])
  const reading = !!content
  return <main ref={surface} className="reading-screen" data-reading-theme={palette} data-reading-mode={paged ? 'paged' : 'scroll'} data-turn-motion={prefs.turnMotion} data-desktop-reading={desktop || undefined} data-wide-reading={tablet || undefined} data-phone-reading={phone || undefined} style={readingStyles} tabIndex={-1}
    onTouchStart={reading && !desktop ? beginTouch : undefined} onTouchMove={reading && !desktop ? moveTouch : undefined}
    onTouchEnd={reading && !desktop ? endTouch : undefined} onTouchCancel={reading && !desktop ? cancelTouch : undefined}
    onWheel={desktop && paged ? e => {
      if (e.ctrlKey || e.metaKey || e.shiftKey || !e.deltaY || Math.abs(e.deltaX) > Math.abs(e.deltaY) ||
          !(e.target instanceof Element) || !e.target.closest('.paged-viewport') || toc || setting || sourcePicker || downloadsOpen) return
      const state = wheel.current
      const delta = e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? innerHeight : 1)
      const now = performance.now()
      if (now - state.last > 150 || Math.sign(delta) !== Math.sign(state.distance)) {
        state.distance = 0
        state.turnedAt = 0
      }
      state.last = now
      state.distance += delta
      const nextNotch = Math.abs(delta) >= 32 && now - state.turnedAt > 200
      if ((!state.turnedAt || nextNotch) && Math.abs(state.distance) >= 32) {
        state.turnedAt = now
        pager.current?.step(delta > 0 ? 1 : -1, 'instant')
      }
    } : undefined}
    onClick={desktop ? undefined : e => {
      if (e.defaultPrevented || !e.detail || e.button !== 0 || !(e.target instanceof Element) ||
          !e.currentTarget.contains(e.target) || isReaderControl(e.target) ||
          e.target.closest('.paged-viewport,.reading-top,.reading-phone-chrome,.reading-tap-guide')) return
      tapReadingPage(e.clientX)
    }}>
    {tablet && <Button className="reading-floating-exit" variant="secondary" size="icon" aria-label={backLabel} title={backLabel} onPress={leaveReader}>
      <ChevronLeft aria-hidden="true" />
    </Button>}
    {!desktop && <Button ref={menuTrigger} className={phone ? 'reading-menu-keyboard sr-only focus-visible:not-sr-only' : 'reading-floating-trigger'} variant="secondary"
      aria-label="阅读菜单"
      aria-expanded={phoneMenu === 'actions'} aria-controls={phoneMenu === 'actions' ? phoneChromeId : undefined} onPress={event => {
        if (phoneMenu === 'actions') setPhoneMenu(null)
        else {
          openPhoneMenu()
          if (phone && (event.pointerType === 'keyboard' || event.pointerType === 'virtual')) requestAnimationFrame(() => chromeClose.current?.focus({ preventScroll: true }))
        }
      }}>{phone ? '阅读菜单' : <Menu aria-hidden="true" />}</Button>}
    {(desktop || (tablet && phoneMenu === 'actions')) && <header id={phoneChromeId} className="reading-top" aria-label="阅读操作">
      <div className="reading-toolbar flex items-center justify-between">
        {desktop && <Button variant="ghost" size="icon" title={backLabel} aria-label={backLabel} onPress={leaveReader}><ChevronLeft /></Button>}
        <div className="reading-rail-info">
          <p>{book?.title ?? '阅读器'}</p>
          {book?.author && <span>{book.author}</span>}
          {book && <span>第 {chapter + 1} / {book.chapters} 章 · {Math.round(totalProgress)}%</span>}
        </div>
        <div className="reading-action-group flex shrink-0 items-center gap-1">
          {book?.format === '在线' && !offline && <Tooltip>
            <TooltipTrigger asChild><Button ref={sourceTrigger} className="reader-tool reader-toolbar-icon" variant="ghost" size="icon" aria-label="切换书源" onClick={() => setSourcePicker(true)}><ArrowLeftRight className="size-5" /><span className="reading-rail-label">切换书源</span></Button></TooltipTrigger>
            <TooltipContent>切换书源</TooltipContent>
          </Tooltip>}
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button className="reader-tool reader-offline-button" variant="ghost" size="icon" aria-label="下载与离线" title="下载与离线">
              <CloudDownload className="size-5" /><span className="reading-rail-label">下载与离线</span>{activeDownload && <span className="reader-download-dot" aria-hidden="true" />}
            </Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-52" data-reader-overlay-theme={palette}>
              <DropdownMenuLabel>{cachedIndices.length > 0 ? '已缓存 ' + cachedIndices.length + ' / ' + (book?.chapters ?? cachedIndices.length) + ' 章' : '下载到此设备'}</DropdownMenuLabel>
              <DropdownMenuItem disabled={!content || hasCache || offline || saving} onSelect={() => { void cacheChapter() }}>
                {hasCache ? <Check /> : <Download />}{hasCache ? '本章已离线' : '保存当前章'}
              </DropdownMenuItem>
              {book && !offline && <>
                <DropdownMenuItem disabled={activeDownload || remaining === 0 || cachedIndices.length === book.chapters} onSelect={() => {
                  void downloads.start(book, { start: chapter + 1, count: 5 }).catch(err => toast.error('无法开始下载', { description: errorText(err) }))
                  openDownloads()
                }}><Download />{remaining > 0 ? `下载接下来 ${remaining} 章` : '已是最后一章'}</DropdownMenuItem>
                <DropdownMenuItem disabled={activeDownload || cachedIndices.length === book.chapters} onSelect={() => {
                  void downloads.start(book).catch(err => toast.error('无法开始下载', { description: errorText(err) }))
                  openDownloads()
                }}><Book />{cachedIndices.length === book.chapters ? '整本已下载' : '下载整本'}</DropdownMenuItem>
              </>}
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={openDownloads}><CloudDownload />打开离线书库</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
          <Tooltip>
            <TooltipTrigger asChild><Button ref={tocTrigger} className="reader-tool reader-toolbar-icon" variant="ghost" size="icon" aria-label="目录" disabled={!book} onClick={openToc}><Menu className="size-5" /><span className="reading-rail-label">目录</span></Button></TooltipTrigger>
            <TooltipContent>目录</TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger asChild><Button ref={settingsTrigger} className="reader-tool reader-toolbar-icon" variant="ghost" size="icon" aria-label="阅读设置" onClick={openSettings}><SlidersHorizontal className="size-5" /><span className="reading-rail-label">阅读设置</span></Button></TooltipTrigger>
            <TooltipContent>阅读设置</TooltipContent>
          </Tooltip>
        </div>
      </div>
      {paged && page.count > 0 && <div className="reading-rail-pages">
        <Button variant="ghost" size="icon" aria-label="上一页" disabled={page.index === 0 && previous < 0} onPress={() => pager.current?.step(-1, 'instant')}><ChevronLeft /></Button>
        <span>{page.index + 1} / {page.count} 页</span>
        <Button variant="ghost" size="icon" aria-label="下一页" disabled={page.index === page.count - 1 && following >= (book?.chapters ?? 0)} onPress={() => pager.current?.step(1, 'instant')}><ChevronRight /></Button>
      </div>}
      {book && <div className="reading-rail-chapters">
        <Button className="reading-chapter-button" variant="ghost" disabled={previous < 0} onClick={() => next(previous)}><ChevronLeft />上一章</Button>
        <Button className="reading-chapter-button" variant="ghost" disabled={following >= book.chapters} onClick={() => next(following)}>下一章<ChevronRight /></Button>
      </div>}
      <ProgressBar value={totalProgress} className="reading-progress h-[2px] rounded-full" aria-label="全书阅读进度" />
    </header>}

    {bookError ? <div className="reading-feedback flex flex-col items-start gap-4">
      <ResultError title="无法打开书籍" message={bookError} className="p-0" />
      <Button variant="secondary" onClick={() => setRetry(n => n + 1)}>重新加载</Button>
    </div> : chapterError ? <div className="reading-feedback flex flex-col items-start gap-4">
      <ResultError title="无法加载此章节" message={chapterError} className="p-0" />
      <div className="flex flex-wrap items-center gap-2"><Button variant="secondary" onClick={() => {
        if (staleChapterError.current) setRetry(n => n + 1)
        else setLoadChapter(n => n + 1)
      }}>重试</Button><Button variant="outline" onClick={openToc}>查看目录</Button>
        {book?.format === '在线' && !offline && <Button variant="outline" onClick={() => setSourcePicker(true)}>换个书源</Button>}
      </div>
    </div> : !content || !book ? <div className="reading-loading grid h-[50dvh] place-items-center"><Spinner className="size-5 text-primary" role="status" aria-label="正在打开章节" /></div> : paged ? <>
      <PagedChapter arrivalOffset={arrivalOffset} waitingFor={boundaryPaper?.index} key={`${chapter}:${book.sourceRevision ?? 0}`} ref={pager} entry={currentPaper!} previous={previousPaper} following={followingPaper} chapterCount={book.chapters}
        headingRef={headingRef} cache={pageCache} restoreSaved={!boundaryLanding} initialPosition={progress.current?.position ?? pageStart}
        initialAnchor={flowAnchor} anchorKey={editionKey} canPersistAnchor={canPersistAnchor} reflowKey={layoutKey}
        onPositionChange={notePosition} onPageChange={showPage} onBoundary={pageBoundary} onGrab={cancelBoundaryLoad} onTap={desktop ? undefined : tapReadingPage}
        turnMotion={prefs.turnMotion} edgeToEdge={!desktop && prefs.turnMotion === 'slide'} chapterDirection={direction} />
    </> : <ContinuousReader key={`${book.id}:${book.sourceRevision ?? 0}:${offline}:${scrollNavigation}:${phone}`} ref={continuousReader}
      startIndex={chapter} startContent={content} startCached={offline || usingCache} startPosition={progress.current?.position ?? pageStart}
      anchorKey={editionKey} canPersistAnchor={canPersistAnchor} initialAnchor={flowAnchor} restoreSaved={scrollNavigation === 0}
      headingRef={headingRef} phone={phone} layoutKey={layoutKey} adjacent={scrollAdjacent} load={loadScrollChapter} onProgress={adoptScrollPosition} />}

    {phone && <ReaderPhoneChrome id={phoneChromeId} open={phoneMenu === 'actions'} closeRef={chromeClose} title={book?.title ?? '阅读器'}
      back={leaveReader} backLabel={backLabel}
      context={book ? [content?.title ?? book.titles[chapter], `${chapter + 1}/${book.chapters} 章`, `${Math.round(totalProgress)}%`].filter(Boolean).join(' · ') : ''}
      hasBook={!!book} canSwitch={book?.format === '在线' && !offline} downloading={activeDownload}
      hide={() => { setPhoneMenu(null); restoreReadingFocus() }} toc={() => openPhonePanel(openToc)}
      settings={() => openPhonePanel(openSettings)} source={() => openPhonePanel(() => setSourcePicker(true))}
      downloads={() => setPhoneMenu('downloads')} />}
    {phone && reading && !guideSeen && !phoneMenu && !toc && !setting && !sourcePicker && !downloadsOpen &&
      <ReaderTapGuide paged={paged} close={dismissGuide} />}

    {phone && <Dialog open={phoneMenu === 'downloads'} onOpenChange={open => { if (!open) setPhoneMenu(value => value === 'downloads' ? null : value) }}>
      <DialogContent className="reader-floating-panel reading-phone-menu" backdropVariant="transparent" data-reader-overlay-theme={palette} onCloseAutoFocus={e => {
        e.preventDefault()
        restoreReadingFocus()
      }}>
        <DialogHeader className="reading-panel-heading">
          <ReaderPanelBack onBack={openPhoneMenu} />
          <div className="reading-panel-heading-copy">
            <DialogTitle className="reading-panel-title">下载与离线</DialogTitle>
            <DialogDescription className="reading-panel-subtitle">
              {cachedIndices.length ? '已缓存 ' + cachedIndices.length + ' / ' + (book?.chapters ?? cachedIndices.length) + ' 章' : '下载到此设备，断网也能继续读。'}
            </DialogDescription>
          </div>
        </DialogHeader>
        <div className="reading-phone-actions">
            <PhoneReaderAction icon={hasCache ? Check : Download} isDisabled={!content || hasCache || offline || saving} onClick={() => { void cacheChapter() }}>{hasCache ? '本章已离线' : '保存当前章'}</PhoneReaderAction>
            {book && !offline && <>
              {remaining > 0 && <PhoneReaderAction icon={Download} isDisabled={activeDownload || cachedIndices.length === book.chapters} onClick={() => downloadFromMenu(true)}>下载接下来 {remaining} 章</PhoneReaderAction>}
              <PhoneReaderAction icon={Book} isDisabled={activeDownload || cachedIndices.length === book.chapters} onClick={() => downloadFromMenu(false)}>{cachedIndices.length === book.chapters ? '整本已下载' : '下载整本'}</PhoneReaderAction>
            </>}
            <PhoneReaderAction icon={CloudDownload} next onClick={() => openPhonePanel(openDownloads)}>离线书库</PhoneReaderAction>
        </div>
      </DialogContent>
    </Dialog>}

    {sourcePicker && book?.format === '在线' && !offline && <Suspense fallback={null}>
      <BookSourceDialog key={book.sourceRevision ?? 0} book={book} cached={cachedIndices.length > 0} theme={palette}
        expired={expired} close={() => setSourcePicker(false)}
        restoreFocus={() => phone ? restoreReadingFocus() : sourceTrigger.current?.focus()} switchTo={switchSource} refreshCurrent={refreshCatalog} />
    </Suspense>}
    {tocMounted && <Suspense fallback={null}>
      <ReaderContents open={toc} onOpenChange={setToc} titles={book?.titles ?? []} chapter={chapter} cachedIndices={readableIndices}
        offline={offline} phone={phone} theme={palette} restoreFocus={() => {
          if (restoreTocFocus.current) {
            if (phone) restoreReadingFocus()
            else tocTrigger.current?.focus()
          }
        }} choose={index => { if (index === chapter) setToc(false); else next(index, true) }} />
    </Suspense>}
    {settingMounted && <Suspense fallback={null}>
      <ReaderSettings wide={tablet} open={setting} onOpenChange={setSetting} value={prefs} systemPalette={systemPalette} onChange={changePrefs}
        restoreFocus={() => phone ? restoreReadingFocus() : settingsTrigger.current?.focus()} />
    </Suspense>}
  </main>
}
