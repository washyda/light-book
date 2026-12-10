type PageSlice = { paragraph: number; start: number; end: number }
export type TextPage = { heading: boolean; slices: PageSlice[] }

const px = (value: string) => Number.parseFloat(value) || 0

// Build real pages from the browser's unfragmented line layout. The visible
// page never depends on how a browser paints an overflowing CSS column.
export function* paginateText(measure: HTMLElement, paragraphs: string[]): Generator<void, TextPage[]> {
  const pages: TextPage[] = [{ heading: true, slices: [] }]
  const article = measure.firstElementChild
  const copy = article?.querySelector<HTMLElement>('.chapter-copy')
  if (!copy) return pages
  const paper = measure.getBoundingClientRect()
  const style = getComputedStyle(measure)
  const cssHeight = px(style.height)
  if (!paper.height || !cssHeight) return pages
  const scale = paper.height / cssHeight
  const top = paper.top + px(style.paddingTop) * scale
  const usable = (cssHeight - px(style.paddingTop) - px(style.paddingBottom)) * scale
  let page = pages[0]
  let remaining = usable - (copy.getBoundingClientRect().top - top)
  let previousGap = 0
  const range = document.createRange()

  function advance() {
    page = { heading: false, slices: [] }
    pages.push(page)
    remaining = usable
    previousGap = 0
  }

  // A single unbroken chapter can take seconds to shape in one browser
  // layout. Measure bounded text windows and resume at a known page break.
  const p = document.createElement('p')
  // Keep paragraph spacing even while a single paragraph is being measured.
  copy.replaceChildren(p, document.createElement('span'))
  const flow = getComputedStyle(p)
  const computedLeading = px(flow.lineHeight) * scale
  const paragraphGap = px(flow.marginBottom) * scale
  for (const [paragraph, value] of paragraphs.entries()) {
    let base = 0, windowSize = 1024
    while (base < value.length) {
      const node = document.createTextNode(value.slice(base, base + windowSize))
      p.toggleAttribute('data-continuation', base > 0)
      p.replaceChildren(node)
      const bounds = p.getBoundingClientRect()
      const leading = computedLeading || bounds.height
      if (!leading) break
      const lines = Math.max(1, Math.round(bounds.height / leading))
      const complete = base + node.length === value.length
      const lineAt = (offset: number) => {
        range.setStart(node, offset)
        range.setEnd(node, offset + 1)
        const rect = range.getClientRects()[0]
        return rect ? Math.max(0, Math.floor(((rect.top + rect.bottom) / 2 - bounds.top) / leading)) : undefined
      }

      let start = 0, usedLines = 0
      while (start < node.length) {
        let fit = Math.floor((remaining - previousGap + .15) / leading)
        if (fit < 1) {
          if (page.heading || page.slices.length) { advance(); continue }
          fit = 1
        }
        // Keep a line of lookahead so cutting this measurement window midword
        // cannot determine where the visible page ends.
        if (!complete && usedLines + fit + 1 >= lines) {
          if (!start) windowSize *= 2
          break
        }
        let end = node.length
        if (usedLines + fit < lines) {
          const firstOffPage = usedLines + fit
          let low = start + 1, high = end
          while (low < high) {
            const middle = (low + high) >>> 1
            const line = lineAt(middle) ?? lineAt(middle - 1) ?? firstOffPage
            if (line < firstOffPage) low = middle + 1
            else high = middle
          }
          end = low
          if (end < node.length && node.data.charCodeAt(end) >= 0xdc00 && node.data.charCodeAt(end) <= 0xdfff) end++
        }
        page.slices.push({ paragraph, start: base + start, end: base + end })
        if (end === node.length) {
          remaining -= previousGap + (lines - usedLines) * leading
          previousGap = paragraphGap
        } else {
          usedLines = lineAt(end) ?? usedLines + fit
          advance()
        }
        start = end
        yield
      }
      base += start
    }
  }
  return pages
}

export function pageForAnchor(pages: TextPage[], paragraph: number, offset: number): number | undefined {
  if (paragraph < 0) return 0
  // End offsets are exclusive. An offset exactly at a break belongs to
  // the continuation, including when reopening an old cross-device position.
  const exact = pages.findIndex(page => page.slices.some(s => s.paragraph === paragraph && s.start <= offset && offset < s.end))
  if (exact !== -1) return exact
  const last = pages.findLastIndex(page => page.slices.some(s => s.paragraph === paragraph))
  return last !== -1 ? last : undefined
}
