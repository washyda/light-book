import { Spinner } from '@/components/ui/spinner'
import { FileField } from '@/components/fields'
import { toast } from '@/components/ui/toast'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { Braces, FileUp, FormInput } from 'lucide-react'
import { useState } from 'react'
import { isLosslessNumber, parse, stringify } from 'lossless-json'
import type { FormEvent } from 'react'
import { APIError, errorText } from '@/api'
import type { RawSource, SourceDetail } from '../sourceCatalog'

type ModalProps = { close: () => void }

const newSource = { bookSourceName: '', bookSourceUrl: '', bookSourceGroup: '', enabled: true, enabledExplore: false }

function parseObject(value: string): RawSource {
  let object: unknown
  try { object = parse(value) } catch { throw new Error('请输入有效的 JSON。') }
  if (!object || typeof object !== 'object' || Array.isArray(object) || isLosslessNumber(object) || Object.getPrototypeOf(object) !== Object.prototype) {
    throw new Error('书源必须是一个 JSON 对象。')
  }
  return object as RawSource
}

const initialText = (value: unknown) => typeof value === 'string' ? value : ''
const fieldsFrom = (source: RawSource) => ({
  name: initialText(source.bookSourceName), url: initialText(source.bookSourceUrl),
  group: initialText(source.bookSourceGroup), enabled: source.enabled !== false,
  comment: initialText(source.bookSourceComment),
})

export function EditorModal({ source, close, save }: ModalProps & {
  source?: SourceDetail; save: (raw: string) => Promise<void>
}) {
  const base = source?.raw ?? newSource
  const [tab, setTab] = useState('basic')
  const [fields, setFields] = useState(() => fieldsFrom(base))
  const [json, setJSON] = useState(() => stringify(base, null, 2)!)
  const [saving, setSaving] = useState(false)
  function merged() {
    const object = parseObject(json)
    const { name, url, group, enabled, comment } = fields
    return {
      ...object, bookSourceName: name.trim(), bookSourceUrl: url.trim(), bookSourceGroup: group.trim(), enabled,
      ...(comment !== '' || 'bookSourceComment' in object ? { bookSourceComment: comment } : {}),
    }
  }
  function changeTab(next: string) {
    try {
      if (next === 'json') setJSON(stringify(merged(), null, 2)!)
      if (next === 'basic') setFields(fieldsFrom(parseObject(json)))
      setTab(next)
    } catch (err) { toast.error('未能切换编辑方式', { description: errorText(err) }) }
  }
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (saving) return
    setSaving(true)
    try {
      const raw = tab === 'json' ? parseObject(json) : merged()
      await save(stringify(raw)!)
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('书源未能保存', { description: errorText(err) })
    } finally { setSaving(false) }
  }
  return <Dialog open onOpenChange={open => { if (!open && !saving) close() }}>
    <DialogContent className="admin-dialog sm:max-w-xl" showCloseButton={!saving}>
      <DialogHeader>
        <DialogTitle>{source ? '编辑书源' : '添加书源'}</DialogTitle>
        <DialogDescription>支持 Legado 书源格式。可填写基础信息，也可以直接编辑完整规则。</DialogDescription>
      </DialogHeader>
      <form className="grid gap-4" onSubmit={submit} noValidate>
        <Tabs value={tab} onValueChange={changeTab} className="gap-4">
          <TabsList aria-label="书源编辑方式">
            <TabsTrigger value="basic" disabled={saving}><FormInput />基础信息</TabsTrigger>
            <TabsTrigger value="json" disabled={saving}><Braces />原始 JSON</TabsTrigger>
          </TabsList>
          <TabsContent value="basic" className="grid gap-4">
            <div className="grid gap-2">
              <Label htmlFor="admin-source-name">书源名称<span className="text-destructive" aria-hidden="true">*</span></Label>
              <Input id="admin-source-name" placeholder="例如：我的小说书源" value={fields.name} onChange={e => setFields({ ...fields, name: e.currentTarget.value })} required disabled={saving} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="admin-source-url">书源 URL<span className="text-destructive" aria-hidden="true">*</span></Label>
              <Input id="admin-source-url" placeholder="https://example.com" value={fields.url} onChange={e => setFields({ ...fields, url: e.currentTarget.value })} required disabled={saving} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="admin-source-group">分组</Label>
              <Input id="admin-source-group" placeholder="用逗号分隔多个分组" value={fields.group} onChange={e => setFields({ ...fields, group: e.currentTarget.value })} disabled={saving} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="admin-source-comment">备注</Label>
              <Textarea id="admin-source-comment" placeholder="为这个书源添加说明" rows={2} value={fields.comment} onChange={e => setFields({ ...fields, comment: e.currentTarget.value })} disabled={saving} />
            </div>
            <div className="flex items-center gap-2">
              <Switch checked={fields.enabled} onCheckedChange={enabled => setFields({ ...fields, enabled })} disabled={saving}>启用此书源</Switch>
            </div>
          </TabsContent>
          <TabsContent value="json" className="grid gap-2">
            <Label htmlFor="admin-source-json">Legado 规则</Label>
            <p className="text-xs text-muted-foreground" id="admin-source-json-hint">保存时会保留未在基础信息中展示的规则字段。</p>
            <Textarea id="admin-source-json" className="admin-json-input" aria-describedby="admin-source-json-hint" rows={13} value={json}
              onChange={e => setJSON(e.currentTarget.value)} spellCheck={false} autoCapitalize="off" autoCorrect="off" disabled={saving} />
          </TabsContent>
        </Tabs>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={close} disabled={saving}>取消</Button>
          <Button type="submit" disabled={saving}>{saving && <Spinner aria-hidden="true" />}保存书源</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

