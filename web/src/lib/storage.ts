import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_CONFIG_KEY, APP_LOCK_FRESH_KEY, APP_LOCK_SEEN_KEY } from '@/features/appLock/keys'

export const TOKEN_KEY = 'token'
// The user the stored token was issued to. The transaction store's owner is
// checked against it: the clear at sign-in may not have reached a stalled
// IndexedDB, so the store cannot vouch for the session by itself.
const SESSION_USER_KEY = 'sessionUserId'
// Set by a deletion schedule request before it is sent (see api/client).
export const DELETION_CLEANUP_KEY = 'econumo.deletionCleanup'
// A heartbeat of a deletion schedule request still awaiting its response, in any tab:
// the page refreshes it every 2 s, so a stamp older than the live window was
// left by a tab that died. Background tabs throttle timers to about once a
// second, well inside the window.
export const DELETION_CONFIRM_IN_FLIGHT_KEY = 'econumo.deletionConfirmInFlight'
export const DELETION_CONFIRM_IN_FLIGHT_LIVE_MS = 10_000
// Set once a deletion is believed committed and kept until the local sign-out
// finished. The next start finishes it, before anyone can sign in; a sign-in
// drops it, because from then on the stores hold a live session's data.
export const DELETION_CLEANUP_OWED_KEY = 'econumo.deletionCleanupOwed'
// The user whose session the owed clean-up ends, kept beside it: the token and
// session user are gone by the time a cut-short clean-up resumes, and this
// device's push state is filed under that user.
export const DELETION_CLEANUP_OWED_USER_KEY = 'econumo.deletionCleanupOwedUser'

export interface TabSession {
  generation: number
  token: string | null
  userId: string | null
}

// The session this tab itself last signed in, out or recorded the user of,
// kept as it was stored then. Another tab's sign-in changes localStorage but
// not this, so the persisted cache can tell the session its memory belongs to
// from a foreign one.
let tabSession: TabSession = { generation: 0, token: null, userId: null }

function recordTabSession(token: string | null, userId: string | null): void {
  tabSession = { generation: tabSession.generation + 1, token, userId }
}

export function lastTabSession(): TabSession {
  return tabSession
}

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

export function hasToken(): boolean {
  return getToken() !== null
}

let signInListener: (() => void) | null = null

// The app lock registers here rather than being imported: it reads this module.
export function setSignInListener(listener: (() => void) | null): void {
  signInListener = listener
}

const signedInListeners = new Set<() => void>()

export function onSignedIn(fn: () => void): () => void {
  signedInListeners.add(fn)
  return () => {
    signedInListeners.delete(fn)
  }
}

function lockOwner(): string | null {
  try {
    const owner: unknown = JSON.parse(localStorage.getItem(APP_LOCK_CONFIG_KEY) ?? 'null')?.userId
    return typeof owner === 'string' ? owner : null
  } catch {
    return null
  }
}

// Every sign-in passes here, so this is the one place that knows both who the
// lock belongs to and who just signed in. Signing in proves more than the PIN
// does: the attempt counter starts over and the tab is not locked.
function startAppLockSession(userId: string | undefined): void {
  const owner = lockOwner()
  if (userId && owner !== null && owner !== userId) {
    localStorage.removeItem(APP_LOCK_CONFIG_KEY)
  }
  localStorage.removeItem(APP_LOCK_ATTEMPTS_KEY)
  try {
    sessionStorage.setItem(APP_LOCK_FRESH_KEY, String(Date.now()))
  } catch {
    // Without the marker the reload after a password login asks for the PIN once.
  }
}

// The user last signed in in this tab, kept past sign-out and expiry so a
// deep link left behind is bound to them, not to whoever signs in next.
const LAST_SESSION_USER_KEY = 'econumo.lastSessionUserId'

export function setToken(token: string, userId?: string): void {
  startAppLockSession(userId)
  // A fresh session is not the one a lost deletion schedule revoked: a later
  // 401 must read as an ordinary expiry, not as that deletion.
  localStorage.removeItem(DELETION_CLEANUP_KEY)
  // A clean-up still owed after a failed resume must not sign this session out
  // at the next start and take its unsent changes with it.
  localStorage.removeItem(DELETION_CLEANUP_OWED_KEY)
  localStorage.removeItem(DELETION_CLEANUP_OWED_USER_KEY)
  localStorage.setItem(TOKEN_KEY, token)
  if (userId) {
    localStorage.setItem(SESSION_USER_KEY, userId)
  } else {
    localStorage.removeItem(SESSION_USER_KEY)
  }
  // The tab's last user is now this one: an earlier user's id left here would
  // bind this user's own deep link to someone else.
  try {
    if (userId) {
      sessionStorage.setItem(LAST_SESSION_USER_KEY, userId)
    } else {
      sessionStorage.removeItem(LAST_SESSION_USER_KEY)
    }
  } catch {
    // storage unavailable: a deep link left in this tab is then unbound
  }
  recordTabSession(token, userId ?? null)
  // After the session is stored, so the app lock sees who is signed in.
  signInListener?.()
  for (const fn of [...signedInListeners]) {
    try {
      fn()
    } catch {
      // a subscriber's failure does not undo the sign-in
    }
  }
}

export function removeToken(): void {
  const user = localStorage.getItem(SESSION_USER_KEY)
  if (user !== null) {
    try {
      sessionStorage.setItem(LAST_SESSION_USER_KEY, user)
    } catch {
      // storage unavailable: a deep link left in this tab is then unbound
    }
  }
  localStorage.removeItem(APP_LOCK_SEEN_KEY)
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(SESSION_USER_KEY)
  recordTabSession(null, null)
}

export function getSessionUserId(): string | null {
  return localStorage.getItem(SESSION_USER_KEY)
}

export function getLastSessionUserId(): string | null {
  try {
    return sessionStorage.getItem(LAST_SESSION_USER_KEY)
  } catch {
    return null
  }
}

// For a session signed in before the user was kept. Never replaces one: a
// late response from a previous session must not relabel the current one.
export function rememberSessionUser(userId: string): void {
  if (!hasToken() || getSessionUserId() !== null) {
    return
  }
  localStorage.setItem(SESSION_USER_KEY, userId)
  recordTabSession(getToken(), userId)
}

export function getItem(key: string): unknown {
  const value = localStorage.getItem(key)
  if (value === null) {
    return null
  }
  try {
    return JSON.parse(value)
  } catch {
    return null
  }
}

export function setItem(key: string, value: unknown): void {
  const encoded = JSON.stringify(value)
  localStorage.setItem(key, encoded)
}

export function removeItem(key: string): void {
  localStorage.removeItem(key)
}
