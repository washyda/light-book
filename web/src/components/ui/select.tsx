import { ListBox, Select as HeroSelect } from '@heroui/react'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'

type SelectProps = Omit<ComponentProps<typeof HeroSelect>, 'value' | 'defaultValue' | 'onChange'> & {
  value?: string | null
  defaultValue?: string
  onValueChange?: (value: string) => void
}

export function Select({ onValueChange, ...props }: SelectProps) {
  return <HeroSelect {...props} onChange={value => {
    if (typeof value === 'string') onValueChange?.(value)
  }} />
}

export function SelectTrigger({ children, className, ...props }: Omit<ComponentProps<typeof HeroSelect.Trigger>, 'children'> & { children?: ReactNode }) {
  return <HeroSelect.Trigger className={cn('h-8 min-w-0', className)} {...props}>
    {children}<HeroSelect.Indicator />
  </HeroSelect.Trigger>
}

export function SelectContent({ children, ...props }: ComponentProps<typeof HeroSelect.Popover>) {
  return <HeroSelect.Popover {...props}><ListBox>{children}</ListBox></HeroSelect.Popover>
}

export function SelectItem({ value, children, disabled, ...props }: Omit<ComponentProps<typeof ListBox.Item>, 'id' | 'children'> & {
  value: string
  children?: ReactNode
  disabled?: boolean
}) {
  return <ListBox.Item
    id={value}
    textValue={typeof children === 'string' ? children : value}
    isDisabled={disabled}
    {...props}
  >{children}<ListBox.ItemIndicator /></ListBox.Item>
}

export const SelectValue = HeroSelect.Value
