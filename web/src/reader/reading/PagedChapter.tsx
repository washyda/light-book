import { memo, useCallback, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { MouseEvent, PointerEvent, Ref } from 'react'
import { Book, WifiOff } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Separator } from '@/components/ui/separator'
import type { Chapter } from '../models'
import type { ReaderTurnMotion } from './readerPreferences'
import { readingParagraphs, readTextAnchor, rememberTextAnchor } from './continuousPosition'
import type { TextReadingAnchor } from './continuousPosition'
import { paginateText, pageForAnchor } from './pagedLayout'
import type { TextPage } from './pagedLayout'
import { isPhonePageSwipe, isReaderControl, mountedPageRadius, pageDragOffset, startsPhonePageDrag } from './readerTap'
import './pagedChapter.css'

type Direction = -1 | 1
type PageTurn = 'animated' | 'instant'
type PagedChapterStatus = { index: number; count: number }
export type PagedChapterHandle = { step: (direction: Direction, turn?: PageTurn) => void; getPosition: () => number; getAnchor: () => TextReadingAnchor | undefined }
export type PagedEntry = { index: number; data: Chapter; cached: boolean }
export type PageLayoutCache = { fontRevision: number; layouts: WeakMap<Chapter, { geometry: string; key: string; pages: TextPage[] }> }

type PagedChapterProps = {
  ref?: Ref<PagedChapterHandle>
  entry: PagedEntry
  previous?: PagedEntry
  following?: PagedEntry
  chapterCount: number
  headingRef: Ref<HTMLHeadingElement>
  cache: PageLayoutCache
  initialPosition: number
  initialAnchor?: TextReadingAnchor
  restoreSaved?: boolean
  anchorKey: string
  canPersistAnchor?: () => boolean
  onPositionChange: (position: number) => void
  arrivalOffset?: number
  waitingFor?: number
  onBoundary: (direction: Direction, ready?: PagedEntry, offset?: number) => void
  onPageChange: (page: PagedChapterStatus) => void
  onGrab: () => void
  onTap?: (clientX: number) => void
  turnMotion: ReaderTurnMotion
  edgeToEdge: boolean
  chapterDirection?: 'next' | 'prev'
  reflowKey: string
}

type Layout = { width: number; stride: number; index: number; pages: TextPage[] }
type Prepared = { entry: PagedEntry; page: TextPage }
type PlanJob = { chapter: Chapter; key: string; steps: ReturnType<typeof paginateText> }
type View = Layout & { previous?: Prepared; following?: Prepared }
type Gesture = { pointer: number; x: number; y: number; startedAt: number; origin: number; dragging: boolean; motion: boolean }
const settleTime = 340
const reducedMotionQuery = typeof matchMedia === 'function' ? matchMedia('(prefers-reduced-motion: reduce)') : null
const prefersReducedMotion = () => reducedMotionQuery?.matches ?? false
const translate = (offset: number) => `translate3d(${offset}px, 0, 0)`
const paintedOffset = (track: HTMLElement) => new DOMMatrixReadOnly(getComputedStyle(track).transform).m41

function normalized(index: number, count: number) { return count === 1 ? 1 : index / (count - 1) }
function validPosition(value: number) { return Number.isFinite(value) ? Math.max(0, Math.min(1, value)) : 0 }
function hasSelection() { const selection = window.getSelection(); return selection && !selection.isCollapsed }

