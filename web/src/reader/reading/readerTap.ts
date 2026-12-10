type ReaderTapZone = 'previous' | 'menu' | 'next'

const sideFraction = .3

export function readerTapZone(clientX: number, left: number, width: number): ReaderTapZone | undefined {
  if (!Number.isFinite(clientX) || !Number.isFinite(left) || !Number.isFinite(width) || width <= 0) return
  const offset = clientX - left
  if (offset < 0 || offset > width) return
  if (offset < width * sideFraction) return 'previous'
  if (offset > width * (1 - sideFraction)) return 'next'
  return 'menu'
}

export function startsPhonePageDrag(dx: number, dy: number) {
  return Math.abs(dx) >= 7 && Math.abs(dx) >= Math.abs(dy) * .86
}

// A settle can still be two pages away when the next finger lands.
// The third mounted page gives that finger a full page of movement.
export const mountedPageRadius = 3

export function pageDragOffset(origin: number, dx: number, stride: number, pagesBefore: number, pagesAfter: number) {
  const back = Math.min(mountedPageRadius, pagesBefore) * stride
  const ahead = Math.min(mountedPageRadius, pagesAfter) * stride
  const bounded = (value: number) => Math.max(-ahead, Math.min(back, value))
  const distance = Math.max(-stride, Math.min(stride, dx))
  const pageOrigin = bounded(origin)
  // Undo edge resistance at the grab point before applying the new drag.
  const target = pageOrigin + (origin - pageOrigin) * 4 + distance
  const pageOffset = bounded(target)
  return pageOffset + Math.max(-stride, Math.min(stride, target - pageOffset)) * .25
}

export function isPhonePageSwipe(dx: number, dy: number, elapsed: number, width: number, dragging = false) {
  const distance = Math.abs(dx)
  const threshold = Math.min(52, Math.max(26, width * .13))
  // A thumb often starts with a small arc and finishes near a diagonal.
  // Once it has picked up the page, only a mostly vertical finish cancels.
  return distance >= Math.abs(dy) * (dragging ? .86 : .96) &&
    (distance >= threshold || distance >= 19 && distance / Math.max(1, elapsed) > .52)
}

export function isReaderControl(target: EventTarget | null) {
  return target instanceof Element && Boolean(target.closest(
    'a,button,input,select,textarea,label,summary,[contenteditable]:not([contenteditable="false"]),[role="button"],[role="link"],[role="slider"]',
  ))
}

const guideKey = 'lightbook.reader.tapGuide.v1'

export function hasSeenTapGuide() {
  try { return localStorage.getItem(guideKey) === '1' }
  catch { return false }
}

export function rememberTapGuide() {
  try { localStorage.setItem(guideKey, '1') } catch { /* Still dismiss for the current view. */ }
}
