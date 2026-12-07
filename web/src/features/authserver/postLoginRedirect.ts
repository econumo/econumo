import { RouterPage } from '@/app/router-pages'
import { appSearchParams, readAppPath } from '@/features/apps/protocol'

const KEY = 'econumo.postLoginRedirect'
const MAX_AGE_MS = 10 * 60 * 1000
const CONSENT_PREFIX = '/oauth/authorize?'
const PARSE_BASE = 'https://x.invalid'
const APP_PATH = /^\/apps\/([0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})$/
const CONTROL = /[\p{Cc}\p{Cf}]/u

// The URL parser drops tabs and newlines and folds backslashes and dot
// segments, so the raw string is checked before it is parsed, and the result
// is rebuilt from the validated parts rather than returned.
export function rebuildAppDeepLink(path: string): string | null {
  if (path.length < 2 || path[0] !== '/' || path[1] === '/' || path[1] === '\\') {
    return null
  }
  if (path.includes('\\') || path.includes(':') || path.includes('#') || CONTROL.test(path)) {
    return null
  }
  let url: URL
  try {
    url = new URL(path, PARSE_BASE)
  } catch {
    return null
  }
  const rawPathname = path.split('?')[0]
  if (url.origin !== PARSE_BASE || url.hash !== '' || url.pathname !== rawPathname) {
    return null
  }
  const match = APP_PATH.exec(url.pathname)
  if (!match) {
    return null
  }
  const keys = [...url.searchParams.keys()]
  if (keys.length === 0) {
    return RouterPage.APP(match[1])
  }
  if (keys.some((k) => k !== 'p')) {
    return null
  }
  const p = readAppPath(url.searchParams)
  return p === null ? null : `${RouterPage.APP(match[1])}?${appSearchParams(p).toString()}`
}

// Only the consent route and an app deep link may be remembered: the value
// ends up in window.location.assign, so anything else would be an open redirect.
function allowedDestination(path: string): string | null {
  return path.startsWith(CONSENT_PREFIX) ? path : rebuildAppDeepLink(path)
}

export function rememberPostLoginRedirect(path: string): void {
  const destination = allowedDestination(path)
  if (destination === null) {
    return
  }
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ path: destination, at: Date.now() }))
  } catch {
    // storage unavailable: the user lands on the home page after sign-in instead
  }
}

export function takePostLoginRedirect(): string {
  let raw: string | null = null
  try {
    raw = sessionStorage.getItem(KEY)
    sessionStorage.removeItem(KEY)
  } catch {
    return '/'
  }
  if (!raw) {
    return '/'
  }
  try {
    const { path, at } = JSON.parse(raw) as { path?: unknown; at?: unknown }
    if (typeof path === 'string' && typeof at === 'number' && Date.now() - at <= MAX_AGE_MS) {
      return allowedDestination(path) ?? '/'
    }
  } catch {
    // corrupt entry: treated as absent
  }
  return '/'
}

export function clearPostLoginRedirect(): void {
  try {
    sessionStorage.removeItem(KEY)
  } catch {
    // nothing to clear
  }
}
