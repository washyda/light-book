import { APIError, NetworkUnavailable } from '../api.ts'

const retryDelays = [300, 600, 1200] as const
const attemptTimeout = 30_000

export function isRetryableReaderError(error: unknown) {
  if (error instanceof NetworkUnavailable || error instanceof DOMException && error.name === 'TimeoutError') return true
  return error instanceof APIError && error.code !== 'unexpected_redirect' &&
    (error.status === 408 || error.status === 429 || error.status >= 500 && error.status < 600)
}

function waitForRetry(delay: number, signal: AbortSignal) {
  signal.throwIfAborted()
  return new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel)
      resolve()
    }, delay)
    function cancel() {
      clearTimeout(timer)
      reject(signal.reason)
    }
    signal.addEventListener('abort', cancel, { once: true })
  })
}

export async function withReaderRequestTimeout<T>(run: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal) {
  signal?.throwIfAborted()
  const attempt = new AbortController()
  const cancel = () => attempt.abort(signal?.reason)
  signal?.addEventListener('abort', cancel, { once: true })
  const timer = setTimeout(() => attempt.abort(new DOMException('书源响应超时，请稍后重试。', 'TimeoutError')), attemptTimeout)
  try {
    const result = await run(attempt.signal)
    signal?.throwIfAborted()
    return result
  } catch (error) {
    signal?.throwIfAborted()
    attempt.signal.throwIfAborted()
    throw error
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener('abort', cancel)
  }
}

// Use on individual, idempotent reads so a failed chapter never restarts a download.
export async function retryReaderRequest<T>(run: (signal: AbortSignal) => Promise<T>, signal: AbortSignal): Promise<T> {
  for (let index = 0; ; index++) {
    try {
      return await withReaderRequestTimeout(run, signal)
    } catch (error) {
      signal.throwIfAborted()
      if (!isRetryableReaderError(error) || index >= retryDelays.length) throw error
      await waitForRetry(retryDelays[index], signal)
    }
  }
}
