import { parse as parseLossless } from 'lossless-json'

export class APIError extends Error {
  status: number
  code?: string
  constructor(status: number, message: string, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export class NetworkUnavailable extends Error {
  constructor() { super('无法连接服务器，请检查网络后重试。') }
}

// The manifest lives at the app root, even when nginx serves a subpath.
const manifestHref = typeof document === 'undefined' ? undefined : document.querySelector<HTMLLinkElement>('link[rel="manifest"]')?.href
export const appRoot = manifestHref ? new URL('.', manifestHref).pathname : '/'
export const apiBase = appRoot + 'api/v1'
export const errorText = (error: unknown) => error instanceof Error ? error.message : '请稍后重试。'
export const isAbortError = (error: unknown) => (error instanceof DOMException || error instanceof Error) && error.name === 'AbortError'

export async function request<T>(path: string, options: { method?: string; json?: string; signal?: AbortSignal; file?: File; keepalive?: boolean; lossless?: boolean } = {}): Promise<T> {
  const { method = 'GET', json, signal, file, keepalive, lossless } = options
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (json !== undefined) headers['Content-Type'] = 'application/json'
  if (file) headers['Content-Type'] = 'application/octet-stream'
  const response = await apiFetch(path, { method, headers, body: file ?? json, signal, keepalive })
  if (!response.ok) {
    const payload = await response.json().catch(() => null)
    throw new APIError(response.status, payload?.error ?? `请求失败 (HTTP ${response.status})`, payload?.code)
  }
  if (response.status === 204) return undefined as T
  try {
    if (lossless) return parseLossless(await response.text()) as T
    return await response.json() as T
  } catch (error) {
    // The connection can fail after the response headers arrive.
    if (!signal?.aborted && error instanceof TypeError) throw new NetworkUnavailable()
    throw error
  }
}

export async function apiFetch(path: string, options: RequestInit): Promise<Response> {
  let response: Response
  try {
    response = await fetch(apiBase + path, {
      ...options, cache: 'no-store', mode: 'same-origin', credentials: 'same-origin', redirect: 'manual',
      // The page defaults to no-referrer, which can make same-origin writes
      // carry Origin: null. API fetches need the actual origin, never the page path.
      referrerPolicy: 'strict-origin',
    })
  } catch (error) {
    if (options.signal?.aborted || !(error instanceof TypeError)) throw error
    throw new NetworkUnavailable()
  }
  if (response.type === 'opaqueredirect' || (response.status >= 300 && response.status < 400)) {
    throw new APIError(502, '服务器返回了意外的跳转。', 'unexpected_redirect')
  }
  return response
}
