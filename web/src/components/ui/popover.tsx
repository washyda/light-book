import { Popover as HeroPopover, cn } from '@heroui/react'
import type { ComponentProps } from 'react'
import { overlayPlacement } from './overlay'
import type { OverlayPlacement, OverlayState } from './overlay'

export function Popover({ open, defaultOpen, onOpenChange, children }: OverlayState) {
  return <HeroPopover isOpen={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange}>{children}</HeroPopover>
}

export function PopoverTrigger({ children, asChild, ...props }: ComponentProps<typeof HeroPopover.Trigger> & {asChild?: boolean}) {
  return asChild ? children : <HeroPopover.Trigger {...props}>{children}</HeroPopover.Trigger>
}

export function PopoverContent({ className, align = 'center', side = 'bottom', sideOffset = 4, children, 'aria-label': label, ...props }:
  Omit<ComponentProps<typeof HeroPopover.Content>, 'placement' | 'offset'> & OverlayPlacement & {'aria-label'?: string}) {
  return <HeroPopover.Content
    className={cn('w-72 rounded-[var(--radius-lg)] border border-[var(--border-subtle)] p-0 shadow-[var(--shadow-md)]', className)}
    placement={overlayPlacement(side, align)}
    offset={sideOffset}
    data-slot="popover-content"
    {...props}
  >
    <HeroPopover.Dialog aria-label={label} className="flex flex-col gap-2.5">{children}</HeroPopover.Dialog>
  </HeroPopover.Content>
}
