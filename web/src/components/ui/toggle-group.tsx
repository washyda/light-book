import { ToggleButtonGroup } from '@heroui/react'
import type { ComponentProps } from 'react'
import { Toggle } from '@/components/ui/toggle'

type ToggleGroupProps = Omit<ComponentProps<typeof ToggleButtonGroup>, 'onSelectionChange'> & {
  variant?: 'default' | 'outline'
  spacing?: number
} & (
  | { type: 'single'; value?: string; onValueChange?: (value: string) => void }
  | { type: 'multiple'; value?: string[]; onValueChange?: (value: string[]) => void }
)

export function ToggleGroup({
  type, value, onValueChange, spacing = 0, variant, ...props
}: ToggleGroupProps) {
  return <ToggleButtonGroup
    data-slot="toggle-group"
    data-variant={variant}
    selectionMode={type}
    disallowEmptySelection={type === 'single'}
    selectedKeys={typeof value === 'string' ? [value] : value}
    onSelectionChange={keys => {
      const values = Array.from(keys, String)
      if (type === 'single') onValueChange?.(values[0] ?? '')
      else onValueChange?.(values)
    }}
    isDetached={spacing > 0}
    {...props}
  />
}

export function ToggleGroupItem({ value, ...props }: Omit<ComponentProps<typeof Toggle>, 'id'> & { value: string }) {
  return <Toggle data-slot="toggle-group-item" id={value} {...props} />
}
