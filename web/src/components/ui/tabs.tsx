import { Tabs as HeroTabs } from '@heroui/react'
import type { ComponentProps } from 'react'

export function Tabs({ value, onValueChange, ...props }: Omit<ComponentProps<typeof HeroTabs>, 'selectedKey' | 'onSelectionChange'> & {
  value: string
  onValueChange: (value: string) => void
}) {
  return <HeroTabs data-slot="tabs" variant="secondary" selectedKey={value} onSelectionChange={key => onValueChange(String(key))} {...props} />
}

export function TabsList(props: ComponentProps<typeof HeroTabs.List>) {
  return <HeroTabs.List data-slot="tabs-list" {...props} />
}

export function TabsTrigger({ value, disabled, children, ...props }: Omit<ComponentProps<typeof HeroTabs.Tab>, 'id' | 'isDisabled' | 'children'> & {
  value: string
  disabled?: boolean
  children: React.ReactNode
}) {
  return <HeroTabs.Tab data-slot="tabs-trigger" id={value} isDisabled={disabled} {...props}>
    <HeroTabs.Indicator />
    {children}
  </HeroTabs.Tab>
}

export function TabsContent({ value, ...props }: Omit<ComponentProps<typeof HeroTabs.Panel>, 'id'> & { value: string }) {
  return <HeroTabs.Panel data-slot="tabs-content" id={value} {...props} />
}
