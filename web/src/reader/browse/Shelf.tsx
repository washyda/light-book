import { memo, useDeferredValue, useMemo, useState } from 'react'
import { BookOpen, Check, ChevronRight, CloudDownload, Download, Ellipsis, FileInput, Info, Trash2, WifiOff } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { toast } from '@/components/ui/toast'
import { ResultError } from '@/components/ResultError'
import { errorText } from '@/api'
import { BookCover } from './BookCover'
import type { BookDownloads, DownloadJob } from '../offline/bookDownloads'
import { sameBookVersion } from '../models'
import type { ShelfBook } from '../models'
import { ContinueReading } from './ContinueReading'
import { ReaderSearchField } from './ReaderSearchField'
import './shelf.css'

type ShelfProps = {
  books: ShelfBook[]
  loading: boolean
  offline: boolean
  error: string
  retry: () => void
  open: (book: ShelfBook) => void
  openDetail: (book: ShelfBook) => void
  upload: () => void
  discover: (keyword?: string) => void
  selectDelete: (book: ShelfBook) => void
  downloads: BookDownloads
  openDownloads: () => void
  onReadIntent?: () => void
  onDetailIntent?: () => void
}

function readingProgress(book: ShelfBook) {
  return book.chapters > 0 ? Math.max(0, Math.min(100, (book.progress.chapter + book.progress.position) / book.chapters * 100)) : 0
}

type ShelfRowProps = {
  book: ShelfBook
  offline: boolean
  cached: BookDownloads['items'][string] | undefined
  job: DownloadJob | undefined
  startDownload: BookDownloads['start']
  open: (book: ShelfBook) => void
  openDetail: (book: ShelfBook) => void
  openDownloads: () => void
  selectDelete: (book: ShelfBook) => void
  onDetailIntent?: () => void
}

const ShelfRow = memo(function ShelfRow({ book, offline, cached, job, startDownload, open, openDetail, openDownloads, selectDelete, onDetailIntent }: ShelfRowProps) {
  const cacheCount = cached && sameBookVersion(book, cached.book) ? cached.chapters.length : 0
  const downloading = job?.state === 'queued' || job?.state === 'running'
  const completeCache = cacheCount > 0 && cacheCount === book.chapters
  const cacheLabel = completeCache ? '已离线' : downloading ? '下载中' : cacheCount > 0 ? '已缓存' : ''
  const progress = readingProgress(book)
  const chapterLabel = book.readAt ? '第 ' + (book.progress.chapter + 1) + ' 章' : '未开始'
  return <li className="shelf-list-row">
    <Button variant="ghost" className="shelf-book-link" aria-label={'查看 ' + book.title + ' 详情'} onHoverStart={onDetailIntent} onFocus={onDetailIntent} onClick={() => openDetail(book)}>
      <BookCover title={book.title} author={book.author} className="shelf-row-cover" />
      <span className="shelf-book-copy">
        <span className="shelf-book-name" title={book.title}>{book.title}</span>
        <span className="shelf-book-meta">
          <span className="shelf-book-byline">
            {book.author && <span className="shelf-book-author" title={book.author}>{book.author}</span>}
            <span className="shelf-book-detail">{book.format}</span>
            <span className="shelf-book-detail">{book.chapters} 章</span>
          </span>
          {cacheLabel && <span className="shelf-cache-flag" title={completeCache ? '整本离线' : downloading ? cacheLabel : '已缓存 ' + cacheCount + ' 章'}>
            {completeCache ? <Check /> : <Download />}<span>{cacheLabel}</span>
          </span>}
        </span>
      </span>
    </Button>
    <div className="shelf-row-state">
      <span>{chapterLabel}</span>
      {book.readAt && <Progress className="shelf-row-progress" aria-label={book.title + ' 阅读进度'} value={progress} />}
    </div>
    <DropdownMenu>
      <DropdownMenuTrigger asChild><Button size="icon" variant="ghost" className="shelf-row-more" aria-label={'更多 ' + book.title}><Ellipsis /></Button></DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="reader-list-popover">
        <DropdownMenuItem onSelect={() => open(book)}><BookOpen />{book.readAt ? '继续阅读' : '开始阅读'}</DropdownMenuItem>
        <DropdownMenuItem onSelect={() => openDetail(book)}><Info />书籍详情</DropdownMenuItem>
        {!offline && cacheCount < book.chapters && <DropdownMenuItem onSelect={() => {
          void startDownload(book).catch(err => toast.error('无法开始下载', { description: errorText(err) }))
          openDownloads()
        }} disabled={downloading}><Download />{cacheCount > 0 ? '补齐剩余章节' : '下载整本'}</DropdownMenuItem>}
        {(cacheCount > 0 || job) && <DropdownMenuItem onSelect={openDownloads}><CloudDownload />查看离线下载</DropdownMenuItem>}
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onSelect={() => selectDelete(book)}><Trash2 />{offline ? '移除离线副本' : '从书架移除'}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  </li>
})

