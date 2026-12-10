import { Button as HeroButton, SearchField } from '@heroui/react'
import { Spinner } from '@/components/ui/spinner'
import type { ReactNode } from 'react'

export function ReaderSearchField({ id, label, placeholder, keyword, change, submit, action, searching = false, disabled = false, readOnly = false }: {
  id?: string
  label: string
  placeholder: string
  keyword: string
  change: (value: string) => void
  submit: () => void
  action: ReactNode
  searching?: boolean
  disabled?: boolean
  readOnly?: boolean
}) {
  const search = () => { if (!disabled) submit() }
  return <div className="flex min-w-0 items-center gap-2.5" role="search" aria-label="搜书">
    <SearchField id={id} aria-label={label} name="keyword" variant="secondary" value={keyword}
      isReadOnly={readOnly} className="min-w-0 flex-1" onChange={change} onSubmit={search}>
      <SearchField.Group className="h-11 rounded-full">
        <span className="relative inline-grid shrink-0 place-items-center">
          <SearchField.SearchIcon className={searching ? 'invisible' : undefined} />
          {searching && <Spinner aria-hidden="true" className="absolute end-0 size-4" />}
        </span>
        <SearchField.Input placeholder={placeholder} enterKeyHint="search" autoComplete="off" maxLength={80} className="min-w-0" />
        <SearchField.ClearButton aria-label="清空搜索" />
      </SearchField.Group>
    </SearchField>
    <HeroButton variant="primary" className="h-11 shrink-0 rounded-full" type="button" aria-busy={searching} isDisabled={disabled} onPress={search}>
      {action}
    </HeroButton>
  </div>
}
