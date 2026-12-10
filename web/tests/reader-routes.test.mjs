import assert from 'node:assert/strict'
import test from 'node:test'
import { getBrowseOrigin, getReaderOrigin, getReaderStartChapter, readerPaths, resolveReaderRoute } from '../src/reader/shell/readerRoutes.ts'

test('reader routes preserve prefixed deep links, book detail, search query and download shortcut', () => {
  const paths = readerPaths('/book/')
  const bookID = '0123456789abcdef0123456789abcdef'
  const at = value => resolveReaderRoute(new URL(value, 'https://example.org'), paths)
  assert.deepEqual(at(paths.home), { section: 'home' })
  assert.deepEqual(at(paths.shelf), { section: 'shelf' })
  assert.deepEqual(at(paths.home + '#downloads'), { section: 'shelf' })
  assert.deepEqual(at(paths.search + '?' + new URLSearchParams({ q: '出发 & 归来' })), { section: 'search', query: '出发 & 归来' })
  assert.deepEqual(at(paths.search + '?q=why?still-here'), { section: 'search', query: 'why?still-here' })
  assert.deepEqual(at(paths.book + bookID), { section: 'book', id: bookID })
  assert.deepEqual(at(paths.book + bookID + '/nested'), { section: 'home' })
  assert.deepEqual(at(paths.read + bookID), { section: 'read', id: bookID })
  assert.deepEqual(at(paths.read + bookID + '/nested'), { section: 'home' })
})

test('reader back actions and start chapter recognize only valid stored state', () => {
  assert.equal(getReaderOrigin({ lightBookOrigin: 'home' }), 'home')
  assert.equal(getReaderOrigin({ lightBookOrigin: 'shelf' }), 'shelf')
  assert.equal(getReaderOrigin({ lightBookOrigin: 'search' }), 'search')
  assert.equal(getReaderOrigin({ lightBookOrigin: 'book' }), 'book')
  assert.equal(getBrowseOrigin({ lightBookOrigin: 'book' }), undefined)
  assert.equal(getBrowseOrigin({ lightBookOrigin: 'shelf' }), 'shelf')
  assert.equal(getReaderOrigin({ lightBookOrigin: '/admin' }), undefined)
  assert.equal(getReaderOrigin(null), undefined)
  assert.equal(getReaderOrigin(undefined), undefined)
  assert.equal(getReaderStartChapter({ lightBookChapter: 0 }), 0)
  assert.equal(getReaderStartChapter({ lightBookChapter: 12 }), 12)
  assert.equal(getReaderStartChapter({ lightBookChapter: -1 }), undefined)
  assert.equal(getReaderStartChapter({ lightBookChapter: 1.5 }), undefined)
  assert.equal(getReaderStartChapter({ lightBookChapter: '3' }), undefined)
})
