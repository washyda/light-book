import { lazy, StrictMode, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/noto-sans-sc'
import { Spinner } from '@/components/ui/spinner'
import { Toaster } from '@/components/ui/toast'
import { TooltipProvider } from '@/components/ui/tooltip'
import { appRoot } from './api'
import './index.css'
import { isIOSHomeScreen, startServiceWorker } from './pwa'

// Keep the initial system-inset viewport when launched from iOS Home Screen.
// Browser tabs and other devices retain their edge-to-edge layout.
if (isIOSHomeScreen()) {
  document.documentElement.dataset.iosHomeScreen = ''
} else {
  const viewport = document.querySelector<HTMLMetaElement>('meta[name="viewport"]')
  if (viewport) viewport.content += ', viewport-fit=cover'
}

const ReaderApp = lazy(() => import('./reader/ReaderApp'))
const AdminApp = lazy(() => import('./admin/AdminApp'))
const isAdmin = location.pathname === appRoot + 'admin'
if (isAdmin) {
  document.title = 'LightBook · 管理控制台'
  document.querySelector('meta[name="theme-color"][media]')?.remove()
}
startServiceWorker()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <TooltipProvider delayDuration={300}>
      <Toaster />
      <Suspense fallback={<div className="app-loading"><Spinner className="size-6" aria-label="加载中" /></div>}>
        {isAdmin ? <AdminApp /> : <ReaderApp />}
      </Suspense>
    </TooltipProvider>
  </StrictMode>,
)
