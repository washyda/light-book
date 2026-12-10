import { buttonVariants } from '@heroui/react'
import { useCallback, useLayoutEffect, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { Badge } from '@/components/ui/badge'

type ReaderChapterItem = { index: number; title: string }
const ROW = 44
const OVERSCAN = 5
const normalRow = buttonVariants({ variant: 'ghost', size: 'sm' })
const selectedRow = buttonVariants({ variant: 'secondary', size: 'sm' })

export default function ReaderChapterList({ items, chapter, cached, emptyText, choose }: {
  items: readonly ReaderChapterItem[]; chapter: number; cached: ReadonlySet<number>
  emptyText: string; choose: (index: number) => void
}) {
  const viewport = useRef<HTMLDivElement>(null)
  const frame = useRef(0)
  const focusRow = useRef<number | null>(null)
  const [slice, setSlice] = useState({ from: 0, to: 18 })

  const update = useCallback((el: HTMLDivElement) => {
    const from = Math.max(0, Math.floor(el.scrollTop / ROW) - OVERSCAN)
    const to = Math.min(items.length, Math.ceil((el.scrollTop + Math.max(el.clientHeight, ROW)) / ROW) + OVERSCAN)
    setSlice(old => old.from === from && old.to === to ? old : { from, to })
  }, [items.length])

  useLayoutEffect(() => {
    focusRow.current = null
    const el = viewport.current
    if (!el) return
    const current = items.findIndex(item => item.index === chapter)
    el.scrollTop = current < 0 ? 0 : Math.max(0, current * ROW - (el.clientHeight - ROW) / 2)
    update(el)
    const observer = new ResizeObserver(() => update(el))
    observer.observe(el)
    return () => { observer.disconnect(); cancelAnimationFrame(frame.current) }
  }, [chapter, items, update])

  useLayoutEffect(() => {
    if (focusRow.current === null) return
    const row = viewport.current?.querySelector<HTMLButtonElement>(`[data-toc-row="${focusRow.current}"]`)
    if (row) { row.focus({ preventScroll: true }); focusRow.current = null }
  })

  function keyDown(event: KeyboardEvent<HTMLDivElement>) {
    const el = viewport.current
    if (!el || !items.length || event.altKey || event.ctrlKey || event.metaKey) return
    const active = event.target instanceof HTMLElement ? Number(event.target.dataset.tocRow) : NaN
    const current = Number.isFinite(active) ? active : Math.floor(el.scrollTop / ROW)
    const target = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 :
      event.key === 'ArrowDown' ? current + (Number.isFinite(active) ? 1 : 0) : event.key === 'ArrowUp' ? current - 1 : undefined
    if (target === undefined) return
    event.preventDefault()
    const index = Math.max(0, Math.min(items.length - 1, target))
    if (index * ROW < el.scrollTop) el.scrollTop = index * ROW
    if ((index + 1) * ROW > el.scrollTop + el.clientHeight) el.scrollTop = (index + 1) * ROW - el.clientHeight
    const mounted = el.querySelector<HTMLButtonElement>(`[data-toc-row="${index}"]`)
    if (mounted) mounted.focus({ preventScroll: true })
    else focusRow.current = index
    update(el)
  }

  return <div className="reader-toc-scroll" ref={viewport} role="region" aria-label="章节列表" tabIndex={0}
    onKeyDown={keyDown} onScroll={event => {
      const el = event.currentTarget
      cancelAnimationFrame(frame.current)
      frame.current = requestAnimationFrame(() => update(el))
    }}>
    {!items.length ? <p className="p-3 text-sm text-muted-foreground">{emptyText}</p> :
      <ul role="list" style={{ paddingBlockStart: slice.from * ROW, paddingBlockEnd: Math.max(0, items.length - slice.to) * ROW }}>
        {items.slice(slice.from, slice.to).map(({ index, title }, offset) => <li key={index} style={{ height: ROW }}
          aria-posinset={slice.from + offset + 1} aria-setsize={items.length}>
          <button type="button" className={(chapter === index ? selectedRow : normalRow) + ' reader-toc-item'}
            data-toc-row={slice.from + offset} aria-current={chapter === index ? 'location' : undefined} onClick={() => choose(index)}>
            <span className="truncate">{title}</span>
            {cached.has(index) && <Badge variant="outline" className="ml-auto">已离线</Badge>}
          </button>
        </li>)}
      </ul>}
  </div>
}
