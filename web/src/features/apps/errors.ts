import { isAxiosError } from 'axios'

export type AppRefusal = 'not_approved' | 'manifest_changed' | 'not_found' | 'not_installed' | 'busy'
  | 'too_many' | 'disabled' | 'not_for_server' | 'invalid' | 'rate_limited' | 'failed'

export class SessionChangedError extends Error {}

const CODED: Record<string, AppRefusal> = {
  'authserver.app_not_approved': 'not_approved',
  'authserver.manifest_changed': 'manifest_changed',
  'authserver.app_not_found': 'not_found',
  'authserver.app_not_installed': 'not_installed',
  'authserver.app_busy': 'busy',
  'authserver.too_many_apps': 'too_many',
  'authserver.disabled': 'disabled',
  'authserver.app_not_for_server': 'not_for_server',
}

// Every app refusal is a 400 with translated text, so only the additive
// messageCode tells them apart; a 400 without one must never read as a lost
// approval, or the user loops on the approval screen.
export function appRefusalOf(err: unknown): AppRefusal {
  if (!isAxiosError(err) || !err.response) {
    return 'failed'
  }
  const { status, data } = err.response
  if (status === 429) {
    return 'rate_limited'
  }
  if (status !== 400) {
    return 'failed'
  }
  const code = (data as { messageCode?: string } | undefined)?.messageCode
  return (code !== undefined && Object.hasOwn(CODED, code) ? CODED[code] : undefined) ?? 'invalid'
}

export function isActivityCursorInvalid(err: unknown): boolean {
  if (!isAxiosError(err) || err.response?.status !== 400) {
    return false
  }
  return (err.response.data as { messageCode?: unknown } | undefined)?.messageCode === 'authserver.activity_cursor_invalid'
}
