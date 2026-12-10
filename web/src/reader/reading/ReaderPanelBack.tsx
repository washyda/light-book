import { Button } from '@/components/ui/button'
import { ArrowLeft } from 'lucide-react'

export default function ReaderPanelBack({ onBack, label = '返回阅读菜单', disabled }: {
  onBack: () => void
  label?: string
  disabled?: boolean
}) {
  return <Button className="reading-panel-back" variant="ghost" size="icon" aria-label={label} title={label} disabled={disabled} onPress={onBack}>
    <ArrowLeft aria-hidden="true" />
  </Button>
}
