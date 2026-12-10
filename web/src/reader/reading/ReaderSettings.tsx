import { Label, Slider } from '@heroui/react'
import { BookOpen, ChevronDown, List, RotateCcw } from 'lucide-react'
import { useId, useState } from 'react'
import type { CSSProperties } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { defaultReaderPreferences, readerPreferenceRanges, readingFontFamilies, readingThemeColors, readingThemeInk, resolveReadingPalette } from './readerPreferences'
import type { ReaderPreferences, ReaderTurnMotion, ReadingPalette, SystemReadingPalette } from './readerPreferences'
import './readerSettings.css'

const themes = [
  ['system', '跟随系统'], ['light', '明亮'], ['paper', '纸张'], ['soft', '柔绿'], ['dark', '夜间'],
] as const
const fonts = [
  ['sans', '无衬线'], ['serif', '衬线'], ['system', '系统'],
] as const
const turnEffects = [
  ['slide', '平滑滑动'], ['fade', '淡入淡出'], ['fold', '纸页翻转'],
] as const satisfies readonly (readonly [ReaderTurnMotion, string])[]

type Metric = keyof typeof readerPreferenceRanges
const metrics: { key: Metric; label: string; unit: string; precision?: number }[] = [
  { key: 'size', label: '字号', unit: 'px' },
  { key: 'spacing', label: '行距', unit: '×', precision: 2 },
  { key: 'letterSpacing', label: '字距', unit: 'em', precision: 2 },
  { key: 'paragraphGap', label: '段距', unit: 'em', precision: 2 },
  { key: 'margin', label: '页边距', unit: 'px' },
  { key: 'width', label: '正文宽度', unit: 'px' },
]

function ReadingMetric({ metric, value, change }: { metric: typeof metrics[number]; value: number; change: (value: number) => void }) {
  const { min, max, step } = readerPreferenceRanges[metric.key]
  const displayed = metric.precision ? value.toFixed(metric.precision).replace(/\.?0+$/, '') : String(value)
  return <Slider className="rs-metric" minValue={min} maxValue={max} step={step} value={value}
    onChange={next => change(Array.isArray(next) ? next[0] : next)}>
    <Label className="rs-metric__label">{metric.label}</Label>
    <Slider.Output className="rs-metric__value">{() => <>{displayed}<span>{metric.unit}</span></>}</Slider.Output>
    <Slider.Track><Slider.Fill /><Slider.Thumb /></Slider.Track>
  </Slider>
}

function Preview({ value, palette }: { value: ReaderPreferences; palette: ReadingPalette }) {
  const style = {
    '--rs-preview-paper': readingThemeColors[palette],
    '--rs-preview-ink': readingThemeInk[palette],
    '--rs-preview-width': `${Math.round(value.width / 2.5)}px`,
    '--rs-preview-inset': `${Math.round(value.margin * .65)}px`,
    '--rs-preview-indent': value.indent ? '2em' : '0',
    '--rs-preview-gap': `${value.paragraphGap}em`,
    fontFamily: readingFontFamilies[value.font],
    fontSize: value.size, lineHeight: value.spacing, letterSpacing: `${value.letterSpacing}em`,
  } satisfies CSSProperties & Record<`--${string}`, string>
  return <div className="rs-preview" aria-label="排版预览" role="region" style={style}>
    <div className="rs-preview__copy">
      <p>夜来风雨声，</p>
      <p>花落知多少。</p>
    </div>
  </div>
}

