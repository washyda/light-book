export type TextReadingAnchor = { chapter: number; paragraph: number; offset: number }

type AnchorEntry = TextReadingAnchor & { key: string; position: number; savedAt?: number }
const storageKey = 'lightbook.reading-anchors'
const maxEntries = 36

export const readingParagraphs = (text: string) => text.split(/\n+/).filter(Boolean)

function entries() {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(storageKey) ?? '[]')
    return Array.isArray(raw) ? raw.filter((row): row is AnchorEntry => !!row && typeof row.key === 'string' &&
      Number.isInteger(row.chapter) && row.chapter >= 0 && Number.isInteger(row.paragraph) && row.paragraph >= -1 &&
      Number.isInteger(row.offset) && row.offset >= 0 && Number.isFinite(row.position) && row.position >= 0 && row.position <= 1) : []
  } catch { return [] }
}

export function readTextAnchor(key: string, chapter: number, position: number): TextReadingAnchor | undefined {
  // A different chapter or materially newer position can come from another device.
  const saved = entries().find(row => row.key === key && row.chapter === chapter && Math.abs(row.position - position) <= .04)
  return saved && { chapter, paragraph: saved.paragraph, offset: saved.offset }
}

export function newerTextPosition(key: string, readAt?: string) {
  const recordedAt = Date.parse(readAt ?? '') || 0
  const saved = entries().find(row => row.key === key && typeof row.savedAt === 'number' && row.savedAt > recordedAt)
  return saved && { chapter: saved.chapter, position: saved.position }
}

function writeEntries(next: AnchorEntry[]) {
  try {
    if (next.length === 0) localStorage.removeItem(storageKey)
    else localStorage.setItem(storageKey, JSON.stringify(next))
  } catch { /* Optional device-local precision. The synchronized fraction still works. */ }
}

export function rememberTextAnchor(key: string, position: number, anchor: TextReadingAnchor) {
  writeEntries([{ key, position, ...anchor, savedAt: Date.now() }, ...entries().filter(row => row.key !== key)].slice(0, maxEntries))
}

export function clearReadingAnchors(uid: string) {
  const prefix = `${uid}:`
  writeEntries(entries().filter(row => !row.key.startsWith(prefix)))
}

export function clearReadingAnchorsExcept(keepUid: string) {
  const prefix = `${keepUid}:`
  writeEntries(entries().filter(row => row.key.startsWith(prefix)))
}

export function clearBookReadingAnchors(uid: string, bookId: string) {
  const prefix = `${uid}:${bookId}:`
  writeEntries(entries().filter(row => !row.key.startsWith(prefix)))
}
