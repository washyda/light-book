import { Chip } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

type BadgeVariant = 'default' | 'secondary' | 'destructive' | 'outline' | 'ghost' | 'link'

export function Badge({ className, variant = 'default', children, ...props }: Omit<ComponentProps<'span'>, 'color'> & { variant?: BadgeVariant }) {
  return <Chip
    size="sm"
    color={variant === 'destructive' ? 'danger' : variant === 'default' ? 'accent' : 'default'}
    variant={variant === 'default' ? 'primary' : variant === 'secondary' ? 'secondary' : variant === 'destructive' ? 'soft' : 'tertiary'}
    render={attributes => <span {...attributes} data-slot="badge" data-variant={variant} />}
    className={cn(
      'inline-flex max-w-full shrink-0 items-center gap-1 truncate border border-transparent font-medium whitespace-nowrap [&>svg]:pointer-events-none [&>svg]:size-3',
      variant === 'outline' && 'border-border bg-transparent text-foreground',
      (variant === 'ghost' || variant === 'link') && 'bg-transparent',
      variant === 'link' && 'text-primary underline-offset-4 hover:underline',
      className,
    )}
    {...props}
  >{children}</Chip>
}
