import { Activity, RefreshCw } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { countText, dateText, healthLabels } from '../sourceCatalog'
import type { SourceHealthState, SourceHealthSummary, SourceWithHealth } from '../sourceCatalog'

const dayInSeconds = 24 * 60 * 60

const healthDescriptions: Record<SourceHealthState, string> = {
  unchecked: '尚未取得足够的健康证据。',
  healthy: '书源最近一次检查通过。',
  temporary: '目前无法确认书源是否可用，将再次检查。',
  needs_repair: '书源有响应，但部分阅读规则可能需要更新。',
  suspected: '多次检查未通过，等待后续复检。',
  unsupported: '自动检查暂不支持此书源的规则。',
}

export function SourceHealthNote({ summary, filtered, review }: {
  summary: SourceHealthSummary | null; filtered: boolean; review: () => void
}) {
  const interval = summary?.intervalSeconds ?? 0
  const period = interval === dayInSeconds ? '每天'
    : interval > 0 ? `约每 ${Math.max(1, Math.round(interval / 60))} 分钟` : '定时'
  const suspected = summary?.counts.suspected ?? 0
  return <div className="source-health-note">
    <p><Activity size={14} strokeWidth={1.7} aria-hidden="true" />
      <span>{summary?.running ? '正在分批检查启用书源' : period + '分批检查启用书源'}。疑似废弃会优先复检，不会自动停用或删除。</span>
    </p>
    {suspected > 0 && !filtered &&
      <Button type="button" variant="ghost" size="xs" className="source-health-shortcut" onClick={review}>疑似废弃 {countText(suspected)} 个</Button>}
  </div>
}

export function SourceHealthButton({ source, open }: { source: SourceWithHealth; open: () => void }) {
  const label = healthLabels[source.health.state]
  return <Button type="button" variant="ghost" size="xs" className="source-health-trigger" data-health={source.health.state}
    aria-haspopup="dialog" aria-label={`查看 ${source.name} 健康详情，${label}`} onClick={open}>{label}</Button>
}

function CheckTime({ value }: { value?: string }) {
  return value ? <time dateTime={value}>{dateText(value)}</time> : <span className="source-health-undated">—</span>
}

export function SourceHealthDialog({ source, checking, busy, close, check }: {
  source: SourceWithHealth; checking: boolean; busy: boolean; close: () => void; check: () => void
}) {
  const { health, enabled } = source
  return <Dialog open onOpenChange={open => { if (!open) close() }}>
    <DialogContent className="admin-dialog source-health-dialog sm:max-w-md">
      <DialogHeader>
        <DialogTitle>书源健康</DialogTitle>
        <DialogDescription className="source-health-name">{source.name}</DialogDescription>
      </DialogHeader>
      <div className="source-health-result" role="status" aria-live="polite">
        <div className="source-health-result-header">
          <Badge variant="secondary" className="source-health-state" data-health={health.state}>{healthLabels[health.state]}</Badge>
          <span className="text-muted-foreground">当前{enabled ? '启用' : '停用'}</span>
        </div>
        <p>{health.reason || healthDescriptions[health.state]}</p>
      </div>
      <dl className="source-health-times">
        <div><dt>最后检查</dt><dd><CheckTime value={health.checkedAt} /></dd></div>
        <div><dt>最后成功</dt><dd><CheckTime value={health.lastSuccessAt} /></dd></div>
        <div><dt>预计下次检查</dt><dd>{enabled ? <CheckTime value={health.nextCheckAt} /> : <span className="source-health-undated">仅手动复检</span>}</dd></div>
      </dl>
      <p className="source-health-dialog-note">健康检查只更新标记，不改变书源的启停状态。</p>
      <DialogFooter>
        <Button type="button" variant="ghost" slot="close">关闭</Button>
        <Button type="button" disabled={busy} onClick={check}>
          {checking ? <Spinner aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}{checking ? '复检中…' : '立即复检'}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
}
