import type { SearchResult } from './streamSearch'

export const resultKey = (result: SearchResult) => result.id || result.variants[0]?.ticket || ''

// The API hashes a title/known-author group. For anonymous works its ID is a
// source-local row number, which can refer to a different book in another query.
const knownAuthorGroup = (result: SearchResult) => /^[a-f0-9]{32}$/.test(result.id)
export function shelfMatchKey(result: SearchResult) {
  return knownAuthorGroup(result) ? result.id : result.variants[0]?.ticket
}

export type ShelfMatch = { id: string; sources: Set<string> }
export type SearchShelfStatus = 'ready' | 'update' | 'added'

export function searchShelfStatus(result: SearchResult, confirmed: Map<string, ShelfMatch>, shelfIds: Set<string>, onlineTitles: Set<string>): SearchShelfStatus {
  const key = shelfMatchKey(result)
  const match = key && confirmed.get(key)
  if (match && shelfIds.has(match.id)) {
    return result.variants.every(variant => match.sources.has(variant.sourceId)) ? 'added' : 'update'
  }
  return knownAuthorGroup(result) && onlineTitles.has(JSON.stringify([result.title, result.author])) ? 'update' : 'ready'
}

// A late, better match can move ahead, but equal-ranked books stay in arrival
// order. A change in source count alone never moves an existing card.
export function appendSearchResults(previous: SearchResult[], snapshot: SearchResult[]): SearchResult[] {
  if (!snapshot.length) return previous
  const next = previous.slice()
  const index = new Map(next.map((book, i) => [resultKey(book), i]))
  for (const book of snapshot) {
    if (!book.variants.length) continue
    const key = resultKey(book)
    const i = index.get(key)
    if (i === undefined) {
      index.set(key, next.length)
      next.push(book)
      continue
    }
    const current = next[i]
    const updates = new Map(book.variants.map(variant => [variant.sourceId, variant]))
    const variants = current.variants.map(variant => {
      const updated = updates.get(variant.sourceId)
      updates.delete(variant.sourceId)
      return updated ?? variant
    }).concat([...updates.values()]).slice(0, 24)
    next[i] = { ...current, author: current.author || book.author, intro: current.intro || book.intro,
      relevance: Math.max(current.relevance ?? 0, book.relevance ?? 0), variants }
  }
  return next.sort((a, b) => (b.relevance ?? 0) - (a.relevance ?? 0)).slice(0, 100)
}
