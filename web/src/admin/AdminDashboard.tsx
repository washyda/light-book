import { Spinner } from '@/components/ui/spinner'
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Book, Code, GitFork, History, Library, LogOut, Menu, Users } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import { toast } from '@/components/ui/toast'
import { APIError, appRoot, errorText, isAbortError, request } from '@/api'
import Accounts from './Accounts'
import { AdminBrand, adminSignoutKey } from './AdminAccess'
import APIDocs from './APIDocs'
import { emptyStats, healthLabels, repository } from './sourceCatalog'
import type { ImportResult, Source, SourceDetail, SourceHealth, SourceWithHealth, Stats, SyncRun, SyncState } from './sourceCatalog'
import { EditorModal, ImportModal } from './sources/SourceDialogs'
import { SourceHealthDialog } from './sources/SourceHealth'
import { SyncHistory } from './sources/SourceSync'
import SourceWorkbench, { SourceSummary } from './sources/SourceWorkbench'
import { noFilters } from './sources/sourceFilters'
import { useSourceList } from './sources/useSourceList'

const nav = [
  { id: 'sources', label: '书源管理', icon: Library },
  { id: 'sync', label: '同步记录', icon: History },
  { id: 'api', label: 'API 文档', icon: Code },
  { id: 'accounts', label: '账号管理', icon: Users },
] as const
type View = typeof nav[number]['id']
type AdminDialog = { kind: 'editor'; source?: SourceDetail } | { kind: 'import' } | { kind: 'delete'; source: Source }
  | { kind: 'health'; source: SourceWithHealth } | null
const currentView = (): View => {
  const hash = location.hash.slice(1)
  return hash === 'sync' || hash === 'api' || hash === 'accounts' ? hash : 'sources'
}

function SidebarLinks({ view, navigate }: { view: View; navigate?: () => void }) {
  const active = nav.findIndex(item => item.id === view)
  return <>
    <nav aria-label="管理台导航" className="admin-nav" style={{ '--admin-nav-index': active } as CSSProperties}>
      {nav.map(({ id, label, icon: Icon }) => <Button key={id} variant="ghost" asChild className="sidebar-link w-full justify-start">
        <a href={'#' + id} aria-current={id === view ? 'page' : undefined} onClick={navigate}><Icon strokeWidth={1.65} />{label}</a>
      </Button>)}
    </nav>
    <div className="sidebar-bottom">
      <Button asChild variant="ghost" className="sidebar-upstream w-full justify-start">
        <a href={repository} target="_blank" rel="noreferrer"><GitFork strokeWidth={1.65} />上游仓库</a>
      </Button>
    </div>
  </>
}

