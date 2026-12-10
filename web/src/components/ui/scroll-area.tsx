import { ScrollShadow } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function ScrollArea({ className, children, ...props }: ComponentProps<'div'>) {
  return <div data-slot="scroll-area" className={cn('relative min-h-0 min-w-0', className)} {...props}>
    <ScrollShadow
      data-slot="scroll-area-viewport"
      className="h-full max-h-[inherit] w-full rounded-[inherit] outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      size={14}
      tabIndex={0}
    >{children}</ScrollShadow>
  </div>
}
