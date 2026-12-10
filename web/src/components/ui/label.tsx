import { Label as HeroLabel } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Label({ className, ...props }: ComponentProps<typeof HeroLabel>) {
  return <HeroLabel className={cn('text-sm font-medium', className)} {...props} />
}
