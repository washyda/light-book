import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join, posix, relative } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { parseSync } from 'vite'

const sourceRoot = fileURLToPath(new URL('../src/', import.meta.url))
const modules = new Map(readdirSync(sourceRoot, { recursive: true, withFileTypes: true })
  .filter(entry => entry.isFile() && /\.(tsx?|css)$/.test(entry.name) && !entry.name.endsWith('.d.ts'))
  .map(entry => {
    const absolute = join(entry.parentPath, entry.name)
    return [relative(sourceRoot, absolute).replaceAll('\\', '/'), readFileSync(absolute, 'utf8')]
  }))

function imports(file, source) {
  if (file.endsWith('.css')) {
    return Array.from(source.matchAll(/@import\s+(?:url\(\s*)?['"]([^'"]+)['"]/g), match => match[1])
  }
  const { module, errors } = parseSync(file, source)
  assert.deepEqual(errors, [], `无法解析 ${file}`)
  return [
    ...module.staticImports.map(entry => entry.moduleRequest.value),
    ...module.staticExports.flatMap(entry => entry.entries.map(item => item.moduleRequest?.value)),
    ...module.dynamicImports.map(({ moduleRequest: { start, end } }) => {
      const literal = source.slice(start, end)
      return /^(['"`])([^'"`$]+)\1$/.exec(literal)?.[2]
    }),
  ].filter(Boolean)
}

function resolveModule(file, specifier) {
  const path = specifier.split(/[?#]/, 1)[0]
  if (!path.startsWith('@/') && !path.startsWith('./') && !path.startsWith('../')) return undefined
  const target = path.startsWith('@/') ? path.slice(2) : posix.join(posix.dirname(file), path)
  return [target, `${target}.ts`, `${target}.tsx`, `${target}/index.ts`, `${target}/index.tsx`]
    .find(candidate => modules.has(candidate))
}

const dependencies = new Map([...modules].map(([file, source]) => [file,
  imports(file, source).map(specifier => resolveModule(file, specifier)).filter(Boolean),
]))

test('production source modules and styles are reachable from the app entry', () => {
  const reached = new Set()
  function visit(file) {
    if (reached.has(file)) return
    reached.add(file)
    for (const dependency of dependencies.get(file) ?? []) visit(dependency)
  }
  visit('main.tsx')
  assert.deepEqual([...modules.keys()].filter(file => !reached.has(file)).sort(), [], '存在没有生产入口的源码')
})

test('reader and admin are independent and shared modules do not depend on either', () => {
  const domain = path => /^(reader|admin)\//.exec(path)?.[1]
  const forbidden = [...dependencies].filter(([file]) => file !== 'main.tsx').flatMap(([file, imports]) =>
    imports.filter(target => domain(target) && domain(file) !== domain(target)).map(target => `${file} → ${target}`),
  )
  assert.deepEqual(forbidden.sort(), [], '把真正共用的依赖移到共享层')
})