export default function AdminDashboard({ sessionEnded }: { sessionEnded: (expired: boolean) => void }) {
  const [mobile, setMobile] = useState(false)
  const [view, setView] = useState(currentView)
  const [stats, setStats] = useState<Stats | null>(null)
  const [syncState, setSyncState] = useState<SyncState | null>(null)
  const [syncPending, setSyncPending] = useState(false)
  const [version, setVersion] = useState(0)
  const [signingOut, setSigningOut] = useState(false)
  const [dialog, setDialog] = useState<AdminDialog>(null)
  const [deleting, setDeleting] = useState(false)
  const [checkingSource, setCheckingSource] = useState<string | null>(null)
  const healthCheck = useRef<AbortController | null>(null)
  const editController = useRef<AbortController | null>(null)

  const abortEdit = useCallback(() => {
    editController.current?.abort()
    editController.current = null
  }, [])
  const openDialog = useCallback((next: AdminDialog) => {
    abortEdit()
    setDialog(next)
  }, [abortEdit])

  const reload = useCallback(() => setVersion(v => v + 1), [])
  const admin = useCallback(async <T,>(path: string, method: string, json?: string, signal?: AbortSignal, lossless = false) => {
    try { return await request<T>('/admin' + path, { method, json, signal, lossless }) }
    catch (err) {
      if (!signal?.aborted && err instanceof APIError && err.status === 401) sessionEnded(true)
      throw err
    }
  }, [sessionEnded])

  useEffect(() => () => {
    healthCheck.current?.abort()
    editController.current?.abort()
  }, [])

  const { filters, changeFilters, changeQuery, searchRevision, page, setPage, data, healthSummary, listError, loading } = useSourceList(admin, view === 'sources', version)

  useEffect(() => {
    function updateView() {
      setView(currentView())
      setMobile(false)
    }
    window.addEventListener('hashchange', updateView)
    return () => window.removeEventListener('hashchange', updateView)
  }, [])

  useEffect(() => {
    const abort = new AbortController()
    Promise.all([admin<Stats>('/stats', 'GET', undefined, abort.signal), admin<SyncState>('/sync', 'GET', undefined, abort.signal)])
      .then(([s, state]) => {
        setStats(s)
        setSyncState(state)
      }).catch(err => { if (!abort.signal.aborted && !(err instanceof APIError && err.status === 401)) toast.warning('服务状态未能刷新', { description: errorText(err) }) })
    return () => abort.abort()
  }, [admin, version])

  useEffect(() => {
    if (!syncState?.running) return
    const abort = new AbortController()
    let pending = false
    const timer = window.setInterval(() => {
      if (pending) return
      pending = true
      admin<SyncState>('/sync', 'GET', undefined, abort.signal).then(state => {
        if (!abort.signal.aborted && !state.running) reload()
      }).catch(() => {}).finally(() => { pending = false })
    }, 1500)
    return () => { clearInterval(timer); abort.abort() }
  }, [admin, syncState?.running, reload])

  async function signOut() {
    setSigningOut(true)
    try {
      try { await request('/admin/logout', { method: 'POST' }) }
      catch (err) { if (!(err instanceof APIError) || err.status !== 401) throw err }
      try { localStorage.setItem(adminSignoutKey, crypto.getRandomValues(new Uint32Array(2)).join('-')) } catch { /* The session was cleared on the server. */ }
      sessionEnded(false)
    } catch (err) {
      toast.error('无法退出管理台', { description: errorText(err) })
    } finally { setSigningOut(false) }
  }
  function add() { openDialog({ kind: 'editor' }) }
  async function edit(source: Source) {
    abortEdit()
    const controller = new AbortController()
    editController.current = controller
    try {
      const detail = await admin<SourceDetail>('/sources/' + encodeURIComponent(source.id), 'GET', undefined, controller.signal, true)
      if (controller.signal.aborted) return
      setDialog({ kind: 'editor', source: detail })
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err) || err instanceof APIError && err.status === 401) return
      toast.error('无法读取书源', { description: errorText(err) })
    } finally {
      if (editController.current === controller) editController.current = null
    }
  }
  async function save(raw: string) {
    const source = dialog?.kind === 'editor' ? dialog.source : undefined
    const result = await admin<Source>(source ? '/sources/' + encodeURIComponent(source.id) : '/sources', source ? 'PUT' : 'POST', raw)
    if (!source) changeFilters(noFilters)
    openDialog(null); reload()
    toast.success(source ? '书源已保存' : '书源已添加', { description: result.name })
  }
  async function importSources(raw: string, overwrite: boolean) {
    const result = await admin<ImportResult>('/import?overwrite=' + overwrite, 'POST', raw)
    openDialog(null); reload()
    toast.success('导入完成', { description: '新增 ' + result.added + ' 条，覆盖 ' + result.updated + ' 条，跳过 ' + result.skipped + ' 条。' })
  }
  async function changeEnabled(source: Source) {
    try {
      await admin('/sources/' + encodeURIComponent(source.id) + '/enabled', 'PATCH', JSON.stringify({ enabled: !source.enabled }))
      reload()
      toast.success(source.enabled ? '书源已停用' : '书源已启用', { description: source.name })
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('无法更新状态', { description: errorText(err) })
    }
  }
  async function checkHealth(source: SourceWithHealth) {
    if (healthCheck.current) return
    const abort = new AbortController()
    healthCheck.current = abort
    setCheckingSource(source.id)
    openDialog({ kind: 'health', source })
    try {
      const health = await admin<SourceHealth>('/sources/' + encodeURIComponent(source.id) + '/health/check', 'POST', undefined, abort.signal)
      if (abort.signal.aborted) return
      setDialog(current => current?.kind === 'health' && current.source.id === source.id
        ? { ...current, source: { ...current.source, health } } : current)
      reload()
      toast.success('复检完成', { description: healthLabels[health.state] })
    } catch (err) {
      if (abort.signal.aborted || err instanceof APIError && err.status === 401) return
      if (err instanceof APIError && err.status === 429) toast.warning('暂时无法复检', { description: errorText(err) })
      else toast.error('复检未完成', { description: errorText(err) })
    } finally {
      if (!abort.signal.aborted) setCheckingSource(null)
      healthCheck.current = null
    }
  }
  async function remove() {
    if (dialog?.kind !== 'delete') return
    setDeleting(true)
    try {
      await admin('/sources/' + encodeURIComponent(dialog.source.id), 'DELETE')
      toast.success('书源已删除', { description: dialog.source.name })
      openDialog(null); reload()
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('书源未能删除', { description: errorText(err) })
    } finally { setDeleting(false) }
  }
  async function runSync() {
    setSyncPending(true)
    try {
      const run = await admin<SyncRun>('/sync', 'POST')
      toast.success(run.status === 'unchanged' ? '上游没有更新' : '同步完成', { description: '新增 ' + run.added + ' 条，更新 ' + run.updated + ' 条，移除 ' + run.removed + ' 条。' })
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('同步未完成', { description: errorText(err) })
    }
    finally { reload(); setSyncPending(false) }
  }
  const title = nav.find(item => item.id === view)!.label
  const subheading = view === 'sync' ? '检查上游更新，查看同步结果。'
    : view === 'accounts' ? '仅管理员可以创建读者账号、重置密码或停用账号。'
    : '查看接口用法，下载 Legado 书源 JSON。'

  return <div className="shell">
    <header className="topbar">
      <div className="topbar-row flex items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <Sheet open={mobile} onOpenChange={setMobile}>
            <SheetTrigger asChild>
              <Button variant="ghost" size="icon-sm" className="admin-menu-toggle sm:hidden" aria-label="切换导航"><Menu /></Button>
            </SheetTrigger>
            <SheetContent side="left" className="admin-mobile-sidebar">
              <SheetTitle className="sr-only">管理台导航</SheetTitle>
              <SheetDescription className="sr-only">打开书源管理、同步记录、API 文档或账号管理。</SheetDescription>
              <AdminBrand dashboard />
              <SidebarLinks view={view} navigate={() => setMobile(false)} />
            </SheetContent>
          </Sheet>
          <AdminBrand dashboard />
        </div>
        <div className="flex items-center gap-1.5">
          <Button asChild size="sm" variant="ghost" className="header-link"><a href={appRoot}><Book />读者端</a></Button>
          <Button size="sm" variant="ghost" className="sign-out" disabled={signingOut} onClick={() => { void signOut() }}>
            {signingOut ? <Spinner aria-hidden="true" /> : <LogOut />}退出管理台
          </Button>
        </div>
      </div>
    </header>
    <aside className="sidebar">
      <SidebarLinks view={view} />
    </aside>

    <main key={view} className="admin-workspace-wrap" data-view={view} aria-labelledby="admin-page-title" tabIndex={view === 'api' ? 0 : undefined}>
      <div className="workspace">
        <header className="page-heading">
          <h1 id="admin-page-title">{title}</h1>
          {view === 'sources' ? <SourceSummary stats={stats} /> : <p className="page-subheading text-muted-foreground">{subheading}</p>}
        </header>
        <div className="admin-page-content">
          {view === 'sources' && <>
            <SourceWorkbench filters={filters} change={changeFilters} changeQuery={changeQuery} searchRevision={searchRevision} stats={stats ?? emptyStats} summary={healthSummary} data={data}
              importJSON={() => openDialog({ kind: 'import' })} sync={syncState} syncPending={syncPending} syncNow={() => { void runSync() }}
              page={page} setPage={setPage} loading={loading} error={listError} retry={reload} add={add} edit={s => { void edit(s) }}
              toggle={s => { void changeEnabled(s) }} remove={s => openDialog({ kind: 'delete', source: s })}
              showHealth={source => openDialog({ kind: 'health', source })} checkHealth={source => { void checkHealth(source) }} checking={checkingSource !== null} />
          </>}
          {view === 'sync' && <SyncHistory sync={syncState} pending={syncPending} run={() => { void runSync() }} />}
          {view === 'api' && <APIDocs />}
          {view === 'accounts' && <Accounts admin={admin} />}
        </div>
      </div>
    </main>
    {dialog?.kind === 'editor' && <EditorModal key={dialog.source?.id ?? 'new'} source={dialog.source} close={() => openDialog(null)} save={save} />}
    {dialog?.kind === 'import' && <ImportModal close={() => openDialog(null)} load={importSources} />}
    {dialog?.kind === 'health' && <SourceHealthDialog source={dialog.source} checking={checkingSource === dialog.source.id} busy={checkingSource !== null}
      close={() => openDialog(null)} check={() => { void checkHealth(dialog.source) }} />}
    {dialog?.kind === 'delete' && <AlertDialog open onOpenChange={open => { if (!open && !deleting) openDialog(null) }}>
      <AlertDialogContent className="admin-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>删除书源</AlertDialogTitle>
          <AlertDialogDescription>确定删除「{dialog.source.name}」？删除后，同步上游也不会自动恢复该书源。</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={deleting} onClick={event => { event.preventDefault(); void remove() }}>
            {deleting && <Spinner aria-hidden="true" />}确认删除
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>}
  </div>
}
