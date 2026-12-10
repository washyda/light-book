import assert from 'node:assert/strict'
import test from 'node:test'
import { filterParams, noFilters } from '../src/admin/sources/sourceFilters.ts'

test('admin query omits absent filters and keeps disabled sources as an explicit selection', () => {
  assert.equal(filterParams({ ...noFilters, q: '  ' }).size, 0)
  const params = filterParams({
    q: '  一部小说  ',
    group: '测试分组',
    enabled: 'false',
    origin: 'local',
    health: 'suspected',
  })
  assert.deepEqual(Object.fromEntries(params), {
    q: '一部小说',
    group: '测试分组',
    enabled: 'false',
    origin: 'local',
    health: 'suspected',
  })
})
