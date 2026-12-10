import { CircleAlert } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

// For a failed result with nothing to display. An action on existing content
// should use a toast so the content and its controls stay in place.
export function ResultError({ title, message, retry, className }: {
  title: string; message: string; retry?: () => void; className?: string
}) {
  return <div className={cn('flex min-w-0 items-start gap-3 px-4 py-5', className)} role="status">
    <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
    <div className="min-w-0 space-y-1">
      <p className="text-sm font-medium">{title}</p>
      <p className="text-sm text-muted-foreground wrap-anywhere">{message}</p>
      {retry && <Button variant="ghost" size="sm" onPress={retry} className="-ml-2">重试</Button>}
    </div>
  </div>
}
