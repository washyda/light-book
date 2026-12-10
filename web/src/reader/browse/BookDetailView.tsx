import { ArrowDownUp, ArrowLeft, ArrowLeftRight, BookOpen, Check, CloudDownload, Download, RefreshCw, Search, Trash2, WifiOff } from 'lucide-react'
import { lazy, Suspense, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react'
import { APIError, errorText, isAbortError } from '@/api'
import { ResultError } from '@/components/ResultError'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toast'
import { BookCover } from './BookCover'
import { recommendations } from './recommendations'
import { bookIdentityKey, normalizeBookTitle } from './searchResults'
import type { BookDetail, ReaderIdentity, ShelfBook } from '../models'
import { sameBookVersion } from '../models'
import type { BookDownloads } from '../offline/bookDownloads'
import { openReaderBook } from '../reading/chapterContent'
import ReaderChapterList from '../reading/ReaderChapterList'
import { refreshBookCatalog, switchBookEdition } from '../reading/streamBookSources'
import './bookDetail.css'

const BookSourceDialog = lazy(() => import('../reading/BookSourceDialog'))

const dateFormatter = new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: 'numeric', day: 'numeric' })

function findRecommendation(title: string, author: string) {
  const identity = bookIdentityKey(title, author)
  const normalizedTitle = normalizeBookTitle(title)
  for (const list of Object.values(recommendations)) {
    const match = list.find(item => identity
      ? bookIdentityKey(item.title, item.author) === identity
      : !author && normalizedTitle && normalizeBookTitle(item.title) === normalizedTitle)
    if (match) return match
  }
  return undefined
}

function formatDate(value?: string) {
  if (!value) return ''
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? '' : dateFormatter.format(parsed)
}

function readingProgress(book: ShelfBook) {
  if (book.chapters <= 0) return 0
  return Math.max(0, Math.min(100, (book.progress.chapter + book.progress.position) / book.chapters * 100))
}

type DetailLoadState = {
  key: string
  detail: BookDetail | null
  indices: number[] | null
  error: string
}

