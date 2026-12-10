import { WifiOff } from 'lucide-react'
import { memo, useMemo, useState } from 'react'
import { ContinueReading } from './ContinueReading'
import { ReaderSearchField } from './ReaderSearchField'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { BookCover } from './BookCover'
import { bookIdentityKey } from './searchResults'
import { recommendations } from './recommendations'
import type { RecommendationChannel } from './recommendations'
import type { ShelfBook } from '../models'
import './readerHome.css'

type Props = {
  books: ShelfBook[]
  offline: boolean
  open: (book: ShelfBook) => void
  openDetail: (book: ShelfBook) => void
  discover: (keyword?: string) => void
  onReadIntent?: () => void
  onDetailIntent?: () => void
}

const channels = [{ value: 'male', label: '男频' }, { value: 'female', label: '女频' }] as const

const RecommendationPicks = memo(function RecommendationPicks({ books, offline, openDetail, discover, onDetailIntent }: Omit<Props, 'open' | 'onReadIntent'>) {
  const [channel, setChannel] = useState<RecommendationChannel>('male')
  const shelfIndex = useMemo(() => {
    const map = new Map<string, ShelfBook>()
    for (const item of books) {
      const key = bookIdentityKey(item.title, item.author)
      if (key && !map.has(key)) map.set(key, item)
    }
    return map
  }, [books])

  return <section className="reader-home-picks" aria-labelledby="home-picks-heading">
    <Tabs className="reader-home-channels" variant="primary" value={channel} onValueChange={value => {
      if (value === 'male' || value === 'female') setChannel(value)
    }}>
      <div className="reader-home-section-head">
        <div><h2 id="home-picks-heading">推荐书单</h2>
          {offline && <p><WifiOff aria-hidden="true" />联网后可查找书源</p>}
        </div>
        <TabsList aria-label="推荐频道">{channels.map(({ value, label }) =>
          <TabsTrigger key={value} value={value}>{label}</TabsTrigger>)}</TabsList>
      </div>
      {channels.map(({ value, label }) => <TabsContent key={value} value={value} className="reader-home-channel-panel">
        <ul className="reader-home-grid" role="list" aria-label={label + '推荐书单'}>
          {recommendations[value].map(book => {
            const saved = shelfIndex.get(bookIdentityKey(book.title, book.author))
            const content = <>
              <BookCover className="reader-home-cover" title={book.title} author={book.author} />
              <span className="reader-home-card-copy">
                <span className="reader-home-category">{book.category}</span>
                <strong>{book.title}</strong>
                <small>{book.author}</small>
                <span className="reader-home-blurb">{book.blurb}</span>
              </span>
            </>
            return <li key={book.title}>
              {offline && !saved ? <div className="reader-home-card">{content}</div> :
                <Button variant="ghost" className="reader-home-card" onHoverStart={saved ? onDetailIntent : undefined}
                  onPress={() => saved ? openDetail(saved) : discover(book.title)}
                  aria-label={saved ? `查看《${book.title}》详情` : `查找《${book.title}》`}>{content}</Button>}
            </li>
          })}
        </ul>
      </TabsContent>)}
    </Tabs>
  </section>
})

export default memo(function ReaderHome({ books, offline, open, openDetail, discover, onReadIntent, onDetailIntent }: Props) {
  const [keyword, setKeyword] = useState('')
  const current = useMemo(() => books.find(book => book.readAt), [books])

  return <section className="reader-workspace reader-home">
    <div className="reader-home-intro">
      <h1>首页</h1>
      {!offline && <ReaderSearchField label="搜索书名或作者" placeholder="搜索书名或作者" keyword={keyword} change={setKeyword}
        action="找书" disabled={!keyword.trim()} submit={() => discover(keyword.trim())} />}
    </div>

    {current && <ContinueReading book={current} open={open} onIntent={onReadIntent} />}

    <RecommendationPicks books={books} offline={offline} openDetail={openDetail} discover={discover} onDetailIntent={onDetailIntent} />
  </section>
})
