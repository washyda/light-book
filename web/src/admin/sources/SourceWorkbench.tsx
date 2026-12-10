import { ResultError } from '@/components/ResultError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardFooter, CardHeader } from '@/components/ui/card'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { SearchSelect } from '@/components/fields'
import { SourceSearch } from './SourceSearch'
import { Spinner } from '@/components/ui/spinner'
import { Pagination, PaginationContent, PaginationEllipsis, PaginationItem } from '@/components/ui/pagination'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Sheet, SheetContent, SheetDescription, SheetTitle } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ChevronLeft, ChevronRight, CircleCheck, CircleMinus, Download, Ellipsis, FileInput, Pencil, Plus, RefreshCw, SlidersHorizontal, Trash2 } from 'lucide-react'
import { useState, useSyncExternalStore } from 'react'
import { apiBase } from '@/api'
import { countText, healthOptions } from '../sourceCatalog'
import type { Source, SourceHealthPage, SourceHealthSummary, SourceWithHealth, Stats, SyncState } from '../sourceCatalog'
import { filterParams, noFilters, pageSize } from './sourceFilters'
import type { Filters } from './sourceFilters'
import { SourceHealthButton, SourceHealthNote } from './SourceHealth'
import { SyncBar } from './SourceSync'

const railQuery = '(min-width: 64em)'
const showSourceRail = () => matchMedia(railQuery).matches
function subscribeSourceRail(change: () => void) {
  const media = matchMedia(railQuery)
  media.addEventListener('change', change)
  return () => media.removeEventListener('change', change)
}
export function SourceSummary({ stats }: { stats: Stats | null }) {
  const metrics = [
    ['全部', stats?.total],
    ['启用', stats?.enabled],
    ['停用', stats?.disabled],
    ['分组', stats?.groups.length],
  ] as const
  return <ul className="summary-strip" aria-label="书源统计">
    {metrics.map(([label, value]) => <li key={label}>
      <span>{label}</span>
      <strong>{value == null ? '—' : countText(value)}</strong>
    </li>)}
  </ul>
}

function Empty({ filtered, reset, add }: { filtered: boolean; reset: () => void; add: () => void }) {
  return <div className="empty empty-source grid justify-items-start gap-1.5">
    <p className="font-semibold">{filtered ? '没有匹配的书源' : '尚无书源'}</p>
    <p className="text-sm text-muted-foreground">{filtered ? '请更换关键词或清除筛选。' : '同步上游、导入 JSON，或手动添加。'}</p>
    <Button size="sm" variant="secondary" onClick={filtered ? reset : add}>{filtered ? '清除筛选' : '添加书源'}</Button>
  </div>
}

