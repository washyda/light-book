import { useEffect, useId, useRef, useState } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { Autocomplete, Button as HeroButton, Description, FieldError, InputGroup, Label, ListBox, SearchField, useFilter } from '@heroui/react'
import { Eye, EyeOff, File, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

type FieldProps = {
  id?: string
  label?: ReactNode
  description?: ReactNode
  error?: ReactNode
  className?: string
}

type PasswordFieldProps = FieldProps & Omit<ComponentProps<'input'>, 'className' | 'id' | 'type'>

type FileFieldProps = FieldProps & {
  value: File | null
  onValueChange: (file: File | null) => void
  accept?: string
  name?: string
  placeholder?: string
  required?: boolean
  disabled?: boolean
}

type SearchSelectProps = FieldProps & {
  value: string | null
  onValueChange: (value: string | null) => void
  options: { value: string; label: string }[]
  placeholder?: string
  searchPlaceholder?: string
  emptyText?: string
  disabled?: boolean
  clearable?: boolean
  'aria-label'?: string
}

function describedBy(id: string, description: ReactNode, error: ReactNode, existing?: string) {
  return [existing, description ? id + '-description' : null, error ? id + '-error' : null]
    .filter(Boolean).join(' ') || undefined
}

function FieldFrame({ id, label, description, error, className, children }: FieldProps & {
  id: string
  children: ReactNode
}) {
  return (
    <div className={cn('grid min-w-0 gap-1.5', className)}>
      {label && <Label htmlFor={id} id={id + '-label'}>{label}</Label>}
      {description && <p id={id + '-description'} className="text-sm text-muted-foreground">{description}</p>}
      {children}
      {error && <p id={id + '-error'} className="text-sm text-destructive" role="alert">{error}</p>}
    </div>
  )
}

export function PasswordField({
  id: providedId, label, description, error, className, disabled, 'aria-describedby': descriptionIds,
  'aria-invalid': invalid, ...inputProps
}: PasswordFieldProps) {
  const generatedId = useId()
  const id = providedId ?? generatedId
  const [visible, setVisible] = useState(false)
  return (
    <FieldFrame id={id} label={label} description={description} error={error} className={className}>
      <InputGroup variant="secondary" fullWidth isDisabled={disabled} isInvalid={!!error || invalid === true || invalid === 'true'}>
        <InputGroup.Input
          {...inputProps}
          id={id}
          type={visible ? 'text' : 'password'}
          disabled={disabled}
          className="min-w-0"
          aria-describedby={describedBy(id, description, error, descriptionIds)}
          aria-invalid={error ? true : invalid}
        />
        <InputGroup.Suffix>
          <HeroButton variant="ghost" size="sm" isIconOnly
            isDisabled={disabled}
            aria-label={visible ? '隐藏密码' : '显示密码'}
            type="button"
            onPress={() => setVisible((value) => !value)}
          >
            {visible ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
          </HeroButton>
        </InputGroup.Suffix>
      </InputGroup>
    </FieldFrame>
  )
}

export function FileField({
  id: providedId, label, description, error, className, value, onValueChange, accept, name,
  placeholder = '选择文件', disabled, required,
}: FileFieldProps) {
  const generatedId = useId()
  const id = providedId ?? generatedId
  const inputRef = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (!value && inputRef.current?.value) inputRef.current.value = ''
  }, [value])
  function clear() {
    if (inputRef.current) inputRef.current.value = ''
    onValueChange(null)
    inputRef.current?.focus()
  }

  return (
    <FieldFrame id={id} label={label} description={description} error={error} className={className}>
      <InputGroup className="h-8" fullWidth>
        <div className="relative flex h-full min-w-0 flex-1 items-center px-2.5">
          <span className="flex min-w-0 items-center gap-2 text-sm text-muted-foreground" aria-hidden="true">
            <File className="size-4 shrink-0" />
            <span className={cn('min-w-0 truncate', value && 'text-foreground')}>{value?.name ?? placeholder}</span>
          </span>
          <InputGroup.Input
            ref={inputRef}
            id={id}
            name={name}
            type="file"
            accept={accept}
            required={required}
            disabled={disabled}
            aria-label={label ? undefined : placeholder}
            aria-describedby={describedBy(id, description, error)}
            aria-invalid={error ? true : undefined}
            className="absolute inset-0 z-10 size-full cursor-pointer p-0 opacity-0 disabled:cursor-default"
            onChange={(event) => onValueChange(event.currentTarget.files?.item(0) ?? null)}
          />
        </div>
        {value && (
          <InputGroup.Suffix>
            <Button variant="ghost" size="icon-xs" disabled={disabled} aria-label="清除已选文件" type="button" onPress={clear}>
              <X aria-hidden="true" />
            </Button>
          </InputGroup.Suffix>
        )}
      </InputGroup>
    </FieldFrame>
  )
}

export function SearchSelect({
  id: providedId, label, description, error, className, value, onValueChange, options,
  placeholder = '请选择', searchPlaceholder = '搜索…', emptyText = '没有匹配的选项',
  disabled, clearable = true, 'aria-label': ariaLabel,
}: SearchSelectProps) {
  const { contains } = useFilter({ sensitivity: 'base' })
  return (
    <Autocomplete
      id={providedId}
      aria-label={ariaLabel ?? (label ? undefined : placeholder)}
      value={value}
      onChange={next => onValueChange(typeof next === 'string' ? next : null)}
      isDisabled={disabled}
      isInvalid={!!error}
      allowsEmptyCollection
      placeholder={placeholder}
      fullWidth
      className={cn('min-w-0 gap-1.5', className)}
    >
      {label && <Label className="text-sm">{label}</Label>}
      {description && <Description>{description}</Description>}
      <Autocomplete.Trigger className="h-8 min-w-0">
        <Autocomplete.Value className="truncate" />
        {clearable && <Autocomplete.ClearButton aria-label="清除选择" />}
        <Autocomplete.Indicator />
      </Autocomplete.Trigger>
      <Autocomplete.Popover className="min-w-44">
        <Autocomplete.Filter filter={contains}>
          <SearchField aria-label={searchPlaceholder}>
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input className="text-base md:text-sm" placeholder={searchPlaceholder} />
            </SearchField.Group>
          </SearchField>
          <ListBox renderEmptyState={() => <div className="p-3 text-center text-sm text-muted-foreground">{emptyText}</div>}>
            {options.map(option => (
              <ListBox.Item key={option.value} id={option.value} textValue={option.label}>
                <span className="min-w-0 truncate" title={option.label}>{option.label}</span>
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Autocomplete.Filter>
      </Autocomplete.Popover>
      {error && <FieldError>{error}</FieldError>}
    </Autocomplete>
  )
}
