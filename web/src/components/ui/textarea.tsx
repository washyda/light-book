import { TextArea } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Textarea({ className, ...props }: ComponentProps<'textarea'>) {
  return <TextArea fullWidth className={cn('min-w-0 text-base md:text-sm', className)} {...props} />
}
