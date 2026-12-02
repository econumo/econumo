import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_FRESH_KEY, appLockAttemptsKey } from '@/features/appLock/keys'
import { migrateLegacyLock } from '@/features/appLock/legacy'

const TOKEN_KEY = 'token'
// The user the stored token was issued to. The transaction store's owner is
// checked against it: the clear at sign-in may not have reached a stalled
// IndexedDB, so the store cannot vouch for the session by itself.
const SESSION_USER_KEY = 'sessionUserId'

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

export function hasToken(): boolean {
  return getToken() !== null
}

// proven: the sign-in checked a password or a provider; opening a desktop
// profile without a password proves nothing.
type SignInListener = (proven: boolean) => void

let signInListener: SignInListener | null = null

// The app lock registers here rather than being imported: it reads this module.
export function setSignInListener(listener: SignInListener | null): void {
  signInListener = listener
}

// Every sign-in passes here, after the session is stored, so the lock reads the
// new user's keys. A proven sign-in proves more than the PIN does: that user's
// attempt counter starts over and the tab is not locked. Every other user's
// lock is kept.
function startAppLockSession(userId: string | null, proven: boolean): void {
  if (userId !== null) {
    migrateLegacyLock(userId)
  }
  try {
    if (proven) {
      sessionStorage.setItem(APP_LOCK_FRESH_KEY, JSON.stringify({ userId, at: Date.now() }))
    } else {
      sessionStorage.removeItem(APP_LOCK_FRESH_KEY)
    }
  } catch {
    // Without the marker the reload after a password login asks for the PIN once.
  }
  if (proven) {
    localStorage.removeItem(userId === null ? APP_LOCK_ATTEMPTS_KEY : appLockAttemptsKey(userId))
  }
  signInListener?.(proven)
}

// The user goes in before the token: another tab reacts to the token event and
// must find the new user's lock by then, not a session with no user.
export function setToken(token: string, userId?: string, options: { proven?: boolean } = {}): void {
  if (userId) {
    localStorage.setItem(SESSION_USER_KEY, userId)
  } else {
    localStorage.removeItem(SESSION_USER_KEY)
  }
  localStorage.setItem(TOKEN_KEY, token)
  startAppLockSession(userId || null, options.proven ?? true)
}

export function removeToken(): void {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(SESSION_USER_KEY)
}

export function getSessionUserId(): string | null {
  return localStorage.getItem(SESSION_USER_KEY)
}

// For a session signed in before the user was kept. Never replaces one: a
// late response from a previous session must not relabel the current one.
export function rememberSessionUser(userId: string): void {
  if (!hasToken() || getSessionUserId() !== null) {
    return
  }
  localStorage.setItem(SESSION_USER_KEY, userId)
  migrateLegacyLock(userId)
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
