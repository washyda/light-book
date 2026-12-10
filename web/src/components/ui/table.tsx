import { Table as HeroTable } from '@heroui/react'
import type { ComponentProps } from 'react'

export function Table({ children, className, ...props }: ComponentProps<typeof HeroTable.Content>) {
  return <HeroTable variant="secondary">
    <HeroTable.ScrollContainer>
      <HeroTable.Content {...props} className={className}>{children}</HeroTable.Content>
    </HeroTable.ScrollContainer>
  </HeroTable>
}

export const TableHeader = HeroTable.Header
export const TableHead = HeroTable.Column
export const TableBody = HeroTable.Body
export const TableRow = HeroTable.Row
export const TableCell = HeroTable.Cell
