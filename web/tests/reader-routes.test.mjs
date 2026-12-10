import assert from 'node:assert/strict'
import test from 'node:test'
import { getReaderOrigin, readerPaths, resolveReaderRoute } from '../src/reader/shell/readerRoutes.ts'

test('reader routes preserve prefixed deep links, search query and download shortcut', () => {
  const paths = readerPaths('/book/')
  const readID = '0123456789abcdef0123456789abcdef'
  const at = value => resolveReaderRoute(new URL(value, 'https://example.org'), paths)
  assert.deepEqual(at(paths.home), { section: 'home' })
  assert.deepEqual(at(paths.shelf), { section: 'shelf' })
  assert.deepEqual(at(paths.home + '#downloads'), { section: 'shelf' })
  assert.deepEqual(at(paths.search + '?' + new URLSearchParams({ q: '出发 & 归来' })), { section: 'search', query: '出发 & 归来' })
  assert.deepEqual(at(paths.search + '?q=why?still-here'), { section: 'search', query: 'why?still-here' })
  assert.deepEqual(at(paths.read + readID), { section: 'read', id: readID })
  assert.deepEqual(at(paths.read + readID + '/nested'), { section: 'home' })
})

test('reader back actions recognize only the stored tab identifiers', () => {
  assert.equal(getReaderOrigin({ lightBookOrigin: 'home' }), 'home')
  assert.equal(getReaderOrigin({ lightBookOrigin: 'shelf' }), 'shelf')
  assert.equal(getReaderOrigin({ lightBookOrigin: 'search' }), 'search')
  assert.equal(getReaderOrigin({ lightBookOrigin: '/admin' }), undefined)
  assert.equal(getReaderOrigin(null), undefined)
  assert.equal(getReaderOrigin(undefined), undefined)
})
