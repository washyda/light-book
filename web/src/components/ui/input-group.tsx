import { InputGroup as HeroInputGroup } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function InputGroup({ className, ...props }: ComponentProps<typeof HeroInputGroup>) {
  return <HeroInputGroup fullWidth className={cn('h-8 min-w-0', className)} {...props} />
}

export function InputGroupAddon({ align = 'inline-start', className, ...props }: ComponentProps<'div'> & {
  align?: 'inline-start' | 'inline-end'
}) {
  const Addon = align === 'inline-end' ? HeroInputGroup.Suffix : HeroInputGroup.Prefix
  return <Addon
    className={cn('border-0 px-2.5 [&_svg]:size-4', align === 'inline-start' ? 'order-first' : 'order-last', className)}
    {...props}
  />
}

export function InputGroupInput({ className, ...props }: ComponentProps<'input'>) {
  return <HeroInputGroup.Input className={cn('h-full min-w-0 text-base md:text-sm', className)} {...props} />
}
