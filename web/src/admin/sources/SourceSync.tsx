import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardDescription, CardHeader } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { GitFork, RefreshCw } from 'lucide-react'
import { countText, dateText, repository } from '../sourceCatalog'
import type { SyncState } from '../sourceCatalog'

export function SyncBar({ sync, pending, run }: { sync: SyncState | null; pending: boolean; run: () => void }) {
  const busy = pending || sync?.running
  const failed = !busy && sync?.history[0]?.status === 'failed'
  return <section className="sync-bar flex flex-wrap items-center justify-between gap-2.5" aria-label="上游书源">
    <div className="sync-meta flex items-start gap-2.5">
      <GitFork className="sync-icon" size={20} strokeWidth={1.7} aria-hidden="true" />
      <div className="grid min-w-0 gap-0.5">
        <a href={repository} target="_blank" rel="noreferrer" className="sync-repository text-sm hover:underline" aria-label="上游书源仓库 luanmuc / legado-book-sources">
          <span className="sync-repository-full">luanmuc / legado-book-sources</span><span className="sync-repository-short">上游书源仓库</span>
        </a>
        <p className="sync-status text-xs" data-failed={failed || undefined} role="status">
          {busy ? '正在检查更新…' : failed
            ? (sync?.lastSuccess ? '最近同步失败，现有书源已保留' : '首次同步失败，请重试')
            : sync?.lastSuccess ? '上次同步 ' + dateText(sync.lastSuccess) : sync ? '尚未同步' : '正在读取同步状态'}
        </p>
      </div>
    </div>
    <Button className="sync-button" variant="secondary" size="sm" onClick={run} disabled={busy}>
      <RefreshCw className={busy ? 'animate-spin motion-reduce:animate-none' : undefined} />同步上游
    </Button>
  </section>
}

export function SyncHistory({ sync, pending, run }: { sync: SyncState | null; pending: boolean; run: () => void }) {
  return <>
    <SyncBar sync={sync} pending={pending} run={run} />
    <Card className="list-card" role="region" aria-labelledby="admin-sync-heading">
      <CardHeader className="list-heading gap-1.5">
        <h2 className="list-title" id="admin-sync-heading">最近同步</h2>
        <CardDescription>最多保留 20 次记录。这里统计的是上游变更，本地修改不受同步影响。</CardDescription>
      </CardHeader>
      {!sync?.history.length ? <p className="empty grid place-items-center text-sm text-muted-foreground">暂无同步记录</p> :
        <Table className="source-table sync-table" aria-label="最近同步">
          <TableHeader>
            <TableHead isRowHeader>同步时间</TableHead><TableHead>结果</TableHead>
            <TableHead className="sync-metric">新增</TableHead><TableHead className="sync-metric">更新</TableHead><TableHead className="sync-metric">移除</TableHead><TableHead className="sync-metric">上游总数</TableHead>
          </TableHeader>
          <TableBody>{sync.history.map(item => <TableRow key={item.at} id={item.at}>
            <TableCell>{dateText(item.at)}</TableCell>
            <TableCell>
              <Badge variant={item.status === 'failed' ? 'destructive' : 'secondary'} className={item.status === 'success' ? 'enabled-badge' : undefined}>
                {item.status === 'success' ? '已同步' : item.status === 'failed' ? '同步失败' : '无变更'}
              </Badge>
              {item.error && <p className="mt-1 max-w-[260px] whitespace-normal text-xs text-destructive">{item.error}</p>}
              <p className="sync-metrics-inline">新增 {countText(item.added)} · 更新 {countText(item.updated)} · 移除 {countText(item.removed)} · 上游 {countText(item.count)}</p>
            </TableCell>
            <TableCell className="sync-metric">{countText(item.added)}</TableCell><TableCell className="sync-metric">{countText(item.updated)}</TableCell>
            <TableCell className="sync-metric">{countText(item.removed)}</TableCell><TableCell className="sync-metric">{countText(item.count)}</TableCell>
          </TableRow>)}</TableBody>
        </Table>}
    </Card>
  </>
}
