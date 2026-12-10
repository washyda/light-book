import { Dropdown, Header, Separator, cn } from '@heroui/react'
import { Children, isValidElement } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { overlayPlacement } from './overlay'
import type { OverlayPlacement, OverlayState } from './overlay'

export function DropdownMenu({ open, defaultOpen, onOpenChange, children }: OverlayState) {
  return <Dropdown isOpen={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange}>{children}</Dropdown>
}

export function DropdownMenuTrigger({ asChild, children, ...props }: Omit<ComponentProps<typeof Dropdown.Trigger>, 'children'> & { asChild?: boolean; children?: ReactNode }) {
  return asChild ? children : <Dropdown.Trigger {...props}>{children}</Dropdown.Trigger>
}

export function DropdownMenuContent({ align = 'start', side = 'bottom', sideOffset = 4, className, children, ...props }:
  Omit<ComponentProps<typeof Dropdown.Popover>, 'placement' | 'offset'> & OverlayPlacement) {
  const entries = Children.toArray(children)
  const labels = entries.filter(node => isValidElement(node) && node.type === DropdownMenuLabel)
  const items = entries.filter(node => !isValidElement(node) || node.type !== DropdownMenuLabel)
  return <Dropdown.Popover className={cn('min-w-36 overflow-hidden rounded-[var(--radius-lg)] border border-[var(--border-subtle)] shadow-[var(--shadow-md)]', className)} placement={overlayPlacement(side, align)} offset={sideOffset} data-slot="dropdown-menu-content" {...props}>
    {labels}
    <Dropdown.Menu className="max-h-(--available-height) overflow-y-auto">
      {items}
    </Dropdown.Menu>
  </Dropdown.Popover>
}

function itemText(children: ReactNode): string {
  if (typeof children === 'string' || typeof children === 'number') return String(children)
  if (isValidElement<{children?: ReactNode}>(children)) return itemText(children.props.children)
  return Children.toArray(children).map(node => typeof node === 'object' && !isValidElement(node) ? '' : itemText(node)).join('').trim()
}

export function DropdownMenuItem({ asChild, children, variant = 'default', disabled, onSelect, className, textValue, ...props }:
  Omit<ComponentProps<typeof Dropdown.Item>, 'variant' | 'children' | 'onSelect'> & {
    asChild?: boolean; children: ReactNode; variant?: 'default' | 'destructive'; disabled?: boolean; onSelect?: () => void
  }) {
  const link = asChild && isValidElement<ComponentProps<'a'>>(children) ? children.props : undefined
  const content = link?.children ?? children
  return <Dropdown.Item
    {...props}
    href={link?.href ?? props.href}
    target={link?.target ?? props.target}
    rel={link?.rel ?? props.rel}
    isDisabled={disabled ?? props.isDisabled}
    onAction={onSelect ?? props.onAction}
    textValue={textValue ?? itemText(content)}
    variant={variant === 'destructive' ? 'danger' : 'default'}
    className={cn('min-w-0 gap-2 [&_svg]:size-4 [&_svg]:shrink-0', link?.className, className)}
    data-slot="dropdown-menu-item"
  >{content}</Dropdown.Item>
}

export function DropdownMenuLabel({ className, children }: ComponentProps<'div'>) {
  return <Header className={cn('px-3 pt-2 pb-1 text-xs font-medium text-muted-foreground', className)} data-slot="dropdown-menu-label">{children}</Header>
}

export function DropdownMenuSeparator() {
  return <Separator className="my-1" data-slot="dropdown-menu-separator" />
}

