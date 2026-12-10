import { Card as HeroCard } from '@heroui/react'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Card({ className, children, size = 'default', ...props }: ComponentProps<'div'> & { size?: 'default' | 'sm' }) {
  return <HeroCard data-size={size} className={cn(
    'min-w-0 overflow-hidden rounded-xl border border-border shadow-none',
    size === 'sm' && 'p-3',
    className,
  )} {...props}>{children}</HeroCard>
}

export const CardHeader = HeroCard.Header
export const CardFooter = HeroCard.Footer
export const CardDescription = HeroCard.Description
export const CardContent = HeroCard.Content