export function ImportModal({ close, load }: ModalProps & { load: (raw: string, overwrite: boolean) => Promise<void> }) {
  const [file, setFile] = useState<File | null>(null)
  const [text, setText] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [saving, setSaving] = useState(false)
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (saving) return
    setSaving(true)
    try {
      if (file && file.size > 32 * 1024 * 1024) throw new Error('文件不能超过 32 MiB。')
      const raw = file ? await file.text() : text
      if (!raw.trim()) throw new Error('请上传文件或粘贴 JSON。')
      await load(raw.replace(/^\uFEFF/, ''), overwrite)
    } catch (err) {
      if (!(err instanceof APIError && err.status === 401)) toast.error('书源未能导入', { description: errorText(err) })
    } finally { setSaving(false) }
  }
  return <Dialog open onOpenChange={open => { if (!open && !saving) close() }}>
    <DialogContent className="admin-dialog sm:max-w-xl" showCloseButton={!saving}>
      <DialogHeader>
        <DialogTitle>导入书源</DialogTitle>
        <DialogDescription>导入 Legado 书源数组。已存在的 URL 默认跳过。</DialogDescription>
      </DialogHeader>
      <form className="grid gap-4" onSubmit={submit}>
        <FileField label="上传 JSON 文件" placeholder="选择本地文件" accept=".json,application/json" value={file} onValueChange={setFile} disabled={saving} />
        <div className="grid gap-2">
          <Label htmlFor="admin-import-json">或粘贴 JSON</Label>
          <Textarea id="admin-import-json" className="admin-json-input" placeholder='[{"bookSourceName": "…", "bookSourceUrl": "https://…"}]' disabled={!!file || saving} value={text}
            onChange={e => setText(e.currentTarget.value)} rows={6} spellCheck={false} autoCapitalize="off" autoCorrect="off" />
        </div>
        <div className="flex items-center gap-2">
          <Switch checked={overwrite} onCheckedChange={setOverwrite} disabled={saving}>覆盖相同 URL 的现有书源</Switch>
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={close} disabled={saving}>取消</Button>
          <Button type="submit" disabled={saving}>{saving ? <Spinner aria-hidden="true" /> : <FileUp />}开始导入</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}
