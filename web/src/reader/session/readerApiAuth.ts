import { APIError } from '@/api'

export function isReaderAuthDenied(error: unknown) {
  return error instanceof APIError && error.status === 401
}