const ChapterSheet = memo(function ChapterSheet({ entry, paragraphs, page, count, headingRef }: {
  entry: PagedEntry; paragraphs?: string[]; page?: TextPage; count: number; headingRef?: Ref<HTMLHeadingElement>
}) {
  return <article className="reading-article reading-article--paged">
    {(!page || page.heading) && <div className="reading-chapter-heading">
      <div className="reading-chapter-meta mb-2.5 flex flex-wrap items-center gap-2">
        <span className="chapter-index"><Book size={14} /> 第 {entry.index + 1} 章 / 共 {count} 章</span>
        {entry.cached && <Badge variant="secondary" className="chapter-cache"><WifiOff />离线副本</Badge>}
      </div>
      <h1 className="chapter-title font-semibold" tabIndex={-1} ref={headingRef}>{entry.data.title}</h1>
      <Separator className="chapter-divider" />
    </div>}
    <div className="chapter-copy">{page?.slices.map(({ paragraph, start, end }) =>
      <p key={paragraph} data-reading-paragraph={paragraph} data-continuation={start > 0 || undefined}>{paragraphs?.[paragraph]?.slice(start, end)}</p>)}</div>
  </article>
})

function makeAnchor(page: TextPage, chapter: number): TextReadingAnchor {
  const start = !page.heading && page.slices[0]
  return start ? { chapter, paragraph: start.paragraph, offset: start.start } : { chapter, paragraph: -1, offset: 0 }
}

function animateSheet(windowElement: HTMLElement, page: Element, motion: 'fold' | 'fade', direction: Direction) {
  if (typeof page.animate !== 'function') return
  const sheet = document.createElement('div')
  sheet.className = 'paged-outgoing' + (motion === 'fold' ? ' paged-outgoing--fold' : '')
  sheet.inert = true
  sheet.setAttribute('aria-hidden', 'true')
  sheet.dataset.foldDirection = direction > 0 ? 'next' : 'prev'
  sheet.style.transformOrigin = direction > 0 ? 'left center' : 'right center'
  const copy = page.cloneNode(true) as HTMLElement
  copy.querySelectorAll('[id]').forEach(node => node.removeAttribute('id'))
  copy.style.insetInlineStart = '0'
  sheet.append(copy)
  windowElement.append(sheet)
  const animation = sheet.animate(motion === 'fade' ? [
    { opacity: 1, transform: 'scale(1)' },
    { opacity: 0, transform: 'scale(.992)' },
  ] : [
    { transform: 'perspective(1800px) rotateY(0deg)', opacity: 1 },
    { transform: `perspective(1800px) rotateY(${direction * 48}deg)`, opacity: .94, offset: .52 },
    { transform: `perspective(1800px) rotateY(${direction * 88}deg)`, opacity: 0 },
  ], {
    duration: motion === 'fold' ? 460 : 320,
    easing: motion === 'fold' ? 'cubic-bezier(.22, .61, .36, 1)' : 'cubic-bezier(.22, 1, .36, 1)',
  })
  animation.onfinish = () => sheet.remove()
  return () => { animation.cancel(); sheet.remove() }
}

