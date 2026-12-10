import { Search, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'

export function SourceSearch({ initialQuery, search }: { initialQuery: string; search: (value: string) => void }) {
  const [draft, setDraft] = useState(initialQuery)
  const composing = useRef(false)
  const timer = useRef<number | undefined>(undefined)
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => () => clearTimeout(timer.current), [])

  function submit(value: string) {
    clearTimeout(timer.current)
    if (!composing.current) search(value.trim())
  }
  function update(value: string) {
    setDraft(value)
    clearTimeout(timer.current)
    if (composing.current) return
    if (value.trim()) timer.current = window.setTimeout(() => submit(value), 220)
    else submit('')
  }

  return <form className="source-search filters" role="search" aria-label="搜索书源" onSubmit={event => { event.preventDefault(); submit(draft) }}>
    <InputGroup>
      <InputGroupAddon><Search aria-hidden="true" /></InputGroupAddon>
      <InputGroupInput ref={input} type="search" enterKeyHint="search" aria-label="搜索书源" placeholder="搜索名称、网址或分组…"
        value={draft} onChange={event => update(event.currentTarget.value)}
        onCompositionStart={() => { composing.current = true; clearTimeout(timer.current) }}
        onCompositionEnd={event => { composing.current = false; update(event.currentTarget.value) }} />
      {draft && <InputGroupAddon align="inline-end">
        <Button type="button" variant="ghost" size="icon-sm" aria-label="清除搜索" onPress={() => { update(''); input.current?.focus() }}><X /></Button>
      </InputGroupAddon>}
    </InputGroup>
  </form>
}
