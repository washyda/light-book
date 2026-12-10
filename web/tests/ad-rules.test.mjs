import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const rules = JSON.parse(readFileSync(new URL('../src/reader/reading/purification/adRules.json', import.meta.url), 'utf8'))

function compileRules() {
  return rules.map(({ isRegex, pattern, replacement }) => {
    if (!isRegex) return { search: pattern, replacement }
    const flags = pattern.match(/^\(\?([ims]+)\)/)
    const search = new RegExp(flags ? pattern.slice(flags[0].length) : pattern, 'g' + (flags?.[1] ?? ''))
    return { search, replacement }
  })
}

test('ad rules parse cleanly, avoid removed destructive entries and preserve prose', () => {
  assert.ok(Array.isArray(rules) && rules.length > 0)
  const patterns = new Set(rules.map(rule => rule.pattern))
  assert.equal(patterns.has('m.'), false)
  assert.equal(patterns.has('有的人死了，但没有完全死……'), false)
  assert.equal(patterns.has('“沈兄！”[\\s\\S]*'), false)
  assert.equal(rules.some(rule => rule.replacement === '【.*APP.*】'), false)

  const compiled = compileRules()
  const clean = text => compiled.reduce((acc, { search, replacement }) => acc.replaceAll(search, replacement), text)
  assert.equal(clean('有的人死了，但没有完全死……'), '有的人死了，但没有完全死……')
  assert.equal(clean('“沈兄！”他回头笑了笑。'), '“沈兄！”他回头笑了笑。')
  assert.equal(clean('房间宽 1.5m.，他点点头。'), '房间宽 1.5m.，他点点头。')
  assert.equal(clean('天才少年站在地上，望向远方。'), '天才少年站在地上，望向远方。')
  assert.equal(clean('网站内容更新慢，请下载某阅读器阅读最新章节内容。'), '')
  assert.equal(clean('https://www.example-novel.com/book/1').trim(), '')
  const domainRule = compiled.at(129)
  assert.equal('正文第一段\nhttps://www.example-novel.com/book/1\n正文第二段'.replaceAll(domainRule.search, domainRule.replacement), '正文第一段\n\n正文第二段')
  assert.equal('正文 https://www.example-novel.com 说明'.replaceAll(domainRule.search, domainRule.replacement), '正文 https://www.example-novel.com 说明')
})

test('updated ad rules finish pathological inputs without catastrophic backtracking', () => {
  const compiled = compileRules()
  const samples = [
    '（' + '感谢盟主'.repeat(80),
    ' ps ' + '感谢'.repeat(40) + '\n' + '月票'.repeat(40) + '\n' + '白银'.repeat(40) + 'x',
    '【' + '感谢大佬求月票'.repeat(60),
    '感' + '谢'.repeat(200) + '在' + '正文内容'.repeat(300),
    'https' + 'a'.repeat(400) + '!',
    '\nabcdef' + 'x'.repeat(400) + '!',
    '最快更新' + '测试文字'.repeat(200),
  ]
  const started = performance.now()
  for (const sample of samples) {
    for (const { search, replacement } of compiled) {
      sample.replaceAll(search, replacement)
    }
  }
  assert.ok(performance.now() - started < 500)
})
