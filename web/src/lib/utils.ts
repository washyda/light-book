import { cn as heroClasses } from '@heroui/styles'

export function cn(...classes: Parameters<typeof heroClasses>) {
  return heroClasses(...classes) ?? ''
}
