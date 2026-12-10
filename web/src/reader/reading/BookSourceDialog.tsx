import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toast'
import { ResultError } from '@/components/ResultError'
import { ArrowLeftRight, Check, CircleAlert, RefreshCw, Search } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { APIError, errorText, isAbortError } from '@/api'
import ReaderPanelBack from './ReaderPanelBack'
import type { BookSource, ShelfBook } from '../models'
import type { ReadingPalette } from './readerPreferences'
import { ApproximateSourceMatchError, streamBookSources } from './streamBookSources'
import type { BookSourceUpdate } from './streamBookSources'

type SourceCheck = NonNullable<BookSourceUpdate['checks']>[number]
type SourceState = { sources: BookSource[]; checks: Map<string, SourceCheck>; finished: number; notice?: string; error?: string }

function mergeChoices(previous: BookSource[], next: BookSource[] | undefined) {
  if (!next?.length) return previous
  const bySource = new Map(previous.map(source => [source.sourceId, source]))
  for (const source of next) bySource.set(source.sourceId, source)
  return [...bySource.values()]
}

export default function BookSourceDialog({ book, close, backToMenu, restoreFocus, switchTo, refreshCurrent, expired, cached, theme }: {
  book: ShelfBook
  close: () => void
  backToMenu?: () => void
  restoreFocus: () => void
  switchTo: (sourceId: string, confirmApproximate?: boolean) => Promise<void>
  refreshCurrent?: () => Promise<void>
  expired: () => void
  cached: boolean
  theme: ReadingPalette
}) {
  const { id, sourceId, sourceRevision = 0 } = book
  const [query, setQuery] = useState({ count: 0, refresh: false })
  const [result, setResult] = useState<SourceState>(() => ({ sources: [], checks: new Map(), finished: -1 }))
  const [selected, setSelected] = useState('')
  const [refreshingCatalog, setRefreshingCatalog] = useState(false)
  const [confirmation, setConfirmation] = useState<{ sourceId: string; title: string }>()
  const notified = useRef(-1)
  const discovery = useRef<AbortController | null>(null)
  const busyRef = useRef(false)
  const actionBusy = !!selected || refreshingCatalog
  const loading = result.finished !== query.count

  useEffect(() => {
    const controller = new AbortController()
    discovery.current = controller
    void streamBookSources({ id, sourceId, sourceRevision }, query.refresh, update => {
      if (controller.signal.aborted) return
      if (update.sourceRevision !== sourceRevision || update.sourceId !== sourceId) {
        throw new APIError(409, '这本书的来源已在其他窗口变更，请重新打开书籍。')
      }
      setResult(previous => {
        const checks = update.checks?.length ? new Map(previous.checks) : previous.checks
        for (const check of update.checks ?? []) checks.set(check.sourceId, check)
        return {
          sources: mergeChoices(previous.sources, update.sources), checks,
          finished: update.complete ? query.count : previous.finished,
          notice: update.notice ?? previous.notice,
        }
      })
    }, controller.signal).catch((err: unknown) => {
      if (controller.signal.aborted) return
      if (err instanceof APIError && err.status === 401) expired()
      else setResult(previous => ({ ...previous, finished: query.count, error: errorText(err) }))
    })
    return () => controller.abort()
  }, [id, sourceId, sourceRevision, query, expired])

  async function choose(target: string, confirmApproximate = false) {
    if (busyRef.current) return
    busyRef.current = true
    if (loading) {
      discovery.current?.abort()
      setResult(previous => ({ ...previous, finished: query.count }))
    }
    setSelected(target)
    setConfirmation(undefined)
    try { await switchTo(target, confirmApproximate) }
    catch (err) {
      if (isAbortError(err)) return
      if (err instanceof ApproximateSourceMatchError) setConfirmation({ sourceId: target, title: err.candidateTitle })
      else if (err instanceof APIError && err.status === 401) expired()
      else toast.error('换源未完成', { description: errorText(err) })
    } finally {
      busyRef.current = false
      setSelected('')
    }
  }

  async function reloadCurrentCatalog() {
    if (!refreshCurrent || busyRef.current) return
    busyRef.current = true
    setRefreshingCatalog(true)
    setConfirmation(undefined)
    try { await refreshCurrent() }
    catch (err) {
      if (isAbortError(err)) return
      if (err instanceof APIError && err.status === 401) expired()
      else toast.error('刷新目录失败', { description: errorText(err) })
    } finally {
      busyRef.current = false
      setRefreshingCatalog(false)
    }
  }

  function refresh() {
    setConfirmation(undefined)
    setResult(previous => ({ ...previous, error: undefined, notice: undefined, checks: new Map([...previous.checks].filter(([, check]) => check.state === 'ready')) }))
    setQuery(previous => ({ count: previous.count + 1, refresh: true }))
  }

  const sources = result.sources
  const hasResults = sources.length > 0
  const notice = result.error ?? result.notice
  useEffect(() => {
    if (!hasResults || loading || !notice || notified.current === result.finished) return
    notified.current = result.finished
    toast.warning('已保留可用书源', { description: notice })
  }, [hasResults, loading, notice, result.finished])
  const hasAlternative = sources.some(source => source.sourceId !== sourceId && source.available !== false)
  return <Dialog open onOpenChange={open => { if (!open && !busyRef.current) close() }}>
    <DialogContent className="reader-floating-panel reader-source-panel" backdropVariant="opaque" data-reader-overlay-theme={theme}
      showCloseButton={!actionBusy} onEscapeKeyDown={e => { if (busyRef.current) e.preventDefault() }}
      onInteractOutside={e => { if (busyRef.current) e.preventDefault() }}
      onCloseAutoFocus={e => { e.preventDefault(); restoreFocus() }}>
      <DialogHeader className={backToMenu ? 'reading-panel-heading' : 'pr-10'}>
        {backToMenu && <ReaderPanelBack onBack={backToMenu} disabled={actionBusy} />}
        <div className="reading-panel-heading-copy">
          <DialogTitle className="flex items-center gap-2">{!backToMenu && <ArrowLeftRight className="size-5 text-primary" aria-hidden="true" />}切换书源</DialogTitle>
          <DialogDescription className="reading-panel-subtitle">准备好新章节后才会替换正文。{cached ? '切换后需重新下载离线章节。' : ''}</DialogDescription>
        </div>
      </DialogHeader>
      {loading && !sources.length ? <div role="status" aria-label="正在读取已知书源" className="grid gap-2">
        <Skeleton className="h-11" /> <Skeleton className="h-11" />
      </div> : sources.length > 0 && <ScrollArea className="min-h-0 min-w-0 **:data-[slot=scroll-area-viewport]:max-h-[min(42dvh,21rem)]">
        <ul aria-label="可用书源" className="divide-y pr-3">
          {sources.map(source => {
            const active = source.sourceId === sourceId
            const busy = selected === source.sourceId
            const check = result.checks.get(source.sourceId)
            const count = active ? source.chapters ?? book.chapters : check?.chapters
            const countLabel = count ? `${check?.partial ? '至少 ' : ''}${count} 章` : source.available === false ? '' :
              check?.state === 'unavailable' || !loading ? '章数暂不可用' : '正在核验章数…'
            return <li key={source.sourceId} className="flex min-w-0 items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <p className="text-sm font-medium wrap-anywhere">{source.sourceName || '当前书源'}</p>
                {(countLabel || source.available === false) && <p className="text-xs tabular-nums text-muted-foreground">
                  {countLabel}{source.available === false && (countLabel ? ' · 书源不可用' : '书源不可用')}
                </p>}
              </div>
              {active ? <div className="flex shrink-0 items-center gap-1.5">
                {refreshCurrent && source.available !== false && <Button variant="ghost" size="sm" disabled={actionBusy} aria-busy={refreshingCatalog}
                  onPress={() => { void reloadCurrentCatalog() }}>
                  {refreshingCatalog ? <Spinner aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}刷新目录
                </Button>}
                <Badge variant="secondary"><Check />当前</Badge>
              </div> : source.available !== false &&
                <Button variant="outline" size="sm" className="w-[5.5rem] shrink-0" disabled={actionBusy} aria-busy={busy}
                  aria-label={'切换到 ' + source.sourceName} onPress={() => { void choose(source.sourceId) }}>
                  {busy && <Spinner aria-hidden="true" />}{busy ? '切换中' : '切换'}
                </Button>}
            </li>
          })}
        </ul>
      </ScrollArea>}
      {!loading && !hasAlternative && !result.error && !result.notice && <p className="text-sm text-muted-foreground">
        {query.refresh ? '这次没有找到更多可切换的同名同作者书源。' : '暂无已保存的备用书源，可以再查找。'}
      </p>}
      {result.notice && !hasResults && !result.error && <p className="text-sm text-muted-foreground" role="status">{result.notice}</p>}
      {result.error && !hasResults && <ResultError title="暂时无法读取书源" message={result.error} className="px-0" />}
      {confirmation && <Alert><CircleAlert /><AlertDescription>
        新书源没能确认当前章，将从「{confirmation.title}」开头继续。
      </AlertDescription></Alert>}
      <DialogFooter className="gap-2">
        {confirmation ? <>
          <Button variant="outline" onPress={() => setConfirmation(undefined)}>先不切换</Button>
          <Button onPress={() => { void choose(confirmation.sourceId, true) }}>仍然切换</Button>
        </> : <Button variant="outline" disabled={loading && query.refresh || actionBusy} onPress={refresh}>
          {loading && query.refresh ? <Spinner aria-hidden="true" /> : <Search />}{loading && query.refresh ? '正在查找…' : '查找更多书源'}
        </Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>
}
