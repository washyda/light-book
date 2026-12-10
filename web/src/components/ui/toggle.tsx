import { ToggleButton } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

type ToggleProps = Omit<ComponentProps<typeof ToggleButton>, 'variant' | 'size' | 'onChange' | 'isDisabled' | 'isSelected'> & {
  variant?: 'default' | 'outline'
  size?: 'default' | 'sm' | 'lg'
  pressed?: boolean
  onPressedChange?: (pressed: boolean) => void
  disabled?: boolean
}

export function Toggle({ variant, size, pressed, onPressedChange, disabled, className, ...props }: ToggleProps) {
  return <ToggleButton
    className={cn(variant === 'outline' && 'border border-input', className)}
    size={size === 'default' ? 'md' : size}
    isSelected={pressed}
    isDisabled={disabled}
    onChange={onPressedChange}
    {...props}
  />
}
