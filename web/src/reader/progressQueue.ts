// A slow write can outlive a reader screen. Keep only the newest unsent write
// for a book, even when the reader leaves it and opens it again.
type Write = { start: () => Promise<void>; supersede: () => void }
const books = new Map<string, { next?: Write }>()

export function queueProgressWrite(key: string, write: () => Promise<void>, replay = false): Promise<void> {
  const active = books.get(key)
  if (active?.next && replay) return Promise.resolve()
  return new Promise((resolve, reject) => {
    const task: Write = { start: async () => { try { await write(); resolve() } catch (error) { reject(error) } }, supersede: resolve }
    if (active) {
      active.next?.supersede()
      active.next = task
      return
    }
    const lane: { next?: Write } = { next: task }
    books.set(key, lane)
    void (async () => {
      while (lane.next) {
        const current = lane.next
        lane.next = undefined
        await current.start()
      }
      books.delete(key)
    })()
  })
}
