import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { FileField } from '@/components/fields'
import { toast } from '@/components/ui/toast'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { errorText, isAbortError, request } from '@/api'
import type { ShelfBook } from '../models'
import { isReaderAuthDenied } from '../session/readerApiAuth'

export default function ImportBookDialog({ close, complete, expired }: { close: () => void; complete: (book: ShelfBook) => void; expired: () => void }) {
  const [file, setFile] = useState<File | null>(null)
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const requestController = useRef<AbortController | null>(null)

  useEffect(() => () => {
    requestController.current?.abort()
    requestController.current = null
  }, [])

  function cancel() {
    requestController.current?.abort()
    requestController.current = null
    close()
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!file || busyRef.current) return
    busyRef.current = true
    const controller = new AbortController()
    requestController.current = controller
    setBusy(true)
    try {
      if (file.size > 16 * 1024 * 1024) throw new Error('单个文件不能超过 16 MiB。')
      const book = await request<ShelfBook>('/reader/books/import?' + new URLSearchParams({ filename: file.name }), {
        method: 'POST',
        file,
        signal: controller.signal,
      })
      if (controller.signal.aborted) return
      complete(book)
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) return
      if (isReaderAuthDenied(err)) expired()
      else toast.error('导入未完成', { description: errorText(err) })
    } finally {
      if (requestController.current === controller) requestController.current = null
      busyRef.current = false
      setBusy(false)
    }
  }
  return <Dialog open onOpenChange={value => { if (!value && !busyRef.current) cancel() }}>
    <DialogContent showCloseButton={!busy}
      onInteractOutside={e => { if (busy) e.preventDefault() }}
      onEscapeKeyDown={e => { if (busy) e.preventDefault() }}>
      <DialogHeader>
        <DialogTitle>导入书籍</DialogTitle>
        <DialogDescription>支持 TXT 和无 DRM 的文字版 EPUB，单个文件不超过 16 MiB。导入的书籍仅在你的账号下可见。</DialogDescription>
      </DialogHeader>
      <form className="flex flex-col gap-4" onSubmit={submit}>
        <FileField label="选择文件" placeholder="选择 TXT 或 EPUB" accept=".txt,.epub,text/plain,application/epub+zip" value={file} onValueChange={setFile} disabled={busy} />
        <DialogFooter><Button variant="outline" onClick={cancel} disabled={busy}>取消</Button><Button type="submit" disabled={!file || busy} aria-busy={busy}>{busy && <Spinner aria-hidden="true" />}加入书架</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}
