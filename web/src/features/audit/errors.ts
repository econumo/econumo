import { isAxiosError } from 'axios'

export function isCursorInvalid(err: unknown): boolean {
  if (!isAxiosError(err) || err.response?.status !== 400) {
    return false
  }
  return (err.response.data as { messageCode?: unknown } | undefined)?.messageCode === 'audit.cursor_invalid'
}