export default function BookDetailView({ id, summary, user, offline, dark, back, backLabel, read, onBookUpdated, selectDelete, downloads, openDownloads, expired, onReadIntent }: {
  id: string
  summary?: ShelfBook
  user: ReaderIdentity
  offline: boolean
  dark: boolean
  back: () => void
  backLabel: string
  read: (book: ShelfBook, chapter?: number) => void
  onBookUpdated: (book: ShelfBook) => void
  selectDelete: (book: ShelfBook) => void
  downloads: BookDownloads
  openDownloads: () => void
  expired: () => void
  onReadIntent?: () => void
}) {
  const [retry, setRetry] = useState(0)
  const requestKey = `${user.id}:${id}:${offline ? '1' : '0'}:${retry}`
  const [loaded, setLoaded] = useState<DetailLoadState>({ key: '', detail: null, indices: null, error: '' })
  const [filter, setFilter] = useState('')
  const deferredFilter = useDeferredValue(filter)
  const [reversed, setReversed] = useState(false)
  const [sourcePicker, setSourcePicker] = useState(false)
  const [refreshingCatalog, setRefreshingCatalog] = useState(false)
  const sourceTrigger = useRef<HTMLButtonElement>(null)
  const switchRequest = useRef<AbortController | null>(null)
  const switching = useRef(false)

  useEffect(() => {
    let active = true
    const controller = new AbortController()
    openReaderBook(user.id, id, offline, controller.signal).then(result => {
      if (!active) return
      setLoaded({ key: requestKey, detail: result.book, indices: result.indices, error: '' })
    }).catch(err => {
      if (!active) return
      if (err instanceof APIError && err.status === 401) expired()
      else setLoaded({ key: requestKey, detail: null, indices: null, error: errorText(err) })
    })
    return () => { active = false; controller.abort() }
  }, [expired, id, offline, requestKey, user.id])

  useEffect(() => {
    if (offline) switchRequest.current?.abort()
  }, [offline])

  useEffect(() => () => { switchRequest.current?.abort() }, [id])

  const detail = loaded.detail?.id === id ? loaded.detail : null
  const availableIndices = loaded.key === requestKey ? loaded.indices : null
  const loadError = loaded.key === requestKey ? loaded.error : ''
  const loading = loaded.key !== requestKey && !detail
  const activeBook: ShelfBook | null = detail ?? summary ?? null

  const cached = downloads.items[id]
  const job = downloads.jobs[id]
  const manualCachedChapters = useMemo(() => (
    activeBook && cached && sameBookVersion(activeBook, cached.book) ? cached.chapters : []
  ), [activeBook, cached])
  const cachedSet = useMemo(() => {
    const set = new Set<number>(manualCachedChapters)
    for (const index of availableIndices ?? []) set.add(index)
    return set
  }, [availableIndices, manualCachedChapters])

  const cacheCount = manualCachedChapters.length
  const downloading = job?.state === 'queued' || job?.state === 'running'
  const totalChapters = activeBook?.chapters ?? 0
  const completeCache = totalChapters > 0 && cacheCount >= totalChapters
  const offlineFallback = availableIndices !== null

  const currentChapter = activeBook && totalChapters > 0
    ? Math.max(0, Math.min(totalChapters - 1, activeBook.progress.chapter))
    : 0
  const currentTitle = detail?.titles[currentChapter] ?? ''
  const progress = activeBook ? readingProgress(activeBook) : 0
  const recommendation = activeBook ? findRecommendation(activeBook.title, activeBook.author) : undefined
  const addedLabel = formatDate(activeBook?.addedAt)
  const readLabel = formatDate(activeBook?.readAt)
  const canRead = !!activeBook && totalChapters > 0 && (!offlineFallback || availableIndices.length > 0)

  const searchableChapters = useMemo(() => {
    if (!detail) return []
    const base = availableIndices
      ? availableIndices
          .filter(index => index >= 0 && index < detail.titles.length)
          .map(index => ({ index, title: detail.titles[index] }))
      : detail.titles.map((title, index) => ({ index, title }))
    return base.map(item => ({ ...item, searchable: item.title.normalize('NFKC').toLowerCase() }))
  }, [availableIndices, detail])

  const chapterItems = useMemo(() => {
    const needle = deferredFilter.trim().normalize('NFKC').toLowerCase()
    const number = /^\d+$/.test(needle) ? Number(needle) : undefined
    const filtered = needle
      ? searchableChapters.filter(item => item.index + 1 === number || item.searchable.includes(needle))
      : searchableChapters
    return reversed ? [...filtered].reverse() : filtered
  }, [deferredFilter, reversed, searchableChapters])

  const switchToSource = useCallback(async (sourceId: string, allowApproximate = false) => {
    const target = detail ?? summary
    if (!target || switching.current || sourceId === target.sourceId) return
    const controller = new AbortController()
    switchRequest.current?.abort()
    switchRequest.current = controller
    switching.current = true
    try {
      const { preview: _preview, ...updated } = await switchBookEdition(target, sourceId, target.progress, allowApproximate, controller.signal)
      void _preview
      if (controller.signal.aborted) return
      void downloads.remove(id, updated.sourceRevision).catch(() => { void downloads.refresh() })
      setLoaded({ key: requestKey, detail: updated, indices: null, error: '' })
      const { titles: _titles, ...shelfItem } = updated
      void _titles
      onBookUpdated(shelfItem)
      setSourcePicker(false)
      toast.success('已切换书源', { description: `共 ${updated.chapters} 章` })
    } finally {
      if (switchRequest.current === controller) switchRequest.current = null
      switching.current = false
    }
  }, [detail, downloads, id, onBookUpdated, requestKey, summary])

  const refreshCurrentCatalog = useCallback(async () => {
    const target = detail ?? summary
    if (!target || offline || target.format !== '在线' || switching.current) return
    const controller = new AbortController()
    switchRequest.current?.abort()
    switchRequest.current = controller
    switching.current = true
    setRefreshingCatalog(true)
    try {
      const resume = target.readAt ? target.progress : undefined
      const { changed, added, ...updated } = await refreshBookCatalog(target, resume, controller.signal)
      if (controller.signal.aborted) return
      if (changed) {
        void downloads.remove(id, updated.sourceRevision).catch(() => { void downloads.refresh() })
      }
      const nextDetail: BookDetail = changed ? updated : {
        ...updated,
        progress: target.readAt ? target.progress : updated.progress,
        readAt: target.readAt && (!updated.readAt || target.readAt > updated.readAt) ? target.readAt : updated.readAt,
      }
      setLoaded({ key: requestKey, detail: nextDetail, indices: null, error: '' })
      const { titles: _titles, ...shelfItem } = nextDetail
      void _titles
      if (changed) onBookUpdated(shelfItem)
      toast.success(changed ? '目录已更新' : '目录已是最新', {
        description: changed && added > 0 ? `新增 ${added} 章，共 ${updated.chapters} 章` : `共 ${updated.chapters} 章`,
      })
    } finally {
      if (switchRequest.current === controller) switchRequest.current = null
      switching.current = false
      setRefreshingCatalog(false)
    }
  }, [detail, downloads, id, offline, onBookUpdated, requestKey, summary])

  function handleRefreshCatalogClick() {
    void refreshCurrentCatalog().catch(err => {
      if (isAbortError(err)) return
      if (err instanceof APIError && err.status === 401) expired()
      else toast.error('刷新目录失败', { description: errorText(err) })
    })
  }

  function startDownload() {
    if (!activeBook) return
    void downloads.start(detail ?? activeBook).catch(err => toast.error('无法开始下载', { description: errorText(err) }))
    openDownloads()
  }

  return <section className="reader-workspace book-detail-workspace" aria-label={activeBook ? `《${activeBook.title}》详情` : '书籍详情'}>
    <div className="book-detail-topbar">
      <Button variant="ghost" size="sm" className="book-detail-back" onPress={back}>
        <ArrowLeft aria-hidden="true" />{backLabel}
      </Button>
    </div>

    {loading && !activeBook ? <div className="book-detail-hero book-detail-hero--skeleton" aria-label="正在加载书籍详情" aria-busy="true">
      <Skeleton className="book-detail-cover-skeleton" />
      <div className="book-detail-hero-body">
        <Skeleton className="h-7 w-48 rounded-lg" />
        <Skeleton className="h-4 w-28 rounded-full" />
        <Skeleton className="h-4 w-64 max-w-full rounded-full" />
        <div className="book-detail-actions">
          <Skeleton className="h-10 w-28 rounded-full" />
          <Skeleton className="h-10 w-28 rounded-full" />
        </div>
      </div>
    </div> : !activeBook ? <ResultError className="book-detail-error-card" title="无法打开书籍详情" message={loadError || '这本书可能已从书架移除。'} retry={() => setRetry(n => n + 1)} /> : <>
      <header className="book-detail-hero">
        <BookCover title={activeBook.title} author={activeBook.author} className="book-detail-cover" />
        <div className="book-detail-hero-body">
          <div className="book-detail-heading">
            <h1 className="book-detail-title">{activeBook.title}</h1>
            <p className="book-detail-author">{activeBook.author || '作者暂无'}</p>
          </div>

          <div className="book-detail-meta" aria-label="书籍信息">
            <Badge variant="secondary">{activeBook.format}</Badge>
            {recommendation && <Badge variant="outline">{recommendation.category}</Badge>}
            <span>{totalChapters} 章</span>
            {completeCache ? <span className="book-detail-cache-tag"><Check aria-hidden="true" />整本已离线</span>
              : downloading ? <span className="book-detail-cache-tag"><Download aria-hidden="true" />下载中{job.total > 0 ? ` ${job.done}/${job.total}` : ''}</span>
                : cacheCount > 0 ? <span className="book-detail-cache-tag"><Download aria-hidden="true" />已缓存 {cacheCount} 章</span> : null}
            {readLabel && <span>最近阅读 {readLabel}</span>}
            {addedLabel && <span>加入于 {addedLabel}</span>}
          </div>

          {recommendation && <p className="book-detail-blurb">{recommendation.blurb}</p>}

          <div className="book-detail-progress-box">
            <div className="book-detail-progress-head">
              <span className="book-detail-progress-label">
                {activeBook.readAt
                  ? `读至第 ${currentChapter + 1} 章${currentTitle ? ` · ${currentTitle}` : ''}`
                  : '尚未开始阅读'}
              </span>
              {activeBook.readAt && totalChapters > 0 && <span className="book-detail-progress-percent">{Math.round(progress)}%</span>}
            </div>
            {activeBook.readAt && totalChapters > 0 && <Progress className="book-detail-progress-bar" aria-label="阅读进度" value={progress} />}
          </div>

          <div className="book-detail-actions">
            <Button className="book-detail-primary" disabled={!canRead} onHoverStart={canRead ? onReadIntent : undefined}
              onFocus={canRead ? onReadIntent : undefined} onPress={() => read(activeBook)}>
              <BookOpen aria-hidden="true" />{activeBook.readAt ? '继续阅读' : '开始阅读'}
            </Button>
            {!offline && totalChapters > 0 && !completeCache && <Button variant="secondary" className="book-detail-action"
              onPress={downloading ? openDownloads : startDownload}>
              <Download aria-hidden="true" />{downloading ? '查看下载进度' : cacheCount > 0 ? '补齐剩余章节' : '下载整本'}
            </Button>}
            {(offline || completeCache) && (cacheCount > 0 || job) && <Button variant="secondary" className="book-detail-action" onPress={openDownloads}>
              <CloudDownload aria-hidden="true" />离线副本
            </Button>}
            {!offline && activeBook.format === '在线' && <Button ref={sourceTrigger} variant="secondary" className="book-detail-action"
              onPress={() => setSourcePicker(true)}>
              <ArrowLeftRight aria-hidden="true" />切换书源
            </Button>}
            <Button variant="ghost" className="book-detail-action book-detail-remove" onPress={() => selectDelete(activeBook)}>
              <Trash2 aria-hidden="true" />{offline ? '移除离线副本' : '移出书架'}
            </Button>
          </div>
        </div>
      </header>

      <section className="book-detail-toc-card" aria-labelledby="book-detail-toc-heading">
        <div className="book-detail-toc-head">
          <div className="book-detail-toc-title">
            <h2 id="book-detail-toc-heading" className="shelf-section-title">目录</h2>
            <span>{offlineFallback ? `${availableIndices.length} / ${totalChapters} 章可离线阅读` : `共 ${totalChapters} 章`}</span>
          </div>
          <div className="flex items-center gap-1">
            {!offline && activeBook.format === '在线' && <Button variant="ghost" size="sm" className="book-detail-sort"
              disabled={refreshingCatalog} aria-busy={refreshingCatalog} onPress={handleRefreshCatalogClick}>
              {refreshingCatalog ? <Spinner aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}刷新目录
            </Button>}
            {detail && detail.titles.length > 1 && <Button variant="ghost" size="sm" className="book-detail-sort"
              aria-pressed={reversed} onPress={() => setReversed(value => !value)}>
              <ArrowDownUp aria-hidden="true" />{reversed ? '倒序' : '正序'}
            </Button>}
          </div>
        </div>

        {offlineFallback && <Alert className="book-detail-offline-note">
          <WifiOff aria-hidden="true" />
          <AlertDescription>{offline ? '当前处于离线模式，仅列出已保存到此设备的章节。' : '网络暂时不可用，已切换为本地缓存目录。'}</AlertDescription>
        </Alert>}

        {detail && detail.titles.length > 0 && <label className="book-detail-toc-search">
          <Search aria-hidden="true" />
          <input type="search" aria-label="搜索章节名称或章号" placeholder="搜索章节名称或章号" value={filter}
            autoComplete="off" onChange={event => setFilter(event.target.value)} />
        </label>}

        {loadError && !detail ? <ResultError title="目录暂时不可用" message={loadError} retry={() => setRetry(n => n + 1)} />
          : !detail ? <div className="book-detail-toc-skeleton" aria-label="正在加载目录" aria-busy="true">
            {[1, 2, 3, 4, 5, 6].map(i => <Skeleton key={i} className="h-9 rounded-lg" />)}
          </div> : <div className="book-detail-toc-list">
            <ReaderChapterList items={chapterItems} chapter={activeBook.readAt ? currentChapter : -1} cached={cachedSet}
              emptyText={filter.trim() ? '没有找到匹配的章节' : offlineFallback ? '暂无已缓存章节' : '暂无章节'}
              choose={index => read(detail, index)} />
          </div>}
      </section>
    </>}

    {sourcePicker && !offline && activeBook?.format === '在线' && <Suspense fallback={null}>
      <BookSourceDialog book={activeBook} close={() => setSourcePicker(false)}
        restoreFocus={() => sourceTrigger.current?.focus()}
        switchTo={switchToSource} refreshCurrent={refreshCurrentCatalog} expired={expired} cached={cacheCount > 0} theme={dark ? 'dark' : 'light'} />
    </Suspense>}
  </section>
}
