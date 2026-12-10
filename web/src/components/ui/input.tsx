import { Input as HeroInput } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Input({ className, ...props }: ComponentProps<'input'>) {
  return <HeroInput fullWidth className={cn('h-8 min-w-0 text-base md:text-sm', className)} {...props} />
}
