import { APIError, isAbortError, NetworkUnavailable } from '../api.ts'

export async function readNdjson<T>(body: ReadableStream<Uint8Array>, onRecord: (record: T) => boolean, interrupted: string, signal?: AbortSignal) {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let tail = ''
  try {
    while (true) {
      let chunk: ReadableStreamReadResult<Uint8Array>
      try {
        chunk = await reader.read()
      } catch (error) {
        if (!signal?.aborted && !isAbortError(error) && error instanceof TypeError) throw new NetworkUnavailable()
        throw error
      }
      const { done, value } = chunk
      const lines = (tail + (done ? decoder.decode() + '\n' : decoder.decode(value, { stream: true }))).split('\n')
      tail = lines.pop() ?? ''
      for (const line of lines) {
        if (!line.trim()) continue
        let record: T
        try {
          record = JSON.parse(line) as T
        } catch (error) {
          if (error instanceof SyntaxError) throw new APIError(502, interrupted)
          throw error
        }
        if (onRecord(record)) return
      }
      if (done) throw new APIError(502, interrupted)
    }
  } finally {
    await reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}
