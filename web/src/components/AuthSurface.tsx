import { Card } from '@/components/ui/card'
import { useDocumentCanvas } from '@/documentCanvas'
import { useId } from 'react'
import type { ReactNode } from 'react'
import './authSurface.css'

export function AuthSurface({ brand, actions, title, description, theme, children }: {
  brand: ReactNode; actions: ReactNode; title: string; description: string; theme?: 'light' | 'dark'; children: ReactNode
}) {
  const heading = useId()
  const surface = useDocumentCanvas<HTMLDivElement>(theme ?? '')
  return <div ref={surface} className="auth-surface" data-auth-theme={theme}>
    <header className="auth-bar">
      <div className="auth-bar-inner">
        {brand}
        <nav className="auth-actions" aria-label="登录页导航">{actions}</nav>
      </div>
    </header>
    <main className="auth-main" aria-labelledby={heading}>
      <Card className="auth-panel">
        <div className="auth-intro">
          <h1 id={heading}>{title}</h1>
          <p>{description}</p>
        </div>
        {children}
      </Card>
    </main>
  </div>
}
