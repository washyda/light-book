import { Spinner } from '@/components/ui/spinner'
import { PasswordField } from '@/components/fields'
import { ResultError } from '@/components/ResultError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardHeader } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Ellipsis, KeyRound, Lock, Plus, Search } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { toast } from '@/components/ui/toast'
import { APIError, errorText } from '@/api'
import type { Account } from '@/account'
import { dateText } from './sourceCatalog'

type AdminCall = <T>(path: string, method: string, json?: string, signal?: AbortSignal) => Promise<T>
type Mode = { kind: 'add' } | { kind: 'reset'; account: Account } | null

export default function Accounts({ admin }: { admin: AdminCall }) {
  const [accounts, setAccounts] = useState<Account[]>([])
  const [mode, setMode] = useState<Mode>(null)
  const [loading, setLoading] = useState(true)
  const [filter, setFilter] = useState('')
  const [error, setError] = useState('')
  const [version, setVersion] = useState(0)
  const [updating, setUpdating] = useState<Set<string>>(() => new Set())
  const loaded = useRef(false)

  useEffect(() => {
    const abort = new AbortController()
    admin<Account[]>('/accounts', 'GET', undefined, abort.signal)
      .then(data => { if (!abort.signal.aborted) { setAccounts(data); loaded.current = true } })
      .catch(err => {
        if (abort.signal.aborted || err instanceof APIError && err.status === 401) return
        if (loaded.current) toast.warning('账号列表未能刷新', { description: errorText(err) })
        else setError(errorText(err))
      })
      .finally(() => { if (!abort.signal.aborted) setLoading(false) })
    return () => abort.abort()
  }, [admin, version])

  const query = filter.trim().toLowerCase()
  const visible = useMemo(() => query ? accounts.filter(account =>
    (account.username + ' ' + account.displayName).toLowerCase().includes(query)) : accounts, [accounts, query])

  function refresh() {
    setError('')
    setLoading(true)
    setVersion(n => n + 1)
  }
  function changed(title: string, account: Account) {
    toast.success(title, { description: account.displayName })
    setAccounts(list => list.map(existing => existing.id === account.id ? account : existing))
    refresh()
  }

  async function toggle(account: Account) {
    setUpdating(current => new Set(current).add(account.username))
    try {
      const updated = await admin<Account>('/accounts/' + encodeURIComponent(account.username), 'PATCH', JSON.stringify({ enabled: !account.enabled }))
      changed(updated.enabled ? '账号已启用' : '账号已停用', updated)
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('无法更新账号', { description: errorText(err) })
    }
    finally {
      setUpdating(current => {
        const pending = new Set(current)
        pending.delete(account.username)
        return pending
      })
    }
  }

  return <>
    <Card className="list-card" role="region" aria-labelledby="admin-accounts-heading">
      <CardHeader className="list-heading gap-4">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <h2 className="list-title" id="admin-accounts-heading">读者账号</h2>
            <span className="list-count text-sm" role="status">{query ? visible.length + ' / ' + accounts.length : accounts.length}</span>
          </div>
          <Button size="sm" onClick={() => setMode({ kind: 'add' })}><Plus />添加读者账号</Button>
        </div>
        <div className="filters">
          <InputGroup className="max-w-[350px]">
            <InputGroupInput type="search" aria-label="搜索账号" placeholder="搜索用户名或显示名称…" value={filter} onChange={e => setFilter(e.currentTarget.value)} />
            <InputGroupAddon><Search aria-hidden="true" /></InputGroupAddon>
          </InputGroup>
        </div>
      </CardHeader>
      {error ? <ResultError title="无法加载账号" message={error} retry={refresh} /> : loading && !accounts.length ? <div className="grid gap-3 p-4" role="status" aria-label="正在加载账号">
        {[1, 2, 3].map(i => <Skeleton key={i} className="h-8" />)}
      </div> : !visible.length ? <div className="empty empty-source grid gap-1.5">
        <p className="font-semibold">{filter ? '没有匹配的读者账号' : '尚无读者账号'}</p>
        {!filter && <p className="text-sm text-muted-foreground">创建账号后，读者即可登录自己的书架。</p>}
      </div> :
        <Table className="source-table accounts-table" aria-label="读者账号" aria-busy={loading}>
          <TableHeader>
            <TableHead isRowHeader className="account-user">用户名</TableHead><TableHead className="account-display">显示名称</TableHead><TableHead className="account-state">状态</TableHead><TableHead className="account-time">创建时间</TableHead><TableHead className="account-action text-right">操作</TableHead>
          </TableHeader>
          <TableBody>{visible.map(a => <TableRow key={a.id} id={a.id}>
            <TableCell className="account-user font-semibold">
              {a.displayName && a.displayName !== a.username && <span className="account-display-inline truncate" title={a.displayName}>{a.displayName}</span>}
              <span className="account-handle block truncate" title={a.username}>{a.username}</span>
              <span className="account-time-inline truncate" title={dateText(a.createdAt)}>{dateText(a.createdAt)}</span>
            </TableCell>
            <TableCell className="account-display truncate"><span title={a.displayName}>{a.displayName}</span></TableCell>
            <TableCell className="account-state"><Badge variant="secondary" className={a.enabled ? 'enabled-badge' : 'disabled-badge'}><span className="status-dot" />{a.enabled ? '已启用' : '已停用'}</Badge></TableCell>
            <TableCell className="account-time">{dateText(a.createdAt)}</TableCell>
            <TableCell className="account-action text-right">
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm" disabled={updating.has(a.username)} aria-label={'管理 ' + a.username}>
                    {updating.has(a.username) ? <Spinner aria-hidden="true" /> : <Ellipsis />}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onSelect={() => setMode({ kind: 'reset', account: a })}><KeyRound />重置密码</DropdownMenuItem>
                  <DropdownMenuItem variant={a.enabled ? 'destructive' : 'default'} onSelect={() => { void toggle(a) }}><Lock />{a.enabled ? '停用账号' : '启用账号'}</DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </TableCell>
          </TableRow>)}</TableBody>
        </Table>}
    </Card>
    {mode && <AccountModal mode={mode} close={() => setMode(null)} submit={async (username, name, password) => {
      const response = mode.kind === 'add'
        ? await admin<Account>('/accounts', 'POST', JSON.stringify({ username, displayName: name, password }))
        : await admin<Account>('/accounts/' + encodeURIComponent(mode.account.username), 'PATCH', JSON.stringify({ password }))
      changed(mode.kind === 'add' ? '读者账号已创建' : '密码已重置', response)
      setMode(null)
    }} />}
  </>
}