export default function PagedChapter({ ref, entry, previous, following, chapterCount, headingRef, cache, initialPosition, initialAnchor,
  restoreSaved = true, anchorKey, canPersistAnchor, onPositionChange, onBoundary, onPageChange, onGrab, onTap, turnMotion, edgeToEdge, chapterDirection, reflowKey, arrivalOffset, waitingFor }: PagedChapterProps) {
  const frame = useRef<HTMLDivElement>(null)
  const viewport = useRef<HTMLDivElement>(null)
  const track = useRef<HTMLDivElement>(null)
  const mainMeasure = useRef<HTMLDivElement>(null)
  const prevMeasure = useRef<HTMLDivElement>(null)
  const nextMeasure = useRef<HTMLDivElement>(null)
  const gesture = useRef<Gesture | null>(null)
  const measureDeferred = useRef(false)
  const measureTimer = useRef(0)
  const plans = useRef(new Map<HTMLElement, PlanJob>())
  const slide = useRef<Animation | undefined>(undefined)
  const arrival = useRef(arrivalOffset)
  const boundaryTurn = useRef<PageTurn>('animated')
  const storeTimer = useRef(0)
  const unsaved = useRef<{ fraction: number; point: TextReadingAnchor } | undefined>(undefined)
  const blockClickUntil = useRef(0)
  const [initial] = useState(() => validPosition(initialPosition))
  const [resumeAnchor] = useState(() => initialAnchor ?? (restoreSaved ? readTextAnchor(anchorKey, entry.index, initial) : undefined))
  const anchor = useRef<TextReadingAnchor | undefined>(resumeAnchor)
  const restored = useRef(false)
  const [view, setView] = useState<View>()
  const layout = useRef<View | undefined>(undefined)
  const latestMeasure = useRef<(neighbors?: boolean) => void>(() => {})
  const stopEffect = useRef<(() => void) | undefined>(undefined)
  const callbacks = useRef({ onPositionChange, onPageChange, onBoundary, canPersistAnchor })
  const followsFinger = turnMotion === 'slide'

  const mainText = useMemo(() => readingParagraphs(entry.data.text), [entry.data.text])
  const prevText = useMemo(() => readingParagraphs(previous?.data.text ?? ''), [previous?.data.text])
  const nextText = useMemo(() => readingParagraphs(following?.data.text ?? ''), [following?.data.text])
  useLayoutEffect(() => { callbacks.current = { onPositionChange, onPageChange, onBoundary, canPersistAnchor } }, [onPositionChange, onPageChange, onBoundary, canPersistAnchor])

  const persistAnchor = useCallback(() => {
    clearTimeout(storeTimer.current)
    if (unsaved.current) {
      if (callbacks.current.canPersistAnchor?.() !== false) {
        rememberTextAnchor(anchorKey, unsaved.current.fraction, unsaved.current.point)
      }
      unsaved.current = undefined
    }
  }, [anchorKey])

  useLayoutEffect(() => {
    const hide = () => { if (document.visibilityState === 'hidden') persistAnchor() }
    document.addEventListener('visibilitychange', hide)
    window.addEventListener('pagehide', persistAnchor)
    return () => {
      document.removeEventListener('visibilitychange', hide)
      window.removeEventListener('pagehide', persistAnchor)
      persistAnchor()
    }
  }, [persistAnchor])

  const publish = useCallback((index: number, pages: TextPage[], positionReady = true) => {
    callbacks.current.onPageChange({ index, count: pages.length })
    if (!positionReady) return
    const fraction = normalized(index, pages.length)
    if (anchor.current) {
      unsaved.current = { fraction, point: anchor.current }
      clearTimeout(storeTimer.current)
      storeTimer.current = window.setTimeout(persistAnchor, 240)
    }
    callbacks.current.onPositionChange(fraction)
  }, [persistAnchor])

  const resumeMeasure = useCallback((delay = 0) => {
    if (!measureDeferred.current || gesture.current) return
    clearTimeout(measureTimer.current)
    measureTimer.current = window.setTimeout(() => latestMeasure.current(true), delay)
  }, [])

  const stopSlide = useCallback(() => {
    slide.current?.cancel()
    slide.current = undefined
  }, [])

  // The selected sheet is always mounted at zero. Only its visual offset
  // animates, so another gesture can take ownership at any point.
  const settle = useCallback((text: HTMLElement, from: number, stride: number, returning = false) => {
    stopSlide()
    text.style.transform = translate(0)
    if (Math.abs(from) < 1 || typeof text.animate !== 'function') {
      text.dataset.pageMotion = 'still'
      return
    }
    text.dataset.pageMotion = returning ? 'returning' : 'turning'
    const distance = Math.min(1, Math.abs(from) / stride)
    const duration = returning ? 130 + 70 * distance : 140 + (settleTime - 140) * distance
    const animation = text.animate([{ transform: translate(from) }, { transform: translate(0) }],
      { duration, easing: 'cubic-bezier(.22, 1, .36, 1)' })
    slide.current = animation
    animation.onfinish = () => {
      if (slide.current !== animation) return
      slide.current = undefined
      text.dataset.pageMotion = 'still'
      resumeMeasure()
    }
  }, [resumeMeasure, stopSlide])

  const measure = useCallback(function measure(prepareNeighbors = false) {
    const viewportElement = viewport.current, text = track.current, main = mainMeasure.current
    if (!viewportElement || !text || !main) return
    if (gesture.current) { measureDeferred.current = true; return }
    measureDeferred.current = false
    const dims = getComputedStyle(viewportElement)
    const width = Number.parseFloat(dims.width), height = Number.parseFloat(dims.height)
    if (!width || !height) return
    const outer = frame.current && Number.parseFloat(getComputedStyle(frame.current).width)
    const stride = edgeToEdge && outer ? outer : width + 36
    const fontReady = document.fonts?.status !== 'loading'
    const geometry = `${reflowKey}:${width}:${height}:${chapterCount}`
    const layoutKey = `${geometry}:${cache.fontRevision}:${fontReady}`
    const lastPaintable = (chapter: PagedEntry) => {
      const stored = cache.layouts.get(chapter.data)
      return stored?.geometry === geometry + ':' + chapter.cached ? stored.pages : undefined
    }
    const getPlan = (chapter: PagedEntry, element: HTMLElement, paragraphs: string[], canBuild: boolean, foreground = false) => {
      const key = layoutKey + ':' + chapter.cached
      const stored = cache.layouts.get(chapter.data)
      if (stored?.key === key) return stored.pages
      if (!canBuild) return undefined
      const until = performance.now() + 3
      let job = plans.current.get(element)
      const copy = element.querySelector<HTMLElement>('.chapter-copy')!
      if (!job || job.chapter !== chapter.data || job.key !== key) {
        job = { chapter: chapter.data, key, steps: paginateText(element, paragraphs) }
        plans.current.set(element, job)
      }
      // Neighboring chapters can have hundreds of pages in one paragraph.
      // Yield between slices so fresh touch input gets a turn.
      do {
        const result = job.steps.next()
        if (result.done) {
          copy.replaceChildren()
          plans.current.delete(element)
          cache.layouts.set(chapter.data, { geometry: geometry + ':' + chapter.cached, key, pages: result.value })
          return result.value
        }
      } while (foreground || performance.now() < until)
      measureDeferred.current = true
    }
    const old = layout.current
    if (old && slide.current && cache.layouts.get(entry.data)?.key !== layoutKey + ':' + entry.cached) {
      measureDeferred.current = true
      return
    }
    // Keep both sides of a running handoff available while new font metrics
    // are being measured. The incoming pager can adopt the same painted pages.
    const incoming = !old && arrival.current !== undefined ? lastPaintable(entry) : undefined
    const pages = incoming ?? getPlan(entry, main, mainText, true, !old)
    if (!pages) {
      resumeMeasure(8)
      return
    }
    // Measuring the text itself can start loading a new Unicode font subset.
    // Keep the saved position until the glyphs used in this layout are ready.
    const positionReady = fontReady && document.fonts?.status !== 'loading' && cache.layouts.get(entry.data)?.key === layoutKey + ':' + entry.cached
    const wasRestored = restored.current
    const saved = anchor.current
    const samePages = old?.pages === pages
    const current = samePages && wasRestored ? old.index :
      !positionReady && !wasRestored ? undefined :
      saved?.chapter === entry.index ? pageForAnchor(pages, saved.paragraph, saved.offset) : undefined
    const index = Math.min(pages.length - 1, current ?? Math.round(initial * (pages.length - 1)))
    if (old && (old.pages !== pages || old.stride !== stride || old.index !== index)) {
      stopEffect.current?.()
      settle(text, 0, stride)
    }
    if (positionReady) {
      anchor.current = saved?.chapter === entry.index && current !== undefined ? saved : makeAnchor(pages[index], entry.index)
      restored.current = true
    }
    const warm = (neighbor: PagedEntry | undefined, element: HTMLElement | null, last: boolean) => {
      if (!neighbor || !element) return
      const neighborPages = getPlan(neighbor, element, last ? prevText : nextText, prepareNeighbors) ?? lastPaintable(neighbor)
      if (neighborPages) return { entry: neighbor, page: last ? neighborPages.at(-1)! : neighborPages[0] }
    }
    const prev = warm(previous, prevMeasure.current, true)
    const next = warm(following, nextMeasure.current, false)
    resumeMeasure(8)
    if (wasRestored === restored.current && old && old.pages === pages && old.index === index && old.stride === stride &&
      old.previous?.page === prev?.page && old.following?.page === next?.page) return
    const measured = { width, stride, index, pages, previous: prev, following: next }
    layout.current = measured
    setView(measured)
    if (!old && arrival.current !== undefined) {
      const offset = arrival.current
      arrival.current = undefined
      if (offset > 0 ? prev : next) settle(text, offset, stride)
    }
    if (!old || old.pages !== pages || old.index !== index || wasRestored !== restored.current) publish(index, pages, positionReady)
  }, [cache, reflowKey, chapterCount, edgeToEdge, entry, initial, previous, following, mainText, prevText, nextText, settle, publish, resumeMeasure])

  useLayoutEffect(() => {
    latestMeasure.current = measure
    const element = viewport.current
    if (!element) return
    const pendingPlans = plans.current
    let raf = 0, active = true
    let cancelWarm: (() => void) | undefined
    const warm = () => {
      cancelWarm?.()
      const run = () => { if (active) measure(true) }
      if ('requestIdleCallback' in window) {
        const id = window.requestIdleCallback(run, { timeout: 180 })
        cancelWarm = () => window.cancelIdleCallback(id)
      } else {
        const id = setTimeout(run, 32)
        cancelWarm = () => clearTimeout(id)
      }
    }
    const schedule = () => {
      if (!active) return
      cancelAnimationFrame(raf)
      raf = requestAnimationFrame(() => { measure(); warm() })
    }
    const resized = new ResizeObserver(schedule)
    resized.observe(element)
    const fontChanged = () => { cache.fontRevision++; schedule() }
    document.fonts?.addEventListener('loadingdone', fontChanged)
    document.fonts?.addEventListener('loadingerror', fontChanged)
    document.fonts?.ready.then(schedule)
    measure()
    warm()
    return () => {
      active = false
      for (const element of pendingPlans.keys()) element.querySelector('.chapter-copy')?.replaceChildren()
      pendingPlans.clear()
      clearTimeout(measureTimer.current)
      cancelAnimationFrame(raf)
      cancelWarm?.()
      resized.disconnect()
      document.fonts?.removeEventListener('loadingdone', fontChanged)
      document.fonts?.removeEventListener('loadingerror', fontChanged)
    }
  }, [cache, measure])

  useLayoutEffect(() => () => {
    clearTimeout(measureTimer.current)
    stopSlide()
    stopEffect.current?.()
  }, [stopSlide])

  const step = useCallback((direction: Direction, turn: PageTurn = 'animated') => {
    const current = layout.current, text = track.current
    if (!current || !text) return
    const index = current.index + direction
    boundaryTurn.current = turn
    if (turn === 'instant') viewport.current?.getAnimations().forEach(animation => animation.cancel())
    const motion = turn === 'animated' && !prefersReducedMotion()
    stopEffect.current?.()
    stopEffect.current = undefined
    if (index < 0 || index >= current.pages.length) {
      const neighbor = direction === 1 ? current.following : current.previous
      if (neighbor && motion && followsFinger) {
        // The new chapter adopts the incoming surface at its painted position.
        // Commit on release so the very next swipe addresses the new chapter.
        const from = paintedOffset(text) + direction * current.stride
        const offset = Math.max(-current.stride, Math.min(current.stride, from))
        callbacks.current.onBoundary(direction, neighbor.entry, offset)
      } else {
        settle(text, followsFinger && motion ? paintedOffset(text) : 0, current.stride, true)
        callbacks.current.onBoundary(direction, neighbor?.entry, turn === 'instant' ? 0 : undefined)
      }
      return
    }
    restored.current = true
    anchor.current = makeAnchor(current.pages[index], entry.index)
    const slides = followsFinger && motion
    const from = slides ? paintedOffset(text) + direction * current.stride : 0
    const next = { ...current, index }
    if (motion && turnMotion !== 'slide' && viewport.current) {
      const oldPage = text.querySelector(`[data-sheet-position="${current.index}"]`)
      if (oldPage) stopEffect.current = animateSheet(viewport.current, oldPage, turnMotion, direction)
    }
    layout.current = next
    setView(next)
    settle(text, Math.max(-2 * current.stride, Math.min(2 * current.stride, from)), current.stride)
    publish(index, next.pages)
  }, [entry.index, followsFinger, publish, settle, turnMotion])

  useLayoutEffect(() => {
    if (waitingFor === undefined || !view || gesture.current) return
    if (view.index === 0 && view.previous?.entry.index === waitingFor) step(-1, boundaryTurn.current)
    else if (view.index === view.pages.length - 1 && view.following?.entry.index === waitingFor) step(1, boundaryTurn.current)
  }, [step, view, waitingFor])

  useImperativeHandle(ref, () => ({
    step,
    getPosition: () => restored.current && layout.current ? normalized(layout.current.index, layout.current.pages.length) : initial,
    getAnchor: () => anchor.current,
  }), [step, initial])

  function snapBack() {
    if (followsFinger && track.current && layout.current)
      settle(track.current, paintedOffset(track.current), layout.current.stride, true)
  }

  function resetDrag() {
    if (gesture.current) {
      blockClickUntil.current = performance.now() + 420
      if (gesture.current.motion) snapBack()
    }
    gesture.current = null
    resumeMeasure()
  }

  function pointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.pointerType === 'mouse' || event.pointerType === 'pen' && event.button !== 0) return
    if (!event.isPrimary) { resetDrag(); return }
    if (isReaderControl(event.target) || hasSelection() || !track.current || !viewport.current) return
    blockClickUntil.current = 0
    if (event.clientX <= 12 || event.clientX >= innerWidth - 12 || (window.visualViewport?.scale ?? 1) > 1.08) return
    onGrab()
    stopEffect.current?.()
    stopEffect.current = undefined
    if (chapterDirection) viewport.current.getAnimations?.().forEach(animation => animation.cancel())
    const motion = followsFinger && !prefersReducedMotion()
    const origin = motion ? paintedOffset(track.current) : 0
    if (motion) {
      stopSlide()
      track.current.style.transform = translate(origin)
      track.current.dataset.pageMotion = 'still'
    }
    gesture.current = { pointer: event.pointerId, x: event.clientX, y: event.clientY, startedAt: performance.now(), origin, dragging: false, motion }
  }

  function pointerMove(event: PointerEvent<HTMLDivElement>) {
    const current = gesture.current, size = layout.current, text = track.current
    if (!current || current.pointer !== event.pointerId || !size || !text) return
    const dx = event.clientX - current.x, dy = event.clientY - current.y
    if (!current.dragging) {
      if (!startsPhonePageDrag(dx, dy)) return
      if (hasSelection()) { resetDrag(); return }
      current.dragging = true
      if (!event.currentTarget.hasPointerCapture(event.pointerId)) {
        try { event.currentTarget.setPointerCapture(event.pointerId) } catch { /* synthetic events */ }
      }
    }
    if (!current.motion) return
    const before = size.index + (size.previous ? 1 : 0)
    const after = size.pages.length - 1 - size.index + (size.following ? 1 : 0)
    text.dataset.pageMotion = 'dragging'
    text.style.transform = translate(pageDragOffset(current.origin, dx, size.stride, before, after))
  }

  function pointerUp(event: PointerEvent<HTMLDivElement>) {
    const current = gesture.current, size = layout.current
    if (!current || current.pointer !== event.pointerId || !size) return
    gesture.current = null
    const dx = event.clientX - current.x, dy = event.clientY - current.y, distance = Math.abs(dx)
    const elapsed = performance.now() - current.startedAt
    const swipe = isPhonePageSwipe(dx, dy, elapsed, size.width, current.dragging)
    if (current.dragging || swipe || distance > 12 || Math.abs(dy) > 12 || elapsed > 500) blockClickUntil.current = performance.now() + 420
    if (!hasSelection() && swipe) step(dx < 0 ? 1 : -1)
    else if (current.motion) snapBack()
    resumeMeasure()
  }

  function cancelPointer(event: PointerEvent<HTMLDivElement>) {
    if (gesture.current?.pointer === event.pointerId) resetDrag()
  }

  function click(event: MouseEvent<HTMLDivElement>) {
    if (!event.detail || event.button !== 0 || performance.now() < blockClickUntil.current || isReaderControl(event.target) || hasSelection()) return
    onTap?.(event.clientX)
  }

  const firstMounted = Math.max(0, (view?.index ?? 0) - mountedPageRadius)
  const sheet = (item: PagedEntry, paragraphs: string[], page: TextPage, index: number, active = false) =>
    <div key={`${item.index}:${index}`} className="paged-paper" data-sheet-position={index} data-sheet-chapter={item.index}
      data-active-sheet={active || undefined} aria-hidden={!active || undefined} inert={!active}
      style={{ insetInlineStart: `${(index - (view?.index ?? 0)) * (view?.stride ?? 0)}px` }}>
      <ChapterSheet entry={item} paragraphs={paragraphs} page={page} count={chapterCount} headingRef={active && page.heading ? headingRef : undefined} />
    </div>

  return <div ref={frame} className="paged-viewport reading-pager" data-edge-to-edge={edgeToEdge || undefined} data-chapter-direction={chapterDirection}
    onClick={onTap && click} onPointerDown={onTap && pointerDown} onPointerMove={onTap && pointerMove}
    onPointerUp={onTap && pointerUp} onPointerCancel={onTap && cancelPointer}
    onLostPointerCapture={event => {
      // A touch starts with implicit capture on the text. That child loses
      // capture when the pager takes it, yet the gesture is still active.
      if (event.target === event.currentTarget) cancelPointer(event)
    }}>
    <div className="paged-window" ref={viewport} role="region" aria-label={entry.data.title + ' 正文'} tabIndex={0} data-page-count={view?.pages.length}>
      <div className="paged-track" ref={track} data-page-index={view?.index}>
        {view?.previous && view.index < mountedPageRadius && sheet(view.previous.entry, prevText, view.previous.page, -1)}
        {view?.pages.slice(firstMounted, view.index + mountedPageRadius + 1).map((page, offset) => {
          const index = firstMounted + offset
          return sheet(entry, mainText, page, index, index === view.index)
        })}
        {view?.following && view.pages.length - view.index <= mountedPageRadius && sheet(view.following.entry, nextText, view.following.page, view.pages.length)}
      </div>
      <div className="paged-measure paged-paper" ref={mainMeasure} inert aria-hidden="true">
        <ChapterSheet entry={entry} count={chapterCount} />
      </div>
      {previous && <div className="paged-measure paged-paper" ref={prevMeasure} inert aria-hidden="true">
        <ChapterSheet entry={previous} count={chapterCount} />
      </div>}
      {following && <div className="paged-measure paged-paper" ref={nextMeasure} inert aria-hidden="true">
        <ChapterSheet entry={following} count={chapterCount} />
      </div>}
    </div>
  </div>
}
