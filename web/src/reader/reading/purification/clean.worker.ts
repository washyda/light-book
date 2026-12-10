import rules from './adRules.json'

// Enabled, unscoped body rules from the upstream 广告净化 group, in Legado order.
// https://github.com/luanmuc/legado-book-sources/blob/main/clean_rules.json
const replacements = rules.flatMap(({ isRegex, pattern, replacement }) => {
  if (!isRegex) return [{ search: pattern as string | RegExp, replacement }]
  const flags = pattern.match(/^\(\?([ims]+)\)/)
  try {
    const search = new RegExp(flags ? pattern.slice(flags[0].length) : pattern, 'g' + (flags?.[1] ?? ''))
    return [{ search, replacement }]
  } catch {
    // Older WebKit versions cannot compile lookbehind assertions.
    return []
  }
})

type CleanRequest = { id: number; text: string }
type CleanResponse = { id: number; text: string }

self.onmessage = ({ data }: MessageEvent<CleanRequest>) => {
  let text = data.text
  for (const { search, replacement } of replacements) {
    text = text.replaceAll(search, replacement)
  }
  const response: CleanResponse = { id: data.id, text: text.trim() || data.text }
  self.postMessage(response)
}
