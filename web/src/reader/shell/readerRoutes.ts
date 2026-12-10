export type BrowseSection = 'home' | 'shelf' | 'search'
export type ReaderPaths = Record<BrowseSection | 'read', string>

type Route = { section: 'home' } | { section: 'shelf' } | { section: 'search'; query?: string } | { section: 'read'; id: string }

export function readerPaths(root: string): ReaderPaths {
  return { home: root, shelf: root + '#shelf', search: root + '#discover', read: root + 'read/' }
}

export function resolveReaderRoute({ pathname, hash }: Pick<Location, 'pathname' | 'hash'>, paths: ReaderPaths): Route {
  const read = pathname.startsWith(paths.read) ? pathname.slice(paths.read.length) : ''
  if (/^[a-f0-9]{32}$/.test(read)) return { section: 'read', id: read }

  const queryStart = hash.indexOf('?')
  const section = queryStart === -1 ? hash : hash.slice(0, queryStart)
  const params = queryStart === -1 ? '' : hash.slice(queryStart + 1)
  if (section === '#discover') return { section: 'search', query: new URLSearchParams(params).get('q')?.slice(0, 160) || undefined }
  return section === '#shelf' || section === '#downloads' ? { section: 'shelf' } : { section: 'home' }
}

export const readerBackLabels: Record<BrowseSection, string> = { home: '返回首页', shelf: '返回书架', search: '返回找书' }

export function getReaderOrigin(state: unknown): BrowseSection | undefined {
  const origin: unknown = (state as { lightBookOrigin?: unknown } | null)?.lightBookOrigin
  return origin === 'home' || origin === 'shelf' || origin === 'search' ? origin : undefined
}