export default function ReaderSettings({ open, onOpenChange, value, systemPalette, onChange, restoreFocus, wide }: {
  wide: boolean
  open: boolean
  onOpenChange: (open: boolean) => void
  value: ReaderPreferences
  systemPalette: SystemReadingPalette
  onChange: (value: ReaderPreferences) => void
  restoreFocus?: () => void
}) {
  const ids = useId()
  const [advanced, setAdvanced] = useState(false)
  const palette = resolveReadingPalette(value.theme, systemPalette)
  const change = <K extends keyof ReaderPreferences,>(key: K, next: ReaderPreferences[K]) => {
    if (value[key] !== next) onChange({ ...value, [key]: next })
  }
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent
      className="reader-floating-panel reader-settings-panel"
      data-reader-settings-theme={palette}
      backdropVariant="opaque"
      onCloseAutoFocus={event => { if (restoreFocus) { event.preventDefault(); restoreFocus() } }}
    >
      <DialogHeader className="rs-header">
        <div className="reading-panel-heading-copy">
          <DialogTitle className="rs-title">阅读设置</DialogTitle>
          <DialogDescription className="rs-subtitle">即时预览，设置保存在此设备。</DialogDescription>
        </div>
      </DialogHeader>
      <div className="rs-body">
        <section className="rs-section" aria-labelledby={`${ids}-theme`}>
          <h3 className="rs-heading" id={`${ids}-theme`}>主题</h3>
          <ToggleGroup className="rs-themes" type="single" value={value.theme} onValueChange={next => {
            const theme = themes.find(([id]) => id === next)?.[0]
            if (theme) change('theme', theme)
          }} aria-labelledby={`${ids}-theme`}>
            {themes.map(([key, label]) => {
              const sample = resolveReadingPalette(key, systemPalette)
              return <ToggleGroupItem key={key} value={key} className="rs-theme" style={{
                backgroundColor: readingThemeColors[sample], color: readingThemeInk[sample],
              }}>
                <span className="rs-theme__sample" aria-hidden="true">阅</span><span>{label}</span>
              </ToggleGroupItem>
            })}
          </ToggleGroup>
        </section>
        <section className="rs-section" aria-labelledby={`${ids}-quick`}>
          <h3 className="rs-heading" id={`${ids}-quick`}>字号与行距</h3>
          <div className="rs-metrics">
            {metrics.slice(0, 2).map(metric => <ReadingMetric key={metric.key} metric={metric} value={value[metric.key]} change={v => change(metric.key, v)} />)}
          </div>
        </section>
        <section className="rs-section" aria-labelledby={`${ids}-mode`}>
          <h3 className="rs-heading" id={`${ids}-mode`}>阅读方式</h3>
          <ToggleGroup className="rs-segment" type="single" value={value.mode} onValueChange={next => {
            if (next === 'paged' || next === 'scroll') change('mode', next)
          }} aria-labelledby={`${ids}-mode`}>
            <ToggleGroupItem value="paged"><BookOpen aria-hidden="true" />横向翻页</ToggleGroupItem>
            <ToggleGroupItem value="scroll"><List aria-hidden="true" />连续滚动</ToggleGroupItem>
          </ToggleGroup>
          <p className="rs-hint">{value.mode === 'paged' ? '左右滑动或按方向键翻页。' : '向下滑过章尾，直接接着读下一章。'}</p>
        </section>
        <Preview value={value} palette={palette} />
        <Button variant="secondary" className="rs-advanced-trigger" aria-expanded={advanced} aria-controls={`${ids}-advanced`} onPress={() => setAdvanced(value => !value)}>
          高级排版<ChevronDown aria-hidden="true" />
        </Button>
        <div className="rs-advanced-collapse" data-open={advanced || undefined} inert={!advanced}>
        <div id={`${ids}-advanced`} className="rs-advanced">
        <div className="rs-advanced-inner">
        <section className="rs-section" aria-labelledby={`${ids}-font`}>
          <h3 className="rs-heading" id={`${ids}-font`}>字体</h3>
          <ToggleGroup className="rs-segment" type="single" value={value.font} onValueChange={next => {
            const font = fonts.find(([id]) => id === next)?.[0]
            if (font) change('font', font)
          }} aria-labelledby={`${ids}-font`}>
            {fonts.map(([key, label]) => <ToggleGroupItem key={key} value={key} style={{ fontFamily: readingFontFamilies[key] }}>{label}</ToggleGroupItem>)}
          </ToggleGroup>
        </section>
        <section className="rs-section" aria-labelledby={`${ids}-layout`}>
          <h3 className="rs-heading" id={`${ids}-layout`}>细排版</h3>
          <div className="rs-metrics">
            {metrics.slice(2).filter(metric => !wide || metric.key !== 'width').map(metric => <ReadingMetric key={metric.key} metric={metric} value={value[metric.key]} change={v => change(metric.key, v)} />)}
            <div className="rs-indent">
              <Switch checked={value.indent} onCheckedChange={v => change('indent', v)}>段首缩进</Switch>
            </div>
          </div>
          <p className="rs-hint">{wide ? '正文铺满可用宽度，页边距控制两侧留白。' : '正文宽度设置每页上限，页边距控制两侧留白。'}</p>
        </section>
        <section className="rs-section" aria-labelledby={`${ids}-turn`}>
          <h3 className="rs-heading" id={`${ids}-turn`}>翻页动画</h3>
          <ToggleGroup className="rs-segment" type="single" value={value.turnMotion} onValueChange={next => {
            const effect = turnEffects.find(([id]) => id === next)
            if (effect) change('turnMotion', effect[0])
          }} aria-labelledby={`${ids}-turn`}>
            {turnEffects.map(([key, label]) => <ToggleGroupItem key={key} value={key}>{label}</ToggleGroupItem>)}
          </ToggleGroup>
          <p className="rs-hint">只影响横向翻页。</p>
        </section>
        </div>
        </div>
        </div>
      </div>
      <DialogFooter className="rs-footer">
        <Button variant="ghost" onClick={() => onChange({ ...defaultReaderPreferences })}><RotateCcw aria-hidden="true" />恢复默认</Button>
        <Button onClick={() => onOpenChange(false)}>完成</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
}
