import { AlertDialog as HeroAlertDialog, cn } from '@heroui/react'
import type { ComponentProps, ReactNode } from 'react'
import { Button } from './button'
import { OverlayCallbacks, OverlayDescriptionProvider, useOverlayBackdrop, useOverlayDescription } from './overlay'
import type { OverlayEvents, OverlayState } from './overlay'

export function AlertDialog({ open, defaultOpen, onOpenChange, children }: OverlayState) {
  return <OverlayDescriptionProvider backdrop={{ isOpen: open, defaultOpen, onOpenChange }}>{children}</OverlayDescriptionProvider>
}

export function AlertDialogContent({
  className, size = 'default', children, onCloseAutoFocus, onEscapeKeyDown, onInteractOutside: _onInteractOutside, ...props
}: Omit<ComponentProps<typeof HeroAlertDialog.Dialog>, 'children'> & OverlayEvents & { size?: 'default' | 'sm'; children?: ReactNode }) {
  const description = useOverlayDescription()
  const backdrop = useOverlayBackdrop()
  return <HeroAlertDialog.Backdrop {...backdrop} variant="blur" isKeyboardDismissDisabled={false}>
    <HeroAlertDialog.Container size={size === 'sm' ? 'xs' : 'sm'} placement="center">
      <HeroAlertDialog.Dialog aria-describedby={description} className={cn('grid max-w-[calc(100%-2rem)] gap-4 rounded-[var(--radius-xl)] border border-[var(--border-subtle)] p-5 text-sm shadow-[var(--shadow-lg)]', className)} data-slot="alert-dialog-content" {...props}>
        {({ close }) => <>
          {children}
          <OverlayCallbacks close={close} onEscapeKeyDown={onEscapeKeyDown} onCloseAutoFocus={onCloseAutoFocus} />
        </>}
      </HeroAlertDialog.Dialog>
    </HeroAlertDialog.Container>
  </HeroAlertDialog.Backdrop>
}

export function AlertDialogHeader({ className, ...props }: ComponentProps<'div'>) {
  return <HeroAlertDialog.Header className={cn('gap-1.5', className)} data-slot="alert-dialog-header" {...props} />
}

export function AlertDialogFooter({ className, ...props }: ComponentProps<'div'>) {
  return <HeroAlertDialog.Footer className={cn('gap-2', className)} data-slot="alert-dialog-footer" {...props} />
}

export function AlertDialogTitle({ className, ...props }: ComponentProps<typeof HeroAlertDialog.Heading>) {
  return <HeroAlertDialog.Heading className={cn('text-base', className)} data-slot="alert-dialog-title" {...props} />
}

export function AlertDialogDescription({ className, ...props }: ComponentProps<'p'>) {
  const id = useOverlayDescription()
  return <p id={id} className={cn('text-sm text-muted-foreground', className)} data-slot="alert-dialog-description" {...props} />
}

export function AlertDialogAction(props: ComponentProps<typeof Button>) {
  return <Button data-slot="alert-dialog-action" {...props} />
}

export function AlertDialogCancel({ variant = 'outline', ...props }: ComponentProps<typeof Button>) {
  return <Button variant={variant} slot="close" autoFocus data-slot="alert-dialog-cancel" {...props} />
}
