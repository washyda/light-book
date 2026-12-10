import assert from 'node:assert/strict'
import test from 'node:test'
import { apiFetch } from '../src/api.ts'

test('API writes preserve the real origin without loosening the fetch boundary', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }))
  await apiFetch('/admin/accounts', {
    method: 'POST',
    body: '{}',
    referrerPolicy: 'no-referrer',
  })

  const [url, options] = fetch.mock.calls[0].arguments
  assert.equal(url, '/api/v1/admin/accounts')
  assert.equal(options.method, 'POST')
  assert.equal(options.mode, 'same-origin')
  assert.equal(options.credentials, 'same-origin')
  assert.equal(options.redirect, 'manual')
  assert.equal(options.cache, 'no-store')
  assert.equal(options.referrerPolicy, 'strict-origin')
})

test('asset and API routes use the installed manifest directory behind a reverse proxy', async t => {
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: { querySelector: () => ({ href: 'https://example.org/book/manifest.webmanifest' }) },
  })
  t.after(() => { delete globalThis.document })
  const { appRoot, apiBase, apiFetch: prefixedFetch } = await import('../src/api.ts?prefixed')
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }))
  await prefixedFetch('/auth/session', { method: 'GET' })
  assert.equal(appRoot, '/book/')
  assert.equal(apiBase, '/book/api/v1')
  assert.equal(fetch.mock.calls[0].arguments[0], '/book/api/v1/auth/session')
})
