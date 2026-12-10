import { useLayoutEffect, useRef } from 'react'

// Match the browser's exposed canvas (including the iOS status-area tint)
// to the active screen. Interactive controls still use their own safe-area insets.
export function useDocumentCanvas<T extends HTMLElement>(appearance = '') {
  const surface = useRef<T>(null)
  useLayoutEffect(() => {
    const element = surface.current
    if (!element) return
    const root = document.documentElement
    const theme = document.createElement('meta')
    theme.name = 'theme-color'
    const previousCanvas = root.style.getPropertyValue('--document-canvas')
    let width = window.innerWidth
    function sync() {
      // Read the target token instead of an in-progress background transition.
      const color = getComputedStyle(element!).getPropertyValue('--document-surface').trim()
      if (!color) return
      root.style.setProperty('--document-canvas', color)
      theme.content = color
      if (!theme.isConnected) document.head.insertBefore(theme, document.querySelector('meta[name="theme-color"]'))
    }
    function viewportChanged() {
      if (width === window.innerWidth) return
      width = window.innerWidth
      sync()
    }
    sync()
    window.addEventListener('resize', viewportChanged, { passive: true })
    return () => {
      window.removeEventListener('resize', viewportChanged)
      if (previousCanvas) root.style.setProperty('--document-canvas', previousCanvas)
      else root.style.removeProperty('--document-canvas')
      theme.remove()
    }
  }, [appearance])
  return surface
}
