import { ArrowDownUp, ListTree, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import ReaderChapterList from './ReaderChapterList'

type ContentsProps = {
  open: boolean
  onOpenChange: (value: boolean) => void
  titles: readonly string[]
  chapter: number
  cachedIndices: readonly number[]
  offline: boolean
  phone: boolean
  theme: string
  restoreFocus: () => void
  choose: (index: number) => void
}

function ContentsSearch({ titles, chapter, cachedIndices, offline, reverse, choose }: Pick<ContentsProps,
  'titles' | 'chapter' | 'cachedIndices' | 'offline' | 'choose'> & { reverse: boolean }) {
  const [query, setQuery] = useState('')
  const cached = useMemo(() => new Set(cachedIndices), [cachedIndices])
  const chapters = useMemo(() => titles.flatMap((title, index) =>
    offline && !cached.has(index) ? [] : [{ index, title, searchable: title.normalize('NFKC').toLowerCase() }]), [titles, offline, cached])
  const needle = query.trim().normalize('NFKC').toLowerCase()
  const items = useMemo(() => {
    const number = /^\d+$/.test(needle) ? Number(needle) : undefined
    const rows = needle ? chapters.filter(row => row.index + 1 === number || row.searchable.includes(needle)) : chapters
    return reverse ? rows.slice().reverse() : rows
  }, [chapters, needle, reverse])
  return <>
    <label className="reader-toc-search">
      <Search aria-hidden="true" size={16} />
      <input type="search" aria-label="搜索章节名称或章号" placeholder="搜索章节名称或章号" value={query}
        autoComplete="off" onChange={event => setQuery(event.target.value)} />
    </label>
    <ReaderChapterList items={items} chapter={chapter} cached={cached} emptyText={needle ? '没有匹配的章节' : offline ? '没有已缓存的章节' : '暂无章节'} choose={choose} />
  </>
}

export default function ReaderContents({ open, onOpenChange, phone, theme, restoreFocus, ...contents }: ContentsProps) {
  const [reverse, setReverse] = useState(false)
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent className="reader-floating-panel reader-toc" backdropVariant="opaque" data-reader-overlay-theme={theme}
      onCloseAutoFocus={event => { event.preventDefault(); restoreFocus() }}>
      <DialogHeader className="reader-toc-header">
        <DialogTitle className="flex items-center gap-2">{!phone && <ListTree className="size-5" aria-hidden="true" />}章节目录</DialogTitle>
        <Button variant="ghost" size="sm" className="reader-toc-order" aria-label={reverse ? '倒序，切换为正序' : '正序，切换为倒序'}
          onPress={() => setReverse(value => !value)}><ArrowDownUp aria-hidden="true" />{reverse ? '倒序' : '正序'}</Button>
        <DialogDescription className="sr-only">{contents.offline ? '离线时仅显示此设备已缓存的章节。' : '搜索或滚动目录并选择章节。'}</DialogDescription>
      </DialogHeader>
      {open && <ContentsSearch {...contents} reverse={reverse} />}
    </DialogContent>
  </Dialog>
}
