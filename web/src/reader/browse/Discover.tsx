import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toast'
import { ResultError } from '@/components/ResultError'
import { Book, Check, ChevronDown, Plus, Search, WifiOff } from 'lucide-react'
import { memo, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { APIError, errorText, request } from '@/api'
import type { ShelfBook } from '../models'
import { useBookSearch } from './useBookSearch'
import type { SearchState } from './useBookSearch'
import type { SearchResult, SearchVariant } from './streamSearch'
import type { SearchShelfStatus, ShelfMatch } from './searchResults'
import { bookIdentityKey, searchShelfStatus, resultKey, shelfMatchKey } from './searchResults'
import { ReaderSearchField } from './ReaderSearchField'
import { BookCover } from './BookCover'
import './discover.css'

type ResultAnchor = { row: Element; top: number; scroller: HTMLElement; scrollTop: number }

const addLabels = { ready: '加入书架', update: '补充书源', loading: '正在加入', added: '已在书架' } as const

function AddToShelfButton({ busy, shelfStatus, disabled, compact, describedBy, add }: {
  busy: boolean; shelfStatus: SearchShelfStatus; disabled: boolean; compact?: boolean; describedBy?: string; add: () => void
}) {
  const state = busy ? 'loading' : shelfStatus
  return <Button type="button" variant={compact ? 'secondary' : 'default'}
    className={'discover-add' + (compact ? ' discover-add--compact' : '')}
    data-add-state={state} aria-label={addLabels[state]} aria-describedby={describedBy}
    isPending={busy} disabled={(disabled && !busy) || shelfStatus === 'added'} onPress={add}>
    <span className="discover-add-icon" aria-hidden="true">{busy ? <Spinner className="discover-add-spinner" /> : shelfStatus === 'added' ? <Check /> : <Plus />}</span>
    <span className="discover-add-label" aria-hidden="true">
      <span data-label="ready">加入<span className="discover-add-suffix">书架</span></span>
      <span data-label="update">补充<span className="discover-add-suffix">书源</span></span>
      <span data-label="loading">{compact ? '加入中' : addLabels.loading}</span>
      <span data-label="added">{compact ? '已加入' : addLabels.added}</span>
    </span>
  </Button>
}

function captureResultAnchor(list: HTMLUListElement | null): ResultAnchor | undefined {
  if (!list || getComputedStyle(list).visibility !== 'visible' || !list.getClientRects().length) return
  const panel = list.closest<HTMLElement>('.reader-tab-content')
  const scroller = panel && getComputedStyle(panel).overflowY === 'auto' ? panel : document.scrollingElement as HTMLElement | null
  if (!scroller || scroller.scrollTop < 1) return
  const cutoff = scroller === panel ? panel.getBoundingClientRect().top :
    document.querySelector('.reader-header')?.getBoundingClientRect().bottom ?? 0
  // Both columns share a grid row. Locate its first visible book without
  // measuring every earlier cover on each stream update.
  let low = 0, high = list.children.length
  while (low < high) {
    const middle = (low + high) >>> 1
    const row = list.children[middle]
    if (row.getBoundingClientRect().bottom > cutoff) high = middle
    else low = middle + 1
  }
  const row = list.children[low]
  if (!row) return
  const top = row.getBoundingClientRect().top
  if (top < innerHeight) return { row, top, scroller, scrollTop: scroller.scrollTop }
}

function SourceVariants({ variants, title, choose, disabled }: { variants: SearchVariant[]; title: string; choose: (variant: SearchVariant) => void; disabled: boolean }) {
  const [open, setOpen] = useState(false)
  if (variants.length === 1) {
    return <span className="discover-single-source" title={variants[0].sourceName}>来自 {variants[0].sourceName}</span>
  }
  return <Popover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <Button variant="ghost" size="xs" className="discover-variants" aria-label={`《${title}》的 ${variants.length} 个来源`}>
        {variants.length} 个来源<ChevronDown aria-hidden="true" />
      </Button>
    </PopoverTrigger>
    <PopoverContent align="start" className="discover-source-popover max-w-[calc(100vw-2rem)]" aria-label={`《${title}》的可选来源`}>
      <div className="grid gap-1 p-1">
        <p className="font-medium">可选来源</p>
        <p className="text-xs text-muted-foreground">默认优先选章节更多的源，也可以指定来源。</p>
      </div>
      <ScrollArea className="max-h-48 **:data-[slot=scroll-area-viewport]:max-h-48">
        <ul className="grid gap-1 px-1 pb-1 text-sm">
          {variants.map(variant => <li key={variant.sourceId} className="flex min-w-0 items-center gap-2 rounded px-1 py-1">
            <Book className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span className="min-w-0 flex-1 wrap-anywhere">{variant.sourceName}</span>
            <Button size="xs" variant="ghost" disabled={disabled} aria-label={'从 ' + variant.sourceName + ' 加入书架'} onPress={() => {
              setOpen(false)
              choose(variant)
            }}>选用</Button>
          </li>)}
        </ul>
      </ScrollArea>
    </PopoverContent>
  </Popover>
}

const SearchResultRow = memo(function SearchResultRow({ result, shelfStatus, busy, disabled, setDetail, addResult }: {
  result: SearchResult; shelfStatus: SearchShelfStatus; busy: boolean; disabled: boolean; setDetail: (key: string) => void
  addResult: (result: SearchResult, preferred?: SearchVariant) => void
}) {
  const titleId = useId()
  const key = resultKey(result)
  return <li className="discover-result">
    <button type="button" className="discover-cover-trigger" aria-haspopup="dialog" aria-label={'查看《' + result.title + '》详情'} onClick={() => setDetail(key)}>
      <BookCover title={result.title} author={result.author} className="discover-result-cover" />
    </button>
    <div className="discover-result-copy">
      <h3 id={titleId} className="discover-result-title"><Button variant="ghost" className="discover-detail-trigger"
        aria-haspopup="dialog" aria-label={'查看《' + result.title + '》详情'} onPress={() => setDetail(key)}>{result.title}</Button></h3>
      <div className="discover-result-details">
        {result.author && <p title={result.author}>{result.author}</p>}
        <SourceVariants title={result.title} variants={result.variants} disabled={disabled} choose={variant => { void addResult(result, variant) }} />
      </div>
      {result.intro && <p className="discover-description line-clamp-2">{result.intro}</p>}
    </div>
    <AddToShelfButton compact busy={busy} shelfStatus={shelfStatus} disabled={disabled} describedBy={titleId}
      add={() => { void addResult(result) }} />
  </li>
})

function DiscoverSearchForm({ initialQuery, activeQuery, disabled, run }: {
  initialQuery: string; activeQuery?: string; disabled: boolean; run: (query: string) => void
}) {
  const [keyword, setKeyword] = useState(initialQuery)
  const searching = activeQuery === keyword.trim()
  return <ReaderSearchField id="discover-keyword" label="书名、作者或关键词" placeholder="搜索书名或作者"
    keyword={keyword} change={value => {
      setKeyword(value)
      if (!value.trim()) run('')
    }} action="搜索" readOnly={disabled} submit={() => run(keyword)}
    searching={searching} disabled={!keyword.trim() || disabled || searching} />
}

export default memo(function Discover({ books, offline, add, openDetail, expired, initialQuery = '' }: {
  books: ShelfBook[]
  offline: boolean
  add: (item: ShelfBook) => void
  openDetail: (item: ShelfBook) => void
  expired: () => void
  initialQuery?: string
}) {
  const [adding, setAdding] = useState<{ key: string; results: SearchState | null } | null>(null)
  const lastNotice = useRef<SearchState | null>(null)
  const [detail, setDetail] = useState('')
  const [confirmed, setConfirmed] = useState(() => new Map<string, ShelfMatch>())
  const shelfIds = useMemo(() => new Set(books.map(book => book.id)), [books])
  const onlineTitles = useMemo(() => new Set(books.filter(book => book.format === '在线')
    .map(book => bookIdentityKey(book.title, book.author)).filter(Boolean)), [books])
  const shelfStatus = (result: SearchResult) => searchShelfStatus(result, confirmed, shelfIds, onlineTitles)
  const addController = useRef<AbortController | null>(null)
  const displayed = useRef<SearchState | null>(null)
  const resultList = useRef<HTMLUListElement>(null)
  const resultAnchor = useRef<ResultAnchor | undefined>(undefined)
  const { search, state: settled, run } = useBookSearch(initialQuery, offline, expired, () => {
    if (!addController.current) resultAnchor.current = captureResultAnchor(resultList.current)
  })
  const pending = adding?.key ?? ''
  // The stream can keep merging results while a button or its dialog is busy.
  // Commit those changes together once the add finishes to avoid moving it.
  const status = adding ? adding.results : settled
  const loading = !!search && !status?.response?.complete && !status?.error && !offline
  useLayoutEffect(() => {
    displayed.current = status
    const anchor = resultAnchor.current
    resultAnchor.current = undefined
    if (!anchor?.row.isConnected || anchor.scroller.scrollTop !== anchor.scrollTop) return
    const change = anchor.row.getBoundingClientRect().top - anchor.top
    if (change) anchor.scroller.scrollTop += change
  }, [status])

  useEffect(() => () => addController.current?.abort(), [])

  function runSearch(query: string) {
    if (offline || addController.current) return
    setDetail('')
    run(query)
  }

  const addResult = useCallback(async (result: SearchResult, preferred?: SearchVariant) => {
    if (offline || addController.current || !result.variants.length) return
    const controller = new AbortController()
    addController.current = controller
    const key = resultKey(result)
    const variant = preferred ?? result.variants[0]
    setAdding({ key, results: displayed.current })
    try {
      const book = await request<ShelfBook>('/reader/books/online', {
        method: 'POST',
        json: JSON.stringify({
          ticket: variant.ticket,
          alternatives: result.variants.filter(other => other !== variant).map(other => other.ticket),
          preferLonger: !preferred && result.variants.length > 1 || undefined,
        }),
        signal: controller.signal,
      })
      if (controller.signal.aborted) return
      const match = shelfMatchKey(result)
      if (match) setConfirmed(old => {
        const existing = old.get(match)
        const sources = new Set(existing?.id === book.id ? existing.sources : [])
        for (const variant of result.variants) sources.add(variant.sourceId)
        return new Map(old).set(match, { id: book.id, sources })
      })
      setDetail('')
      add(book)
    } catch (error) {
      if (controller.signal.aborted) return
      if (error instanceof APIError && error.status === 401) { expired(); return }
      const message = error instanceof APIError && error.status === 400
        ? '搜索结果可能已过期，请重新搜索后再加入。'
        : errorText(error)
      toast.error('未能加入书架', { description: message })
    } finally {
      if (addController.current === controller) addController.current = null
      if (!controller.signal.aborted) {
        resultAnchor.current = captureResultAnchor(resultList.current)
        setAdding(null)
      }
    }
  }, [add, expired, offline])

  const response = status?.response
  const results = response?.results ?? []
  const hasResults = results.length > 0
  useEffect(() => {
    if (offline || !hasResults || !status?.error || lastNotice.current === status) return
    lastNotice.current = status
    toast.warning('已保留搜索结果', { description: status.error })
  }, [hasResults, offline, status])
  const currentDetail = detail && results.find(result => resultKey(result) === detail)
  const currentDetailBook = useMemo(() => {
    if (!currentDetail) return undefined
    const matchKey = shelfMatchKey(currentDetail)
    const matchedId = matchKey ? confirmed.get(matchKey)?.id : undefined
    if (matchedId) {
      const byId = books.find(book => book.id === matchedId)
      if (byId) return byId
    }
    const identity = bookIdentityKey(currentDetail.title, currentDetail.author)
    if (!identity) return undefined
    return books.find(book => book.format === '在线' && bookIdentityKey(book.title, book.author) === identity)
  }, [books, confirmed, currentDetail])
  const emptyTitle = !response?.available ? '暂无可用书源' : !response.searched ? '书源暂时没有响应' : '没有找到匹配的书'
  const emptyDescription = !response?.available ? '请联系管理员同步或添加可用于搜索的书源。'
    : !response.searched ? '可用书源都未成功返回，可以稍后重试。' : '可试试完整书名、作者名，或换一个关键词。'

  return <section className="book-discover reader-workspace">
    <h1 className="discover-page-heading">找书</h1>

    {offline ? <Alert><WifiOff aria-hidden="true" /><AlertTitle>当前处于离线模式</AlertTitle><AlertDescription>联网后即可搜索在线书籍。</AlertDescription></Alert> :
      <DiscoverSearchForm initialQuery={search?.query ?? initialQuery} activeQuery={loading ? search?.query : undefined}
        disabled={!!pending} run={runSearch} />}

    <p className="sr-only" role="status" aria-live="polite">
      {loading ? '正在同时搜索书源' : !offline && response ? `搜索结束，找到 ${results.length} 本书` : ''}
    </p>

    {!offline && search && <section className="discover-results-section" aria-labelledby="discover-results-title">
      <div className="discover-results-heading">
        <h2 id="discover-results-title" className="shelf-section-title">搜索结果 <span>{results.length} 本</span></h2>
        <p>{loading ? response ? `正在查找 · ${response.searched} 个书源已返回` : '正在连接书源…'
          : response ? `${response.searched} 个书源已返回` : ''}
          {!!response?.failed && ` · ${response.failed} 个未成功返回`}
        </p>
      </div>

      {loading && !hasResults ? <div className="discover-skeleton" aria-hidden="true">
        {[1, 2, 3].map(index => <div key={index}><Skeleton className="discover-skeleton-cover" /><span><Skeleton className="h-3.5 w-32 rounded-full" /><Skeleton className="h-2.5 w-20 rounded-full" /></span></div>)}
      </div> :
      <div className="discover-list-surface">
          {results.length ? <ul ref={resultList} className="discover-results-grid" role="list" aria-label="匹配的书籍">
            {results.map(result => {
              const key = resultKey(result)
              return <SearchResultRow key={key} result={result} shelfStatus={shelfStatus(result)} busy={pending === key}
                disabled={!!pending} setDetail={setDetail} addResult={addResult} />
            })}
          </ul> : status?.error ? <ResultError title="暂时无法搜索" message={status.error} retry={() => runSearch(search.query)} />
            : <div className="discover-empty">
            <span className="literary-glyph"><Search className="size-[18px]" aria-hidden="true" /></span>
            <div className="grid gap-1">
              <p className="font-medium">{emptyTitle}</p>
              <p className="text-sm text-muted-foreground">{emptyDescription}</p>
              {!response?.searched && <Button variant="link" className="h-auto w-fit p-0" onClick={() => runSearch(search.query)}>重试</Button>}
            </div>
          </div>}
      </div>}
    </section>}
    {currentDetail && <Dialog open onOpenChange={open => { if (!open) setDetail('') }}>
      <DialogContent className="reader-floating-panel discover-detail-panel">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere pr-6">{currentDetail.title}</DialogTitle>
          <DialogDescription>{currentDetail.author || '作者暂无'} · {currentDetail.variants.length} 个可用书源</DialogDescription>
        </DialogHeader>
        <div className="discover-detail-copy">
          <div className="discover-detail-book">
            <BookCover title={currentDetail.title} author={currentDetail.author} className="discover-detail-cover" />
            <div className="discover-detail-summary">
              <p>{currentDetail.intro || '书源暂未提供简介。'}</p>
              <SourceVariants title={currentDetail.title} variants={currentDetail.variants} disabled={!!pending}
                choose={variant => { void addResult(currentDetail, variant) }} />
            </div>
          </div>
        </div>
        <DialogFooter><Button variant="secondary" onPress={() => setDetail('')}>返回结果</Button>
          {currentDetailBook && <Button variant="outline" onPress={() => { setDetail(''); openDetail(currentDetailBook) }}>查看详情</Button>}
          <AddToShelfButton busy={pending === detail} shelfStatus={shelfStatus(currentDetail)} disabled={!!pending}
            add={() => { void addResult(currentDetail) }} />
        </DialogFooter>
      </DialogContent>
    </Dialog>}
  </section>
})
