const KEY = 'econumo.postLoginRedirect'
const MAX_AGE_MS = 10 * 60 * 1000
const CONSENT_PREFIX = '/oauth/authorize?'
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

function allowed(path: string): string | null {
  if (path.startsWith(CONSENT_PREFIX)) {
    return path
  }
  return addTransactionLink(path)?.path ?? null
}

// Only the consent route and the reminder links may be remembered: the value
// ends up in window.location.assign, so anything else would be an open redirect.
export function rememberPostLoginRedirect(path: string): void {
  const kept = allowed(path)
  if (kept === null) {
    return
  }
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ path: kept, at: Date.now() }))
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
    if (typeof path === 'string' && typeof at === 'number' && allowed(path) === path && Date.now() - at <= MAX_AGE_MS) {
      return path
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
