import assert from 'node:assert/strict'
import test from 'node:test'
import { appendSearchResults, bookIdentityKey, searchShelfStatus, shelfMatchKey } from '../src/reader/browse/searchResults.ts'

const sample = (id, sources) => ({
  id, title: id, author: '', intro: '', variants: sources.map(sourceId => ({
    sourceId, sourceName: sourceId, ticket: id + ':' + sourceId,
  })),
})

test('later search snapshots retain positions and merge sources into their original book', () => {
  const old = [sample('first', ['one']), sample('second', ['one'])]
  const next = appendSearchResults(old, [sample('new', ['two']), sample('first', ['two', 'one'])])
  assert.deepEqual(next.map(book => book.id), ['first', 'second', 'new'])
  assert.deepEqual(next[0].variants.map(source => source.sourceId), ['one', 'two'])
  assert.strictEqual(next[1], old[1])
})

test('late exact matches move ahead of weaker matches, even when the display is full', () => {
  const old = Array.from({ length: 100 }, (_, i) => ({ ...sample('related-' + i, ['one']), relevance: 75 }))
  const exact = { ...sample('exact', ['two']), relevance: 100 }
  const next = appendSearchResults(old, [exact, { ...sample('related-50', ['three']), relevance: 75 }])
  assert.equal(next.length, 100)
  assert.equal(next[0].id, 'exact')
  assert.equal(next[1].id, 'related-0')
  assert.equal(next[51].id, 'related-50')
  assert.deepEqual(next[51].variants.map(source => source.sourceId), ['one', 'three'])
})

test('shelf status uses known author groups or a confirmed shelf id for this ticket', () => {
  const item = { ...sample('a'.repeat(32), ['A']), title: '远山', author: '林' }
  const knownTitles = new Set([JSON.stringify([item.title, item.author])])
  const confirmed = new Map()
  const shelf = new Set(['shelf-id'])
  assert.equal(searchShelfStatus(item, confirmed, shelf, knownTitles), 'update')
  assert.equal(searchShelfStatus({ ...item, author: '齐' }, confirmed, shelf, knownTitles), 'ready')
  const unknown = { ...item, id: 'source:0' }
  assert.equal(searchShelfStatus(unknown, confirmed, shelf, knownTitles), 'ready')
  confirmed.set(shelfMatchKey(unknown), { id: 'shelf-id', sources: new Set(['A']) })
  assert.equal(searchShelfStatus(unknown, confirmed, shelf, knownTitles), 'added')
  assert.equal(searchShelfStatus({ ...unknown, variants: [...unknown.variants, {sourceId: 'B'}] }, confirmed, shelf, knownTitles), 'update')
  const differentHit = { ...unknown, variants: [{ ...unknown.variants[0], ticket: 'another-ticket' }] }
  assert.equal(searchShelfStatus(differentHit, confirmed, shelf, knownTitles), 'ready')
  shelf.clear()
  assert.equal(searchShelfStatus(unknown, confirmed, shelf, knownTitles), 'ready')
})

test('bookIdentityKey normalizes title quotes, author affixes and CJK spacing like backend', () => {
  assert.equal(bookIdentityKey('《西游记》', '作者：吴 承 恩 著'), bookIdentityKey('西游记', '吴承恩'))
  assert.equal(bookIdentityKey('The Man', 'by Alice'), bookIdentityKey('the man', 'ALICE'))
  assert.notEqual(bookIdentityKey('The Man', 'Alice'), bookIdentityKey('Theman', 'Alice'))
  assert.equal(bookIdentityKey('无名书', '佚名'), '')
})
