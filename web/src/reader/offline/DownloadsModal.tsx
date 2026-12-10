import { Spinner } from '@/components/ui/spinner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { toast } from '@/components/ui/toast'
import { ResultError } from '@/components/ResultError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Progress } from '@/components/ui/progress'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import {
  CircleAlert, Book, Check, Clock, CloudDownload, Download,
  FileDown, Pause, RefreshCw, Trash2, WifiOff, X,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { errorText } from '@/api'
import { formatCacheBytes } from './bookDownloads'
import type { BookDownloads, DownloadJob } from './bookDownloads'
import { offlineByteLimit } from './offlineStore'
import type { BookDetail } from '../models'

type Props = {
  opened: boolean
  onClose: () => void
  downloads: BookDownloads
  openBook: (book: BookDetail) => void
  offline: boolean
}

function Status({ job, complete }: { job?: DownloadJob; complete: boolean }) {
  if (job?.state === 'running') return <Badge variant="secondary"><Download />下载中</Badge>
  if (job?.state === 'queued') return <Badge variant="outline" className="download-quiet-status"><Clock />等待下载</Badge>
  if (job?.state === 'paused') return <Badge variant="outline" className="download-quiet-status"><Pause />已暂停</Badge>
  if (job?.state === 'error') return <Badge variant="destructive"><CircleAlert />下载未完成</Badge>
  if (complete) return <Badge variant="secondary"><Check />已下载</Badge>
  return <Badge variant="outline" className="download-quiet-status">部分章节</Badge>
}

