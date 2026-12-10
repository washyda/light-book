import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { memo, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react'
import type { Ref } from 'react'
import type { Chapter } from '../models'
import { readTextAnchor, readingParagraphs, rememberTextAnchor } from './continuousPosition'
import type { TextReadingAnchor } from './continuousPosition'
import './continuousReader.css'

type Direction = -1 | 1
export type ContinuousAnchor = TextReadingAnchor
export type ContinuousReaderHandle = { getAnchor: () => ContinuousAnchor | undefined; savePosition: () => void; scrollByPage: (direction: Direction, behavior?: ScrollBehavior) => void }
type ContinuousChapter = { data: Chapter; cached: boolean }
export type ContinuousProgress = ContinuousChapter & { chapter: number; position: number }
type Entry = ContinuousChapter & { index: number }
const retainedChapters = 24
const reducedMotionQuery = typeof matchMedia === 'function' ? matchMedia('(prefers-reduced-motion: reduce)') : null

function trimChapters(entries: Entry[], active: number) {
  if (entries.length <= retainedChapters) return entries
  const center = entries.findIndex(entry => entry.index === active)
  if (center < 0) return entries
  const from = Math.max(0, Math.min(entries.length - retainedChapters, center - retainedChapters / 2))
  return entries.slice(from, from + retainedChapters)
}

type Alignment = { anchor: ContinuousAnchor; y: number }
type Props = {
  ref?: Ref<ContinuousReaderHandle>
  startIndex: number
  startContent: Chapter
  startCached?: boolean
  startPosition: number
  initialAnchor?: ContinuousAnchor
  restoreSaved?: boolean
  anchorKey: string
  canPersistAnchor?: () => boolean
  phone: boolean
  layoutKey: string
  headingRef?: Ref<HTMLHeadingElement>
  adjacent: (chapter: number, direction: Direction) => number | undefined
  load: (index: number, signal: AbortSignal) => Promise<ContinuousChapter>
  onProgress: (active: ContinuousProgress) => void
}

const ChapterText = memo(function ChapterText({ text }: { text: string }) {
  return <div className="chapter-copy">{readingParagraphs(text).map((line, i) => <p key={i}>{line}</p>)}</div>
})

const Section = memo(function Section({ chapter, header, previous }: {
  chapter: Entry; header?: Ref<HTMLHeadingElement>; previous?: number
}) {
  return <section className="reader-continuous-chapter" data-reader-section={chapter.index} aria-label={chapter.data.title}>
    <header className="reader-continuous-heading">
      {previous !== undefined && <span className="reader-continuous-marker">第 {chapter.index + 1} 章{chapter.cached && chapter.index - previous > 1 ? ' · 中间章节未缓存' : ''}</span>}
      <h1 className="chapter-title font-semibold" tabIndex={-1} ref={header}>{chapter.data.title}</h1>
    </header>
    <ChapterText text={chapter.data.text} />
  </section>
})

function firstIndex(size: number, predicate: (index: number) => boolean) {
  let low = 0, high = size
  while (low < high) {
    const middle = (low + high) >>> 1
    if (predicate(middle)) high = middle
    else low = middle + 1
  }
  return low
}

function paragraphAt(section: Element, y: number, chapter: number): Alignment {
  const paragraphs = section.querySelector('.chapter-copy')?.children
  if (!paragraphs?.length || y < paragraphs[0].getBoundingClientRect().top) {
    return { anchor: { chapter, paragraph: -1, offset: 0 }, y: section.getBoundingClientRect().top }
  }
  const paragraph = Math.min(paragraphs.length - 1, firstIndex(paragraphs.length, i => paragraphs[i].getBoundingClientRect().bottom > y))
  const line = paragraphs[paragraph]
  const node = line.firstChild
  if (!(node instanceof Text) || node.length <= 1) return { anchor: { chapter, paragraph, offset: 0 }, y: line.getBoundingClientRect().top }
  const range = document.createRange()
  const rectAt = (index: number) => {
    range.setStart(node, index)
    range.setEnd(node, index + 1)
    return range.getBoundingClientRect()
  }
  // The middle of a wrapped multi-line paragraph remains a useful anchor
  // after changing type size. A search by line geometry doesn't walk every glyph.
  let offset = Math.min(node.length - 1, firstIndex(node.length, i => rectAt(i).bottom > y + 1))
  if (offset > 0 && /[\uDC00-\uDFFF]/.test(node.data[offset])) offset--
  return { anchor: { chapter, paragraph, offset }, y: rectAt(offset).top }
}

function textTop(section: Element, anchor: ContinuousAnchor) {
  if (anchor.paragraph < 0) return section.getBoundingClientRect().top
  const paragraph = section.querySelector('.chapter-copy')?.children[anchor.paragraph]
  if (!paragraph) return undefined
  const node = paragraph.firstChild
  if (!(node instanceof Text) || node.length === 0) return paragraph.getBoundingClientRect().top
  const range = document.createRange()
  const offset = Math.min(anchor.offset, node.length - 1)
  range.setStart(node, offset)
  range.setEnd(node, offset + 1)
  return range.getBoundingClientRect().top
}

export default function ContinuousReader({ ref, startIndex, startContent, startCached = false, startPosition, restoreSaved = true,
  initialAnchor, anchorKey, canPersistAnchor, phone, layoutKey, headingRef, adjacent, load, onProgress }: Props) {
  const [sections, setSections] = useState<Entry[]>(() => [{ index: startIndex, data: startContent, cached: startCached }])
  const [active, setActive] = useState(startIndex)
  const [failed, setFailed] = useState<Set<number>>(() => new Set())
  const [retry, setRetry] = useState(0)
  const frame = useRef<HTMLDivElement>(null)
  const article = useRef<HTMLElement>(null)
  const visible = useRef<Alignment | undefined>(undefined)
  const windowChange = useRef<{ chapter: number; documentTop: number } | undefined>(undefined)
  const lastLayout = useRef(layoutKey)
  const anchoredScroll = useRef(0)
  const initial = useRef({ index: startIndex, position: startPosition, anchor: initialAnchor, restoreSaved })
  const restored = useRef(false)
  const frameId = useRef(0)
  const latest = useRef({ adjacent, load, onProgress, phone, canPersistAnchor })
  const snapshot = useRef<{ value: ContinuousProgress; time: number } | undefined>(undefined)
  const anchorStore = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const sectionsRef = useRef(sections)
  const planned = useRef(sections)

  useLayoutEffect(() => {
    latest.current = { adjacent, load, onProgress, phone, canPersistAnchor }
    sectionsRef.current = sections
  }, [adjacent, canPersistAnchor, load, onProgress, phone, sections])

  const scroller = useCallback(() => latest.current.phone && frame.current ? frame.current : window, [])
  const metrics = useCallback(() => {
    const target = scroller()
    if (target instanceof HTMLElement) {
      const rect = target.getBoundingClientRect()
      return { top: rect.top, height: rect.height }
    }
    const header = article.current?.closest('.reading-screen:not([data-wide-reading])')?.querySelector('.reading-top')
    const top = Math.max(0, header?.getBoundingClientRect().bottom ?? 0)
    return { top, height: Math.max(1, window.innerHeight - top) }
  }, [scroller])
  const elementAt = useCallback((index: number) => article.current?.querySelector<HTMLElement>(`[data-reader-section="${index}"]`), [])
  const shift = useCallback((delta: number) => {
    if (Math.abs(delta) < .8 || !Number.isFinite(delta)) return
    const target = scroller()
    const old = target instanceof HTMLElement ? target.scrollTop : window.scrollY
    target.scrollTo({ top: old + delta, behavior: 'instant' })
  }, [scroller])

  const restore = useCallback((anchor: Alignment) => {
    const element = elementAt(anchor.anchor.chapter)
    const y = element && textTop(element, anchor.anchor)
    if (typeof y === 'number') shift(y - anchor.y)
  }, [elementAt, shift])

  const scrollOffset = useCallback(() => {
    const target = scroller()
    return target instanceof HTMLElement ? target.scrollTop : window.scrollY
  }, [scroller])

  const replaceSections = useCallback((next: Entry[], activeIndex: number) => {
    if (next === planned.current) return
    if (sectionsRef.current[0].index !== next[0].index && !windowChange.current) {
      const heading = elementAt(activeIndex)?.querySelector('h1')
      const body = article.current
      if (heading && body) {
        windowChange.current = { chapter: activeIndex, documentTop: heading.getBoundingClientRect().top + scrollOffset() }
        body.style.minHeight = body.getBoundingClientRect().height + 'px'
      }
    }
    planned.current = next
    setSections(next)
  }, [elementAt, scrollOffset])

  const readPosition = useCallback((precise: boolean) => {
    if (!restored.current || !article.current?.isConnected) return
    const bounds = metrics()
    const y = bounds.top + 10
    const entries = sectionsRef.current
    const children = article.current.children
    const index = Math.min(entries.length - 1, firstIndex(entries.length, i => children[i].getBoundingClientRect().bottom > y))
    const entry = entries[index]
    const element = children[index]
    const rect = element.getBoundingClientRect()
    const available = rect.height - bounds.height
    const position = available <= 8 ? (y > rect.top + 4 ? 1 : 0) : Math.max(0, Math.min(1, (bounds.top - rect.top) / available))
    const prior = snapshot.current
    const changedChapter = prior?.value.chapter !== entry.index
    const now = performance.now()
    if (!prior || changedChapter || (prior.value.position !== position && (precise || now - prior.time >= 120))) {
      const value = { chapter: entry.index, position, data: entry.data, cached: entry.cached }
      snapshot.current = { value, time: now }
      latest.current.onProgress(value)
      if (changedChapter) setActive(entry.index)
    }
    if (precise) {
      const point = paragraphAt(element, y, entry.index)
      visible.current = point
      anchoredScroll.current = scrollOffset()
      if (latest.current.canPersistAnchor?.() !== false) {
        rememberTextAnchor(anchorKey, position, point.anchor)
      }
      return point.anchor
    }
  }, [anchorKey, metrics, scrollOffset])

  const savePosition = useCallback(() => {
    clearTimeout(anchorStore.current)
    return readPosition(true)
  }, [readPosition])

  const scheduleRead = useCallback(() => {
    if (frameId.current) return
    frameId.current = requestAnimationFrame(() => {
      frameId.current = 0
      readPosition(false)
      clearTimeout(anchorStore.current)
      anchorStore.current = setTimeout(() => {
        // Glyphs can reflow before loadingdone fires. Keep the saved line
        // until the font handler realigns it, unless the reader has moved.
        if (document.fonts?.status === 'loading' && visible.current &&
            Math.abs(scrollOffset() - anchoredScroll.current) < 1) return
        const anchor = savePosition()
        if (anchor) replaceSections(trimChapters(planned.current, anchor.chapter), anchor.chapter)
      }, 180)
    })
  }, [readPosition, replaceSections, savePosition, scrollOffset])

  useImperativeHandle(ref, () => ({
    getAnchor: savePosition,
    savePosition,
    scrollByPage(direction, behavior) {
      scroller().scrollBy({ top: direction * metrics().height * .82,
        behavior: behavior ?? (reducedMotionQuery?.matches ? 'instant' : 'smooth') })
    },
  }), [metrics, scroller, savePosition])

  useLayoutEffect(() => {
    if (restored.current) {
      const change = windowChange.current
      windowChange.current = undefined
      if (change) {
        const heading = elementAt(change.chapter)?.querySelector('h1')
        if (heading) {
          const before = scrollOffset()
          shift(heading.getBoundingClientRect().top + before - change.documentTop)
          anchoredScroll.current += scrollOffset() - before
        }
        article.current?.style.removeProperty('min-height')
      }
      if (lastLayout.current !== layoutKey && visible.current && Math.abs(scrollOffset() - anchoredScroll.current) < 1) restore(visible.current)
      lastLayout.current = layoutKey
      scheduleRead()
      return
    }
    const { index, position, anchor, restoreSaved } = initial.current
    const section = elementAt(index)
    if (!section) return
    const bounds = metrics()
    const saved = (anchor?.chapter === index ? anchor : undefined) ??
      (restoreSaved ? readTextAnchor(anchorKey, index, position) : undefined)
    let positionRestored = false
    if (saved) {
      const top = textTop(section, saved)
      if (top !== undefined) { shift(top - bounds.top - (saved.paragraph < 0 ? 0 : 10)); positionRestored = true }
    }
    if (!positionRestored && position > 0) {
      const rect = section.getBoundingClientRect()
      shift(rect.top - bounds.top + Math.max(0, rect.height - bounds.height) * position)
    } else if (!positionRestored) scroller().scrollTo({ top: 0, behavior: 'instant' })
    if (positionRestored && saved) visible.current = { anchor: saved, y: bounds.top + (saved.paragraph < 0 ? 0 : 10) }
    else if (position > 0) visible.current = paragraphAt(section, bounds.top + 10, index)
    anchoredScroll.current = scrollOffset()
    restored.current = true
    scheduleRead()
  }, [anchorKey, elementAt, layoutKey, metrics, phone, restore, scheduleRead, scroller, scrollOffset, sections, shift])

  useLayoutEffect(() => {
    const target = scroller()
    target.addEventListener('scroll', scheduleRead, { passive: true })
    // Wait for late fonts while keeping the passage attached to the top line.
    let resizeFrame = 0
    const realign = () => {
      if (visible.current && Math.abs(scrollOffset() - anchoredScroll.current) < 1) {
        restore(visible.current)
        anchoredScroll.current = scrollOffset()
      }
      scheduleRead()
    }
    const onResize = () => {
      cancelAnimationFrame(resizeFrame)
      resizeFrame = requestAnimationFrame(realign)
    }
    document.fonts?.addEventListener('loadingdone', realign)
    document.fonts?.addEventListener('loadingerror', realign)
    window.addEventListener('resize', onResize, { passive: true })
    const hide = () => { if (document.visibilityState === 'hidden') savePosition() }
    document.addEventListener('visibilitychange', hide)
    window.addEventListener('pagehide', savePosition)
    window.addEventListener('popstate', savePosition, true)
    return () => {
      target.removeEventListener('scroll', scheduleRead)
      document.fonts?.removeEventListener('loadingdone', realign)
      document.fonts?.removeEventListener('loadingerror', realign)
      window.removeEventListener('resize', onResize)
      cancelAnimationFrame(resizeFrame)
      document.removeEventListener('visibilitychange', hide)
      window.removeEventListener('pagehide', savePosition)
      window.removeEventListener('popstate', savePosition, true)
      cancelAnimationFrame(frameId.current)
      frameId.current = 0
      clearTimeout(anchorStore.current)
      savePosition()
    }
  }, [savePosition, phone, restore, scheduleRead, scroller, scrollOffset])

  useEffect(() => {
    const controller = new AbortController()
    const before = latest.current.adjacent(active, -1)
    const after = latest.current.adjacent(active, 1)
    for (const index of [before, after]) {
      if (index === undefined || planned.current.some(entry => entry.index === index)) continue
      latest.current.load(index, controller.signal).then(chapter => {
        if (controller.signal.aborted) return
        setFailed(current => !current.has(index) ? current : new Set([...current].filter(value => value !== index)))
        const current = planned.current
        if (current.some(entry => entry.index === index)) return
        const next = [...current, { index, ...chapter }].sort((a, b) => a.index - b.index)
        // Trim on idle normally. Bound memory even during uninterrupted scrolling.
        replaceSections(next.length > retainedChapters * 2 ? trimChapters(next, active) : next, active)
      }).catch(() => {
        if (!controller.signal.aborted) setFailed(current => new Set(current).add(index))
      })
    }
    return () => controller.abort()
  }, [active, adjacent, retry, replaceSections])

  const missingNext = adjacent(active, 1)
  const tail = missingNext !== undefined && !sections.some(entry => entry.index === missingNext)
  const body = <article className="reading-article reading-article--scroll reader-continuous" ref={article}>
    {sections.map((entry, i) => <Section key={entry.index} chapter={entry} header={entry.index === active ? headingRef : undefined} previous={sections[i - 1]?.index} />)}
    {tail && <footer className="reader-continuous-tail">
      {failed.has(missingNext) ? <><span>暂时无法加载下一章</span><Button variant="secondary" size="sm" onPress={() => {
        setFailed(current => new Set([...current].filter(value => value !== missingNext)))
        setRetry(count => count + 1)
      }}>重试</Button></> : <><Spinner aria-hidden="true" /><span>正在准备下一章</span></>}
    </footer>}
  </article>
  return phone ? <div className="reading-phone-scroll" ref={frame}>{body}</div> : body
}
