export type BrowseSection = 'home' | 'shelf' | 'search'
export type ReaderOrigin = BrowseSection | 'book'
export type ReaderPaths = Record<BrowseSection | 'book' | 'read', string>

type Route =
  | { section: 'home' }
  | { section: 'shelf' }
  | { section: 'search'; query?: string }
  | { section: 'book'; id: string }
  | { section: 'read'; id: string }

const bookIDPattern = /^[a-f0-9]{32}$/

export function readerPaths(root: string): ReaderPaths {
  return { home: root, shelf: root + '#shelf', search: root + '#discover', book: root + 'book/', read: root + 'read/' }
}

export function resolveReaderRoute({ pathname, hash }: Pick<Location, 'pathname' | 'hash'>, paths: ReaderPaths): Route {
  const read = pathname.startsWith(paths.read) ? pathname.slice(paths.read.length) : ''
  if (bookIDPattern.test(read)) return { section: 'read', id: read }

  const book = pathname.startsWith(paths.book) ? pathname.slice(paths.book.length) : ''
  if (bookIDPattern.test(book)) return { section: 'book', id: book }

  const queryStart = hash.indexOf('?')
  const section = queryStart === -1 ? hash : hash.slice(0, queryStart)
  const params = queryStart === -1 ? '' : hash.slice(queryStart + 1)
  if (section === '#discover') return { section: 'search', query: new URLSearchParams(params).get('q')?.slice(0, 160) || undefined }
  return section === '#shelf' || section === '#downloads' ? { section: 'shelf' } : { section: 'home' }
}

export const readerBackLabels: Record<ReaderOrigin, string> = {
  home: '返回首页',
  shelf: '返回书架',
  search: '返回找书',
  book: '返回详情',
}

export function getBrowseOrigin(state: unknown): BrowseSection | undefined {
  const origin: unknown = (state as { lightBookOrigin?: unknown } | null)?.lightBookOrigin
  return origin === 'home' || origin === 'shelf' || origin === 'search' ? origin : undefined
}

export function getReaderOrigin(state: unknown): ReaderOrigin | undefined {
  const browse = getBrowseOrigin(state)
  if (browse) return browse
  const origin: unknown = (state as { lightBookOrigin?: unknown } | null)?.lightBookOrigin
  return origin === 'book' ? 'book' : undefined
}

export function getReaderStartChapter(state: unknown): number | undefined {
  const chapter: unknown = (state as { lightBookChapter?: unknown } | null)?.lightBookChapter
  return typeof chapter === 'number' && Number.isInteger(chapter) && chapter >= 0 ? chapter : undefined
}
