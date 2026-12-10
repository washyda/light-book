import { Label, Switch as HeroSwitch } from '@heroui/react'
import type { ComponentProps, ReactNode } from 'react'

type SwitchProps = Omit<ComponentProps<typeof HeroSwitch>, 'children' | 'onChange' | 'defaultSelected' | 'isSelected' | 'isDisabled'> & {
  checked?: boolean
  defaultChecked?: boolean
  onCheckedChange?: (checked: boolean) => void
  disabled?: boolean
  children?: ReactNode
}

export function Switch({
  checked, defaultChecked, onCheckedChange, disabled, children,
  'aria-label': ariaLabel, 'aria-labelledby': ariaLabelledBy, ...props
}: SwitchProps) {
  return <HeroSwitch
    isSelected={checked}
    defaultSelected={defaultChecked}
    onChange={onCheckedChange}
    isDisabled={disabled}
    size="sm"
    {...props}
  >
    <HeroSwitch.Content aria-label={ariaLabel} aria-labelledby={ariaLabelledBy}>
      <HeroSwitch.Control><HeroSwitch.Thumb /></HeroSwitch.Control>
      {children && <Label>{children}</Label>}
    </HeroSwitch.Content>
  </HeroSwitch>
}
