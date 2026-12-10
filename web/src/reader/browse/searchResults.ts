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

const formatChars = /\p{Cf}/gu
const hanChar = /\p{Script=Han}/u
const authorPrefixes = new Set(['作者', '作家', '著者', 'author', 'by'])
const unknownAuthors = new Set(['', '未知', '佚名', '无名氏', '匿名', '未署名', '不详', '暂无', 'unknown', 'anonymous', '-', '—', '--', 'n/a'])

function foldBookWords(value: string): string[] {
  return value.normalize('NFKC').toLowerCase().replace(formatChars, '').trim().split(/\s+/).filter(Boolean)
}

function joinBookWords(words: string[]): string {
  let out = ''
  let previous = ''
  for (let i = 0; i < words.length; i++) {
    const word = words[i]
    const chars = Array.from(word)
    const first = chars[0] ?? ''
    if (i > 0 && !(hanChar.test(previous) && hanChar.test(first))) out += ' '
    out += word
    previous = chars[chars.length - 1] ?? ''
  }
  return out
}

export function normalizeBookTitle(value: string): string {
  const normalized = joinBookWords(foldBookWords(value))
  if (normalized.startsWith('《') && normalized.endsWith('》')) {
    return normalized.slice(1, -1).trim()
  }
  return normalized
}

export function normalizeBookAuthor(value: string): string {
  let text = foldBookWords(value).join(' ')
  const colon = text.indexOf(':')
  if (colon >= 0) {
    const prefix = text.slice(0, colon).replace(/\s+/g, '')
    if (authorPrefixes.has(prefix)) text = text.slice(colon + 1).trim()
  } else if (text.startsWith('by ')) {
    text = text.slice(3)
  }
  const words = text.trim().split(/\s+/).filter(Boolean)
  if (words.length > 1 && words[words.length - 1] === '著') words.pop()
  const normalized = joinBookWords(words)
  return unknownAuthors.has(normalized) ? '' : normalized
}

export function bookIdentityKey(title: string, author: string): string {
  const normalizedTitle = normalizeBookTitle(title)
  const normalizedAuthor = normalizeBookAuthor(author)
  return normalizedTitle && normalizedAuthor ? JSON.stringify([normalizedTitle, normalizedAuthor]) : ''
}

export function searchShelfStatus(result: SearchResult, confirmed: Map<string, ShelfMatch>, shelfIds: Set<string>, onlineTitles: Set<string>): SearchShelfStatus {
  const key = shelfMatchKey(result)
  const match = key && confirmed.get(key)
  if (match && shelfIds.has(match.id)) {
    return result.variants.every(variant => match.sources.has(variant.sourceId)) ? 'added' : 'update'
  }
  const identity = knownAuthorGroup(result) ? bookIdentityKey(result.title, result.author) : ''
  return identity && onlineTitles.has(identity) ? 'update' : 'ready'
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