function AccountModal({ mode, close, submit }: {
  mode: NonNullable<Mode>; close: () => void; submit: (username: string, name: string, password: string) => Promise<void>
}) {
  const [username, setUsername] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [saving, setSaving] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    if (saving) return
    if ([...password].length < 8) { toast.error('密码至少 8 个字符'); return }
    if (new TextEncoder().encode(password).length > 72) { toast.error('密码不能超过 72 字节'); return }
    setSaving(true)
    try { await submit(username.trim(), name.trim(), password) }
    catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('账号未能保存', { description: errorText(err) })
    } finally { setSaving(false) }
  }
  const isAdd = mode.kind === 'add'
  return <Dialog open onOpenChange={open => { if (!open && !saving) close() }}>
    <DialogContent className="admin-dialog" showCloseButton={!saving}>
      <DialogHeader>
        <DialogTitle>{isAdd ? '添加读者账号' : '重置读者密码'}</DialogTitle>
        <DialogDescription>{isAdd ? '创建后，读者可使用此账号登录自己的书架。' : '重置 ' + mode.account.username + ' 的密码会使现有的在线会话失效。'}</DialogDescription>
      </DialogHeader>
      <form className="grid gap-4" onSubmit={save}>
        {isAdd && <>
          <div className="grid gap-2">
            <Label htmlFor="admin-account-username">用户名</Label>
            <Input id="admin-account-username" value={username} onChange={e => setUsername(e.currentTarget.value)}
              aria-describedby="admin-account-username-hint" required autoComplete="off" maxLength={32} disabled={saving} />
            <p id="admin-account-username-hint" className="text-xs text-muted-foreground">3–32 个字母、数字或 ._-</p>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="admin-account-displayname">显示名称</Label>
            <Input id="admin-account-displayname" placeholder="留空则使用用户名" value={name} onChange={e => setName(e.currentTarget.value)} maxLength={40} disabled={saving} />
          </div>
        </>}
        <PasswordField label={isAdd ? '初始密码' : '新密码'} description="至少 8 个字符，最多 72 字节" value={password}
          onChange={e => setPassword(e.currentTarget.value)} required autoComplete="new-password" disabled={saving} />
        <DialogFooter>
          <Button type="button" variant="outline" disabled={saving} onClick={close}>取消</Button>
          <Button type="submit" disabled={saving}>{saving && <Spinner aria-hidden="true" />}{isAdd ? '创建账号' : '保存新密码'}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}
