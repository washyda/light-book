import { ProgressBar as HeroProgressBar } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Progress({ className, value, max = 100, ...props }: Omit<ComponentProps<typeof HeroProgressBar>, 'children' | 'className' | 'value' | 'maxValue'> & {
  className?: string
  value?: number | null
  max?: number
}) {
  return <HeroProgressBar
    data-slot="progress"
    className={cn('h-1 w-full overflow-hidden rounded-full bg-secondary', className)}
    value={value ?? 0}
    maxValue={max}
    size="sm"
    isIndeterminate={value == null}
    {...props}
  >
    <HeroProgressBar.Track className="h-full rounded-[inherit] bg-transparent">
      <HeroProgressBar.Fill data-slot="progress-indicator" className="h-full rounded-[inherit] transition-[width] duration-300 ease-[var(--ease-out-expo)] motion-reduce:transition-none" />
    </HeroProgressBar.Track>
  </HeroProgressBar>
}
