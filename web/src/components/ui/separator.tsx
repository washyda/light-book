import { Separator as HeroSeparator } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Separator({ className, decorative = true, orientation = 'horizontal', ...props }: ComponentProps<typeof HeroSeparator> & { decorative?: boolean }) {
  return <HeroSeparator
    data-slot="separator"
    className={cn('shrink-0', className)}
    isDecorative={decorative}
    orientation={orientation}
    {...props}
  />
}
