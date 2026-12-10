import { Drawer, cn } from '@heroui/react'
import { Children, isValidElement } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { OverlayCallbacks, OverlayDescriptionProvider, allowOutsideDismiss, useOverlayBackdrop, useOverlayDescription } from './overlay'
import type { OverlayEvents, OverlayState } from './overlay'

export function Sheet({ open, defaultOpen, onOpenChange, children }: OverlayState) {
  const state = { isOpen: open, defaultOpen, onOpenChange }
  return Children.toArray(children).some(child => isValidElement(child) && child.type === SheetTrigger)
    ? <Drawer {...state}><OverlayDescriptionProvider>{children}</OverlayDescriptionProvider></Drawer>
    : <OverlayDescriptionProvider backdrop={state}>{children}</OverlayDescriptionProvider>
}

export function SheetTrigger({ asChild, children, ...props }: Omit<ComponentProps<typeof Drawer.Trigger>, 'children'> & { asChild?: boolean; children?: ReactNode }) {
  return asChild ? children : <Drawer.Trigger {...props}>{children}</Drawer.Trigger>
}

export function SheetContent({
  className, children, side = 'right', showCloseButton = true, onEscapeKeyDown, onCloseAutoFocus, onInteractOutside, ...props
}: Omit<ComponentProps<typeof Drawer.Dialog>, 'children'> & OverlayEvents & { side?: 'top' | 'right' | 'bottom' | 'left'; showCloseButton?: boolean; children?: ReactNode }) {
  const description = useOverlayDescription()
  const backdrop = useOverlayBackdrop()
  return <Drawer.Backdrop {...backdrop} variant="blur" shouldCloseOnInteractOutside={allowOutsideDismiss(onInteractOutside)}>
    <Drawer.Content placement={side}>
      <Drawer.Dialog aria-describedby={description} data-slot="sheet-content" data-side={side} className={cn('relative flex min-h-0 w-[min(85vw,24rem)] flex-col gap-4 text-sm', className)} {...props}>
        {({ close }) => <>
          {children}
          <OverlayCallbacks close={close} onEscapeKeyDown={onEscapeKeyDown} onCloseAutoFocus={onCloseAutoFocus} />
          {showCloseButton && <Drawer.CloseTrigger className="absolute top-3 right-3" aria-label="关闭" data-slot="sheet-close" />}
        </>}
      </Drawer.Dialog>
    </Drawer.Content>
  </Drawer.Backdrop>
}

export function SheetTitle({ className, ...props }: ComponentProps<typeof Drawer.Heading>) {
  return <Drawer.Heading className={cn('text-base', className)} data-slot="sheet-title" {...props} />
}

export function SheetDescription({ className, ...props }: ComponentProps<'p'>) {
  const id = useOverlayDescription()
  return <p id={id} className={cn('text-sm text-muted-foreground', className)} data-slot="sheet-description" {...props} />
}
