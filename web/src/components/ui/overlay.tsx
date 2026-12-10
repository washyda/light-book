import { createContext, useContext, useEffect, useId, useRef } from 'react'
import type { ReactNode } from 'react'

type BackdropState = { isOpen?: boolean; defaultOpen?: boolean; onOpenChange?: (open: boolean) => void }
const OverlayContext = createContext<{ description?: string; backdrop?: BackdropState }>({})

export function OverlayDescriptionProvider({ children, backdrop }: { children: ReactNode; backdrop?: BackdropState }) {
  const id = useId()
  return <OverlayContext.Provider value={{ description: id, backdrop }}>{children}</OverlayContext.Provider>
}

export function useOverlayDescription() { return useContext(OverlayContext).description }
export function useOverlayBackdrop() { return useContext(OverlayContext).backdrop }

export type OverlayState = { open?: boolean; defaultOpen?: boolean; onOpenChange?: (open: boolean) => void; children?: ReactNode }

type DismissHandler = (event: Event) => void
export type OverlayEvents = {
  onCloseAutoFocus?: DismissHandler
  onEscapeKeyDown?: (event: KeyboardEvent) => void
  onInteractOutside?: DismissHandler
}

export function allowOutsideDismiss(handler: OverlayEvents['onInteractOutside']) {
  return () => {
    const event = new Event('lightbook:interactoutside', { cancelable: true })
    handler?.(event)
    return !event.defaultPrevented
  }
}

// React Aria already traps and restores focus. These callbacks support the reader's
// explicit focus destination after an externally controlled overlay has closed.
export function OverlayCallbacks({ close, onCloseAutoFocus, onEscapeKeyDown }: OverlayEvents & { close: () => void }) {
  const anchor = useRef<HTMLSpanElement>(null)
  const callbacks = useRef({ close, onCloseAutoFocus, onEscapeKeyDown })
  useEffect(() => { callbacks.current = { close, onCloseAutoFocus, onEscapeKeyDown } }, [close, onCloseAutoFocus, onEscapeKeyDown])
  useEffect(() => {
    const node = anchor.current
    const overlay = node?.closest('[role="dialog"], [role="alertdialog"]')
    function handleKey(event: KeyboardEvent) {
      if (event.key !== 'Escape' || event.isComposing || !overlay) return
      const dialogs = Array.from(document.querySelectorAll('[data-slot="dialog-content"], [data-slot="alert-dialog-content"], [data-slot="sheet-content"]'))
        .filter(dialog => !dialog.closest('[data-exiting="true"]'))
      if (dialogs.at(-1) !== overlay) return
      const target = event.target instanceof Element ? event.target : null
      const owner = target?.closest('[role="dialog"], [role="alertdialog"], [role="listbox"], [role="menu"]')
      if (owner && owner !== overlay) return
      callbacks.current.onEscapeKeyDown?.(event)
      if (event.defaultPrevented) { event.stopPropagation(); return }
      // Disabling the focused button while a form or switch is in flight can move
      // focus to body. Restore Escape without bypassing the controlled open state.
      if (target && !overlay.contains(target)) {
        event.preventDefault()
        event.stopPropagation()
        callbacks.current.close()
      }
    }
    document.addEventListener('keydown', handleKey, true)
    return () => {
      document.removeEventListener('keydown', handleKey, true)
      requestAnimationFrame(() => {
        if (node && !node.isConnected) callbacks.current.onCloseAutoFocus?.(new Event('lightbook:closeautofocus', { cancelable: true }))
      })
    }
  }, [])
  return <span ref={anchor} hidden aria-hidden="true" />
}

export type OverlayPlacement = { side?: 'top' | 'right' | 'bottom' | 'left'; align?: 'start' | 'center' | 'end'; sideOffset?: number }

export function overlayPlacement(side: NonNullable<OverlayPlacement['side']>, align: NonNullable<OverlayPlacement['align']>) {
  if (align === 'center') return side
  return side === 'top' || side === 'bottom'
    ? `${side} ${align}` as const
    : `${side} ${align === 'start' ? 'top' : 'bottom'}` as const
}
