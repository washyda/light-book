import assert from 'node:assert/strict'
import { test } from 'node:test'
import { recommendations } from '../src/reader/browse/recommendations.ts'

test('curated channels have distinct searchable books across several genres', () => {
  assert.deepEqual(Object.keys(recommendations).sort(), ['female', 'male'])
  const seen = new Set()
  for (const books of Object.values(recommendations)) {
    assert.ok(books.length >= 4)
    assert.ok(new Set(books.map(book => book.category)).size >= 3)
    for (const { title, author, category, blurb } of books) {
      for (const value of [title, author, category, blurb]) {
        assert.ok(value.trim())
        assert.equal(value, value.trim())
      }
      assert.ok(title.length <= 160, `search deep links truncate ${title}`)
      assert.ok(!seen.has(title), `${title} is recommended twice`)
      seen.add(title)
    }
  }
})
