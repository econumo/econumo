import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_CONFIG_KEY, appLockAttemptsKey, appLockConfigKey } from './keys'

// Import-free but for the keys, like keys.ts: lib/storage.ts runs this at sign-in.
// A device lock goes to its owner only, so another user signing in first never
// takes or drops it. It replaces a per-user lock already there: only a tab of an
// older build still writes the device key, so it holds the newer choice.
export function migrateLegacyLock(userId: string): void {
  const raw = localStorage.getItem(APP_LOCK_CONFIG_KEY)
  if (raw === null) {
    return
  }
  let value: unknown = null
  try {
    value = JSON.parse(raw)
  } catch {
    // unreadable: it never locked anything
  }
  const record = typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : null
  const owner = record?.userId
  if (typeof owner === 'string' && owner !== '' && owner !== userId) {
    return
  }
  if (record !== null) {
    localStorage.setItem(appLockConfigKey(userId), JSON.stringify({ ...record, userId }))
    const attempts = localStorage.getItem(APP_LOCK_ATTEMPTS_KEY)
    if (attempts === null) {
      localStorage.removeItem(appLockAttemptsKey(userId))
    } else {
      localStorage.setItem(appLockAttemptsKey(userId), attempts)
    }
  }
  localStorage.removeItem(APP_LOCK_CONFIG_KEY)
  localStorage.removeItem(APP_LOCK_ATTEMPTS_KEY)
}
