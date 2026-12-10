const AHEAD = 10
const CONCURRENCY = 2

type Entry<T> = { controller: AbortController; pending: Promise<T>; value?: T }

// Memory-only and scoped by the caller to one reader, book and source revision.
export class ChapterReadAhead<T> {
  private entries = new Map<number, Entry<T>>()
  private listeners = new Set<() => void>()
  private queue: number[] = []
  private running = 0
  private currentIndex?: number
  private direction = 1
  private total: number
  private fetchChapter: (index: number, signal: AbortSignal) => Promise<T>

  constructor(total: number, fetchChapter: (index: number, signal: AbortSignal) => Promise<T>) {
    this.total = total
    this.fetchChapter = fetchChapter
  }

  peek(index: number) { return this.entries.get(index)?.value }
  get(index: number) { return this.entries.get(index)?.pending }
  subscribe(listener: () => void) {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }

  prepare(index: number) {
    if (this.currentIndex !== undefined && index !== this.currentIndex) this.direction = Math.sign(index - this.currentIndex)
    this.currentIndex = index
    this.queue = []
    for (const [number, entry] of this.entries) {
      if (Math.abs(number - index) <= AHEAD) continue
      this.entries.delete(number)
      entry.controller.abort()
    }
  }

  warm(index: number, current?: T) {
    this.prepare(index)
    if (current !== undefined && !this.entries.has(index)) {
      this.entries.set(index, { controller: new AbortController(), pending: Promise.resolve(current), value: current })
    }
    for (const neighbor of [index - 1, index + 1]) {
      if (neighbor >= 0 && neighbor < this.total && !this.entries.has(neighbor)) this.queue.push(neighbor)
    }
    // Give a newly exposed neighbor a slot even if distant reads are slow.
    const distant = [...this.entries].filter(([i, entry]) => Math.abs(i - index) > 1 && entry.value === undefined)
    let slots = CONCURRENCY - this.running
    while (slots < this.queue.length && distant.length) {
      const [i, entry] = distant.pop()!
      this.entries.delete(i)
      entry.controller.abort()
      slots++
    }
    for (let distance = 2; distance <= AHEAD; distance++) {
      const candidate = index + distance * this.direction
      if (candidate < 0 || candidate >= this.total) break
      if (!this.entries.has(candidate)) this.queue.push(candidate)
    }
    this.pump()
  }

  clear() {
    this.currentIndex = undefined
    this.direction = 1
    this.queue = []
    for (const entry of this.entries.values()) entry.controller.abort()
    this.entries.clear()
  }

  private pump() {
    while (this.running < CONCURRENCY && this.queue.length) {
      const index = this.queue.shift()!
      const controller = new AbortController()
      const pending = this.fetchChapter(index, controller.signal)
      const entry: Entry<T> = { controller, pending }
      this.entries.set(index, entry)
      this.running++
      void pending.then(value => {
        if (this.entries.get(index) !== entry) return
        entry.value = value
        for (const notify of this.listeners) notify()
      }, () => {
        if (this.entries.get(index) === entry) this.entries.delete(index)
      }).finally(() => {
        this.running--
        this.pump()
      })
    }
  }
}
