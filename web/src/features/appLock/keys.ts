// Kept import-free: lib/storage.ts needs these at sign-in, and the rest of the
// feature imports lib/storage.ts.
// The device-wide lock of builds before per-user locks. Still read by a session
// that has not recorded its user yet, and moved to its owner's keys.
export const APP_LOCK_CONFIG_KEY = 'econumo.appLock'
export const APP_LOCK_ATTEMPTS_KEY = 'econumo.appLock.attempts'
// sessionStorage: set by every sign-in so the reload that follows a password
// login does not ask for the PIN that was just made unnecessary.
export const APP_LOCK_FRESH_KEY = 'econumo.appLock.fresh'
// sessionStorage: when this tab was last unlocked and on screen, so a reload
// within "Lock after" does not ask again. Per tab: a new tab or a fresh
// launch has none and starts locked.
export const APP_LOCK_SEEN_KEY = 'econumo.appLock.seen'

export function appLockConfigKey(userId: string): string {
  return `${APP_LOCK_CONFIG_KEY}.${userId}`
}

export function appLockAttemptsKey(userId: string): string {
  return `${APP_LOCK_ATTEMPTS_KEY}.${userId}`
}
