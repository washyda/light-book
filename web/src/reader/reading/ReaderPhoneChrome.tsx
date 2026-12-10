import type { Ref } from 'react'
import { ArrowLeft, ArrowLeftRight, ArrowRight, ChevronLeft, CloudDownload, ListTree, PanelTop, SlidersHorizontal, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import './readerPhoneChrome.css'

function Action({ icon: Icon, label, name = label, disabled, active, onPress }: {
  icon: LucideIcon; label: string; name?: string; disabled?: boolean; active?: boolean; onPress: () => void
}) {
  return <Button variant="ghost" className="reading-quick-action" aria-label={name} disabled={disabled} onPress={onPress}>
    <Icon aria-hidden="true" /><span>{label}</span>
    {active && <span className="reader-download-dot" aria-hidden="true" />}
  </Button>
}

export function ReaderPhoneChrome({ id, open, closeRef, title, context, hasBook, canSwitch, downloading, back, backLabel, hide, toc, settings, source, downloads }: {
  id: string; open: boolean; closeRef: Ref<HTMLButtonElement>; title: string; context: string; hasBook: boolean; canSwitch: boolean; downloading: boolean
  back: () => void; backLabel: string; hide: () => void; toc: () => void; settings: () => void; source: () => void; downloads: () => void
}) {
  return <div className="reading-phone-chrome" id={id} data-open={open || undefined} inert={!open}>
    <header className="reading-phone-header" aria-label="阅读信息">
      <Button type="button" className="reading-chrome-icon" variant="ghost" size="icon" aria-label={backLabel} onPress={back}><ChevronLeft aria-hidden="true" /></Button>
      <div className="reading-phone-title">
        <strong title={title}>{title}</strong>
        {context && <span title={context}>{context}</span>}
      </div>
      <Button type="button" ref={closeRef} className="reading-chrome-icon reading-chrome-close" variant="ghost" size="icon" aria-label="收起阅读菜单" onPress={hide}><X aria-hidden="true" /></Button>
    </header>
    <nav className="reading-quick-actions" aria-label="阅读操作">
      <Action icon={ListTree} label="目录" disabled={!hasBook} onPress={toc} />
      <Action icon={SlidersHorizontal} label="排版" name="阅读设置" onPress={settings} />
      {canSwitch && <Action icon={ArrowLeftRight} label="换源" name="切换书源" onPress={source} />}
      <Action icon={CloudDownload} label="离线" name="下载与离线" active={downloading} onPress={downloads} />
    </nav>
  </div>
}

export function ReaderTapGuide({ paged, close }: { paged: boolean; close: () => void }) {
  return <aside className="reading-tap-guide" aria-label="手机阅读引导">
    <div className="reading-tap-guide-header">
      <p>点按屏幕阅读</p>
      <Button type="button" className="reading-chrome-icon" variant="ghost" size="icon" aria-label="关闭阅读引导" onPress={close}><X aria-hidden="true" /></Button>
    </div>
    <ul>
      <li><ArrowLeft aria-hidden="true" /><span>左侧<span>{paged ? '上一页' : '向上滚一屏'}</span></span></li>
      <li><PanelTop aria-hidden="true" /><span>中间<span>显示或收起工具</span></span></li>
      <li><ArrowRight aria-hidden="true" /><span>右侧<span>{paged ? '下一页' : '向下滚一屏'}</span></span></li>
    </ul>
  </aside>
}
