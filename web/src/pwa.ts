import { useSyncExternalStore } from 'react'
import { registerSW } from 'virtual:pwa-register'

type InstallPrompt = Event & {
  prompt: () => Promise<unknown>
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>
}

const standalone = matchMedia('(display-mode: standalone)')
export const isIOSHomeScreen = () => (navigator as Navigator & { standalone?: boolean }).standalone === true
const isStandalone = () => standalone.matches || isIOSHomeScreen()
let installPrompt: InstallPrompt | null = null
let state = { installed: isStandalone(), updateReady: false }
const listeners = new Set<() => void>()
const subscribe = (fn: () => void) => { listeners.add(fn); return () => { listeners.delete(fn) } }

function change(patch: Partial<typeof state>) {
  state = { ...state, ...patch }
  listeners.forEach(listener => listener())
}

export const usePwa = () => useSyncExternalStore(subscribe, () => state)

window.addEventListener('beforeinstallprompt', event => {
  event.preventDefault()
  installPrompt = event as InstallPrompt
})
window.addEventListener('appinstalled', () => { installPrompt = null; change({ installed: true }) })
standalone.addEventListener('change', () => change({ installed: isStandalone() }))

export async function promptInstall(): Promise<'installed' | 'dismissed' | 'unavailable'> {
  if (state.installed) return 'installed'
  if (!installPrompt) return 'unavailable'
  const prompt = installPrompt
  installPrompt = null
  try {
    await prompt.prompt()
    const choice = await prompt.userChoice
    if (choice.outcome === 'dismissed') return 'dismissed'
    change({ installed: true })
    return 'installed'
  } catch {
    return 'unavailable'
  }
}

let activateUpdate: ((reload?: boolean) => Promise<void>) | undefined

export function startServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator) || activateUpdate) return
  activateUpdate = registerSW({
    immediate: true,
    onNeedRefresh() { change({ updateReady: true }) },
  })
}

export async function applyUpdate() {
  await activateUpdate?.(true)
}
