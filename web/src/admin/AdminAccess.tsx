import { Spinner } from '@/components/ui/spinner'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { PasswordField } from '@/components/fields'
import { Lock, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import type { FormEvent } from 'react'
import { APIError, appRoot, errorText, request } from '@/api'
import { AuthSurface } from '@/components/AuthSurface'
import { LightBookMark } from '@/LightBookMark'
import { toast } from '@/components/ui/toast'
import { ResultError } from '@/components/ResultError'

export const adminSignoutKey = 'lightbook.adminSignedOut'

export type AdminSession =
  | { kind: 'checking' | 'ready' | 'unconfigured' }
  | { kind: 'signedOut'; expired?: boolean }
  | { kind: 'unavailable'; error: string }

export function AdminBrand({ dashboard = false }: { dashboard?: boolean }) {
  return <div className="brand flex items-center gap-2.5">
    <LightBookMark size={29} />
    <span className="brand-name">LightBook</span>
    {dashboard && <span className="brand-subtitle hidden sm:block">管理台</span>}
  </div>
}

export function AdminAccess({ session, onLogin, retry }: { session: AdminSession; onLogin: () => void; retry: () => void }) {
  const [password, setPassword] = useState('')
  const [saving, setSaving] = useState(false)
  const [missingPassword, setMissingPassword] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (saving || !password) return
    setSaving(true)
    try {
      await request('/admin/login', { method: 'POST', json: JSON.stringify({ password }) })
      setPassword('')
      onLogin()
    } catch (err) {
      if (err instanceof APIError && err.code === 'admin_not_configured') setMissingPassword(true)
      else toast.error('登录未完成', { description: errorText(err) })
    } finally {
      setSaving(false)
    }
  }

  const unconfigured = session.kind === 'unconfigured' || missingPassword
  return <AuthSurface brand={<AdminBrand />} title="管理台登录" description={session.kind === 'signedOut' && session.expired ? '管理会话已过期，请重新登录。' : '输入部署时设置的管理员密码。'}
    actions={<Button asChild variant="ghost" className="auth-nav-action"><a href={appRoot}>返回读者端</a></Button>}>
      {session.kind === 'checking' ? <div className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
        <Spinner aria-hidden="true" />正在验证管理会话…
      </div> : unconfigured ? <div className="auth-status">
        <Alert><Lock /><AlertTitle>尚未设置管理员密码</AlertTitle>
          <AlertDescription><p>在服务配置中设置 <code>LIGHTBOOK_ADMIN_PASSWORD</code>，重启后即可登录。</p></AlertDescription>
        </Alert>
        <Button variant="secondary" onPress={() => { setMissingPassword(false); retry() }}><RefreshCw />重新检查</Button>
      </div> : session.kind === 'unavailable' ? <div className="auth-status">
        <ResultError title="管理服务暂不可用" message={session.error} retry={retry} className="px-0" />
      </div> : <form className="auth-form" onSubmit={submit} aria-busy={saving}>
        <PasswordField className="auth-field" id="admin-login-password" label="管理员密码" name="password" autoComplete="current-password" value={password}
          onChange={e => setPassword(e.currentTarget.value)} disabled={saving} required />
        <Button className="auth-submit" type="submit" disabled={saving} aria-busy={saving}>
          {saving && <Spinner aria-hidden="true" />}{saving ? '正在登录…' : '登录管理台'}
        </Button>
      </form>}
  </AuthSurface>
}
