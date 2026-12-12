import { RouterPage } from '@/app/router-pages'
import { appSearchParams, readAppPath } from '@/features/apps/protocol'
import { getLastSessionUserId, getSessionUserId } from '@/lib/storage'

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

const ADD_TRANSACTION_SOURCES = ['push', 'telegram'] as const

export type AddTransactionSource = (typeof ADD_TRANSACTION_SOURCES)[number]

// A reminder's link is rebuilt from its two known parameters, so nothing else
// from the query reaches window.location.assign.
export function addTransactionLink(path: string): { path: string; source: AddTransactionSource } | null {
  try {
    const url = new URL(path, 'http://app.invalid')
    const source = ADD_TRANSACTION_SOURCES.find((s) => s === url.searchParams.get('src'))
    if (url.origin !== 'http://app.invalid' || url.pathname !== '/' || url.searchParams.get('add') !== 'transaction' || !source) {
      return null
    }
    return { path: `/?add=transaction&src=${source}`, source }
  } catch {
    return null
  }
}

// Only the consent route, an app deep link and the reminder links may be
// remembered: the value ends up in window.location.assign, so anything else
// would be an open redirect.
function allowedDestination(path: string): string | null {
  if (path.startsWith(CONSENT_PREFIX)) {
    return path
  }
  return addTransactionLink(path)?.path ?? rebuildAppDeepLink(path)
}

// A stored reminder link is restored only as kept; an app deep link is
// restored rebuilt.
function restoredDestination(path: string): string | null {
  const add = addTransactionLink(path)
  if (add !== null) {
    return add.path === path ? path : null
  }
  return allowedDestination(path)
}

export function rememberPostLoginRedirect(path: string): void {
  const destination = allowedDestination(path)
  if (destination === null) {
    return
  }
  // An app link left behind by a session (expired or signed out in this tab) is
  // that user's, never the next person's to land in.
  const user = rebuildAppDeepLink(destination) !== null ? getSessionUserId() ?? getLastSessionUserId() : null
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ path: destination, at: Date.now(), ...(user !== null ? { user } : {}) }))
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
    const { path, at, user } = JSON.parse(raw) as { path?: unknown; at?: unknown; user?: unknown }
    if (user !== undefined && user !== getSessionUserId()) {
      return '/'
    }
    if (typeof path === 'string' && typeof at === 'number' && Date.now() - at <= MAX_AGE_MS) {
      return restoredDestination(path) ?? '/'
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

// A reminder's link belongs to the session that was signed out; an app's
// authorization request in progress is not, so it stays.
export function clearAddTransactionLink(): void {
  try {
    const raw = sessionStorage.getItem(KEY)
    const path = raw ? (JSON.parse(raw) as { path?: unknown }).path : undefined
    if (typeof path === 'string' && addTransactionLink(path) !== null) {
      sessionStorage.removeItem(KEY)
    }
  } catch {
    // unreadable entry: never restored either
  }
}
