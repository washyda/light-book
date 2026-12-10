import { Tooltip as HeroTooltip, cn } from '@heroui/react'
import { createContext, useContext } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { overlayPlacement } from './overlay'
import type { OverlayPlacement, OverlayState } from './overlay'

const DelayContext = createContext(300)

export function TooltipProvider({ delayDuration = 300, children }: { delayDuration?: number; children: ReactNode }) {
  return <DelayContext.Provider value={delayDuration}>{children}</DelayContext.Provider>
}

export function Tooltip({ children, open, defaultOpen, onOpenChange, delayDuration }: OverlayState & { delayDuration?: number }) {
  const delay = useContext(DelayContext)
  return <HeroTooltip delay={delayDuration ?? delay} isOpen={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange}>
    {children}
  </HeroTooltip>
}

export function TooltipTrigger({ asChild, children, ...props }: ComponentProps<typeof HeroTooltip.Trigger> & { asChild?: boolean }) {
  return asChild ? children : <HeroTooltip.Trigger {...props}>{children}</HeroTooltip.Trigger>
}

export function TooltipContent({ className, side = 'top', align = 'center', sideOffset = 6, children, ...props }:
  Omit<ComponentProps<typeof HeroTooltip.Content>, 'placement' | 'offset'> & OverlayPlacement) {
  return <HeroTooltip.Content showArrow offset={sideOffset} placement={overlayPlacement(side, align)} className={cn('max-w-xs text-xs', className)} data-slot="tooltip-content" {...props}>
    {children}
  </HeroTooltip.Content>
}
