import { BookOpen, House, Search } from 'lucide-react'
import type { MouseEvent } from 'react'
import { Button } from '@/components/ui/button'
import type { BrowseSection, ReaderPaths } from './readerRoutes'

const readerTabs = [
  { section: 'home', label: '首页', Icon: House },
  { section: 'shelf', label: '书架', Icon: BookOpen },
  { section: 'search', label: '找书', Icon: Search },
] as const

export function followLocally(event: MouseEvent<HTMLAnchorElement>, navigate: () => void) {
  if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  navigate()
}

export function ReaderTabs({ section, inSubpage = false, go, paths }: { section: BrowseSection; inSubpage?: boolean; go: (path: string) => void; paths: ReaderPaths }) {
  return <nav className="reader-nav" data-active-section={section} aria-label="读者导航">
    <span className="reader-nav-indicator" aria-hidden="true" />
    {readerTabs.map(({ section: target, label, Icon }) => <Button key={target} asChild variant="ghost" className="reader-nav-item">
      <a href={paths[target]} aria-current={section === target && !inSubpage ? 'page' : undefined} onClick={event => followLocally(event, () => { if (inSubpage || section !== target) go(paths[target]) })}>
        <Icon className="reader-tab-icon" aria-hidden="true" />{label}
      </a>
    </Button>)}
  </nav>
}
