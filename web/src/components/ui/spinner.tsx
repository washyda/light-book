import { Spinner as HeroSpinner } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Spinner({ className, ...props }: ComponentProps<typeof HeroSpinner>) {
  return <HeroSpinner
    size="sm"
    color="current"
    className={cn('size-4 shrink-0', className)}
    aria-label="加载中"
    {...props}
  />
}