function SourceFilter<T extends string>({ label, allLabel, options, value, change }: {
  label: string; allLabel: string; options: { value: T; label: string }[]
  value: T | null; change: (v: T | null) => void
}) {
  return <Select aria-label={label} value={value ?? 'all'} onValueChange={next => change(options.find(option => option.value === next)?.value ?? null)}>
    <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
    <SelectContent>
      <SelectItem value="all">{allLabel}</SelectItem>
      {options.map(option => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
    </SelectContent>
  </Select>
}

function SourcePagination({ page, total, change }: { page: number; total: number; change: (n: number) => void }) {
  const items = Array.from(new Set([1, page - 1, page, page + 1, total])).filter(n => n >= 1 && n <= total).sort((a, b) => a - b)
  return <Pagination className="admin-pagination mx-0 w-auto" aria-label="书源分页">
    <PaginationContent className="flex-wrap gap-0.5">
      <PaginationItem><Pagination.Previous isDisabled={page <= 1} onPress={() => change(page - 1)} aria-label="上一页"><ChevronLeft className="size-4" /></Pagination.Previous></PaginationItem>
      {items.flatMap((n, i) => [
        ...(i > 0 && n - items[i - 1] > 1 ? [<PaginationItem key={'gap-' + n}><PaginationEllipsis className="size-5" /></PaginationItem>] : []),
        <PaginationItem key={n}>
          <Pagination.Link isActive={n === page} aria-label={'第 ' + n + ' 页'} onPress={() => change(n)}>{n}</Pagination.Link>
        </PaginationItem>,
      ])}
      <PaginationItem><Pagination.Next isDisabled={page >= total} onPress={() => change(page + 1)} aria-label="下一页"><ChevronRight className="size-4" /></Pagination.Next></PaginationItem>
    </PaginationContent>
  </Pagination>
}

export default function SourceWorkbench({
  filters, change, changeQuery, searchRevision, stats, summary, data, page, setPage, loading, error, retry, add, edit, toggle, remove, showHealth, checkHealth, checking, importJSON, sync, syncPending, syncNow,
}: {
  filters: Filters; change: (value: Filters) => void; changeQuery: (value: string) => void; searchRevision: number
  stats: Stats; summary: SourceHealthSummary | null; data: SourceHealthPage | null
  page: number; setPage: (n: number) => void; loading: boolean; error: string; retry: () => void
  add: () => void; edit: (source: Source) => void; toggle: (source: Source) => void; remove: (source: Source) => void
  showHealth: (source: SourceWithHealth) => void; checkHealth: (source: SourceWithHealth) => void; checking: boolean
  importJSON: () => void; sync: SyncState | null; syncPending: boolean; syncNow: () => void
}) {
  const params = filterParams(filters)
  const hasFilters = params.size !== 0
  const hasFacets = !!(filters.group || filters.enabled || filters.health || filters.origin)
  params.set('download', 'true')
  const total = data?.total ?? 0
  const totalPages = Math.ceil(total / pageSize)
  const quick = [
    { key: 'all', label: '全部', value: {} },
    { key: 'enabled', label: '已启用', value: { enabled: 'true' } },
    { key: 'disabled', label: '已停用', value: { enabled: 'false' } },
    { key: 'suspected', label: '疑似废弃', value: { health: 'suspected' as const } },
  ]
  const wide = useSyncExternalStore(subscribeSourceRail, showSourceRail, () => false)
  const [drawer, setDrawer] = useState(false)
  const controls = <>
    <section className="source-rail-filters" aria-label="筛选书源">
      <h3 className="source-rail-heading">筛选</h3>
      <div className="admin-filter-quick" role="group" aria-label="常用书源筛选">
        {quick.map(({ key, label, value }) => {
          const pressed = key === 'all' ? !hasFacets
            : filters.enabled === (value.enabled ?? null) && filters.health === (value.health ?? null)
          return <Button key={key} size="sm" variant={pressed ? 'secondary' : 'ghost'} aria-pressed={pressed}
            onPress={() => change(key === 'all' ? { ...noFilters, q: filters.q } : { ...filters, enabled: null, health: null, ...value })}>{label}</Button>
        })}
        {hasFilters && <Button size="sm" variant="ghost" className="admin-reset-filters" onPress={() => change(noFilters)}>清除筛选</Button>}
      </div>
      <div className="filters source-health-filters">
        <SearchSelect aria-label="按分组筛选" placeholder="全部分组" searchPlaceholder="搜索分组…" emptyText="没有匹配的分组。"
          value={filters.group} onValueChange={group => change({ ...filters, group })} options={stats.groups.map(g => ({ value: g.name, label: g.name }))} />
        <SourceFilter label="按来源筛选" allLabel="全部来源" value={filters.origin} change={origin => change({ ...filters, origin })}
          options={[{ value: 'upstream', label: 'GitHub' }, { value: 'local', label: '本地' }]} />
        <SourceFilter label="按健康状态筛选" allLabel="全部健康状态" value={filters.health} change={health => change({ ...filters, health })}
          options={healthOptions} />
      </div>
      <SourceHealthNote summary={summary} filtered={filters.health === 'suspected'} review={() => change({ ...noFilters, health: 'suspected' })} />
    </section>
    <SyncBar sync={sync} pending={syncPending} run={syncNow} />
  </>
  return <div className="source-workbench">
  <Card className="list-card source-workbench-table" role="region" aria-labelledby="admin-source-heading">
    <CardHeader className="list-heading source-workbench-toolbar">
      <div className="flex items-center gap-2">
        <h2 className="list-title" id="admin-source-heading">书源列表</h2>
        <span className="list-count text-sm" role="status">{loading ? <Spinner aria-label="正在加载书源" /> : data && !error ? <><span className="sr-only">匹配书源数</span>{countText(total)}</> : null}</span>
      </div>
      <div className="source-toolbar-actions">
        {!wide && <Button variant={hasFacets ? 'secondary' : 'ghost'} size="sm" onPress={() => setDrawer(true)} aria-haspopup="dialog">
          <SlidersHorizontal />筛选{hasFacets && <span className="source-active-dot" />}
        </Button>}
        <Button asChild variant="ghost" size="sm" className="export-button" aria-label="导出 JSON">
          <a href={apiBase + '/admin/sources/export?' + params.toString()}><Download /><span className="source-action-text">导出</span></a>
        </Button>
        <Button variant="secondary" size="sm" onPress={importJSON} aria-label="导入 JSON"><FileInput /><span className="source-action-text">导入</span></Button>
        <Button size="sm" onPress={add} aria-label="添加书源"><Plus /><span className="source-action-text">添加书源</span></Button>
      </div>
      <SourceSearch key={searchRevision} initialQuery={filters.q} search={changeQuery} />
    </CardHeader>
    {error && !data ? <ResultError title="书源列表加载失败" message={error} retry={retry} /> : !data && loading ? <div className="grid gap-3 p-5" role="status" aria-label="正在加载书源">
      {Array.from({ length: 5 }, (_, i) => <Skeleton key={i} className="h-7" />)}
    </div> : !total || !data ? <Empty filtered={hasFilters} reset={() => change(noFilters)} add={add} />
      : <>
        <Table key={data.page} className="source-table source-catalog" aria-busy={loading} aria-label="书源列表">
          <TableHeader>
            <TableHead id="name" isRowHeader className="source-cell">书源名称</TableHead>
            <TableHead id="groups" className="group-cell">分组</TableHead>
            <TableHead id="state" className="state-cell">状态</TableHead>
            <TableHead id="origin" className="origin-cell">来源</TableHead>
            <TableHead id="actions" className="action-cell text-right">操作</TableHead>
          </TableHeader>
          <TableBody>
            {data.items.map(source => <TableRow key={source.id} id={source.id}>
              <TableCell className="source-cell">
                <div className="source-info grid gap-0.5">
                  <span className="source-name truncate" title={source.name}>{source.name}</span>
                  <span className="source-url truncate" title={source.url}>{source.url}</span>
                </div>
              </TableCell>
              <TableCell className="group-cell">
                {source.groups.length > 0
                  ? <div className="flex items-center gap-1.5" title={source.groups.join('、')}>
                    <span className="source-group truncate">{source.groups[0]}</span>
                    {source.groups.length > 1 && <span className="text-xs text-muted-foreground">+{source.groups.length - 1}</span>}
                  </div>
                  : <span className="text-muted-foreground">—</span>}
              </TableCell>
              <TableCell className="state-cell">
                <div className="source-health-row">
                  <Badge variant="secondary" className={source.enabled ? 'enabled-badge' : 'disabled-badge'}><span className="status-dot" />{source.enabled ? '已启用' : '已停用'}</Badge>
                  <SourceHealthButton source={source} open={() => showHealth(source)} />
                </div>
              </TableCell>
              <TableCell className="origin-cell"><span className="origin-label">{source.origin === 'upstream' ? 'GitHub' : '本地'}</span></TableCell>
              <TableCell className="action-cell">
                <div className="flex justify-end gap-1">
                  <Button size="icon-sm" variant="ghost" className="quick-edit" title="编辑" aria-label={'编辑 ' + source.name} onClick={() => edit(source)}><Pencil /></Button>
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild><Button size="icon-sm" variant="ghost" aria-label={'更多操作 ' + source.name}><Ellipsis /></Button></DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem onSelect={() => edit(source)}><Pencil />编辑书源</DropdownMenuItem>
                      <DropdownMenuItem disabled={checking} onSelect={() => checkHealth(source)}><RefreshCw />复检书源</DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => toggle(source)}>{source.enabled ? <CircleMinus /> : <CircleCheck />}{source.enabled ? '停用书源' : '启用书源'}</DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem variant="destructive" onSelect={() => remove(source)}><Trash2 />删除书源</DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              </TableCell>
            </TableRow>)}
          </TableBody>
        </Table>
        <CardFooter className="list-footer flex-wrap justify-between gap-2 text-sm text-muted-foreground">
          <span>第 {countText((data.page - 1) * pageSize + 1)}–{countText(Math.min(data.page * pageSize, total))} 条，共 {countText(total)} 条</span>
          {totalPages > 1 && <SourcePagination page={Math.min(page, totalPages)} total={totalPages} change={setPage} />}
        </CardFooter>
      </>}
  </Card>
  {wide ? <aside className="source-workbench-rail" aria-label="书源筛选与同步">{controls}</aside>
    : <Sheet open={drawer} onOpenChange={setDrawer}>
      <SheetContent className="source-filter-sheet" side="right">
        <SheetTitle>筛选与同步</SheetTitle>
        <SheetDescription className="sr-only">调整书源列表筛选，或同步上游。</SheetDescription>
        <div className="source-workbench-rail">{controls}</div>
        <Button variant="secondary" onPress={() => setDrawer(false)}>完成</Button>
      </SheetContent>
    </Sheet>}
  </div>
}
