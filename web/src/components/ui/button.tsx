import { Button as HeroButton, Link as HeroLink, buttonVariants } from '@heroui/react'
import { isValidElement } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'

type ButtonVariant = 'default' | 'outline' | 'secondary' | 'ghost' | 'destructive' | 'link'
type ButtonSize = 'default' | 'xs' | 'sm' | 'lg' | 'icon' | 'icon-xs' | 'icon-sm' | 'icon-lg'
type ButtonProps = Omit<ComponentProps<typeof HeroButton>, 'variant' | 'size' | 'className' | 'children'> & {
  variant?: ButtonVariant
  size?: ButtonSize
  disabled?: boolean
  asChild?: boolean
  title?: string
  className?: string
  children?: ReactNode
}

const variants = {
  default: 'primary', outline: 'outline', secondary: 'secondary',
  ghost: 'ghost', destructive: 'danger-soft', link: 'ghost',
} as const

const sizes = {
  default: 'h-8 min-w-0 px-2.5',
  xs: 'h-6 min-w-0 gap-1 px-2 text-xs',
  sm: 'h-7 min-w-0 gap-1 px-2.5 text-sm',
  lg: 'h-9 min-w-0 px-3',
  icon: 'size-8 min-w-0 p-0',
  'icon-xs': 'size-6 min-w-0 p-0',
  'icon-sm': 'size-7 min-w-0 p-0',
  'icon-lg': 'size-9 min-w-0 p-0',
} as const

export function Button({
  variant = 'default', size = 'default', asChild, disabled, isDisabled,
  className, children, title, render, ...props
}: ButtonProps) {
  const heroSize = size === 'lg' || size === 'icon-lg' ? 'md' : 'sm'
  const isIconOnly = size.startsWith('icon')
  const classes = cn(
    'shrink-0 gap-1.5 whitespace-nowrap [&_svg]:shrink-0 [&_svg:not([class*=size-])]:size-4',
    sizes[size],
    variant === 'link' && 'text-primary hover:bg-transparent hover:underline',
    className,
  )

  // A navigation or download link keeps genuine anchor semantics even when it looks like a button.
  if (asChild && isValidElement<ComponentProps<'a'>>(children) && children.type === 'a') {
    const anchor = children.props
    return <HeroLink
      id={anchor.id ?? props.id}
      href={anchor.href}
      target={anchor.target}
      rel={anchor.rel}
      download={anchor.download}
      aria-label={anchor['aria-label'] ?? props['aria-label']}
      aria-describedby={anchor['aria-describedby'] ?? props['aria-describedby']}
      aria-current={anchor['aria-current'] ?? props['aria-current']}
      onClick={anchor.onClick as ComponentProps<typeof HeroLink>['onClick']}
      ref={anchor.ref ?? (props.ref as ComponentProps<'a'>['ref'])}
      isDisabled={isDisabled ?? disabled}
      data-slot="button"
      className={cn(buttonVariants({ variant: variants[variant], size: heroSize, isIconOnly }), 'no-underline', classes, anchor.className)}
    >{anchor.children}</HeroLink>
  }

  return <HeroButton
    {...props}
    variant={variants[variant]}
    size={heroSize}
    isIconOnly={isIconOnly}
    isDisabled={isDisabled ?? disabled}
    className={classes}
    render={render ?? (title ? buttonProps => <button {...(buttonProps as ComponentProps<'button'>)} title={title} /> : undefined)}
  >{children}</HeroButton>
}
