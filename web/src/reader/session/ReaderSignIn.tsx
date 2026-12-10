import { toast } from '@/components/ui/toast'
import { Button } from '@/components/ui/button'
import { Input } from '@heroui/react'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import { PasswordField } from '@/components/fields'
import { AuthSurface } from '@/components/AuthSurface'
import { Smartphone } from 'lucide-react'
import { useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { appRoot, errorText } from '@/api'

export default function ReaderSignIn({ signIn, install, mark, disabled = false, dark = false }: {
  signIn: (username: string, password: string) => Promise<void>; install?: () => void; mark: ReactNode; disabled?: boolean; dark?: boolean
}) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const name = username.trim()
    if (busyRef.current || disabled || !name || !password) return
    busyRef.current = true
    setBusy(true)
    try {
      await signIn(name, password)
    } catch (err) {
      toast.error('登录未完成', { description: errorText(err) })
    } finally {
      busyRef.current = false
      setBusy(false)
    }
  }

  return <AuthSurface brand={mark} title="登录轻阅" description="使用管理员分配的读者账号。" theme={dark ? 'dark' : 'light'} actions={<>
    {install && <Button variant="ghost" className="auth-nav-action" onPress={install}><Smartphone aria-hidden="true" />安装应用</Button>}
    <Button asChild variant="ghost" className="auth-nav-action"><a href={appRoot + 'admin'}>管理台</a></Button>
  </>}>
    <form className="auth-form" onSubmit={submit} aria-busy={busy || disabled}>
      <div className="auth-field">
        <Label htmlFor="reader-login-username">用户名</Label>
        <Input variant="secondary" fullWidth id="reader-login-username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false}
          value={username} onChange={event => setUsername(event.currentTarget.value)} disabled={busy || disabled} required />
      </div>
      <PasswordField className="auth-field" id="reader-login-password" name="password" label="密码" autoComplete="current-password"
        value={password} onChange={event => setPassword(event.currentTarget.value)} disabled={busy || disabled} required />
      <Button className="auth-submit" type="submit" disabled={busy || disabled} aria-busy={busy || disabled}>
        {(busy || disabled) && <Spinner aria-hidden="true" />}{disabled ? '正在退出…' : busy ? '正在登录…' : '登录'}
      </Button>
    </form>
  </AuthSurface>
}