export function DownloadsModal({ opened, onClose, downloads, openBook, offline }: Props) {
  const [confirm, setConfirm] = useState<string | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const { items, jobs, bytes, loading, storageError, refresh } = downloads
  useEffect(() => {
    if (opened) void refresh()
    else setConfirm(null)
  }, [opened, refresh])

  const ids = useMemo(() => {
    const list = [...new Set([...Object.keys(jobs), ...Object.keys(items)])]
    list.sort((a, b) => {
      const active = (id: string) => jobs[id]?.state === 'running' || jobs[id]?.state === 'queued'
      const order = Number(active(b)) - Number(active(a))
      if (order) return order
      const left = items[a]?.book ?? jobs[a]?.book
      const right = items[b]?.book ?? jobs[b]?.book
      return (right?.readAt ?? right?.addedAt ?? '').localeCompare(left?.readAt ?? left?.addedAt ?? '')
    })
    return list
  }, [items, jobs])
  const hasResults = ids.length > 0
  useEffect(() => {
    if (opened && hasResults && storageError) toast.warning('缓存列表未能刷新', { description: storageError })
  }, [hasResults, opened, storageError])

  async function resume(id: string) {
    try { await downloads.resume(id) }
    catch (err) { toast.error('下载未能继续', { description: errorText(err) }) }
  }

  async function remove(id: string) {
    setRemoving(id)
    try {
      await downloads.remove(id)
      setConfirm(null)
    } catch (err) {
      toast.error('缓存未能清除', { description: errorText(err) })
    } finally {
      setRemoving(null)
    }
  }

  function close() {
    setConfirm(null)
    onClose()
  }

  return <Dialog open={opened} onOpenChange={value => { if (!value && !removing) close() }}>
    <DialogContent className="download-modal gap-0 p-0 sm:max-w-[590px]" showCloseButton={false}
      onInteractOutside={e => { if (removing) e.preventDefault() }}
      onEscapeKeyDown={e => { if (removing) e.preventDefault() }}>
      <DialogHeader className="download-modal-header relative px-4 pt-4 pr-12 pb-3 sm:px-5 sm:pr-14">
        <DialogTitle>离线下载</DialogTitle>
        <DialogDescription className="sr-only">查看设备上的缓存书籍及下载任务。</DialogDescription>
        <DialogClose asChild><Button variant="ghost" size="icon" className="absolute top-3 right-3 size-9 rounded-full" aria-label="关闭离线下载" disabled={!!removing}><X /></Button></DialogClose>
      </DialogHeader>
      <ScrollArea className="download-scroll min-w-0"><div className="flex flex-col gap-4 px-4 pt-1 pb-5 sm:px-5">
        <Card size="sm" className="download-storage">
          <CardContent className="flex items-start gap-3">
            <FileDown className="mt-0.5 size-5 shrink-0 text-primary" strokeWidth={1.75} />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
                <p className="text-sm font-semibold">此设备上的离线书籍</p>
                <p className="text-xs text-muted-foreground">{formatCacheBytes(bytes)} / {formatCacheBytes(offlineByteLimit)}</p>
              </div>
              <Progress value={Math.min(100, bytes / offlineByteLimit * 100)} className="h-1.5" aria-label="离线缓存空间" />
              <p className="text-xs text-muted-foreground">已缓存 {Object.keys(items).length} 本，未完成的下载可以继续。</p>
            </div>
          </CardContent>
        </Card>

        {offline && <Alert><WifiOff /><AlertDescription>当前未联网。已保存的章节可以正常阅读。</AlertDescription></Alert>}
        {storageError && !hasResults ? <ResultError title="暂时无法读取缓存" message={storageError} retry={() => { void refresh() }} /> : loading && !ids.length && !storageError ? <div className="flex flex-col gap-2.5" aria-label="正在读取离线书籍">
          <Skeleton className="h-[82px]" /><Skeleton className="h-[82px]" />
        </div> : !ids.length && !storageError ? <div className="flex flex-col items-center gap-2 py-6">
          <span className="grid size-12 place-items-center rounded-[var(--radius-md)] bg-[var(--accent-soft)] text-primary"><CloudDownload size={23} strokeWidth={1.65} /></span>
          <p className="text-sm font-semibold">还没有离线书籍</p>
          <p className="text-center text-sm text-muted-foreground">在书架或阅读器选择要下载的书籍或章节。</p>
        </div> : ids.length > 0 && <ul className="download-list" aria-label="离线书籍与下载队列">
          {ids.map(id => {
            const item = items[id]
            const job = jobs[id]
            const book = item?.book ?? job?.book
            if (!book) return null
            const cached = item?.chapters.length ?? 0
            const complete = cached >= book.chapters
            const active = job?.state === 'running' || job?.state === 'queued'
            const percentage = job ? job.done / Math.max(1, job.total) * 100 : cached / Math.max(1, book.chapters) * 100
            return <li key={id} className="download-row">
              <div className="flex flex-col gap-2.5">
                <div className="flex items-start justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className="book-mark grid size-8 place-items-center rounded-[10px]" aria-hidden="true"><Book size={17} strokeWidth={1.8} /></span>
                    <div className="min-w-0 space-y-0.5">
                      <p className="truncate text-sm font-semibold" title={book.title}>{book.title}</p>
                      <p className="truncate text-xs text-muted-foreground" title={job?.message}>
                        {job?.message || `已缓存 ${cached} / ${book.chapters} 章${item ? ' · ' + formatCacheBytes(item.bytes) : ''}`}
                      </p>
                    </div>
                  </div>
                  <Status job={job} complete={complete} />
                </div>

                {(!complete || job) && <Progress
                  className={'h-[5px]' + (job?.state === 'error' ? ' download-progress-error' : '')} value={Math.min(100, percentage)}
                  aria-label={book.title + (job ? '下载任务进度' : '已缓存进度')}
                />}
                {job?.state === 'running' && <p className="text-xs text-muted-foreground">本次任务已完成 {job.done} / {job.total} 章</p>}

                {confirm === id ? <div className="flex flex-col gap-1.5">
                  <p className="text-xs text-muted-foreground">本机缓存会被移除，不影响你的在线书架。</p>
                  <div className="flex flex-wrap gap-1.5">
                    <Button variant="destructive" size="sm" disabled={removing === id} aria-busy={removing === id} onClick={() => { void remove(id) }}>{removing === id && <Spinner aria-hidden="true" />}确认清除</Button>
                    <Button variant="ghost" size="sm" disabled={removing === id} onClick={() => setConfirm(null)}>取消</Button>
                  </div>
                </div> : <div className="flex flex-wrap gap-1.5">
                  {item && cached > 0 && <Button variant="secondary" size="sm" aria-label={'离线阅读 ' + book.title}
                    onClick={() => { close(); openBook(item.book) }}
                  ><Book />阅读</Button>}
                  {active ? <Button variant="secondary" size="sm" aria-label={'暂停下载 ' + book.title}
                    onClick={() => downloads.cancel(id)}
                  ><Pause />暂停</Button> : !complete && <Button variant="secondary" size="sm"
                    disabled={offline || !!removing}
                    aria-label={(job ? '继续下载 ' : '下载剩余章节 ') + book.title}
                    onClick={() => { void resume(id) }}
                  >{job?.state === 'error' ? <RefreshCw /> : <Download />}{job?.state === 'error' ? '重试' : job ? '继续下载' : '下载剩余章节'}</Button>}
                  {(item || (job && !active)) && <Button variant="ghost" size="sm"
                    disabled={!!removing} aria-label={'清除离线缓存 ' + book.title} onClick={() => setConfirm(id)}
                  ><Trash2 />清除</Button>}
                </div>}
              </div>
            </li>
          })}
        </ul>}

        <p className="text-xs text-muted-foreground">下载时保持轻阅打开。退出登录会清除这个账号在本机的离线副本。</p>
      </div></ScrollArea>
    </DialogContent>
  </Dialog>
}

export default DownloadsModal
