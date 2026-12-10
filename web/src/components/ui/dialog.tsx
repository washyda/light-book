import { Modal, cn } from '@heroui/react'
import { cloneElement, isValidElement } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { OverlayCallbacks, OverlayDescriptionProvider, allowOutsideDismiss, useOverlayBackdrop, useOverlayDescription } from './overlay'
import type { OverlayEvents, OverlayState } from './overlay'

export function Dialog({ open, defaultOpen, onOpenChange, children }: OverlayState) {
  return <OverlayDescriptionProvider backdrop={{ isOpen: open, defaultOpen, onOpenChange }}>{children}</OverlayDescriptionProvider>
}

export function DialogClose({ asChild, children }: { asChild?: boolean; children: ReactNode }) {
  if (asChild && isValidElement<{ slot?: string }>(children)) return cloneElement(children, { slot: 'close' })
  return <Modal.CloseTrigger aria-label="关闭" data-slot="dialog-close">{children}</Modal.CloseTrigger>
}

export function DialogContent({
  className, children, showCloseButton = true, backdropVariant = 'blur', onEscapeKeyDown, onInteractOutside, onCloseAutoFocus, ...props
}: Omit<ComponentProps<typeof Modal.Dialog>, 'children'> & OverlayEvents & { showCloseButton?: boolean; children?: ReactNode; backdropVariant?: ComponentProps<typeof Modal.Backdrop>['variant'] }) {
  const description = useOverlayDescription()
  const backdrop = useOverlayBackdrop()
  return <Modal.Backdrop {...backdrop} variant={backdropVariant} isDismissable shouldCloseOnInteractOutside={allowOutsideDismiss(onInteractOutside)}>
    <Modal.Container size="sm" placement="center" scroll="outside">
      <Modal.Dialog aria-describedby={description} className={cn('relative grid max-w-[calc(100%-2rem)] gap-4 rounded-[var(--radius-xl)] border border-[var(--border-subtle)] p-5 text-sm shadow-[var(--shadow-lg)] sm:max-w-sm', className)} data-slot="dialog-content" {...props}>
        {({ close }) => <>
          {children}
          <OverlayCallbacks close={close} onEscapeKeyDown={onEscapeKeyDown} onCloseAutoFocus={onCloseAutoFocus} />
          {showCloseButton && <Modal.CloseTrigger className="absolute top-2 right-2" aria-label="关闭" data-slot="dialog-close" />}
        </>}
      </Modal.Dialog>
    </Modal.Container>
  </Modal.Backdrop>
}

export function DialogHeader({ className, ...props }: ComponentProps<'div'>) {
  return <Modal.Header className={cn('gap-2', className)} data-slot="dialog-header" {...props} />
}

export function DialogFooter({ className, ...props }: ComponentProps<'div'>) {
  return <Modal.Footer className={cn('gap-2', className)} data-slot="dialog-footer" {...props} />
}

export function DialogTitle({ className, ...props }: ComponentProps<typeof Modal.Heading>) {
  return <Modal.Heading className={cn('text-base', className)} data-slot="dialog-title" {...props} />
}

export function DialogDescription({ className, ...props }: ComponentProps<'p'>) {
  const id = useOverlayDescription()
  return <p id={id} className={cn('text-sm text-muted-foreground', className)} data-slot="dialog-description" {...props} />
}