export default memo(function Shelf({ books, loading, offline, error, retry, open, openDetail, upload, discover, selectDelete, downloads, openDownloads, onReadIntent, onDetailIntent }: ShelfProps) {
  const current = useMemo(() => books.find(book => book.readAt), [books])
  const [keyword, setKeyword] = useState('')
  const deferredKeyword = useDeferredValue(keyword)
  const needle = deferredKeyword.trim().normalize('NFKC').toLowerCase()
  const visibleBooks = useMemo(() => needle ? books.filter(book =>
    (book.title + ' ' + book.author).normalize('NFKC').toLowerCase().includes(needle)) : books, [books, needle])
  return <section className="reader-workspace shelf-workspace">
    <div className="shelf-page-heading">
      <div>
        <h1>我的书架</h1>
        <p aria-hidden={loading && !books.length || undefined}>{loading && !books.length ? '\u00a0' : `${books.length} 本书`}</p>
      </div>
      {!offline && <Button variant="secondary" className="shelf-import-action" onClick={upload}><FileInput />导入书籍</Button>}
    </div>
    {offline ? <input className="shelf-local-search" type="search" aria-label="筛选书架" placeholder="搜索书架中的书名或作者"
      value={keyword} onChange={event => setKeyword(event.target.value)} /> :
      <ReaderSearchField label="按书名或作者筛选书架" placeholder="输入书名或作者筛选书架" keyword={keyword} change={setKeyword}
        action="在线找书" disabled={!keyword.trim()} submit={() => discover(keyword.trim())} />}
    {offline && <Alert><WifiOff /><AlertTitle>离线模式</AlertTitle><AlertDescription>可阅读最近读过或已手动下载到此设备的章节。</AlertDescription></Alert>}
    {current && !needle && <ContinueReading book={current} open={open} onIntent={onReadIntent} />}
    {loading && !books.length ? <div className="shelf-list-surface shelf-list-skeleton" aria-label="正在加载书架" aria-busy="true">
      {[1, 2, 3].map(i => <div key={i}><Skeleton className="size-10 rounded-xl" /><span><Skeleton className="h-3.5 w-32 rounded-full" /><Skeleton className="h-2.5 w-20 rounded-full" /></span></div>)}
    </div> : visibleBooks.length ? <section className="shelf-group" aria-labelledby="shelf-all-heading">
      <h2 className="shelf-section-title" id="shelf-all-heading">{needle ? `匹配书籍（${visibleBooks.length}）` : '全部书籍'}</h2>
      <ul className="shelf-list-surface" role="list" aria-labelledby="shelf-all-heading">
        {visibleBooks.map(book => <ShelfRow key={book.id} book={book} offline={offline}
          cached={downloads.items[book.id]} job={downloads.jobs[book.id]} startDownload={downloads.start}
          open={open} openDetail={openDetail} openDownloads={openDownloads} selectDelete={selectDelete} onDetailIntent={onDetailIntent} />)}
      </ul>
    </section> : needle && books.length ? <div className="shelf-quiet-state" role="status">
      <p>书架中没有匹配的书籍</p><Button variant="link" onPress={() => setKeyword('')}>清除筛选</Button>
    </div> : error ? <ResultError className="shelf-list-surface" title="书架暂时不可用" message={error} retry={retry} /> : <div className="shelf-list-surface shelf-quiet-state">
      <span className="literary-glyph literary-glyph--prominent" aria-hidden="true"><BookOpen strokeWidth={1.6} /></span>
      <div>
        <p className="font-semibold">{offline ? '没有离线书籍' : '书架暂时没有书'}</p>
        <p className="text-sm text-muted-foreground">{offline ? '联网后，可在书架或阅读器下载书籍。' : '导入 TXT 或 EPUB，或者去找一本想读的书。'}</p>
        {!offline && <Button variant="link" className="shelf-empty-action" onClick={() => discover()}>在线找书<ChevronRight /></Button>}
      </div>
    </div>}
  </section>
})
