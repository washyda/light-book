import { Alert as HeroAlert } from '@heroui/react'
import { Children, isValidElement } from 'react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Alert({ children, className, variant = 'default', ...props }: ComponentProps<'div'> & { variant?: 'default' | 'destructive' }) {
  const items = Children.toArray(children)
  const first = items[0]
  const hasIcon = isValidElement(first) && first.type !== AlertTitle && first.type !== AlertDescription
  return <HeroAlert
    data-slot="alert"
    role="alert"
    status={variant === 'destructive' ? 'danger' : 'default'}
    className={cn('w-full rounded-lg border border-border px-3 py-2.5', className)}
    {...props}
  >
    {hasIcon && <HeroAlert.Indicator className="mt-0.5 [&>svg]:size-4">{first}</HeroAlert.Indicator>}
    <HeroAlert.Content className="min-w-0">{hasIcon ? items.slice(1) : items}</HeroAlert.Content>
  </HeroAlert>
}

export function AlertTitle({ className, ...props }: ComponentProps<'p'>) {
  return <HeroAlert.Title className={cn('font-medium', className)} {...props} />
}

export function AlertDescription({ className, ...props }: ComponentProps<'div'>) {
  return <HeroAlert.Description<'div'>
    render={attributes => <div {...attributes} />}
    className={cn('text-sm [&_a]:underline [&_a]:underline-offset-3', className)}
    {...props}
  />
}
